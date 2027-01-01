package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestShouldPromptKeepDeleteThreshold(t *testing.T) {
	cases := []struct {
		name      string
		pos       float64
		dur       float64
		completed bool
		want      bool
	}{
		{"early exit 0%", 0, 7200, false, false},
		{"mid-movie 50%", 3600, 7200, false, false},
		{"just under 90%", 6479, 7200, false, false},
		{"exact 90%", 6480, 7200, false, true},
		{"95% watched", 6840, 7200, false, true},
		{"completed flag overrides position", 120, 7200, true, true},
		{"unknown duration not completed", 300, 0, false, false},
		{"unknown duration completed", 0, 0, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldPromptKeepDelete(tc.pos, tc.dur, tc.completed)
			if got != tc.want {
				t.Fatalf("ShouldPromptKeepDelete(%v, %v, %v) = %v, want %v", tc.pos, tc.dur, tc.completed, got, tc.want)
			}
		})
	}
}

func TestNZBBlocklistFilteringInNewznabSelection(t *testing.T) {
	// Mock Newznab indexer returning two valid 1080p HEVC 5.1 releases:
	// Release A (already blocklisted in core.nzb_blocklist by signature/title) and Release B (clean alternate).
	const xmlResp = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/">
  <channel>
    <item>
      <title>Cars.2.2011.2160p.WEB-DL.DDP5.1.H265-BADGRP</title>
      <guid>guid-cars2-bad-1</guid>
      <link>https://indexer.example/getnzb/bad.nzb</link>
      <enclosure url="https://indexer.example/getnzb/bad.nzb" length="8589934592" type="application/x-nzb"/>
    </item>
    <item>
      <title>Cars.2.2011.2160p.WEB-DL.DDP5.1.H265-GOODGRP</title>
      <guid>guid-cars2-good-2</guid>
      <link>https://indexer.example/getnzb/good.nzb</link>
      <enclosure url="https://indexer.example/getnzb/good.nzb" length="8589934592" type="application/x-nzb"/>
    </item>
  </channel>
</rss>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(xmlResp))
	}))
	defer srv.Close()

	store := NewMemoryStore()
	ctx := context.Background()
	if err := store.UpsertNewznabIndexer(ctx, &NewznabIndexer{
		Name:       "TestIndexer",
		BaseURL:    srv.URL,
		APIKey:     "test-key",
		Categories: "2000",
		Enabled:    true,
	}); err != nil {
		t.Fatalf("upsert indexer: %v", err)
	}

	// Blocklist release A via core.nzb_blocklist (using release signature + GUID)
	if err := store.AddNZBBlocklist(ctx, &NZBBlocklistEntry{
		MediaType:        "movie",
		TMDBID:           49013,
		NZBGUID:          "guid-cars2-bad-1",
		NZBTitle:         "Cars.2.2011.2160p.WEB-DL.DDP5.1.H265-BADGRP",
		Indexer:          "TestIndexer",
		ReleaseSignature: ExtractReleaseSignature("/media/Movies/Cars 2 (2011)/Cars.2.2011.2160p.WEB-DL.DDP5.1.H265-BADGRP.mkv"),
		Reason:           "Corrupt stream",
	}); err != nil {
		t.Fatalf("add nzb blocklist: %v", err)
	}

	resolver := NewSettingsResolver(store, nil)
	client := NewNewznabClient(store, resolver, nil, srv.Client())
	prof := defaultQualityProfile()

	rels, err := client.SearchInteractive(ctx, InteractiveSearchParams{
		MediaType: "movie",
		Query:     "Cars 2",
		Year:      2011,
		TMDBID:    49013,
	}, &prof, nil, nil)
	if err != nil {
		t.Fatalf("SearchInteractive: %v", err)
	}
	if len(rels) != 2 {
		t.Fatalf("expected 2 scored releases, got %d", len(rels))
	}

	// Best release (index 0) MUST be GOODGRP; BADGRP MUST be marked IsBlocklisted with negative score.
	if rels[0].GUID != "guid-cars2-good-2" || rels[0].IsBlocklisted || rels[0].Rejected {
		t.Fatalf("expected GOODGRP selected first and unblocked, got %+v", rels[0])
	}
	if rels[1].GUID != "guid-cars2-bad-1" || !rels[1].IsBlocklisted || rels[1].Score >= 0 {
		t.Fatalf("expected BADGRP blocklisted with negative score, got %+v", rels[1])
	}
}

func TestHiddenMediaFilteringAndUnhideAndActivityLog(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	ctx := context.Background()

	// Seed watchlist with 2 items, hide 1 of them
	_ = store.UpsertWatchlistItem(ctx, &WatchlistItem{
		ID:        "wl-1",
		TMDBID:    101,
		MediaType: "movie",
		Title:     "Hidden Movie",
		Status:    "watching",
	})
	_ = store.UpsertWatchlistItem(ctx, &WatchlistItem{
		ID:        "wl-2",
		TMDBID:    202,
		MediaType: "movie",
		Title:     "Visible Movie",
		Status:    "watching",
	})

	// Hide TMDB 101 via HTTP handler
	body, _ := json.Marshal(map[string]any{
		"media_type":  "movie",
		"tmdb_id":     101,
		"title":       "Hidden Movie",
		"year":        2025,
		"poster_path": "/poster.jpg",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/hidden", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	svc.handleHideMedia(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("handleHideMedia status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Verify Discover / For You / Watchlist filtering removes TMDB 101
	hiddenSet := svc.loadHiddenSet(ctx)
	disc := filterHiddenDiscoverItems([]DiscoverItem{
		{TMDBID: 101, MediaType: "movie", Title: "Hidden Movie"},
		{TMDBID: 202, MediaType: "movie", Title: "Visible Movie"},
	}, hiddenSet)
	if len(disc) != 1 || disc[0].TMDBID != 202 {
		t.Fatalf("expected TMDB 101 filtered from discover, got %+v", disc)
	}

	fy := ForYouResponse{
		Sections: []ForYouSection{
			{ID: "ai", Title: "Picks", Items: []DiscoverItem{
				{TMDBID: 101, MediaType: "movie", Title: "Hidden Movie"},
				{TMDBID: 202, MediaType: "movie", Title: "Visible Movie"},
			}},
		},
	}
	filterHiddenForYouResponse(&fy, hiddenSet)
	if len(fy.Sections) != 1 || len(fy.Sections[0].Items) != 1 || fy.Sections[0].Items[0].TMDBID != 202 {
		t.Fatalf("expected TMDB 101 filtered from ForYouResponse, got %+v", fy.Sections)
	}

	wlReq := httptest.NewRequest(http.MethodGet, "/api/watchlist", nil)
	wlRec := httptest.NewRecorder()
	svc.handleListWatchlist(wlRec, wlReq)
	var wlResp struct {
		Items []WatchlistItem `json:"items"`
	}
	if err := json.Unmarshal(wlRec.Body.Bytes(), &wlResp); err != nil {
		t.Fatalf("decode watchlist: %v", err)
	}
	if len(wlResp.Items) != 1 || wlResp.Items[0].TMDBID != 202 {
		t.Fatalf("expected TMDB 101 filtered from watchlist, got %+v", wlResp.Items)
	}

	// Unhide TMDB 101
	unhideReq := httptest.NewRequest(http.MethodDelete, "/api/hidden/movie/101", nil)
	unhideReq.SetPathValue("mediaType", "movie")
	unhideReq.SetPathValue("tmdbId", "101")
	unhideRec := httptest.NewRecorder()
	svc.handleUnhideMedia(unhideRec, unhideReq)
	if unhideRec.Code != http.StatusOK {
		t.Fatalf("handleUnhideMedia status = %d, body = %s", unhideRec.Code, unhideRec.Body.String())
	}
	if rem, _ := store.ListHiddenMedia(ctx); len(rem) != 0 {
		t.Fatalf("expected 0 hidden items after unhide, got %d", len(rem))
	}

	// Activity log must contain both hide and unhide entries
	acts, err := store.ListActivityLog(ctx, "hidden", "", 50)
	if err != nil {
		t.Fatalf("ListActivityLog: %v", err)
	}
	if len(acts) != 2 {
		t.Fatalf("expected 2 hidden activity log entries, got %d: %+v", len(acts), acts)
	}
	if acts[0].ActionType != ActivityUnhide || acts[1].ActionType != ActivityHide {
		t.Fatalf("unexpected activity order/types: %+v", acts)
	}
}

func TestRedownloadUnmonitorAndPostWatchActivity(t *testing.T) {
	mediaRoot := t.TempDir()
	t.Setenv("MEDIA_ROOT", mediaRoot)

	movieDir := filepath.Join(mediaRoot, "Movies", "Test Movie (2024)")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	moviePath := filepath.Join(movieDir, "Test.Movie.2024.2160p.WEB-DL.H265-BAD.mkv")
	if err := os.WriteFile(moviePath, []byte("dummy-mkv"), 0o644); err != nil {
		t.Fatalf("write movie: %v", err)
	}

	epDir := filepath.Join(mediaRoot, "TV", "Test Show", "Season 01")
	if err := os.MkdirAll(epDir, 0o755); err != nil {
		t.Fatalf("mkdir ep: %v", err)
	}
	epPath := filepath.Join(epDir, "Test.Show.S01E01.mkv")
	if err := os.WriteFile(epPath, []byte("dummy-ep"), 0o644); err != nil {
		t.Fatalf("write ep: %v", err)
	}

	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	ctx := context.Background()

	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:        "lib-movie-1",
		TMDBID:    555,
		MediaType: "movie",
		Title:     "Test Movie",
		Year:      2024,
		FilePath:  moviePath,
		AddedAt:   time.Now().UTC(),
	})
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:            "lib-ep-1",
		TMDBID:        777,
		MediaType:     "tv",
		Title:         "Test Show",
		SeasonNumber:  1,
		EpisodeNumber: 1,
		EpisodeTitle:  "Pilot",
		FilePath:      epPath,
		AddedAt:       time.Now().UTC(),
	})
	_ = store.UpsertWatchlistItem(ctx, &WatchlistItem{
		ID:           "wl-tv-777",
		TMDBID:       777,
		MediaType:    "tv",
		Title:        "Test Show",
		AutoDownload: true,
	})
	_ = store.UpsertMonitoredSeries(ctx, &MonitoredSeries{
		TMDBID:      777,
		Title:       "Test Show",
		MonitorMode: "all",
		Seasons:     []MonitoredSeasonState{{SeasonNumber: 1, Monitored: true}},
	})

	// 1. Post-watch "keep" logs keep_watched without deleting file
	keepBody, _ := json.Marshal(map[string]any{"action": "keep", "position_sec": 6800, "duration_sec": 7200, "completed": true})
	keepReq := httptest.NewRequest(http.MethodPost, "/api/library/lib-movie-1/post-watch", bytes.NewReader(keepBody))
	keepReq.SetPathValue("id", "lib-movie-1")
	keepRec := httptest.NewRecorder()
	svc.handlePostWatchDecision(keepRec, keepReq)
	if keepRec.Code != http.StatusOK {
		t.Fatalf("post-watch keep status = %d", keepRec.Code)
	}
	if _, err := os.Stat(moviePath); err != nil {
		t.Fatalf("expected movie file still on disk after keep: %v", err)
	}

	// 2. Re-download deletes file, removes library row, adds to nzb_blocklist, logs redownload
	rdReq := httptest.NewRequest(http.MethodPost, "/api/library/lib-movie-1/redownload", nil)
	rdReq.SetPathValue("id", "lib-movie-1")
	rdRec := httptest.NewRecorder()
	svc.handleRedownloadLibraryItem(rdRec, rdReq)
	if rdRec.Code != http.StatusAccepted {
		t.Fatalf("redownload status = %d, body = %s", rdRec.Code, rdRec.Body.String())
	}
	if _, err := os.Stat(moviePath); !os.IsNotExist(err) {
		t.Fatalf("expected movie file removed on redownload")
	}
	bl, _ := store.ListNZBBlocklist(ctx, 20)
	if len(bl) != 1 || bl[0].TMDBID != 555 || bl[0].ReleaseSignature == "" {
		t.Fatalf("expected 1 nzb_blocklist entry with release signature, got %+v", bl)
	}

	// 3. Un-monitor delete removes TV episode file, watchlist, and sets TV monitor to none
	umReq := httptest.NewRequest(http.MethodPost, "/api/library/lib-ep-1/unmonitor-delete", nil)
	umReq.SetPathValue("id", "lib-ep-1")
	umRec := httptest.NewRecorder()
	svc.handleUnmonitorDeleteLibraryItem(umRec, umReq)
	if umRec.Code != http.StatusOK {
		t.Fatalf("unmonitor-delete status = %d, body = %s", umRec.Code, umRec.Body.String())
	}
	if _, err := os.Stat(epPath); !os.IsNotExist(err) {
		t.Fatalf("expected episode file removed on unmonitor-delete")
	}
	ms, _ := store.GetMonitoredSeries(ctx, 777)
	if ms == nil || ms.MonitorMode != "none" || ms.Seasons[0].Monitored {
		t.Fatalf("expected TV series unmonitored, got %+v", ms)
	}
	if wls, _ := store.ListWatchlistItems(ctx, "all"); len(wls) != 0 {
		t.Fatalf("expected watchlist entry removed, got %+v", wls)
	}

	// Verify activity_log recorded keep_watched, redownload, and unmonitor_delete
	allActs, _ := store.ListActivityLog(ctx, "all", "", 50)
	seen := make(map[string]bool)
	for _, a := range allActs {
		seen[a.ActionType] = true
	}
	for _, want := range []string{ActivityKeepWatched, ActivityRedownload, ActivityUnmonitorDelete} {
		if !seen[want] {
			t.Fatalf("expected activity_log to contain %q; got %+v", want, allActs)
		}
	}
}
