package domain

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (s *Service) registerCinemaRoutes(
	mux *http.ServeMux,
	reqCinemaAuth func(http.HandlerFunc) http.Handler,
	reqAuth func(http.HandlerFunc) http.Handler,
	reqAdmin func(http.HandlerFunc) http.Handler,
) {
	// Unified Cinema Library (Home, Movies, TV Shows — accessible to Web, PWA & paired /tv)
	mux.Handle("GET /api/home", reqCinemaAuth(s.handleHomeOverview))
	mux.Handle("GET /api/library", reqCinemaAuth(s.handleLibraryAll))
	mux.Handle("GET /api/library/movies", reqCinemaAuth(s.handleLibraryMovies))
	mux.Handle("GET /api/library/tv", reqCinemaAuth(s.handleLibraryTV))
	mux.Handle("POST /api/library/scan", reqAuth(s.handleLibraryScanStart))
	mux.Handle("GET /api/library/scan/status", reqCinemaAuth(s.handleLibraryScanStatus))
	mux.Handle("POST /api/library/index", reqAuth(s.handleLibraryIndex))

	// Watchlist (Future Auto-Download)
	mux.Handle("GET /api/watchlist", reqCinemaAuth(s.handleListWatchlist))
	mux.Handle("POST /api/watchlist", reqCinemaAuth(s.handleAddWatchlist))
	mux.Handle("DELETE /api/watchlist/{id}", reqCinemaAuth(s.handleDeleteWatchlist))
	mux.Handle("POST /api/watchlist/check", reqAuth(s.handleRunWatchlistCheck))

	// Direct Download & Live Activity Pipeline (Newznab + NZBGet, fallback to *arr)
	mux.Handle("GET /api/activities", reqCinemaAuth(s.handleListActivities))
	mux.Handle("POST /api/downloads", reqCinemaAuth(s.handleStartDownload))
	mux.Handle("GET /api/newznab/search", reqAuth(s.handleNewznabSearch))

	// Admin Newznab Indexers CRUD (AES-256-GCM encrypted in core.newznab_indexers)
	mux.Handle("GET /api/settings/newznab", reqAuth(s.handleListNewznabIndexers))
	mux.Handle("POST /api/settings/newznab", reqAdmin(s.handleUpsertNewznabIndexer))
	mux.Handle("DELETE /api/settings/newznab/{id}", reqAdmin(s.handleDeleteNewznabIndexer))
	mux.Handle("POST /api/settings/newznab/test", reqAdmin(s.handleTestNewznabIndexers))
}

func (s *Service) handleHomeOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	movies, _ := s.store.ListLibraryItems(ctx, "movie", "", 16)
	tvEps, _ := s.store.ListLibraryItems(ctx, "tv", "", 200)
	tvShows := GroupTVShows(tvEps)
	if len(tvShows) > 16 {
		tvShows = tvShows[:16]
	}
	activities, _ := s.store.ListDownloadActivities(ctx, 20)
	watchlist, _ := s.store.ListWatchlistItems(ctx, "all")
	readyWatchlist := make([]WatchlistItem, 0)
	upcomingWatchlist := make([]WatchlistItem, 0)
	for _, wItem := range watchlist {
		if wItem.Status == "ready" {
			readyWatchlist = append(readyWatchlist, wItem)
		} else {
			upcomingWatchlist = append(upcomingWatchlist, wItem)
		}
	}

	// Quick picks: trending titles from persistent Discover SWR cache (instant, zero live blocking)
	var quickPicks []DiscoverItem
	if s.catalog.Configured(ctx) {
		var (
			res *DiscoverResult
			err error
		)
		if s.discoverCache != nil {
			res, err = s.discoverCache.Discover(ctx, DiscoverQuery{Section: "trending", Page: 1})
		} else {
			res, err = s.catalog.Discover(ctx, DiscoverQuery{Section: "trending", Page: 1})
		}
		if err == nil && res != nil {
			s.enrichDiscoverItems(ctx, res.Items)
			if len(res.Items) > 10 {
				quickPicks = res.Items[:10]
			} else {
				quickPicks = res.Items
			}
		}
	}

	// Continue Watching rail from core.watch_progress
	continueWatching := make([]ContinueWatchingItem, 0)
	if wps, err := s.store.ListWatchProgress(ctx, userIDFromReq(r), 16); err == nil {
		for _, wp := range wps {
			if wp.Completed || wp.PositionSec < 10 {
				continue
			}
			li, err := s.store.GetLibraryItem(ctx, wp.LibraryItemID)
			if err != nil || li == nil {
				continue
			}
			dur := wp.DurationSec
			if dur <= 0 {
				dur = li.DurationSec
			}
			pct := 0.0
			if dur > 0 {
				pct = (wp.PositionSec / dur) * 100
				if pct > 100 {
					pct = 100
				}
			}
			continueWatching = append(continueWatching, ContinueWatchingItem{
				Item:        *li,
				Progress:    wp,
				ProgressPct: pct,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"continue_watching":  continueWatching,
		"recent_movies":      movies,
		"recent_tv":          tvShows,
		"activities":         activities,
		"watchlist_ready":    readyWatchlist,
		"watchlist_upcoming": upcomingWatchlist,
		"quick_picks":        quickPicks,
	})
}

func (s *Service) handleLibraryAll(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	movies, err := s.store.ListLibraryItems(r.Context(), "movie", q, 10000)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	eps, err := s.store.ListLibraryItems(r.Context(), "tv", q, 25000)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	shows := GroupTVShows(eps)
	writeJSON(w, http.StatusOK, map[string]any{
		"movies":       movies,
		"movies_total": len(movies),
		"shows":        shows,
		"shows_total":  len(shows),
		"episodes":     len(eps),
	})
}

func (s *Service) handleLibraryMovies(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	movies, err := s.store.ListLibraryItems(r.Context(), "movie", q, 10000)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"movies": movies,
		"total":  len(movies),
	})
}

func (s *Service) handleLibraryTV(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	eps, err := s.store.ListLibraryItems(r.Context(), "tv", q, 25000)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	shows := GroupTVShows(eps)
	writeJSON(w, http.StatusOK, map[string]any{
		"shows": shows,
		"total": len(shows),
	})
}

func (s *Service) handleLibraryScanStart(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	st, started := s.libScanner.StartScan(force)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":      true,
		"started": started,
		"status":  st,
	})
}

func (s *Service) handleLibraryScanStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.libScanner.Status())
}

func (s *Service) handleLibraryIndex(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	if r.URL.Query().Get("sync") == "1" {
		st, err := s.libScanner.RunScanSync(r.Context(), force)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "indexed": st.Scanned, "status": st})
		return
	}
	st, started := s.libScanner.StartScan(force)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": started, "status": st})
}

func (s *Service) handleListWatchlist(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	items, err := s.store.ListWatchlistItems(r.Context(), status)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleAddWatchlist(w http.ResponseWriter, r *http.Request) {
	var in WatchlistItem
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid watchlist payload")
		return
	}
	if in.TMDBID <= 0 || (in.MediaType != "movie" && in.MediaType != "tv") {
		writeJSONError(w, http.StatusBadRequest, "tmdb_id and media_type (movie|tv) required")
		return
	}
	in.UserID = userIDFromReq(r)
	if in.Status == "" {
		in.Status = "watching"
	}
	if !in.AutoDownload {
		in.AutoDownload = true
	}
	if err := s.store.UpsertWatchlistItem(r.Context(), &in); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": in})
}

func (s *Service) handleDeleteWatchlist(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteWatchlistItem(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleRunWatchlistCheck(w http.ResponseWriter, r *http.Request) {
	grabbed, err := s.pipeline.RunWatchlistAutoGrab(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "grabbed": grabbed})
}

func (s *Service) handleListActivities(w http.ResponseWriter, r *http.Request) {
	acts, err := s.store.ListDownloadActivities(r.Context(), 30)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"activities": acts})
}

func (s *Service) handleStartDownload(w http.ResponseWriter, r *http.Request) {
	var in RequestTitleInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid download payload")
		return
	}
	if in.TMDBID <= 0 || (in.MediaType != "movie" && in.MediaType != "tv") {
		writeJSONError(w, http.StatusBadRequest, "tmdb_id and media_type (movie|tv) required")
		return
	}
	act, err := s.pipeline.StartDownload(r.Context(), in, userIDFromReq(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"activity": act})
}

func (s *Service) handleNewznabSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mt := q.Get("media_type")
	if mt != "tv" {
		mt = "movie"
	}
	title := strings.TrimSpace(q.Get("q"))
	rels, err := s.newznab.SearchAll(r.Context(), mt, 0, title, 0, nil)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"releases": rels})
}

func (s *Service) handleListNewznabIndexers(w http.ResponseWriter, r *http.Request) {
	indexers := s.newznab.ResolveIndexers(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"indexers": indexers})
}

func (s *Service) handleUpsertNewznabIndexer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		BaseURL    string `json:"base_url"`
		APIKey     string `json:"api_key"`
		Categories string `json:"categories"`
		Priority   int    `json:"priority"`
		Enabled    *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid indexer payload")
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	ix := &NewznabIndexer{
		ID:         in.ID,
		Name:       in.Name,
		BaseURL:    in.BaseURL,
		Categories: in.Categories,
		Priority:   in.Priority,
		Enabled:    enabled,
	}
	if err := s.newznab.SaveIndexer(r.Context(), ix, in.APIKey); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"indexers": s.newznab.ResolveIndexers(r.Context()),
	})
}

func (s *Service) handleDeleteNewznabIndexer(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteNewznabIndexer(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "indexer not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"indexers": s.newznab.ResolveIndexers(r.Context()),
	})
}

func (s *Service) handleTestNewznabIndexers(w http.ResponseWriter, r *http.Request) {
	indexers := s.newznab.ResolveIndexers(r.Context())
	results := make([]map[string]any, 0, len(indexers))
	for _, ix := range indexers {
		ok, msg := s.newznab.TestIndexer(r.Context(), ix)
		results = append(results, map[string]any{
			"name":    ix.Name,
			"ok":      ok,
			"message": msg,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
