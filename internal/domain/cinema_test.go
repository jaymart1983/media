package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewznabReleaseScorerAndSearch(t *testing.T) {
	// Scoring tests: prefer 2160p/1080p HEVC + DDP/EAC3 5.1; reject CAM/TS; penalize HE-AAC
	best := ScoreNewznabRelease(NewznabRelease{Title: "Dune.Part.Two.2024.2160p.WEB-DL.HDR10.DDP5.1.H.265-FLUX"})
	h264 := ScoreNewznabRelease(NewznabRelease{Title: "Dune.Part.Two.2024.1080p.WEB-DL.HE-AAC.5.1.x264-GRP"})
	cam := ScoreNewznabRelease(NewznabRelease{Title: "Dune.Part.Two.2024.HDCAM.1xBet.x264-CAM"})

	if cam.Rejected != true {
		t.Fatalf("expected CAM/1xBet release to be rejected: %+v", cam)
	}
	if best.Score <= h264.Score {
		t.Fatalf("expected 2160p HEVC DDP5.1 (%d) to outscore HE-AAC x264 (%d)", best.Score, h264.Score)
	}
	if best.VideoCodec != "hevc" || best.AudioCodec != "eac3" || !best.HDR {
		t.Fatalf("unexpected parsed metadata: %+v", best)
	}

	// Mock Newznab RSS XML: pass 1 (tmdbid) returns 0, pass 2 (clean title + year fallback) returns releases!
	var sawIDQuery, sawTitleFallback bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/indexer/api") {
			w.Header().Set("Content-Type", "application/xml")
			if r.URL.Query().Get("tmdbid") != "" {
				sawIDQuery = true
				// Simulate indexer that doesn't have TMDB ID mapped yet
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel></channel></rss>`))
				return
			}
			if strings.Contains(strings.ToLower(r.URL.Query().Get("q")), "prism horizon 2026") {
				sawTitleFallback = true
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
				<rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/">
				  <channel>
				    <item>
				      <title>Prism.Horizon.2026.HDCAM.KORSUB-BAD</title>
				      <guid>bad-1</guid>
				      <enclosure url="https://idx.example/bad.nzb" length="1200000000"/>
				    </item>
				    <item>
				      <title>Prism.Horizon.2026.2160p.WEB-DL.DDP5.1.HEVC-GOOD</title>
				      <guid>good-1</guid>
				      <enclosure url="https://idx.example/good.nzb" length="9500000000"/>
				    </item>
				  </channel>
				</rss>`))
				return
			}
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel></channel></rss>`))
		}
	}))
	defer srv.Close()

	store := NewMemoryStore()
	box, _ := NewSecretBox("", []byte("0123456789abcdef0123456789abcdef"))
	resolver := NewSettingsResolver(store, box)

	client := NewNewznabClient(store, resolver, box, srv.Client())
	if err := client.SaveIndexer(context.Background(), &NewznabIndexer{
		Name:    "TestGeek",
		BaseURL: srv.URL + "/indexer",
		Enabled: true,
	}, "secret-newznab-key"); err != nil {
		t.Fatalf("SaveIndexer: %v", err)
	}

	rels, err := client.SearchAll(context.Background(), "movie", 101, "Prism: Horizon", 2026, nil)
	if err != nil || len(rels) != 1 || rels[0].GUID != "good-1" {
		t.Fatalf("expected only good-1 release after ID->title+year fallback & CAM rejection, got %+v err=%v", rels, err)
	}
	if !sawIDQuery || !sawTitleFallback {
		t.Fatalf("expected both ID query (%v) and title+year fallback (%v)", sawIDQuery, sawTitleFallback)
	}
}

func TestTMDBTrailerAndLibraryGrouping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 303, "title": "Trailer Test Film", "release_date": "2026-07-10",
			"videos": map[string]any{
				"results": []map[string]any{
					{"key": "teaser123", "name": "Teaser", "site": "YouTube", "type": "Teaser", "official": true},
					{"key": "trail456", "name": "Official Trailer", "site": "YouTube", "type": "Trailer", "official": true},
				},
			},
		})
	}))
	defer srv.Close()

	store := NewMemoryStore()
	resolver := NewSettingsResolver(store, nil)
	_ = resolver.SaveOverrides(context.Background(), map[string]string{"tmdb_api_key": "v3key123456"}, nil, "admin")
	tmdb := NewTMDBProvider(resolver, srv.Client())
	tmdb.SetBaseURL(srv.URL)

	det, err := tmdb.Details(context.Background(), "movie", 303)
	if err != nil {
		t.Fatalf("Details: %v", err)
	}
	if det.TrailerKey != "trail456" || !strings.Contains(det.TrailerEmbedURL, "youtube-nocookie.com/embed/trail456") {
		t.Fatalf("expected official YouTube nocookie trailer, got key=%q url=%q", det.TrailerKey, det.TrailerEmbedURL)
	}

	// Path inference & TV grouping
	mt, title, year, s, e := inferMediaFromPath("TV/Severance (2022)/Season 02/Severance - S02E03.mkv")
	if mt != "tv" || title != "Severance" || s != 2 || e != 3 {
		t.Fatalf("inferMediaFromPath tv got mt=%q title=%q year=%d s=%d e=%d", mt, title, year, s, e)
	}
	mt2, title2, year2, _, _ := inferMediaFromPath("Movies/Interstellar (2014)/Interstellar.2014.2160p.HEVC.mkv")
	if mt2 != "movie" || title2 != "Interstellar" || year2 != 2014 {
		t.Fatalf("inferMediaFromPath movie got mt=%q title=%q year=%d", mt2, title2, year2)
	}

	shows := GroupTVShows([]CinemaLibraryItem{
		{ID: "1", MediaType: "tv", TMDBID: 95396, Title: "Severance", SeasonNumber: 1, EpisodeNumber: 2},
		{ID: "2", MediaType: "tv", TMDBID: 95396, Title: "Severance", SeasonNumber: 1, EpisodeNumber: 1},
		{ID: "3", MediaType: "tv", TMDBID: 95396, Title: "Severance", SeasonNumber: 2, EpisodeNumber: 1},
	})
	if len(shows) != 1 || len(shows[0].Seasons) != 2 || shows[0].Seasons[0].Episodes[0].EpisodeNumber != 1 {
		t.Fatalf("GroupTVShows ordering wrong: %+v", shows)
	}
}

func TestDeleteActivityAndReconcileOrphanedLegacy(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	svc := NewService(Options{
		Store: store,
	})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// Seed 4 activities: 2 legacy active (radarr, nzbget), 1 legacy completed (sonarr/ready), 1 native active
	seed := []DownloadActivity{
		{ID: "legacy-radarr", MediaType: "movie", TMDBID: 11, Title: "Old Radarr Movie", Stage: "downloading", IndexerName: "Radarr"},
		{ID: "legacy-nzbget", MediaType: "movie", TMDBID: 12, Title: "Old NZBGet Movie", Stage: "unpacking", IndexerName: "nzbget"},
		{ID: "legacy-ready", MediaType: "tv", TMDBID: 13, Title: "Completed Sonarr Show", Stage: "ready", IndexerName: "sonarr"},
		{ID: "native-active", MediaType: "movie", TMDBID: 14, Title: "Native Download", Stage: "downloading", IndexerName: "NZBgeek"},
	}
	for i := range seed {
		if err := store.CreateDownloadActivity(ctx, &seed[i]); err != nil {
			t.Fatalf("CreateDownloadActivity: %v", err)
		}
	}

	// Reconcile on startup cleans up ONLY active legacy pre-native activities
	cleaned := svc.pipeline.ReconcileOrphanedActivities(ctx)
	if cleaned != 2 {
		t.Fatalf("expected 2 orphaned legacy activities cleaned, got %d", cleaned)
	}
	remaining, err := store.ListDownloadActivities(ctx, 20)
	if err != nil {
		t.Fatalf("ListDownloadActivities: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining activities (legacy-ready + native-active), got %d: %+v", len(remaining), remaining)
	}

	// DELETE /api/activities/{id} removes the activity cleanly
	req := httptest.NewRequest(http.MethodDelete, "/api/activities/native-active", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting native-active, got %d: %s", rec.Code, rec.Body.String())
	}

	// Deleting again returns 404
	req2 := httptest.NewRequest(http.MethodDelete, "/api/activities/native-active", nil)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting already-deleted activity, got %d: %s", rec2.Code, rec2.Body.String())
	}

	// Verify only legacy-ready remains
	afterDelete, _ := store.ListDownloadActivities(ctx, 20)
	if len(afterDelete) != 1 || afterDelete[0].ID != "legacy-ready" {
		t.Fatalf("expected only legacy-ready remaining, got %+v", afterDelete)
	}
}
