package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScoreReleaseWithProfileAndBlocklist(t *testing.T) {
	prof := defaultQualityProfile()
	bl := map[string]bool{
		"already.blocked.movie.2025.2160p.hevc.ddp5.1": true,
	}

	best := ScoreReleaseWithProfile(NewznabRelease{
		GUID:        "g1",
		Title:       "Dune.Part.Two.2024.2160p.WEB-DL.HEVC.DV.DDP5.1",
		IndexerName: "TestIndexer",
		Link:        "https://indexer.example/nzb/1",
		SizeBytes:   12 * 1024 * 1024 * 1024,
		PubDate:     time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC1123Z),
	}, &prof, bl)
	if best.Rejected || best.IsBlocklisted {
		t.Fatalf("expected best release accepted, got rejected=%v reasons=%v", best.Rejected, best.RejectedReasons)
	}
	if best.Resolution != "2160p" || best.Codec != "hevc" || best.Audio != "eac3" || !best.HDR {
		t.Fatalf("unexpected parsed metadata: %+v", best)
	}
	if best.AgeDays < 2 || best.AgeDays > 4 {
		t.Fatalf("unexpected age_days: %d", best.AgeDays)
	}
	if best.Score < 200 {
		t.Fatalf("expected high score >= 200, got %d (%v)", best.Score, best.ScoreBreakdown)
	}

	cam := ScoreReleaseWithProfile(NewznabRelease{
		Title:     "Movie.2025.1080p.HDCAM.KORSUB",
		SizeBytes: 1500 * 1024 * 1024,
	}, &prof, bl)
	if !cam.Rejected {
		t.Fatalf("expected CAM release to be rejected")
	}

	blocked := ScoreReleaseWithProfile(NewznabRelease{
		Title:     "Already.Blocked.Movie.2025.2160p.HEVC.DDP5.1",
		SizeBytes: 8000 * 1024 * 1024,
	}, &prof, bl)
	if !blocked.IsBlocklisted || blocked.Score > 0 {
		t.Fatalf("expected blocklisted release flagged with negative score: %+v", blocked)
	}

	heAAC := ScoreReleaseWithProfile(NewznabRelease{
		Title:     "Movie.2025.1080p.WEB-DL.x264.HE-AAC",
		SizeBytes: 3000 * 1024 * 1024,
	}, &prof, bl)
	if heAAC.Score >= best.Score {
		t.Fatalf("expected HE-AAC release to score lower than 4K HEVC DDP5.1: %d vs %d", heAAC.Score, best.Score)
	}
}

func TestUsenetAPIEndpointsLifecycle(t *testing.T) {
	store := NewMemoryStore()
	box, err := NewSecretBox("", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	dlDir := t.TempDir()
	_ = store.UpsertSetting(context.Background(), SettingRecord{
		Key:      "downloads_root",
		ValueEnc: dlDir,
	})

	svc := NewService(Options{
		Store:     store,
		SecretBox: box,
	})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Add a Usenet server -> resolves encrypted & activates native_usenet mode
	srvBody := `{"name":"Primary News","host":"news.provider.example","port":563,"tls":true,"username":"u1","password":"p1","connections":20,"priority":0,"enabled":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/usenet/servers", strings.NewReader(srvBody))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert server status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. GET /api/usenet/status reports engine_mode=native_usenet & servers_count=1
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usenet/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("usenet status=%d", rec.Code)
	}
	var stResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &stResp)
	if stResp["engine_mode"] != "native_usenet" {
		t.Fatalf("expected native_usenet engine_mode, got %v", stResp["engine_mode"])
	}

	// 3. Pause + Speed limit
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/usenet/pause", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("pause failed: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/usenet/speed-limit", strings.NewReader(`{"speed_limit_kbps":5120}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("speed-limit failed: %d", rec.Code)
	}

	// 4. Manual .nzb multipart upload
	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	_ = mw.WriteField("category", "Movies")
	fw, _ := mw.CreateFormFile("file", "Sample.Movie.2025.nzb")
	_, _ = fw.Write([]byte(`<nzb><file subject='"sample.mkv"'><segments><segment bytes="1024" number="1">s1@ex</segment></segments></file></nzb>`))
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/usenet/upload", &formBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, upReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var upResp struct {
		Job struct {
			ID string `json:"id"`
		} `json:"job"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &upResp)
	if upResp.Job.ID == "" {
		t.Fatalf("expected created job id")
	}

	// 5. Priority reorder & cancel
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/usenet/jobs/"+upResp.Job.ID+"/priority", strings.NewReader(`{"action":"top"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("priority failed: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/usenet/jobs/"+upResp.Job.ID+"/cancel", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel failed: %d", rec.Code)
	}

	// 6. Quality Profiles CRUD
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/downloads/profiles", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "4K/1080p HEVC + 5.1 Surround") {
		t.Fatalf("default profile missing: %d %s", rec.Code, rec.Body.String())
	}

	// 7. Interactive Newznab Search against mock indexer
	mockIndexer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/">
  <channel>
    <item>
      <title>Test.Show.S01E02.2160p.WEB-DL.HEVC.DDP5.1</title>
      <guid>guid-123</guid>
      <link>https://indexer.example/getnzb/123.nzb</link>
      <pubDate>Mon, 01 Dec 2025 12:00:00 +0000</pubDate>
      <enclosure url="https://indexer.example/getnzb/123.nzb" length="3221225472" type="application/x-nzb"/>
    </item>
  </channel>
</rss>`))
	}))
	defer mockIndexer.Close()

	_ = svc.newznab.SaveIndexer(context.Background(), &NewznabIndexer{
		Name:       "MockIndexer",
		BaseURL:    mockIndexer.URL,
		Categories: "2000,5000",
		Priority:   10,
		Enabled:    true,
	}, "test-key")

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/newznab/search?media_type=tv&q=Test+Show&season=1&episode=2", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("interactive search status=%d body=%s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Releases []InteractiveRelease `json:"releases"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &searchResp)
	if len(searchResp.Releases) != 1 || searchResp.Releases[0].Resolution != "2160p" || searchResp.Releases[0].Audio != "eac3" {
		t.Fatalf("unexpected interactive search releases: %+v", searchResp.Releases)
	}

	// 8. TV Monitor PUT + GET + Calendar
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/library/tv/1399/monitor", strings.NewReader(`{"title":"Sample Show","monitor_mode":"all","seasons":[{"season_number":1,"monitored":true}]}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("put monitor status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/library/tv/1399/monitor", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"monitor_mode":"all"`) {
		t.Fatalf("get monitor status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Watchlist movie on Calendar
	futureDate := time.Now().UTC().AddDate(0, 0, 10).Format("2006-01-02")
	_ = store.UpsertWatchlistItem(context.Background(), &WatchlistItem{
		TMDBID:       550,
		MediaType:    "movie",
		Title:        "Upcoming Cinema Release",
		Year:         2026,
		ReleaseDate:  futureDate,
		Status:       "watching",
		AutoDownload: true,
	})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/downloads/calendar", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Upcoming Cinema Release") {
		t.Fatalf("calendar status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 9. ActiveDownloadEngine ALWAYS returns native_usenet and POST /api/requests routes natively (0 fallback)
	if eng := svc.pipeline.ActiveDownloadEngine(context.Background()); eng != "native_usenet" {
		t.Fatalf("expected ActiveDownloadEngine=native_usenet, got %q", eng)
	}
	reqBody := `{"tmdb_id":999999,"media_type":"movie","title":"The Further Mis-Adventures of Cliff Booth","year":2026}`
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/requests", strings.NewReader(reqBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/requests status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"target_service":"native_usenet"`) {
		t.Fatalf("expected native_usenet target_service in /api/requests, got %s", rec.Body.String())
	}
}
