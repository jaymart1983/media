package domain

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type hlsSession struct {
	key         string
	dir         string
	item        *CinemaLibraryItem
	audioTrack  int
	segDuration int
	totalSegs   int
	mu          sync.Mutex
	workerStart int
	cancel      context.CancelFunc
	lastAccess  time.Time
}

// StreamEngine serves HTTP 206 Direct Play, on-the-fly Intel QSV (or CPU fallback) HLS transcoding
// under /temp/hls/<session> with idle reaper cleanup, and on-demand WebVTT subtitle extraction.
type StreamEngine struct {
	store    Store
	resolver *SettingsResolver
	engine   TranscodeEngine
	logger   *slog.Logger

	mu       sync.Mutex
	sessions map[string]*hlsSession
}

// NewStreamEngine initializes the built-in streaming engine.
func NewStreamEngine(store Store, resolver *SettingsResolver, engine TranscodeEngine, logger *slog.Logger) *StreamEngine {
	if logger == nil {
		logger = slog.Default()
	}
	return &StreamEngine{
		store:    store,
		resolver: resolver,
		engine:   engine,
		logger:   logger,
		sessions: make(map[string]*hlsSession),
	}
}

// Start launches the periodic idle HLS session reaper (cleans up /temp/hls/<session> after 10m idle).
func (se *StreamEngine) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				se.stopAll()
				return
			case <-ticker.C:
				se.reapIdle(10 * time.Minute)
			}
		}
	}()
}

func (se *StreamEngine) hlsRootDir(ctx context.Context) string {
	cfg := se.resolver.Resolve(ctx)
	base := cfg.TranscodeTempDir
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "hls")
}

func (se *StreamEngine) stopAll() {
	se.mu.Lock()
	defer se.mu.Unlock()
	for k, s := range se.sessions {
		s.mu.Lock()
		if s.cancel != nil {
			s.cancel()
		}
		s.mu.Unlock()
		_ = os.RemoveAll(s.dir)
		delete(se.sessions, k)
	}
}

func (se *StreamEngine) reapIdle(maxIdle time.Duration) {
	cutoff := time.Now().Add(-maxIdle)
	se.mu.Lock()
	defer se.mu.Unlock()
	for k, s := range se.sessions {
		if s.lastAccess.Before(cutoff) {
			s.mu.Lock()
			if s.cancel != nil {
				s.cancel()
			}
			s.mu.Unlock()
			_ = os.RemoveAll(s.dir)
			delete(se.sessions, k)
		}
	}
}

func (se *StreamEngine) startHLSWorker(sess *hlsSession, startSeg int) {
	sess.mu.Lock()
	if sess.cancel != nil {
		sess.cancel()
	}
	sessCtx, cancel := context.WithCancel(context.Background())
	sess.cancel = cancel
	sess.workerStart = startSeg
	sess.mu.Unlock()

	segDur := sess.segDuration
	startSec := startSeg * segDur
	item := sess.item
	caps := se.engine.Capabilities(context.Background())

	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	if startSec > 0 {
		args = append(args, "-ss", strconv.Itoa(startSec))
	}
	args = append(args, "-i", item.FilePath, "-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", sess.audioTrack))

	// Hardware Intel QSV 1080p H.264 with exact forced keyframes every segDur seconds so VOD segment numbers & timestamps align
	kfExpr := fmt.Sprintf("expr:gte(t,n_forced*%d)", segDur)
	vc := strings.ToLower(item.VideoCodec)
	if (vc == "h264" || vc == "avc") && item.Width > 0 && item.Width <= 1920 && startSeg == 0 {
		args = append(args, "-c:v", "copy")
	} else if caps.QSVAvailable {
		args = append(args,
			"-init_hw_device", "qsv=hw", "-filter_hw_device", "hw",
			"-vf", "scale=min(1920\\,iw):-2,format=nv12",
			"-c:v", "h264_qsv", "-preset", "veryfast", "-global_quality", "23",
			"-force_key_frames", kfExpr,
		)
	} else {
		args = append(args,
			"-vf", "scale=min(1920\\,iw):-2,format=yuv420p",
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "22",
			"-force_key_frames", kfExpr,
		)
	}

	args = append(args,
		"-c:a", "aac", "-ac", "2", "-b:a", "192k",
		"-sn",
		"-f", "hls",
		"-hls_time", strconv.Itoa(segDur),
		"-hls_list_size", "0",
		"-hls_flags", "independent_segments+temp_file",
		"-start_number", strconv.Itoa(startSeg),
		"-hls_segment_filename", filepath.Join(sess.dir, "seg_%05d.ts"),
		filepath.Join(sess.dir, "ffmpeg_index.m3u8"),
	)

	go func() {
		cmd := exec.CommandContext(sessCtx, "ffmpeg", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil && sessCtx.Err() == nil {
			se.logger.Warn("hls ffmpeg transcode exited", "item", item.ID, "start_seg", startSeg, "err", err, "stderr", strings.TrimSpace(stderr.String()))
		}
	}()
}

func (se *StreamEngine) ensureHLSSession(ctx context.Context, item *CinemaLibraryItem, audioTrack int, startSec int) (*hlsSession, error) {
	if startSec < 0 {
		startSec = 0
	}
	if audioTrack < 0 {
		audioTrack = 0
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("vod:%s:%d", item.ID, audioTrack)))
	key := hex.EncodeToString(h[:8])

	se.mu.Lock()
	if existing, ok := se.sessions[key]; ok {
		existing.lastAccess = time.Now()
		se.mu.Unlock()
		return existing, nil
	}

	sessDir := filepath.Join(se.hlsRootDir(ctx), key)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		se.mu.Unlock()
		return nil, err
	}
	const segDur = 4
	dur := item.DurationSec
	if dur <= 0 {
		dur = 7200
	}
	totalSegs := int(dur / float64(segDur))
	if dur-float64(totalSegs*segDur) > 0.25 {
		totalSegs++
	}
	if totalSegs < 1 {
		totalSegs = 1
	}

	itemCopy := *item
	sess := &hlsSession{
		key:         key,
		dir:         sessDir,
		item:        &itemCopy,
		audioTrack:  audioTrack,
		segDuration: segDur,
		totalSegs:   totalSegs,
		lastAccess:  time.Now(),
	}
	se.sessions[key] = sess
	se.mu.Unlock()

	startSeg := startSec / segDur
	if startSeg >= totalSegs {
		startSeg = 0
	}
	se.startHLSWorker(sess, startSeg)

	// Wait briefly (up to 4s) for the initial segment so playback starts cleanly without buffering retries
	firstSeg := filepath.Join(sessDir, fmt.Sprintf("seg_%05d.ts", startSeg))
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(firstSeg); err == nil && info.Size() > 0 {
			break
		}
		select {
		case <-ctx.Done():
			return sess, nil
		case <-time.After(100 * time.Millisecond):
		}
	}
	return sess, nil
}

func (s *Service) registerStreamingRoutes(mux *http.ServeMux) {
	reqStreamAuth := s.requireMediaOrTVAuth

	mux.Handle("GET /api/stream/{id}/info", reqStreamAuth(s.handleStreamInfo))
	mux.Handle("GET /api/stream/{id}/direct", reqStreamAuth(s.handleStreamDirect))
	mux.Handle("GET /api/stream/{id}/master.m3u8", reqStreamAuth(s.handleStreamHLSMaster))
	mux.Handle("GET /api/stream/{id}/playlist.m3u8", reqStreamAuth(s.handleStreamHLSPlaylist))
	mux.Handle("GET /api/stream/{id}/seg/{session}/{file}", reqStreamAuth(s.handleStreamHLSSegment))
	mux.Handle("GET /api/stream/{id}/subs/{track}", reqStreamAuth(s.handleStreamSubtitleVTT))

	mux.Handle("GET /api/watch-progress", reqStreamAuth(s.handleListWatchProgress))
	mux.Handle("PUT /api/watch-progress/{id}", reqStreamAuth(s.handleSaveWatchProgress))
}

func (s *Service) handleStreamInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "library item not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	tvTokenQuery := ""
	if tok := extractTVToken(r); tok != "" {
		tvTokenQuery = "?tv_token=" + tok
	}

	audioTracks := make([]StreamTrackOption, 0)
	subTracks := make([]StreamTrackOption, 0)
	// Performance: Native TV ExoPlayer demuxes tracks directly in <5ms and does NOT use WebVTT sidecars,
	// so skip synchronous ffprobe on TV tokens (eliminates 5-10s HDD spinup/probe delay on Play!).
	if item.FilePath != "" && tvTokenQuery == "" {
		var probe *ProbeResult
		if mf, err := s.store.GetMediaFileByPath(ctx, item.FilePath); err == nil && mf != nil {
			probe = &ProbeResult{
				AudioStreams:    mf.AudioStreams,
				SubtitleStreams: ExtractSubtitleStreamsFromProbe(mf.ProbeJSON),
			}
		} else if s.engine != nil {
			probeCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			probe, _ = s.engine.ProbeFile(probeCtx, item.FilePath)
			cancel()
		}
		if probe != nil {
			for _, a := range probe.AudioStreams {
				lbl := strings.ToUpper(a.Language)
				if lbl == "" {
					lbl = fmt.Sprintf("Track %d", a.AudioIndex+1)
				}
				if a.Title != "" {
					lbl += " — " + a.Title
				}
				lbl += fmt.Sprintf(" (%s %dch)", strings.ToUpper(a.Codec), a.Channels)
				audioTracks = append(audioTracks, StreamTrackOption{
					Index:    a.AudioIndex,
					Language: a.Language,
					Label:    lbl,
					Codec:    a.Codec,
					Channels: a.Channels,
					Default:  a.IsDefault,
				})
			}
			for _, sub := range probe.SubtitleStreams {
				// Only expose WebVTT sidecar URLs for text-based subtitles; bitmap formats (PGS/VobSub)
				// cannot be converted to WebVTT by ffmpeg (causing 404s) and are decoded natively by ExoPlayer.
				sc := strings.ToLower(strings.TrimSpace(sub.Codec))
				switch sc {
				case "subrip", "srt", "ass", "ssa", "webvtt", "mov_text", "text", "tx3g", "sami", "microdvd":
				default:
					continue
				}
				lbl := strings.ToUpper(sub.Language)
				if lbl == "" {
					lbl = fmt.Sprintf("Subtitle %d", sub.SubIndex+1)
				}
				if sub.Title != "" {
					lbl += " — " + sub.Title
				} else if sub.IsForced {
					lbl += " (Forced)"
				}
				subTracks = append(subTracks, StreamTrackOption{
					Index:    sub.SubIndex,
					Language: sub.Language,
					Label:    lbl,
					Codec:    sub.Codec,
					Default:  sub.IsDefault,
					Forced:   sub.IsForced,
					URL:      fmt.Sprintf("/api/stream/%s/subs/%d.vtt%s", item.ID, sub.SubIndex, tvTokenQuery),
				})
			}
		}
	}

	ext := strings.ToLower(filepath.Ext(item.FilePath))
	vc := strings.ToLower(item.VideoCodec)
	ac := strings.ToLower(item.AudioCodec)
	preferDirect := (ext == ".mp4" || ext == ".m4v" || ext == ".webm") &&
		(item.Width == 0 || item.Width <= 1920) &&
		(vc == "h264" || vc == "avc") &&
		(ac == "aac" || ac == "mp3" || ac == "opus")

	uid := userIDFromReq(r)
	wp, _ := s.store.GetWatchProgress(ctx, uid, item.ID)

	// Find Next Episode if TV show
	var nextEp *CinemaLibraryItem
	if item.MediaType == "tv" {
		if allEps, err := s.store.ListLibraryItems(ctx, "tv", item.Title, 500); err == nil {
			shows := GroupTVShows(allEps)
			for _, sh := range shows {
				for si, sea := range sh.Seasons {
					for ei, ep := range sea.Episodes {
						if ep.ID == item.ID {
							if ei+1 < len(sea.Episodes) {
								cp := sea.Episodes[ei+1]
								nextEp = &cp
							} else if si+1 < len(sh.Seasons) && len(sh.Seasons[si+1].Episodes) > 0 {
								cp := sh.Seasons[si+1].Episodes[0]
								nextEp = &cp
							}
						}
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, StreamInfo{
		Item:           *item,
		DirectPlayURL:  fmt.Sprintf("/api/stream/%s/direct%s", item.ID, tvTokenQuery),
		HLSURL:         fmt.Sprintf("/api/stream/%s/master.m3u8%s", item.ID, tvTokenQuery),
		PreferDirect:   preferDirect,
		AudioTracks:    audioTracks,
		SubtitleTracks: subTracks,
		Progress:       wp,
		NextEpisode:    nextEp,
	})
}

func (s *Service) handleStreamDirect(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.GetLibraryItem(r.Context(), r.PathValue("id"))
	if err != nil || item.FilePath == "" {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(item.FilePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch strings.ToLower(filepath.Ext(item.FilePath)) {
	case ".mp4", ".m4v":
		w.Header().Set("Content-Type", "video/mp4")
	case ".webm":
		w.Header().Set("Content-Type", "video/webm")
	case ".mkv":
		w.Header().Set("Content-Type", "video/x-matroska")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, filepath.Base(item.FilePath), info.ModTime(), f)
}

func (s *Service) handleStreamHLSMaster(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	audio := r.URL.Query().Get("audio")
	start := r.URL.Query().Get("start")
	tvTok := extractTVToken(r)
	q := []string{}
	if audio != "" {
		q = append(q, "audio="+audio)
	}
	if start != "" {
		q = append(q, "start="+start)
	}
	if tvTok != "" {
		q = append(q, "tv_token="+tvTok)
	}
	qs := ""
	if len(q) > 0 {
		qs = "?" + strings.Join(q, "&")
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-STREAM-INF:BANDWIDTH=6000000,RESOLUTION=1920x1080\n/api/stream/%s/playlist.m3u8%s\n", id, qs)
}

func (s *Service) handleStreamHLSPlaylist(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, r.PathValue("id"))
	if err != nil || item.FilePath == "" {
		http.NotFound(w, r)
		return
	}
	audioIdx, _ := strconv.Atoi(r.URL.Query().Get("audio"))
	startSec, _ := strconv.Atoi(r.URL.Query().Get("start"))
	sess, err := s.streamEngine.ensureHLSSession(ctx, item, audioIdx, startSec)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Build a complete VOD HLS playlist with the full movie runtime right away so the scrubber/progress bar
	// shows the exact total duration (e.g. 1:47:45) instead of a growing live/event window!
	tvSuffix := ""
	if tok := extractTVToken(r); tok != "" {
		tvSuffix = "?tv_token=" + tok
	}
	var b strings.Builder
	b.Grow(sess.totalSegs * 72)
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", sess.segDuration+1)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	rem := item.DurationSec
	if rem <= 0 {
		rem = float64(sess.totalSegs * sess.segDuration)
	}
	for i := 0; i < sess.totalSegs; i++ {
		segLen := float64(sess.segDuration)
		if i == sess.totalSegs-1 {
			left := rem - float64(i*sess.segDuration)
			if left > 0.1 && left < segLen {
				segLen = left
			}
		}
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n/api/stream/%s/seg/%s/seg_%05d.ts%s\n", segLen, item.ID, sess.key, i, tvSuffix)
	}
	b.WriteString("#EXT-X-ENDLIST\n")

	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Service) handleStreamHLSSegment(w http.ResponseWriter, r *http.Request) {
	sessKey := r.PathValue("session")
	fileName := filepath.Base(r.PathValue("file"))
	if strings.Contains(sessKey, "/") || strings.Contains(sessKey, "..") || (!strings.HasSuffix(fileName, ".ts") && !strings.HasSuffix(fileName, ".m4s")) {
		http.NotFound(w, r)
		return
	}
	s.streamEngine.mu.Lock()
	sess, ok := s.streamEngine.sessions[sessKey]
	if ok {
		sess.lastAccess = time.Now()
	}
	s.streamEngine.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	segPath := filepath.Join(sess.dir, fileName)

	// Parse requested segment index so we can wait briefly or seek-restart ffmpeg when user scrubs!
	segNum := -1
	if strings.HasPrefix(fileName, "seg_") && strings.HasSuffix(fileName, ".ts") {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(fileName, "seg_"), ".ts")); err == nil {
			segNum = n
		}
	}

	if _, err := os.Stat(segPath); err != nil && segNum >= 0 {
		// If user scrubbed backward or far ahead of ffmpeg's current worker, restart ffmpeg at segNum
		sess.mu.Lock()
		curStart := sess.workerStart
		sess.mu.Unlock()
		if segNum < curStart || segNum > curStart+10 {
			// Check if an adjacent prior segment exists (meaning ffmpeg is actively transcoding near here)
			prevPath := filepath.Join(sess.dir, fmt.Sprintf("seg_%05d.ts", segNum-3))
			if segNum < curStart {
				s.streamEngine.startHLSWorker(sess, segNum)
			} else if _, perr := os.Stat(prevPath); perr != nil {
				s.streamEngine.startHLSWorker(sess, segNum)
			}
		}

		// Wait up to 10s for ffmpeg to finish atomically writing this segment (temp_file flag guarantees atomic rename)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if info, serr := os.Stat(segPath); serr == nil && info.Size() > 0 {
				break
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}

	if _, err := os.Stat(segPath); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeFile(w, r, segPath)
}

func (s *Service) handleStreamSubtitleVTT(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, r.PathValue("id"))
	if err != nil || item.FilePath == "" {
		http.NotFound(w, r)
		return
	}
	rawTrack := strings.TrimSuffix(strings.TrimSpace(r.PathValue("track")), ".vtt")
	trackIdx, err := strconv.Atoi(rawTrack)
	if err != nil || trackIdx < 0 {
		http.Error(w, "invalid track index", http.StatusBadRequest)
		return
	}

	subsDir := filepath.Join(s.streamEngine.hlsRootDir(ctx), "subs")
	_ = os.MkdirAll(subsDir, 0o755)
	cacheFile := filepath.Join(subsDir, fmt.Sprintf("%s_%d.vtt", item.ID, trackIdx))
	if data, err := os.ReadFile(cacheFile); err == nil && len(data) > 0 {
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		_, _ = w.Write(data)
		return
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-i", item.FilePath, "-map", fmt.Sprintf("0:s:%d", trackIdx), "-f", "webvtt", "pipe:1")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.Len() == 0 {
		// Return valid empty WebVTT instead of 404 so players never stall/retry forever on non-text tracks
		w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=300")
		_, _ = w.Write([]byte("WEBVTT\n\n"))
		return
	}
	_ = os.WriteFile(cacheFile, out.Bytes(), 0o644)
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(out.Bytes())
}

func (s *Service) handleListWatchProgress(w http.ResponseWriter, r *http.Request) {
	uid := userIDFromReq(r)
	list, err := s.store.ListWatchProgress(r.Context(), uid, 30)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"progress": list})
}

func (s *Service) handleSaveWatchProgress(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PositionSec   float64 `json:"position_sec"`
		DurationSec   float64 `json:"duration_sec"`
		Completed     *bool   `json:"completed"`
		AudioTrack    int     `json:"audio_track"`
		SubtitleTrack int     `json:"subtitle_track"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid watch progress payload")
		return
	}
	completed := false
	if in.Completed != nil {
		completed = *in.Completed
	} else if in.DurationSec > 30 && (in.PositionSec/in.DurationSec) >= 0.90 {
		completed = true
	}
	wp := &WatchProgress{
		UserID:        userIDFromReq(r),
		LibraryItemID: r.PathValue("id"),
		PositionSec:   in.PositionSec,
		DurationSec:   in.DurationSec,
		Completed:     completed,
		AudioTrack:    in.AudioTrack,
		SubtitleTrack: in.SubtitleTrack,
	}
	if err := s.store.UpsertWatchProgress(r.Context(), wp); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"progress": wp})
}
