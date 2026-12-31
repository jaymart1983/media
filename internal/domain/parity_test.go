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

	"github.com/jaymart1983/media/internal/usenet"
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

func TestNativeAuditUsenetResumeAndBlocklistRegrab(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// Pause Usenet engine and seed a failed Usenet job + CAM media file
	svc.usenetMgr.PauseAll(context.Background())
	_ = store.UpsertUsenetJob(context.Background(), &usenet.Job{
		ID:             "11111111-1111-1111-1111-111111111111",
		Title:          "Cliff Booth",
		ReleaseTitle:   "Cliff.Booth.2026.1080p.WEB-DL-BAD",
		MediaType:      "movie",
		TMDBID:         777,
		Status:         usenet.StatusFailed,
		TotalArticles:  100,
		FailedArticles: 42,
		ErrorMessage:   "missing articles",
	})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/audit/run", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("audit run failed: %d %s", rec.Code, rec.Body.String())
	}
	var detail AuditRunDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}

	foundRegrab := false
	for _, f := range detail.Findings {
		if f.FixAction == FixActionUsenetBlocklistRegrab {
			foundRegrab = true
			fRec := httptest.NewRecorder()
			mux.ServeHTTP(fRec, httptest.NewRequest(http.MethodPost, "/api/audit/findings/"+f.ID+"/fix", nil))
			if fRec.Code != http.StatusOK {
				t.Fatalf("blocklist regrab fix failed: %d %s", fRec.Code, fRec.Body.String())
			}
		}
	}
	if !foundRegrab {
		t.Fatalf("expected usenet_blocklist_regrab finding in audit: %+v", detail.Findings)
	}
	bl, _ := store.ListReleaseBlocklist(context.Background(), 50)
	if len(bl) != 1 || bl[0].ReleaseTitle != "Cliff.Booth.2026.1080p.WEB-DL-BAD" {
		t.Fatalf("expected release added to native blocklist, got %+v", bl)
	}
}
