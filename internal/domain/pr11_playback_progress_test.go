package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWatchProgressIncludedInHomeLibraryAndDetails(t *testing.T) {
	store := NewMemoryStore()
	cat := &countingCatalog{}
	svc := NewService(Options{Store: store, Catalog: cat})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	ctx := context.Background()
	mov := &CinemaLibraryItem{
		MediaType:   "movie",
		TMDBID:      603,
		Title:       "The Matrix",
		Year:        1999,
		FilePath:    "/media/Movies/The Matrix (1999).mkv",
		DurationSec: 8160,
	}
	if err := store.UpsertLibraryItem(ctx, mov); err != nil {
		t.Fatalf("UpsertLibraryItem: %v", err)
	}
	svc.crossRef.RefreshLocal(ctx)

	wp := &WatchProgress{
		UserID:        "anonymous",
		LibraryItemID: mov.ID,
		PositionSec:   2040,
		DurationSec:   8160,
		Completed:     false,
	}
	if err := store.UpsertWatchProgress(ctx, wp); err != nil {
		t.Fatalf("UpsertWatchProgress: %v", err)
	}

	// 1. GET /api/tv/home includes watch_progress on recent_movies
	homeRec := httptest.NewRecorder()
	mux.ServeHTTP(homeRec, httptest.NewRequest(http.MethodGet, "/api/tv/home", nil))
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET /api/tv/home status = %d", homeRec.Code)
	}
	var homeResp struct {
		RecentMovies []CinemaLibraryItem `json:"recent_movies"`
	}
	if err := json.Unmarshal(homeRec.Body.Bytes(), &homeResp); err != nil {
		t.Fatalf("decode home: %v", err)
	}
	if len(homeResp.RecentMovies) != 1 || homeResp.RecentMovies[0].WatchProgress == nil {
		t.Fatalf("expected watch_progress on recent_movies, got %+v", homeResp.RecentMovies)
	}
	if homeResp.RecentMovies[0].WatchProgress.PositionSec != 2040 {
		t.Fatalf("home position_sec = %v, want 2040", homeResp.RecentMovies[0].WatchProgress.PositionSec)
	}

	// 2. GET /api/library includes watch_progress on movies
	libRec := httptest.NewRecorder()
	mux.ServeHTTP(libRec, httptest.NewRequest(http.MethodGet, "/api/library", nil))
	if libRec.Code != http.StatusOK {
		t.Fatalf("GET /api/library status = %d", libRec.Code)
	}
	var libResp struct {
		Movies []CinemaLibraryItem `json:"movies"`
	}
	if err := json.Unmarshal(libRec.Body.Bytes(), &libResp); err != nil {
		t.Fatalf("decode library: %v", err)
	}
	if len(libResp.Movies) != 1 || libResp.Movies[0].WatchProgress == nil || libResp.Movies[0].WatchProgress.DurationSec != 8160 {
		t.Fatalf("expected watch_progress on /api/library movies, got %+v", libResp.Movies)
	}

	// 3. GET /api/discover/movie/603 includes watch_progress
	detRec := httptest.NewRecorder()
	mux.ServeHTTP(detRec, httptest.NewRequest(http.MethodGet, "/api/discover/movie/603", nil))
	if detRec.Code != http.StatusOK {
		t.Fatalf("GET /api/discover/movie/603 status = %d body=%s", detRec.Code, detRec.Body.String())
	}
	var detResp TitleDetails
	if err := json.Unmarshal(detRec.Body.Bytes(), &detResp); err != nil {
		t.Fatalf("decode details: %v", err)
	}
	if detResp.WatchProgress == nil || detResp.WatchProgress.PositionSec != 2040 || detResp.WatchProgress.Completed {
		t.Fatalf("expected watch_progress on details, got %+v", detResp.WatchProgress)
	}
}
