package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTMDBv4BearerAndv3KeyAutoDetection(t *testing.T) {
	var sawAuthHeader, sawQueryKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuthHeader = r.Header.Get("Authorization")
		sawQueryKey = r.URL.Query().Get("api_key")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"page": 1, "total_pages": 1, "total_results": 1,
			"results": []map[string]any{{"id": 42, "title": "Blockbuster One", "release_date": "2026-12-25"}},
		})
	}))
	defer srv.Close()

	store := NewMemoryStore()
	box, _ := NewSecretBox("", []byte("0123456789abcdef0123456789abcdef"))
	resolver := NewSettingsResolver(store, box)

	// 1. TMDB v4 JWT Read Access Token (contains '.' and >64 chars) -> Authorization: Bearer, no api_key query
	jwtToken := "eyJhbGciOiJIUzI1NiJ9." + strings.Repeat("a", 120) + "." + strings.Repeat("b", 40)
	_ = resolver.SaveOverrides(context.Background(), map[string]string{"tmdb_api_key": jwtToken}, nil, "admin")
	tmdb := NewTMDBProvider(resolver, srv.Client())
	tmdb.SetBaseURL(srv.URL)

	res, err := tmdb.Discover(context.Background(), DiscoverQuery{Section: "blockbusters"})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("v4 Discover blockbusters failed: res=%+v err=%v", res, err)
	}
	if sawAuthHeader != "Bearer "+jwtToken {
		t.Fatalf("expected Bearer header for v4 JWT, got %q", sawAuthHeader)
	}
	if sawQueryKey != "" {
		t.Fatalf("expected NO api_key query param for v4 JWT, got %q", sawQueryKey)
	}

	// 2. TMDB v3 32-char API key -> ?api_key=, no Authorization header
	sawAuthHeader, sawQueryKey = "", ""
	v3Key := "1234567890abcdef1234567890abcdef"
	_ = resolver.SaveOverrides(context.Background(), map[string]string{"tmdb_api_key": v3Key}, nil, "admin")
	tmdb2 := NewTMDBProvider(resolver, srv.Client())
	tmdb2.SetBaseURL(srv.URL)

	if _, err := tmdb2.Discover(context.Background(), DiscoverQuery{Section: "trending"}); err != nil {
		t.Fatalf("v3 Discover failed: %v", err)
	}
	if sawQueryKey != v3Key {
		t.Fatalf("expected api_key=%q, got %q", v3Key, sawQueryKey)
	}
	if sawAuthHeader != "" {
		t.Fatalf("expected NO Authorization header for v3 key, got %q", sawAuthHeader)
	}
}

func TestCAMTSAndPreDigitalDetection(t *testing.T) {
	cases := []struct {
		file, group, qual string
		want              bool
	}{
		{"Movie.2026.HDCAM.1080p.1xBet.mkv", "", "CAM", true},
		{"Movie.2026.HDTS.KORSUB.x264.mkv", "", "", true},
		{"Movie.2026.TELESYNC.LINE.AUDIO.mkv", "", "", true},
		{"Movie.2026.2160p.WEB-DL.HEVC.mkv", "FLUX", "WEBDL-2160p", false},
	}
	for _, tc := range cases {
		got, _ := DetectCAMTSRelease(tc.file, tc.group, tc.qual)
		if got != tc.want {
			t.Fatalf("DetectCAMTSRelease(%q) = %v, want %v", tc.file, got, tc.want)
		}
	}

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if pre, _ := IsPreDigitalRelease("inCinemas", "2026-12-20", "2027-02-15", "", now); !pre {
		t.Fatalf("expected future digital release to be flagged pre-digital")
	}
	if pre, _ := IsPreDigitalRelease("released", "2026-08-01", "2026-10-01", "2026-11-01", now); pre {
		t.Fatalf("expected released movie to NOT be flagged pre-digital")
	}
}

func TestSubtitleHygieneForcedEnglishPolicy(t *testing.T) {
	streams := []SubtitleStreamInfo{
		{SubIndex: 0, Language: "eng", Title: "English Full", IsDefault: true, IsForced: false},
		{SubIndex: 1, Language: "eng", Title: "English Forced", IsDefault: false, IsForced: true},
		{SubIndex: 2, Language: "spa", Title: "Spanish", IsDefault: false, IsForced: false},
	}
	needsFix, args, _ := EvaluateSubtitleHygiene(streams)
	if !needsFix {
		t.Fatalf("expected subtitle hygiene mismatch")
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--edit track:s1 --set flag-default=0 --set flag-forced=0") {
		t.Fatalf("expected track:s1 default cleared, got %s", joined)
	}
	if !strings.Contains(joined, "--edit track:s2 --set flag-default=1 --set flag-forced=1") {
		t.Fatalf("expected track:s2 forced English set default=1 forced=1, got %s", joined)
	}
}

func TestSparseZeroFileAndRuntimeTruncationIntegrity(t *testing.T) {
	dir := t.TempDir()
	zeroFile := filepath.Join(dir, "sparse.mkv")
	if err := os.WriteFile(zeroFile, make([]byte, 128*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	isZero, _, err := IsSparseOrAllZeroFile(zeroFile)
	if err != nil || !isZero {
		t.Fatalf("expected all-zero file to be detected, got isZero=%v err=%v", isZero, err)
	}

	nonZeroFile := filepath.Join(dir, "real.mkv")
	buf := make([]byte, 4096)
	buf[100] = 0x1A
	if err := os.WriteFile(nonZeroFile, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	chk := CheckFileIntegrity(context.Background(), "nonexistent-ffmpeg", "nonexistent-ffprobe", nonZeroFile, 3000, 120)
	if !chk.Truncated || chk.Healthy {
		t.Fatalf("expected truncated file (<0.85 runtime ratio) to fail integrity: %+v", chk)
	}
}

func TestPosterProxyAndBlocklistReplace(t *testing.T) {
	deletedFile := false
	blocklistedHist := false
	searched := false
	sawPlexToken := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/plex/library/metadata/42/thumb/1":
			sawPlexToken = r.Header.Get("X-Plex-Token")
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("\xff\xd8\xff\xe0fakejpeg"))
		case r.Method == http.MethodDelete && r.URL.Path == "/radarr/api/v3/moviefile/77":
			deletedFile = true
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/radarr/api/v3/history/movie":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 888, "eventType": "grabbed"}})
		case r.Method == http.MethodPost && r.URL.Path == "/radarr/api/v3/history/failed/888":
			blocklistedHist = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/radarr/api/v3/command":
			searched = true
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	store := NewMemoryStore()
	resolver := NewSettingsResolver(store, nil)
	_ = resolver.SaveOverrides(context.Background(), map[string]string{
		"plex_url":       srv.URL + "/plex",
		"plex_token":     "secret-plex-token",
		"radarr_url":     srv.URL + "/radarr",
		"radarr_api_key": "secret-radarr-key",
	}, nil, "admin")

	plex := NewPlexLibraryProvider(resolver, srv.Client())
	arr := NewArrAcquisitionProvider(resolver, srv.Client())
	svc := NewService(Options{
		Store:       store,
		Library:     plex,
		Acquisition: arr,
	})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// Valid poster proxy attaches X-Plex-Token server-side
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/poster?path=/library/metadata/42/thumb/1", nil))
	if rec.Code != http.StatusOK || sawPlexToken != "secret-plex-token" || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("poster proxy failed: code=%d tok=%q ct=%q", rec.Code, sawPlexToken, rec.Header().Get("Content-Type"))
	}

	// Path traversal rejected
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/api/poster?path=/../etc/passwd", nil))
	if recBad.Code == http.StatusOK {
		t.Fatalf("expected traversal path to be rejected")
	}

	// Blocklist & Replace
	if _, err := arr.BlocklistAndReplace(context.Background(), "radarr", 10, 77); err != nil {
		t.Fatalf("BlocklistAndReplace: %v", err)
	}
	if !deletedFile || !blocklistedHist || !searched {
		t.Fatalf("expected delete=%v blocklist=%v search=%v all true", deletedFile, blocklistedHist, searched)
	}
}
