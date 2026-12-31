package domain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var rxYouTubeKey = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

// ResolvedTrailerStream holds a short-lived direct video (+ optional separate audio) stream resolved via yt-dlp.
type ResolvedTrailerStream struct {
	Key       string    `json:"key"`
	VideoURL  string    `json:"-"`
	AudioURL  string    `json:"-"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	ExpiresAt time.Time `json:"expires_at"`
}

// TrailerStreamResolver resolves YouTube trailer keys into direct stream URLs on-the-fly
// without saving video files to disk, caching resolved URLs in memory until shortly before expiry.
type TrailerStreamResolver struct {
	ytdlpPath  string
	ffmpegPath string
	tmpDir     string
	httpClient *http.Client
	logger     *slog.Logger

	mu       sync.RWMutex
	cache    map[string]*ResolvedTrailerStream
	inflight map[string]*trailerInflight
}

type trailerInflight struct {
	done chan struct{}
	res  *ResolvedTrailerStream
	err  error
}

// NewTrailerStreamResolver creates a new on-the-fly trailer stream resolver.
func NewTrailerStreamResolver(baseTempDir string, logger *slog.Logger) *TrailerStreamResolver {
	if logger == nil {
		logger = slog.Default()
	}
	ytdlp, _ := exec.LookPath("yt-dlp")
	ffmpeg, _ := exec.LookPath("ffmpeg")
	tmpDir := ""
	if strings.TrimSpace(baseTempDir) != "" {
		cand := filepath.Join(strings.TrimSpace(baseTempDir), "ytdlp")
		if err := os.MkdirAll(cand, 0o755); err == nil {
			tmpDir = cand
		}
	}
	return &TrailerStreamResolver{
		ytdlpPath:  ytdlp,
		ffmpegPath: ffmpeg,
		tmpDir:     tmpDir,
		httpClient: &http.Client{Timeout: 0},
		logger:     logger,
		cache:      make(map[string]*ResolvedTrailerStream),
		inflight:   make(map[string]*trailerInflight),
	}
}

// Available reports whether yt-dlp is installed on this host.
func (r *TrailerStreamResolver) Available() bool {
	return r != nil && r.ytdlpPath != ""
}

// Resolve returns cached or freshly resolved direct stream URLs and natural dimensions for a YouTube video key.
func (r *TrailerStreamResolver) Resolve(ctx context.Context, key string) (*ResolvedTrailerStream, error) {
	key = strings.TrimSpace(key)
	if !rxYouTubeKey.MatchString(key) {
		return nil, errors.New("invalid youtube trailer key")
	}
	if !r.Available() {
		return nil, errors.New("yt-dlp not available")
	}

	now := time.Now().UTC()
	r.mu.RLock()
	if hit, ok := r.cache[key]; ok && now.Before(hit.ExpiresAt) {
		r.mu.RUnlock()
		return hit, nil
	}
	r.mu.RUnlock()

	r.mu.Lock()
	if hit, ok := r.cache[key]; ok && now.Before(hit.ExpiresAt) {
		r.mu.Unlock()
		return hit, nil
	}
	if call, ok := r.inflight[key]; ok {
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-call.done:
			return call.res, call.err
		}
	}
	call := &trailerInflight{done: make(chan struct{})}
	r.inflight[key] = call
	r.mu.Unlock()

	res, err := r.resolveFresh(ctx, key)

	r.mu.Lock()
	delete(r.inflight, key)
	if err == nil && res != nil {
		// Keep bounded memory cache (max 256 trailer URLs)
		if len(r.cache) >= 256 {
			for k, v := range r.cache {
				if time.Now().UTC().After(v.ExpiresAt) || len(r.cache) >= 256 {
					delete(r.cache, k)
					if len(r.cache) < 200 {
						break
					}
				}
			}
		}
		r.cache[key] = res
	}
	call.res = res
	call.err = err
	close(call.done)
	r.mu.Unlock()

	return res, err
}

func (r *TrailerStreamResolver) resolveFresh(ctx context.Context, key string) (*ResolvedTrailerStream, error) {
	cCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()

	// Prefer lightweight 480p H.264 MP4 + M4A AAC audio for fast buffering & low GPU load on TV preview panes,
	// falling back to 720p H.264 if 480p isn't offered.
	formatSel := "bestvideo[ext=mp4][height<=480][vcodec^=avc1]+bestaudio[ext=m4a]/bestvideo[ext=mp4][height<=720][vcodec^=avc1]+bestaudio[ext=m4a]/best[ext=mp4][height<=720]/bestvideo[height<=720]+bestaudio/best"
	args := []string{
		"-f", formatSel,
		"--print", "%(width)s %(height)s",
		"-g",
		"--no-warnings",
		"--no-playlist",
		"--no-check-certificates",
		"https://www.youtube.com/watch?v=" + key,
	}
	cmd := exec.CommandContext(cCtx, r.ytdlpPath, args...)
	if r.tmpDir != "" {
		_ = os.MkdirAll(r.tmpDir, 0o755)
		cmd.Env = append(os.Environ(), "TMPDIR="+r.tmpDir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("yt-dlp failed: %s", msg)
	}

	rawLines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	lines := make([]string, 0, len(rawLines))
	for _, ln := range rawLines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) < 2 {
		return nil, errors.New("yt-dlp returned insufficient output")
	}

	width, height := 1280, 720
	dimParts := strings.Fields(lines[0])
	if len(dimParts) >= 2 {
		if w, err := strconv.Atoi(dimParts[0]); err == nil && w > 0 {
			width = w
		}
		if h, err := strconv.Atoi(dimParts[1]); err == nil && h > 0 {
			height = h
		}
	}

	var urls []string
	for _, ln := range lines[1:] {
		if strings.HasPrefix(ln, "http://") || strings.HasPrefix(ln, "https://") {
			urls = append(urls, ln)
		}
	}
	if len(urls) == 0 {
		return nil, errors.New("yt-dlp returned no stream URLs")
	}

	videoURL := urls[0]
	audioURL := ""
	if len(urls) >= 2 {
		audioURL = urls[1]
	}

	expiresAt := time.Now().UTC().Add(3 * time.Hour)
	if parsed, err := url.Parse(videoURL); err == nil {
		if expStr := parsed.Query().Get("expire"); expStr != "" {
			if expUnix, err := strconv.ParseInt(expStr, 10, 64); err == nil && expUnix > 0 {
				t := time.Unix(expUnix, 0).UTC().Add(-15 * time.Minute)
				if t.After(time.Now().UTC().Add(5 * time.Minute)) && t.Before(expiresAt) {
					expiresAt = t
				}
			}
		}
	}

	return &ResolvedTrailerStream{
		Key:       key,
		VideoURL:  videoURL,
		AudioURL:  audioURL,
		Width:     width,
		Height:    height,
		ExpiresAt: expiresAt,
	}, nil
}

// Stream writes a native H.264/AAC MP4 video stream directly to the HTTP response without touching disk.
func (r *TrailerStreamResolver) Stream(w http.ResponseWriter, req *http.Request, key string) {
	resolved, err := r.Resolve(req.Context(), key)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "trailer stream unavailable")
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Trailer-Width", strconv.Itoa(resolved.Width))
	w.Header().Set("X-Trailer-Height", strconv.Itoa(resolved.Height))

	// Case 1: single muxed MP4 stream -> direct proxy (supports Range cleanly)
	if resolved.AudioURL == "" {
		upReq, err := http.NewRequestWithContext(req.Context(), http.MethodGet, resolved.VideoURL, nil)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "invalid upstream stream")
			return
		}
		if rng := req.Header.Get("Range"); rng != "" {
			upReq.Header.Set("Range", rng)
		}
		upReq.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := r.httpClient.Do(upReq)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "upstream trailer fetch failed")
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			r.Invalidate(key)
			writeJSONError(w, http.StatusBadGateway, "upstream trailer rejected")
			return
		}
		if cl := resp.Header.Get("Content-Length"); cl != "" {
			w.Header().Set("Content-Length", cl)
		}
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			w.Header().Set("Content-Range", cr)
		}
		if ar := resp.Header.Get("Accept-Ranges"); ar != "" {
			w.Header().Set("Accept-Ranges", ar)
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
		return
	}

	// Case 2: separate H.264 video + AAC audio -> real-time zero-CPU packet copy (-c copy) into fragmented MP4
	if r.ffmpegPath == "" {
		writeJSONError(w, http.StatusServiceUnavailable, "ffmpeg unavailable for trailer mux")
		return
	}

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "2",
		"-i", resolved.VideoURL,
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "2",
		"-i", resolved.AudioURL,
		"-map", "0:v:0",
		"-map", "1:a:0",
		"-c", "copy",
		"-sn",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	}
	cmd := exec.CommandContext(req.Context(), r.ffmpegPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to open trailer pipe")
		return
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		writeJSONError(w, http.StatusBadGateway, "failed to start trailer mux")
		return
	}

	w.Header().Set("Accept-Ranges", "none")
	w.WriteHeader(http.StatusOK)

	buf := make([]byte, 32*1024)
	flusher, canFlush := w.(http.Flusher)
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil && req.Context().Err() == nil {
		// If upstream URL expired early, clear cache entry so next play re-resolves cleanly
		if strings.Contains(stderr.String(), "403") || strings.Contains(stderr.String(), "410") {
			r.Invalidate(key)
		}
	}
}

// Invalidate removes a cached resolved URL entry.
func (r *TrailerStreamResolver) Invalidate(key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.cache, strings.TrimSpace(key))
	r.mu.Unlock()
}
