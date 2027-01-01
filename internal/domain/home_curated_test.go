package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type homeTestCatalog struct {
	discoverCalls atomic.Int32
}

func (c *homeTestCatalog) Name() string                  { return "home-test-tmdb" }
func (c *homeTestCatalog) Configured(context.Context) bool { return true }
func (c *homeTestCatalog) Providers(context.Context) []StreamingProvider {
	return []StreamingProvider{{ID: 8, Slug: "netflix", Name: "Netflix", Color: "#e50914"}}
}
func (c *homeTestCatalog) Genres(_ context.Context, _ string) ([]Genre, error) {
	return []Genre{{ID: 878, Name: "Science Fiction"}}, nil
}
func (c *homeTestCatalog) Details(_ context.Context, mediaType string, tmdbID int) (*TitleDetails, error) {
	return &TitleDetails{TMDBID: tmdbID, MediaType: mediaType, Title: "Test"}, nil
}
func (c *homeTestCatalog) Search(_ context.Context, _ string, _ string, _ int) (*DiscoverResult, error) {
	return &DiscoverResult{Configured: true}, nil
}
func (c *homeTestCatalog) Discover(_ context.Context, req DiscoverQuery) (*DiscoverResult, error) {
	c.discoverCalls.Add(1)
	if req.MediaType == "tv" {
		return &DiscoverResult{
			Section:    "popular",
			Region:     "US",
			Page:       1,
			Configured: true,
			Items: []DiscoverItem{
				{TMDBID: 2001, MediaType: "tv", Title: "Popular Show One", VoteAverage: 8.6},
				{TMDBID: 2002, MediaType: "tv", Title: "Popular Show Two", VoteAverage: 8.1},
			},
		}, nil
	}
	return &DiscoverResult{
		Section:    "popular",
		Region:     "US",
		Page:       1,
		Configured: true,
		Items: []DiscoverItem{
			{TMDBID: 1001, MediaType: "movie", Title: "Popular Movie One", VoteAverage: 8.8},
			{TMDBID: 1002, MediaType: "movie", Title: "Popular Movie Two", VoteAverage: 8.2},
		},
	}, nil
}

func TestHomeOverviewCuratedRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	cat := &homeTestCatalog{}
	svc := NewService(Options{Store: store, Catalog: cat})

	now := time.Now().UTC()
	// 1. Unwatched high-rated movie -> MUST appear first in popular_unwatched
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:          "mov-unwatched-hi",
		MediaType:   "movie",
		TMDBID:      1001,
		Title:       "Dune: Part Two",
		Year:        2024,
		VoteAverage: 8.8,
		DurationSec: 9900,
		FilePath:    "/media/Movies/Dune Part Two (2024)/Dune Part Two (2024).mkv",
		AddedAt:     now.Add(-2 * time.Hour),
	})
	// 2. Completed movie (>= 92% watched) -> MUST be excluded from popular_unwatched
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:          "mov-done",
		MediaType:   "movie",
		TMDBID:      1099,
		Title:       "Completed Epic",
		Year:        2023,
		VoteAverage: 9.5,
		DurationSec: 7200,
		FilePath:    "/media/Movies/Completed Epic (2023)/Completed Epic (2023).mkv",
		AddedAt:     now.Add(-1 * time.Hour),
	})
	_ = store.UpsertWatchProgress(ctx, &WatchProgress{
		UserID:        "anonymous",
		LibraryItemID: "mov-done",
		PositionSec:   6700, // 93%
		DurationSec:   7200,
		Completed:     false,
		UpdatedAt:     now,
	})
	// 3. Multi-episode TV show with S01E01 completed and S01E02 in-progress -> MUST appear ONCE with S01E02 progress
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:            "tv-sh1-e1",
		MediaType:     "tv",
		TMDBID:        5001,
		Title:         "Severance",
		Year:          2022,
		VoteAverage:   8.7,
		SeasonNumber:  1,
		EpisodeNumber: 1,
		DurationSec:   3000,
		FilePath:      "/media/TV/Severance/Season 01/Severance - S01E01.mkv",
		AddedAt:       now.Add(-3 * time.Hour),
	})
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:            "tv-sh1-e2",
		MediaType:     "tv",
		TMDBID:        5001,
		Title:         "Severance",
		Year:          2022,
		VoteAverage:   8.7,
		SeasonNumber:  1,
		EpisodeNumber: 2,
		DurationSec:   3000,
		FilePath:      "/media/TV/Severance/Season 01/Severance - S01E02.mkv",
		AddedAt:       now.Add(-3 * time.Hour),
	})
	_ = store.UpsertWatchProgress(ctx, &WatchProgress{
		UserID:        "anonymous",
		LibraryItemID: "tv-sh1-e1",
		PositionSec:   2950,
		DurationSec:   3000,
		Completed:     true,
		UpdatedAt:     now.Add(-20 * time.Minute),
	})
	_ = store.UpsertWatchProgress(ctx, &WatchProgress{
		UserID:        "anonymous",
		LibraryItemID: "tv-sh1-e2",
		PositionSec:   900,
		DurationSec:   3000,
		Completed:     false,
		UpdatedAt:     now.Add(-5 * time.Minute),
	})
	// 4. Fully completed TV show -> MUST be excluded from popular_unwatched
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:            "tv-done-e1",
		MediaType:     "tv",
		TMDBID:        5002,
		Title:         "Finished Miniseries",
		Year:          2021,
		VoteAverage:   9.2,
		SeasonNumber:  1,
		EpisodeNumber: 1,
		DurationSec:   3000,
		FilePath:      "/media/TV/Finished Miniseries/Season 01/Finished Miniseries - S01E01.mkv",
		AddedAt:       now,
	})
	_ = store.UpsertWatchProgress(ctx, &WatchProgress{
		UserID:        "anonymous",
		LibraryItemID: "tv-done-e1",
		PositionSec:   3000,
		DurationSec:   3000,
		Completed:     true,
		UpdatedAt:     now,
	})

	// Pre-warm core.discover_cache for movie/current, tv/current & trending using the active flow policy,
	// then reset call counter to prove GET /api/tv/home makes ZERO live TMDB calls!
	policy := svc.ActiveNonLibraryPolicy(ctx)
	if _, err := svc.discoverCache.Discover(ctx, DiscoverQuery{
		MediaType: "movie", ReleaseFilter: "current", Region: "US",
		OrigLanguage: policy.PrimaryLanguage, ProviderIDs: policy.ProviderIDs,
		IncludeCinema: policy.IncludeCinema, MajorOnly: true, FlowHash: policy.PolicyHash, Page: 1,
	}); err != nil {
		t.Fatalf("prewarm movie discover: %v", err)
	}
	if _, err := svc.discoverCache.Discover(ctx, DiscoverQuery{
		MediaType: "tv", ReleaseFilter: "current", Region: "US",
		OrigLanguage: policy.PrimaryLanguage, ProviderIDs: policy.ProviderIDs,
		MajorOnly: true, FlowHash: policy.PolicyHash, Page: 1,
	}); err != nil {
		t.Fatalf("prewarm tv discover: %v", err)
	}
	if _, err := svc.discoverCache.Discover(ctx, DiscoverQuery{
		Section: "trending", Region: "US",
		OrigLanguage: policy.PrimaryLanguage, MajorOnly: true, FlowHash: policy.PolicyHash, Page: 1,
	}); err != nil {
		t.Fatalf("prewarm trending discover: %v", err)
	}
	svc.crossRef.InvalidateLocal()
	cat.discoverCalls.Store(0)

	mux := http.NewServeMux()
	svc.Register(mux, nil)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tv/home", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tv/home status = %d body=%s", rec.Code, rec.Body.String())
	}

	var got HomeOverview
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode HomeOverview: %v", err)
	}

	// Verify popular_unwatched: Dune (8.8), Severance (8.7, ONCE, with S01E02 progress); Completed Epic & Finished Miniseries excluded!
	if len(got.PopularUnwatched) != 2 {
		t.Fatalf("popular_unwatched len = %d, want 2: %+v", len(got.PopularUnwatched), got.PopularUnwatched)
	}
	if got.PopularUnwatched[0].Title != "Dune: Part Two" {
		t.Errorf("popular_unwatched[0] = %q, want Dune: Part Two", got.PopularUnwatched[0].Title)
	}
	if got.PopularUnwatched[1].Title != "Severance" || got.PopularUnwatched[1].WatchProgress == nil || got.PopularUnwatched[1].EpisodeNumber != 2 {
		t.Errorf("popular_unwatched[1] = %+v, want Severance S01E02 with watch_progress attached", got.PopularUnwatched[1])
	}

	// Verify popular_discover: excludes owned library title 1001, leaving 3 unowned discover items (2001, 1002, 2002), and 0 live TMDB calls!
	if len(got.PopularDiscover) != 3 {
		t.Fatalf("popular_discover len = %d, want 3: %+v", len(got.PopularDiscover), got.PopularDiscover)
	}
	for i, it := range got.PopularDiscover {
		if it.TMDBID == 1001 {
			t.Errorf("popular_discover[%d] unexpectedly included owned title 1001", i)
		}
		if it.LocalStatus != LocalStatusNotInLibrary {
			t.Errorf("popular_discover[%d].LocalStatus = %q, want %q", i, it.LocalStatus, LocalStatusNotInLibrary)
		}
	}
	if calls := cat.discoverCalls.Load(); calls != 0 {
		t.Errorf("expected 0 live TMDB Discover calls during /api/tv/home, got %d", calls)
	}
}
