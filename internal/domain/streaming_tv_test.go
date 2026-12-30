package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectPlayByteRangeAndStreamInfo(t *testing.T) {
	tmpDir := t.TempDir()
	sampleFile := filepath.Join(tmpDir, "Sample.Show.S01E01.mp4")
	sampleFile2 := filepath.Join(tmpDir, "Sample.Show.S01E02.mkv")
	payload := bytes.Repeat([]byte("0123456789ABCDEF"), 128) // 2048 bytes
	if err := os.WriteFile(sampleFile, payload, 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	if err := os.WriteFile(sampleFile2, payload, 0o644); err != nil {
		t.Fatalf("write sample2: %v", err)
	}

	store := NewMemoryStore()
	ep1 := &CinemaLibraryItem{
		MediaType:     "tv",
		TMDBID:        501,
		Title:         "Prism Tales",
		SortTitle:     "prism tales",
		Year:          2025,
		SeasonNumber:  1,
		EpisodeNumber: 1,
		EpisodeTitle:  "Pilot",
		FilePath:      sampleFile,
		SizeBytes:     int64(len(payload)),
		DurationSec:   3600,
		VideoCodec:    "h264",
		Width:         1920,
		Height:        1080,
		AudioCodec:    "aac",
		AudioChannels: 2,
	}
	ep2 := &CinemaLibraryItem{
		MediaType:     "tv",
		TMDBID:        501,
		Title:         "Prism Tales",
		SortTitle:     "prism tales",
		Year:          2025,
		SeasonNumber:  1,
		EpisodeNumber: 2,
		EpisodeTitle:  "Second Wave",
		FilePath:      sampleFile2,
		SizeBytes:     int64(len(payload)),
		DurationSec:   3600,
		VideoCodec:    "hevc",
		AudioCodec:    "eac3",
		AudioChannels: 6,
	}
	_ = store.UpsertLibraryItem(context.Background(), ep1)
	_ = store.UpsertLibraryItem(context.Background(), ep2)

	svc := NewService(Options{Store: store})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Save watch progress
	saveReq := httptest.NewRequest(http.MethodPut, "/api/watch-progress/"+ep1.ID, strings.NewReader(`{"position_sec":125,"duration_sec":3600,"audio_track":0,"subtitle_track":-1}`))
	saveRec := httptest.NewRecorder()
	mux.ServeHTTP(saveRec, saveReq)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("PUT watch-progress status=%d body=%s", saveRec.Code, saveRec.Body.String())
	}

	// 2. GET /api/home includes continue_watching
	homeReq := httptest.NewRequest(http.MethodGet, "/api/home", nil)
	homeRec := httptest.NewRecorder()
	mux.ServeHTTP(homeRec, homeReq)
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET /api/home status=%d", homeRec.Code)
	}
	var homeResp struct {
		ContinueWatching []ContinueWatchingItem `json:"continue_watching"`
	}
	if err := json.Unmarshal(homeRec.Body.Bytes(), &homeResp); err != nil {
		t.Fatalf("decode home: %v", err)
	}
	if len(homeResp.ContinueWatching) != 1 || homeResp.ContinueWatching[0].Item.ID != ep1.ID {
		t.Fatalf("expected 1 continue_watching item for ep1, got %+v", homeResp.ContinueWatching)
	}

	// 3. GET /api/stream/{id}/info resolves direct play preference, progress, and next episode
	infoReq := httptest.NewRequest(http.MethodGet, "/api/stream/"+ep1.ID+"/info", nil)
	infoRec := httptest.NewRecorder()
	mux.ServeHTTP(infoRec, infoReq)
	if infoRec.Code != http.StatusOK {
		t.Fatalf("GET stream info status=%d body=%s", infoRec.Code, infoRec.Body.String())
	}
	var info StreamInfo
	if err := json.Unmarshal(infoRec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode stream info: %v", err)
	}
	if !info.PreferDirect || info.Progress == nil || info.Progress.PositionSec != 125 {
		t.Fatalf("unexpected stream info: %+v", info)
	}
	if info.NextEpisode == nil || info.NextEpisode.ID != ep2.ID {
		t.Fatalf("expected NextEpisode=%s, got %+v", ep2.ID, info.NextEpisode)
	}

	// 4. HTTP 206 Partial Content byte-range streaming
	rangeReq := httptest.NewRequest(http.MethodGet, "/api/stream/"+ep1.ID+"/direct", nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	mux.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rangeRec.Code)
	}
	if got := rangeRec.Body.String(); got != "0123456789ABCDEF" {
		t.Fatalf("unexpected partial body: %q", got)
	}
	if ct := rangeRec.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("expected video/mp4, got %q", ct)
	}

	// 5. HLS master playlist returns valid M3U8
	hlsReq := httptest.NewRequest(http.MethodGet, "/api/stream/"+ep1.ID+"/master.m3u8", nil)
	hlsRec := httptest.NewRecorder()
	mux.ServeHTTP(hlsRec, hlsReq)
	if hlsRec.Code != http.StatusOK || !strings.Contains(hlsRec.Body.String(), "#EXTM3U") {
		t.Fatalf("unexpected HLS master response: %d %s", hlsRec.Code, hlsRec.Body.String())
	}
}

func TestTVPairingLifecycleAndRevocation(t *testing.T) {
	store := NewMemoryStore()
	box, err := NewSecretBox("", []byte("test-session-secret-key-32-bytes!!"))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	svc := NewService(Options{Store: store, SecretBox: box})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Start pairing from TV
	startReq := httptest.NewRequest(http.MethodPost, "/api/tv/pair/start", strings.NewReader(`{"device_name":"Family Room Chromecast"}`))
	startRec := httptest.NewRecorder()
	mux.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusCreated {
		t.Fatalf("pair start status=%d body=%s", startRec.Code, startRec.Body.String())
	}
	var startResp struct {
		Code       string `json:"code"`
		PollSecret string `json:"poll_secret"`
	}
	_ = json.Unmarshal(startRec.Body.Bytes(), &startResp)
	if len(startResp.Code) != 6 || startResp.PollSecret == "" {
		t.Fatalf("invalid start response: %+v", startResp)
	}

	// 2. Poll before approval -> pending
	pollReq1 := httptest.NewRequest(http.MethodGet, "/api/tv/pair/poll?code="+startResp.Code+"&secret="+startResp.PollSecret, nil)
	pollRec1 := httptest.NewRecorder()
	mux.ServeHTTP(pollRec1, pollReq1)
	if !strings.Contains(pollRec1.Body.String(), `"pending"`) {
		t.Fatalf("expected pending, got %s", pollRec1.Body.String())
	}

	// 3. Approve from authenticated phone/browser (supports hyphen formatting)
	formatted := startResp.Code[:3] + "-" + startResp.Code[3:]
	approveReq := httptest.NewRequest(http.MethodPost, "/api/tv/pair/approve", strings.NewReader(`{"code":"`+formatted+`"}`))
	approveRec := httptest.NewRecorder()
	mux.ServeHTTP(approveRec, approveReq)
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve status=%d body=%s", approveRec.Code, approveRec.Body.String())
	}
	var approveResp struct {
		Device TVDevice `json:"device"`
	}
	_ = json.Unmarshal(approveRec.Body.Bytes(), &approveResp)

	// 4. Poll after approval -> returns media_tv_ token ONCE
	pollReq2 := httptest.NewRequest(http.MethodGet, "/api/tv/pair/poll?code="+startResp.Code+"&secret="+startResp.PollSecret, nil)
	pollRec2 := httptest.NewRecorder()
	mux.ServeHTTP(pollRec2, pollReq2)
	var pollResp2 struct {
		Status      string `json:"status"`
		DeviceToken string `json:"device_token"`
	}
	_ = json.Unmarshal(pollRec2.Body.Bytes(), &pollResp2)
	if pollResp2.Status != "approved" || !strings.HasPrefix(pollResp2.DeviceToken, "media_tv_") {
		t.Fatalf("expected approved + media_tv_ token, got %+v", pollResp2)
	}

	// Second poll must NOT leak token again
	pollReq3 := httptest.NewRequest(http.MethodGet, "/api/tv/pair/poll?code="+startResp.Code+"&secret="+startResp.PollSecret, nil)
	pollRec3 := httptest.NewRecorder()
	mux.ServeHTTP(pollRec3, pollReq3)
	if strings.Contains(pollRec3.Body.String(), "media_tv_") {
		t.Fatalf("token leaked on second poll: %s", pollRec3.Body.String())
	}

	// 5. Authenticate to /api/tv/me with Bearer token
	meReq := httptest.NewRequest(http.MethodGet, "/api/tv/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+pollResp2.DeviceToken)
	meRec := httptest.NewRecorder()
	mux.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/tv/me with valid TV token, got %d: %s", meRec.Code, meRec.Body.String())
	}

	// 6. Revoke device -> token immediately rejected with 401
	revReq := httptest.NewRequest(http.MethodDelete, "/api/tv/devices/"+approveResp.Device.ID, nil)
	revRec := httptest.NewRecorder()
	mux.ServeHTTP(revRec, revReq)
	if revRec.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", revRec.Code, revRec.Body.String())
	}
	meReq2 := httptest.NewRequest(http.MethodGet, "/api/tv/me", nil)
	meReq2.Header.Set("Authorization", "Bearer "+pollResp2.DeviceToken)
	meRec2 := httptest.NewRecorder()
	mux.ServeHTTP(meRec2, meReq2)
	if meRec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d", meRec2.Code)
	}
}
