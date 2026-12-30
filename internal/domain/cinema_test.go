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

	// Mock Newznab RSS XML + NZBGet append
	var appendedURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/indexer/api"):
			w.Header().Set("Content-Type", "application/xml")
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
		case r.URL.Path == "/nzbget/jsonrpc":
			var rpc struct {
				Method string `json:"method"`
				Params []any  `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			if rpc.Method == "append" && len(rpc.Params) >= 2 {
				appendedURL, _ = rpc.Params[1].(string)
				_ = json.NewEncoder(w).Encode(map[string]any{"result": 55})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": true})
		}
	}))
	defer srv.Close()

	store := NewMemoryStore()
	box, _ := NewSecretBox("", []byte("0123456789abcdef0123456789abcdef"))
	resolver := NewSettingsResolver(store, box)
	_ = resolver.SaveOverrides(context.Background(), map[string]string{"nzbget_url": srv.URL + "/nzbget"}, nil, "admin")

	client := NewNewznabClient(store, resolver, box, srv.Client())
	if err := client.SaveIndexer(context.Background(), &NewznabIndexer{
		Name:    "TestGeek",
		BaseURL: srv.URL + "/indexer",
		Enabled: true,
	}, "secret-newznab-key"); err != nil {
		t.Fatalf("SaveIndexer: %v", err)
	}

	rels, err := client.SearchAll(context.Background(), "movie", 101, "Prism Horizon", 2026, nil)
	if err != nil || len(rels) != 1 || rels[0].GUID != "good-1" {
		t.Fatalf("expected only good-1 release after CAM rejection, got %+v err=%v", rels, err)
	}

	nzbID, err := client.NZBGetAppend(context.Background(), rels[0].Title+".nzb", rels[0].Link, "Movies")
	if err != nil || nzbID != 55 || appendedURL != "https://idx.example/good.nzb" {
		t.Fatalf("NZBGetAppend failed: id=%d url=%q err=%v", nzbID, appendedURL, err)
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
