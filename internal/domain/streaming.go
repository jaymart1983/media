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
	key           string
	dir           string
	item          *CinemaLibraryItem
	audioTrack    int
	quality       string
	segDuration   int
	totalSegs     int
	mu            sync.Mutex
	workerStart   int
	workerRunning bool
	workerGen     uint64
	workerStarted time.Time
	lastExitErr   string
	useSWFallback bool
	cancel        context.CancelFunc
	lastAccess    time.Time
}

// StreamEngine serves HTTP 206 Direct Play, on-the-fly Intel VAAPI/QSV (or CPU fallback) HLS transcoding
// under /temp/hls/<session> with idle reaper cleanup, and on-demand WebVTT subtitle extraction.
type StreamEngine struct {
	store    Store
	resolver *SettingsResolver
	engine   TranscodeEngine
	logger   *slog.Logger

	segWaitTimeout time.Duration // defaults to 25s; overridable in tests
	disableSpawn   bool          // test hook to avoid spawning real ffmpeg in unit tests

	vaapiOnce  sync.Once
	vaapiAvail bool

	mu       sync.Mutex
	sessions map[string]*hlsSession
}

// NewStreamEngine initializes the built-in streaming engine.
func NewStreamEngine(store Store, resolver *SettingsResolver, engine TranscodeEngine, logger *slog.Logger) *StreamEngine {
	if logger == nil {
		logger = slog.Default()
	}
	return &StreamEngine{
		store:          store,
		resolver:       resolver,
		engine:         engine,
		logger:         logger,
		segWaitTimeout: 25 * time.Second,
		sessions:       make(map[string]*hlsSession),
	}
}

func (se *StreamEngine) segmentWaitTimeout() time.Duration {
	if se.segWaitTimeout > 0 {
		return se.segWaitTimeout
	}
	return 25 * time.Second
}

// parseHLSQuality normalizes optional ?quality= query parameter into (canonical, maxWidth, bitrateKbps).
func parseHLSQuality(raw string) (string, int, int) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1080p_high", "1080p-high", "1080h":
		return "1080p_high", 1920, 12000
	case "1080p", "1080":
		return "1080p", 1920, 8000
	case "720p", "720":
		return "720p", 1280, 4000
	case "480p", "480":
		return "480p", 854, 1500
	default:
		return "", 1920, 0
	}
}

func hlsSessionKey(itemID string, audioTrack int, quality ...string) string {
	q := ""
	if len(quality) > 0 {
		q, _, _ = parseHLSQuality(quality[0])
	}
	raw := fmt.Sprintf("vod:%s:%d", itemID, audioTrack)
	if q != "" {
		raw += ":" + q
	}
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:8])
}

func (se *StreamEngine) vaapiAvailable(ctx context.Context) bool {
	se.vaapiOnce.Do(func() {
		if _, err := os.Stat("/dev/dri/renderD128"); err != nil {
			return
		}
		if se.engine != nil {
			caps := se.engine.Capabilities(ctx)
			if !caps.FFmpegAvailable || !caps.DRIAvailable {
				return
			}
		}
		out, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
		if err == nil && strings.Contains(string(out), "h264_vaapi") {
			se.vaapiAvail = true
		}
	})
	return se.vaapiAvail
}

func highestWrittenSeg(dir string, minSeg int) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return -1
	}
	highest := -1
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "seg_") || !strings.HasSuffix(name, ".ts") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg_"), ".ts"))
		if err != nil || n < minSeg {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() <= 0 {
			continue
		}
		if n > highest {
			highest = n
		}
	}
	return highest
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
	sess.workerRunning = true
	sess.workerGen++
	gen := sess.workerGen
	sess.workerStarted = time.Now()
	useSWFallback := sess.useSWFallback
	sess.mu.Unlock()

	if se.disableSpawn {
		return
	}

	segDur := sess.segDuration
	startSec := startSeg * segDur
	item := sess.item
	var caps TranscodeCapabilities
	if se.engine != nil {
		caps = se.engine.Capabilities(context.Background())
	}

	kfExpr := fmt.Sprintf("expr:gte(t,n_forced*%d)", segDur)
	vc := strings.ToLower(item.VideoCodec)
	useVAAPI := !useSWFallback && se.vaapiAvailable(context.Background())
	qCanon, maxW, bitrateKbps := parseHLSQuality(sess.quality)
	pipeline := "libx264"

	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	if qCanon == "" && (vc == "h264" || vc == "avc") && item.Width > 0 && item.Width <= 1920 && startSeg == 0 {
		pipeline = "copy"
		if startSec > 0 {
			args = append(args, "-ss", strconv.Itoa(startSec))
		}
		args = append(args, "-i", item.FilePath, "-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", sess.audioTrack), "-c:v", "copy")
	} else if useVAAPI {
		// Full Intel VAAPI hardware decode + hardware scale + hardware H.264 encode (>1.7x-3.5x realtime on 4K 10-bit HEVC).
		pipeline = "vaapi"
		targetW := item.Width
		if targetW <= 0 || targetW > maxW {
			targetW = maxW
		}
		targetW &^= 1
		if targetW < 2 {
			targetW = maxW
		}
		args = append(args,
			"-hwaccel", "vaapi",
			"-hwaccel_device", "/dev/dri/renderD128",
			"-hwaccel_output_format", "vaapi",
		)
		if startSec > 0 {
			args = append(args, "-ss", strconv.Itoa(startSec))
		}
		args = append(args,
			"-i", item.FilePath,
			"-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", sess.audioTrack),
			"-vf", fmt.Sprintf("scale_vaapi=w=%d:h=-2:format=nv12", targetW),
			"-c:v", "h264_vaapi",
		)
		if bitrateKbps > 0 {
			args = append(args,
				"-b:v", fmt.Sprintf("%dk", bitrateKbps),
				"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
				"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2),
			)
		} else {
			args = append(args, "-qp", "23")
		}
		args = append(args, "-force_key_frames", kfExpr)
	} else if caps.QSVAvailable {
		pipeline = "qsv"
		if startSec > 0 {
			args = append(args, "-ss", strconv.Itoa(startSec))
		}
		args = append(args,
			"-i", item.FilePath,
			"-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", sess.audioTrack),
			"-init_hw_device", "qsv=hw", "-filter_hw_device", "hw",
			"-vf", fmt.Sprintf("scale=min(%d\\,iw):-2,format=nv12", maxW),
			"-c:v", "h264_qsv", "-preset", "veryfast",
		)
		if bitrateKbps > 0 {
			args = append(args,
				"-b:v", fmt.Sprintf("%dk", bitrateKbps),
				"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
				"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2),
			)
		} else {
			args = append(args, "-global_quality", "23")
		}
		args = append(args, "-force_key_frames", kfExpr)
	} else {
		pipeline = "libx264"
		if startSec > 0 {
			args = append(args, "-ss", strconv.Itoa(startSec))
		}
		args = append(args,
			"-i", item.FilePath,
			"-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", sess.audioTrack),
			"-vf", fmt.Sprintf("scale=min(%d\\,iw):-2,format=yuv420p", maxW),
			"-c:v", "libx264", "-preset", "veryfast",
		)
		if bitrateKbps > 0 {
			args = append(args,
				"-b:v", fmt.Sprintf("%dk", bitrateKbps),
				"-maxrate", fmt.Sprintf("%dk", bitrateKbps),
				"-bufsize", fmt.Sprintf("%dk", bitrateKbps*2),
			)
		} else {
			args = append(args, "-crf", "22")
		}
		args = append(args, "-force_key_frames", kfExpr)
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

	se.logger.Info("hls ffmpeg worker started", "item", item.ID, "title", item.Title, "session", sess.key, "start_seg", startSeg, "pipeline", pipeline)

	go func() {
		startedAt := time.Now()
		cmd := exec.CommandContext(sessCtx, "ffmpeg", args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		elapsed := time.Since(startedAt)
		errText := strings.TrimSpace(stderr.String())

		shouldFallback := false
		sess.mu.Lock()
		if sess.workerGen == gen {
			sess.workerRunning = false
			if err != nil && sessCtx.Err() == nil {
				sess.lastExitErr = errText
				if sess.lastExitErr == "" {
					sess.lastExitErr = err.Error()
				}
				if pipeline == "vaapi" && !sess.useSWFallback && elapsed < 10*time.Second {
					firstSeg := filepath.Join(sess.dir, fmt.Sprintf("seg_%05d.ts", startSeg))
					if info, serr := os.Stat(firstSeg); serr != nil || info.Size() == 0 {
						sess.useSWFallback = true
						shouldFallback = true
					}
				}
			}
		}
		sess.mu.Unlock()

		if err != nil && sessCtx.Err() == nil {
			se.logger.Warn("hls ffmpeg transcode exited with error",
				"item", item.ID,
				"session", sess.key,
				"start_seg", startSeg,
				"pipeline", pipeline,
				"elapsed", elapsed.Round(time.Millisecond).String(),
				"fallback", shouldFallback,
				"err", err,
				"stderr", errText,
			)
			if shouldFallback {
				se.startHLSWorker(sess, startSeg)
			}
		} else if sessCtx.Err() == nil {
			se.logger.Info("hls ffmpeg transcode finished",
				"item", item.ID,
				"session", sess.key,
				"start_seg", startSeg,
				"pipeline", pipeline,
				"elapsed", elapsed.Round(time.Millisecond).String(),
			)
		}
	}()
}

func (se *StreamEngine) buildHLSSession(ctx context.Context, item *CinemaLibraryItem, audioTrack int, quality string, key string) (*hlsSession, error) {
	sessDir := filepath.Join(se.hlsRootDir(ctx), key)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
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
	qCanon, _, _ := parseHLSQuality(quality)
	return &hlsSession{
		key:         key,
		dir:         sessDir,
		item:        &itemCopy,
		audioTrack:  audioTrack,
		quality:     qCanon,
		segDuration: segDur,
		totalSegs:   totalSegs,
		lastAccess:  time.Now(),
	}, nil
}

func (se *StreamEngine) ensureHLSSession(ctx context.Context, item *CinemaLibraryItem, audioTrack int, quality string, startSec int) (*hlsSession, error) {
	if startSec < 0 {
		startSec = 0
	}
	if audioTrack < 0 {
		audioTrack = 0
	}
	qCanon, _, _ := parseHLSQuality(quality)
	key := hlsSessionKey(item.ID, audioTrack, qCanon)

	se.mu.Lock()
	if existing, ok := se.sessions[key]; ok {
		existing.lastAccess = time.Now()
		se.mu.Unlock()
		return existing, nil
	}

	sess, err := se.buildHLSSession(ctx, item, audioTrack, qCanon, key)
	if err != nil {
		se.mu.Unlock()
		return nil, err
	}
	se.sessions[key] = sess
	se.mu.Unlock()

	startSeg := startSec / sess.segDuration
	if startSeg >= sess.totalSegs {
		startSeg = 0
	}
	firstSeg := filepath.Join(sess.dir, fmt.Sprintf("seg_%05d.ts", startSeg))
	if info, err := os.Stat(firstSeg); err != nil || info.Size() == 0 {
		se.startHLSWorker(sess, startSeg)
	}

	// Wait briefly (up to 4s) for the initial segment so playback starts cleanly without buffering retries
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

func (se *StreamEngine) recoverHLSSession(ctx context.Context, item *CinemaLibraryItem, sessKey string) (*hlsSession, bool) {
	if item == nil || item.FilePath == "" {
		return nil, false
	}
	matchedAudio := -1
	matchedQuality := ""
	qualities := []string{"", "1080p_high", "1080p", "720p", "480p"}
	for _, q := range qualities {
		for track := 0; track < 12; track++ {
			if hlsSessionKey(item.ID, track, q) == sessKey {
				matchedAudio = track
				matchedQuality = q
				break
			}
		}
		if matchedAudio >= 0 {
			break
		}
	}
	if matchedAudio < 0 {
		// Allow recovery if an existing directory for sessKey is already on disk
		if info, err := os.Stat(filepath.Join(se.hlsRootDir(ctx), sessKey)); err == nil && info.IsDir() {
			matchedAudio = 0
		} else {
			return nil, false
		}
	}

	se.mu.Lock()
	defer se.mu.Unlock()
	if existing, ok := se.sessions[sessKey]; ok {
		existing.lastAccess = time.Now()
		return existing, true
	}
	sess, err := se.buildHLSSession(ctx, item, matchedAudio, matchedQuality, sessKey)
	if err != nil {
		return nil, false
	}
	se.sessions[sessKey] = sess
	se.logger.Info("hls session recovered", "item", item.ID, "session", sessKey, "audio_track", matchedAudio, "quality", matchedQuality)
	return sess, true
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
	mux.Handle("GET /api/watch-progress/{id}/viewers", reqStreamAuth(s.handleGetItemViewerStatuses))
	mux.Handle("POST /api/watch-progress/{id}/branch", reqStreamAuth(s.handleBranchWatchProgress))
	mux.Handle("PUT /api/watch-progress/{id}/watched", reqStreamAuth(s.handleToggleWatched))
	mux.Handle("PUT /api/watch-progress/tv/{tmdbId}/watched", reqStreamAuth(s.handleBulkToggleTVWatched))

	// Auto-Play Next, Parental Alerts & Media Markers (0021)
	mux.Handle("GET /api/playback/{id}/up-next", reqStreamAuth(s.handlePlaybackUpNext))
	mux.Handle("GET /api/parental-alerts", reqStreamAuth(s.handleListParentalAlerts))
	mux.Handle("POST /api/parental-alerts/{id}/dismiss", reqStreamAuth(s.handleDismissParentalAlert))
	mux.Handle("POST /api/parental-alerts/dismiss-all", reqStreamAuth(s.handleDismissAllParentalAlerts))
	mux.Handle("GET /api/markers/status", reqStreamAuth(s.handleGetMarkerScanStatus))
	mux.Handle("POST /api/markers/scan", reqStreamAuth(s.handleStartMarkerScan))
	mux.Handle("POST /api/markers/scan/stop", reqStreamAuth(s.handleStopMarkerScan))
	mux.Handle("GET /api/markers/{id}", reqStreamAuth(s.handleGetItemMarkers))
	mux.Handle("POST /api/markers/detect/{id}", reqStreamAuth(s.handleDetectItemMarkers))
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
	// Always read cached probe metadata from Postgres (<1ms, zero HDD spinup) so both Web and
	// Android TV Options Drawer receive real audio/subtitle track lists immediately; only skip
	// live synchronous ffprobe fallback on TV tokens to eliminate 5-10s HDD spinup delay on Play.
	if item.FilePath != "" {
		var probe *ProbeResult
		if mf, err := s.store.GetMediaFileByPath(ctx, item.FilePath); err == nil && mf != nil {
			probe = &ProbeResult{
				AudioStreams:    mf.AudioStreams,
				SubtitleStreams: ExtractSubtitleStreamsFromProbe(mf.ProbeJSON),
			}
		} else if tvTokenQuery == "" && s.engine != nil {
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
	viewerID := strings.TrimSpace(r.URL.Query().Get("viewer_id"))
	var parentalAlert *ParentalAlert
	if viewerID != "" {
		s.setActiveViewerSession(uid, item.ID, viewerID)
		parentalAlert = s.checkAndRecordParentalAlert(ctx, r, viewerID, item)
		if vp, err := s.store.GetViewerWatchProgress(ctx, viewerID, item.ID); err == nil && vp != nil {
			wp = &WatchProgress{
				UserID:        uid,
				LibraryItemID: item.ID,
				PositionSec:   vp.PositionSec,
				DurationSec:   vp.DurationSec,
				Completed:     vp.Watched,
				UpdatedAt:     vp.UpdatedAt,
			}
		} else {
			wp = nil
		}
	}
	item.ViewerStatuses = s.buildViewerStatusesForItem(ctx, item.ID)
	markers, _ := s.store.GetMediaMarkers(ctx, item.ID)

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
		Markers:        markers,
		ParentalAlert:  parentalAlert,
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
	quality, maxW, bitrateKbps := parseHLSQuality(r.URL.Query().Get("quality"))
	start := r.URL.Query().Get("start")
	tvTok := extractTVToken(r)
	q := []string{}
	if audio != "" {
		q = append(q, "audio="+audio)
	}
	if quality != "" {
		q = append(q, "quality="+quality)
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
	bw := 6000000
	if bitrateKbps > 0 {
		bw = bitrateKbps * 1000
	}
	resH := (maxW * 9) / 16
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d\n/api/stream/%s/playlist.m3u8%s\n", bw, maxW, resH, id, qs)
}

func (s *Service) handleStreamHLSPlaylist(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, r.PathValue("id"))
	if err != nil || item.FilePath == "" {
		http.NotFound(w, r)
		return
	}
	audioIdx, _ := strconv.Atoi(r.URL.Query().Get("audio"))
	quality := r.URL.Query().Get("quality")
	startSec, _ := strconv.Atoi(r.URL.Query().Get("start"))
	sess, err := s.streamEngine.ensureHLSSession(ctx, item, audioIdx, quality, startSec)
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
	ctx := r.Context()
	itemID := r.PathValue("id")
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
		item, err := s.store.GetLibraryItem(ctx, itemID)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sess, ok = s.streamEngine.recoverHLSSession(ctx, item, sessKey)
		if !ok {
			http.NotFound(w, r)
			return
		}
	}
	segPath := filepath.Join(sess.dir, fileName)

	// Parse requested segment index so we can wait cleanly or seek-restart ffmpeg only on genuine seeks.
	segNum := -1
	if strings.HasPrefix(fileName, "seg_") && strings.HasSuffix(fileName, ".ts") {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(fileName, "seg_"), ".ts")); err == nil {
			segNum = n
		}
	}
	if segNum >= 0 && sess.totalSegs > 0 && segNum >= sess.totalSegs {
		http.NotFound(w, r)
		return
	}

	if info, err := os.Stat(segPath); err != nil || info.Size() == 0 {
		if segNum >= 0 {
			sess.mu.Lock()
			workerRunning := sess.workerRunning
			curStart := sess.workerStart
			sess.mu.Unlock()

			// Never kill an active ffmpeg worker that is already transcoding nearby!
			// Only start/restart ffmpeg if:
			//  1) no worker is running, OR
			//  2) user scrubbed backward before curStart, OR
			//  3) user scrubbed >15 segments (~60s) ahead of the active worker's written frontier.
			if !workerRunning {
				s.streamEngine.startHLSWorker(sess, segNum)
			} else if segNum < curStart {
				s.streamEngine.startHLSWorker(sess, segNum)
			} else {
				highest := highestWrittenSeg(sess.dir, curStart)
				frontier := curStart
				if highest > frontier {
					frontier = highest
				}
				if segNum > frontier+15 {
					s.streamEngine.startHLSWorker(sess, segNum)
				}
			}

			// Wait up to 25s for ffmpeg to finish atomically writing this segment (temp_file flag guarantees atomic rename).
			restartedOnce := false
			deadline := time.Now().Add(s.streamEngine.segmentWaitTimeout())
			for time.Now().Before(deadline) {
				if info, serr := os.Stat(segPath); serr == nil && info.Size() > 0 {
					break
				}
				sess.mu.Lock()
				stillRunning := sess.workerRunning
				sess.mu.Unlock()
				if !stillRunning && !restartedOnce {
					restartedOnce = true
					s.streamEngine.startHLSWorker(sess, segNum)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		}
	}

	if info, err := os.Stat(segPath); err != nil || info.Size() == 0 {
		sess.mu.Lock()
		running := sess.workerRunning
		curStart := sess.workerStart
		lastErr := sess.lastExitErr
		sess.mu.Unlock()
		s.streamEngine.logger.Warn("hls segment unavailable after wait; returning 503 retry",
			"item", itemID,
			"session", sessKey,
			"seg", segNum,
			"worker_running", running,
			"worker_start", curStart,
			"highest_seg", highestWrittenSeg(sess.dir, curStart),
			"last_err", lastErr,
		)
		w.Header().Set("Retry-After", "2")
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "segment transcoding in progress, please retry", http.StatusServiceUnavailable)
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
		ViewerID      string  `json:"viewer_id"`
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
	itemID := strings.TrimSpace(r.PathValue("id"))
	uid := userIDFromReq(r)
	completed := false
	if in.Completed != nil {
		completed = *in.Completed
	} else if in.DurationSec > 30 && (in.PositionSec/in.DurationSec) >= 0.90 {
		completed = true
	}
	if !completed && in.DurationSec > 0 && in.PositionSec >= in.DurationSec*0.90 {
		completed = true
	}
	wp := &WatchProgress{
		UserID:        uid,
		LibraryItemID: itemID,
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

	viewerID := strings.TrimSpace(in.ViewerID)
	if viewerID == "" {
		viewerID = strings.TrimSpace(r.Header.Get("X-Media-Viewer-ID"))
	}
	if viewerID == "" {
		viewerID = s.getActiveViewerSession(uid, itemID)
	}
	if viewerID != "" {
		s.setActiveViewerSession(uid, itemID, viewerID)
		_, _ = s.recordViewerProgressWithRollDown(r.Context(), viewerID, itemID, in.PositionSec, in.DurationSec, completed)
	}

	statuses := s.buildViewerStatusesForItem(r.Context(), itemID)
	writeJSON(w, http.StatusOK, map[string]any{
		"progress":        wp,
		"viewer_statuses": statuses,
	})
}
