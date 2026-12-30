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
)

func TestMediaTrailerCacheUIPrefsAndRichTVHome(t *testing.T) {
	store := NewMemoryStore()
	_ = store.UpsertLibraryItem(context.Background(), &CinemaLibraryItem{
		MediaType:   "movie",
		TMDBID:      101,
		Title:       "Cached Odyssey",
		Year:        2025,
		VoteAverage: 8.9,
		Genres:      []string{"Science Fiction", "Action"},
		TrailerKey:  "abc123XYZ",
		Director:    "Jane Director",
		Cast:        []CastMember{{Name: "Alex Lead", Character: "Captain"}},
		FilePath:    "/media/Movies/Cached Odyssey (2025)/Cached Odyssey (2025).mkv",
	})
	_ = store.UpsertLibraryItem(context.Background(), &CinemaLibraryItem{
		MediaType:   "movie",
		TMDBID:      102,
		Title:       "Quantum Drift",
		Year:        2024,
		VoteAverage: 7.8,
		Genres:      []string{"Science Fiction"},
		FilePath:    "/media/Movies/Quantum Drift (2024)/Quantum Drift (2024).mkv",
	})

	cat := &countingCatalog{}
	svc := NewService(Options{Store: store, Catalog: cat})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. GET /api/ui-prefs returns defaults (autoplay=true, delay=5s, grid=6)
	getReq := httptest.NewRequest(http.MethodGet, "/api/ui-prefs", nil)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/ui-prefs status=%d", getRec.Code)
	}
	var defPrefs UserUIPrefs
	_ = json.Unmarshal(getRec.Body.Bytes(), &defPrefs)
	if !defPrefs.AutoplayTrailers || defPrefs.TrailerDelaySec != 5 || defPrefs.GridColumns != 6 {
		t.Fatalf("unexpected default UI prefs: %+v", defPrefs)
	}

	// 2. PUT /api/ui-prefs persists updated values & clamps out-of-range inputs
	putReq := httptest.NewRequest(http.MethodPut, "/api/ui-prefs", strings.NewReader(`{"autoplay_trailers":false,"trailer_delay_sec":8,"grid_columns":8}`))
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/ui-prefs status=%d body=%s", putRec.Code, putRec.Body.String())
	}
	var savedPrefs UserUIPrefs
	_ = json.Unmarshal(putRec.Body.Bytes(), &savedPrefs)
	if savedPrefs.AutoplayTrailers || savedPrefs.TrailerDelaySec != 8 || savedPrefs.GridColumns != 8 {
		t.Fatalf("unexpected saved UI prefs: %+v", savedPrefs)
	}

	// 3. GET /api/media/trailer caches 30 days in discover_cache
	trReq1 := httptest.NewRequest(http.MethodGet, "/api/media/trailer?media_type=movie&tmdb_id=101", nil)
	trRec1 := httptest.NewRecorder()
	mux.ServeHTTP(trRec1, trReq1)
	if trRec1.Code != http.StatusOK {
		t.Fatalf("GET /api/media/trailer status=%d body=%s", trRec1.Code, trRec1.Body.String())
	}
	trReq2 := httptest.NewRequest(http.MethodGet, "/api/media/trailer?media_type=movie&tmdb_id=101", nil)
	trRec2 := httptest.NewRecorder()
	mux.ServeHTTP(trRec2, trReq2)
	if cat.detailsCalls.Load() != 1 {
		t.Fatalf("expected trailer endpoint to cache after 1st lookup, detailsCalls=%d", cat.detailsCalls.Load())
	}

	// 4. GET /api/tv/home returns rich sections (top_rated + genre_rows)
	homeReq := httptest.NewRequest(http.MethodGet, "/api/tv/home", nil)
	homeRec := httptest.NewRecorder()
	mux.ServeHTTP(homeRec, homeReq)
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET /api/tv/home status=%d", homeRec.Code)
	}
	var home struct {
		TopRated  []CinemaLibraryItem `json:"top_rated"`
		GenreRows []GenreLibraryRow   `json:"genre_rows"`
	}
	_ = json.Unmarshal(homeRec.Body.Bytes(), &home)
	if len(home.TopRated) != 2 || home.TopRated[0].Title != "Cached Odyssey" {
		t.Fatalf("expected top_rated sorted by vote_average, got %+v", home.TopRated)
	}
	if len(home.GenreRows) != 1 || home.GenreRows[0].Genre != "Science Fiction" || len(home.GenreRows[0].Items) != 2 {
		t.Fatalf("expected Science Fiction genre row with 2 items, got %+v", home.GenreRows)
	}
}

func TestSmartStartupAutoScanCondition(t *testing.T) {
	root := t.TempDir()
	// Create 1 movie + 1 TV episode on disk
	for _, rel := range []string{"Movies/Alpha (2025)/Alpha (2025).mkv", "TV/Bravo/Season 01/Bravo - S01E01.mkv"} {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("video"), 0o644)
	}
	t.Setenv("MEDIA_ROOT", root)
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})

	// Empty DB -> needs scan
	if !svc.libScanner.NeedsStartupScan(context.Background()) {
		t.Fatalf("expected NeedsStartupScan=true when library_items is empty")
	}

	// Only movie indexed, 0 TV indexed while /media/TV has files -> still needs scan!
	_ = store.UpsertLibraryItem(context.Background(), &CinemaLibraryItem{
		MediaType: "movie", Title: "Alpha", FilePath: filepath.Join(root, "Movies/Alpha (2025)/Alpha (2025).mkv"),
	})
	if !svc.libScanner.NeedsStartupScan(context.Background()) {
		t.Fatalf("expected NeedsStartupScan=true when TV count is 0 while /media/TV has files")
	}

	// Both movie & TV indexed -> no startup scan needed
	_ = store.UpsertLibraryItem(context.Background(), &CinemaLibraryItem{
		MediaType: "tv", Title: "Bravo", SeasonNumber: 1, EpisodeNumber: 1,
		FilePath: filepath.Join(root, "TV/Bravo/Season 01/Bravo - S01E01.mkv"),
	})
	if svc.libScanner.NeedsStartupScan(context.Background()) {
		t.Fatalf("expected NeedsStartupScan=false when disk and DB match")
	}
}
