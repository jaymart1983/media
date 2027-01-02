package domain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHandleStreamHLSSegment_RecoveryAndProtection(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("TRANSCODE_TEMP_DIR", tempDir)
	store := NewMemoryStore()
	resolver := NewSettingsResolver(store, nil)
	svc := NewService(Options{Store: store})
	svc.streamEngine = NewStreamEngine(store, resolver, nil, nil)
	svc.streamEngine.segWaitTimeout = 150 * time.Millisecond
	svc.streamEngine.disableSpawn = true

	item := &CinemaLibraryItem{
		ID:          "cars-2-item",
		MediaType:   "movie",
		Title:       "Cars 2",
		VideoCodec:  "hevc",
		AudioCodec:  "eac3",
		Width:       3840,
		Height:      1604,
		DurationSec: 6396,
		FilePath:    "/media/Movies/Cars 2 (2011)/Cars 2 (2011).mkv",
	}
	if err := store.UpsertLibraryItem(context.Background(), item); err != nil {
		t.Fatalf("seed library item: %v", err)
	}

	sessKey := hlsSessionKey(item.ID, 0)
	sessDir := filepath.Join(tempDir, "hls", sessKey)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatalf("mkdir hls dir: %v", err)
	}
	seg291 := filepath.Join(sessDir, "seg_00291.ts")
	if err := os.WriteFile(seg291, []byte("fake-ts-payload"), 0o644); err != nil {
		t.Fatalf("write seg_00291: %v", err)
	}

	// 1. Session missing from memory map (e.g. after container restart) -> recovers from DB + disk and serves 200 OK.
	req := httptest.NewRequest(http.MethodGet, "/api/stream/"+item.ID+"/seg/"+sessKey+"/seg_00291.ts", nil)
	req.SetPathValue("id", item.ID)
	req.SetPathValue("session", sessKey)
	req.SetPathValue("file", "seg_00291.ts")
	rec := httptest.NewRecorder()
	svc.handleStreamHLSSegment(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on recovered disk segment, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Active worker near frontier must NOT be killed when requesting seg_00295 (frontier=291, diff=4 <= 15),
	// and when segment isn't ready yet, returns 503 with Retry-After instead of hard 404.
	svc.streamEngine.mu.Lock()
	sess := svc.streamEngine.sessions[sessKey]
	svc.streamEngine.mu.Unlock()
	if sess == nil {
		t.Fatalf("expected recovered session to be registered in map")
	}
	sess.mu.Lock()
	sess.workerRunning = true
	sess.workerStart = 143
	sess.workerGen = 7
	sess.mu.Unlock()

	req2 := httptest.NewRequest(http.MethodGet, "/api/stream/"+item.ID+"/seg/"+sessKey+"/seg_00295.ts", nil)
	req2.SetPathValue("id", item.ID)
	req2.SetPathValue("session", sessKey)
	req2.SetPathValue("file", "seg_00295.ts")
	rec2 := httptest.NewRecorder()
	svc.handleStreamHLSSegment(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Retry-After when worker actively transcoding nearby, got %d", rec2.Code)
	}
	if rec2.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 503 response")
	}
	sess.mu.Lock()
	gotGen := sess.workerGen
	gotStart := sess.workerStart
	sess.mu.Unlock()
	if gotGen != 7 || gotStart != 143 {
		t.Fatalf("active worker should NOT have been restarted for nearby seg_00295 (gen=%d, start=%d)", gotGen, gotStart)
	}

	// 3. Genuine forward seek far beyond frontier (seg_00400 > 291 + 15) SHOULD restart worker at 400.
	req3 := httptest.NewRequest(http.MethodGet, "/api/stream/"+item.ID+"/seg/"+sessKey+"/seg_00400.ts", nil)
	req3.SetPathValue("id", item.ID)
	req3.SetPathValue("session", sessKey)
	req3.SetPathValue("file", "seg_00400.ts")
	rec3 := httptest.NewRecorder()
	svc.handleStreamHLSSegment(rec3, req3)
	sess.mu.Lock()
	afterSeekGen := sess.workerGen
	afterSeekStart := sess.workerStart
	sess.mu.Unlock()
	if afterSeekGen != 8 || afterSeekStart != 400 {
		t.Fatalf("expected forward seek to restart worker at seg 400 (gen=%d, start=%d)", afterSeekGen, afterSeekStart)
	}

	// 4. Out-of-bounds segment >= totalSegs returns 404 Not Found.
	req4 := httptest.NewRequest(http.MethodGet, "/api/stream/"+item.ID+"/seg/"+sessKey+"/seg_99999.ts", nil)
	req4.SetPathValue("id", item.ID)
	req4.SetPathValue("session", sessKey)
	req4.SetPathValue("file", "seg_99999.ts")
	rec4 := httptest.NewRecorder()
	svc.handleStreamHLSSegment(rec4, req4)
	if rec4.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for out-of-bounds segment, got %d", rec4.Code)
	}
}

func TestHLSQualityTiersAndSessionKeys(t *testing.T) {
	cases := []struct {
		raw      string
		wantName string
		wantW    int
		wantKbps int
	}{
		{"", "", 1920, 0},
		{"original", "", 1920, 0},
		{"1080p_high", "1080p_high", 1920, 12000},
		{"1080p", "1080p", 1920, 8000},
		{"720p", "720p", 1280, 4000},
		{"480p", "480p", 854, 1500},
	}
	for _, tc := range cases {
		gotName, gotW, gotKbps := parseHLSQuality(tc.raw)
		if gotName != tc.wantName || gotW != tc.wantW || gotKbps != tc.wantKbps {
			t.Fatalf("parseHLSQuality(%q) = (%q,%d,%d), want (%q,%d,%d)", tc.raw, gotName, gotW, gotKbps, tc.wantName, tc.wantW, tc.wantKbps)
		}
	}

	kDefault := hlsSessionKey("movie-1", 0)
	kEmpty := hlsSessionKey("movie-1", 0, "")
	k720 := hlsSessionKey("movie-1", 0, "720p")
	k480 := hlsSessionKey("movie-1", 0, "480p")
	if kDefault != kEmpty {
		t.Fatalf("default session key must match empty quality: %s vs %s", kDefault, kEmpty)
	}
	if k720 == kDefault || k720 == k480 {
		t.Fatalf("distinct quality tiers must yield distinct session keys: default=%s 720p=%s 480p=%s", kDefault, k720, k480)
	}

	// Verify master playlist propagates ?quality=720p
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	req := httptest.NewRequest(http.MethodGet, "/api/stream/movie-1/master.m3u8?audio=1&quality=720p", nil)
	req.SetPathValue("id", "movie-1")
	rec := httptest.NewRecorder()
	svc.handleStreamHLSMaster(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("master.m3u8 returned %d", rec.Code)
	}
	body := rec.Body.String()
	if !containsAll(body, "BANDWIDTH=4000000", "RESOLUTION=1280x720", "quality=720p", "audio=1") {
		t.Fatalf("unexpected master.m3u8 output:\n%s", body)
	}
}

func containsAll(haystack string, needles ...string) bool {
	for _, n := range needles {
		found := false
		for i := 0; i+len(n) <= len(haystack); i++ {
			if haystack[i:i+len(n)] == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
