package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (s *Service) registerCinemaRoutes(
	mux *http.ServeMux,
	reqCinemaAuth func(http.HandlerFunc) http.Handler,
	reqAuth func(http.HandlerFunc) http.Handler,
	reqAdmin func(http.HandlerFunc) http.Handler,
) {
	// Unified Cinema Library (Home, Movies, TV Shows — accessible to Web, PWA & paired /tv)
	mux.Handle("GET /api/home", reqCinemaAuth(s.handleHomeOverview))
	mux.Handle("GET /api/tv/home", reqCinemaAuth(s.handleHomeOverview))
	mux.Handle("GET /api/library", reqCinemaAuth(s.handleLibraryAll))
	mux.Handle("GET /api/library/movies", reqCinemaAuth(s.handleLibraryMovies))
	mux.Handle("GET /api/library/tv", reqCinemaAuth(s.handleLibraryTV))
	mux.Handle("POST /api/library/scan", reqAuth(s.handleLibraryScanStart))
	mux.Handle("GET /api/library/scan/status", reqCinemaAuth(s.handleLibraryScanStatus))
	mux.Handle("POST /api/library/index", reqAuth(s.handleLibraryIndex))

	// Fast 30-day cached YouTube trailer lookup + native on-the-fly trailer streaming + LAN image cache + actor credits
	mux.Handle("GET /api/media/trailer", reqCinemaAuth(s.handleMediaTrailer))
	mux.Handle("GET /api/media/trailer/resolve", reqCinemaAuth(s.handleMediaTrailerResolve))
	mux.Handle("GET /api/media/trailer/stream", reqCinemaAuth(s.handleMediaTrailerStream))
	mux.Handle("GET /api/media/img", reqCinemaAuth(s.handleTMDBImageProxy))
	mux.Handle("GET /api/discover/person", reqCinemaAuth(s.handleDiscoverPerson))
	mux.Handle("GET /api/ui-prefs", reqCinemaAuth(s.handleGetUIPrefs))
	mux.Handle("PUT /api/ui-prefs", reqCinemaAuth(s.handlePutUIPrefs))

	// Watchlist (Future Auto-Download)
	mux.Handle("GET /api/watchlist", reqCinemaAuth(s.handleListWatchlist))
	mux.Handle("POST /api/watchlist", reqCinemaAuth(s.handleAddWatchlist))
	mux.Handle("DELETE /api/watchlist/{id}", reqCinemaAuth(s.handleDeleteWatchlist))
	mux.Handle("POST /api/watchlist/check", reqAuth(s.handleRunWatchlistCheck))

	// Direct Download & Live Activity Pipeline (100% Built-in Native Usenet Engine)
	mux.Handle("GET /api/activities", reqCinemaAuth(s.handleListActivities))
	mux.Handle("DELETE /api/activities/{id}", reqAuth(s.handleDeleteActivity))
	mux.Handle("POST /api/downloads", reqCinemaAuth(s.handleStartDownload))
	mux.Handle("GET /api/newznab/search", reqAuth(s.handleInteractiveNewznabSearch))

	// Admin Newznab Indexers CRUD (AES-256-GCM encrypted in core.newznab_indexers)
	mux.Handle("GET /api/settings/newznab", reqAuth(s.handleListNewznabIndexers))
	mux.Handle("POST /api/settings/newznab", reqAdmin(s.handleUpsertNewznabIndexer))
	mux.Handle("DELETE /api/settings/newznab/{id}", reqAdmin(s.handleDeleteNewznabIndexer))
	mux.Handle("POST /api/settings/newznab/test", reqAdmin(s.handleTestNewznabIndexers))
}

func (s *Service) invalidateLibraryCache() {
	s.libCacheMu.Lock()
	s.libCacheAt = time.Time{}
	s.libMoviesSnap = nil
	s.libTVEpsSnap = nil
	s.libCacheMu.Unlock()
}

// loadCachedLibrarySnapshot returns copies of all movies & TV episodes from a 30s in-memory cache
// so parallel /api/tv/home + /api/library loads don't query 35,000 Postgres rows twice.
func (s *Service) loadCachedLibrarySnapshot(ctx context.Context) ([]CinemaLibraryItem, []CinemaLibraryItem, error) {
	now := time.Now()
	s.libCacheMu.RLock()
	if !s.libCacheAt.IsZero() && now.Sub(s.libCacheAt) < 30*time.Second && s.libMoviesSnap != nil {
		moviesCopy := make([]CinemaLibraryItem, len(s.libMoviesSnap))
		copy(moviesCopy, s.libMoviesSnap)
		tvCopy := make([]CinemaLibraryItem, len(s.libTVEpsSnap))
		copy(tvCopy, s.libTVEpsSnap)
		s.libCacheMu.RUnlock()
		return moviesCopy, tvCopy, nil
	}
	s.libCacheMu.RUnlock()

	movies, err := s.store.ListLibraryItems(ctx, "movie", "", 10000)
	if err != nil {
		return nil, nil, err
	}
	tvEps, err := s.store.ListLibraryItems(ctx, "tv", "", 25000)
	if err != nil {
		return nil, nil, err
	}

	s.libCacheMu.Lock()
	s.libMoviesSnap = append([]CinemaLibraryItem(nil), movies...)
	s.libTVEpsSnap = append([]CinemaLibraryItem(nil), tvEps...)
	s.libCacheAt = time.Now()
	s.libCacheMu.Unlock()

	moviesCopy := make([]CinemaLibraryItem, len(movies))
	copy(moviesCopy, movies)
	tvCopy := make([]CinemaLibraryItem, len(tvEps))
	copy(tvCopy, tvEps)
	return moviesCopy, tvCopy, nil
}

func (s *Service) loadWatchProgressMap(r *http.Request) map[string]WatchProgress {
	out := make(map[string]WatchProgress)
	if wps, err := s.store.ListWatchProgress(r.Context(), userIDFromReq(r), 5000); err == nil {
		for _, wp := range wps {
			out[wp.LibraryItemID] = wp
		}
	}
	return out
}

func attachWatchProgressToItems(items []CinemaLibraryItem, wpMap map[string]WatchProgress) {
	if len(wpMap) == 0 {
		return
	}
	for i := range items {
		if wp, ok := wpMap[items[i].ID]; ok {
			wpCopy := wp
			items[i].WatchProgress = &wpCopy
		}
	}
}

func attachWatchProgressToShows(shows []TVShowGroup, wpMap map[string]WatchProgress) {
	if len(wpMap) == 0 {
		return
	}
	for si := range shows {
		var best *WatchProgress
		for sei := range shows[si].Seasons {
			eps := shows[si].Seasons[sei].Episodes
			for ei := range eps {
				if wp, ok := wpMap[eps[ei].ID]; ok {
					wpCopy := wp
					eps[ei].WatchProgress = &wpCopy
					if best == nil || wpCopy.UpdatedAt.After(best.UpdatedAt) {
						best = &wpCopy
					}
				}
			}
		}
		shows[si].WatchProgress = best
	}
}

func (s *Service) handleHomeOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wpMap := s.loadWatchProgressMap(r)
	allMovies, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
	attachWatchProgressToItems(allMovies, wpMap)
	attachWatchProgressToItems(tvEps, wpMap)
	allShows := GroupTVShows(tvEps)
	attachWatchProgressToShows(allShows, wpMap)

	recentMovies := allMovies
	if len(recentMovies) > 48 {
		recentMovies = recentMovies[:48]
	}
	recentTV := allShows
	if len(recentTV) > 48 {
		recentTV = recentTV[:48]
	}

	// Top Rated in Your Library (combining movies + representative first episode of each TV show)
	ratedPool := make([]CinemaLibraryItem, 0, len(allMovies)+len(allShows))
	ratedPool = append(ratedPool, allMovies...)
	for _, sh := range allShows {
		if len(sh.Seasons) > 0 && len(sh.Seasons[0].Episodes) > 0 {
			rep := sh.Seasons[0].Episodes[0]
			rep.VoteAverage = sh.VoteAverage
			if rep.PosterURL == "" {
				rep.PosterURL = sh.PosterURL
			}
			if rep.BackdropURL == "" {
				rep.BackdropURL = sh.BackdropURL
			}
			if rep.TrailerKey == "" {
				rep.TrailerKey = sh.TrailerKey
			}
			if len(rep.Genres) == 0 {
				rep.Genres = sh.Genres
			}
			ratedPool = append(ratedPool, rep)
		}
	}
	sort.Slice(ratedPool, func(i, j int) bool {
		if ratedPool[i].VoteAverage != ratedPool[j].VoteAverage {
			return ratedPool[i].VoteAverage > ratedPool[j].VoteAverage
		}
		return ratedPool[i].AddedAt.After(ratedPool[j].AddedAt)
	})
	topRated := ratedPool
	if len(topRated) > 24 {
		topRated = topRated[:24]
	}

	// Dynamic Genre Rows from user's top library genres
	genreMap := make(map[string][]CinemaLibraryItem)
	for _, it := range ratedPool {
		for _, g := range it.Genres {
			gn := strings.TrimSpace(g)
			if gn == "" {
				continue
			}
			genreMap[gn] = append(genreMap[gn], it)
		}
	}
	type gPair struct {
		name  string
		items []CinemaLibraryItem
	}
	gPairs := make([]gPair, 0, len(genreMap))
	for gn, items := range genreMap {
		if len(items) >= 2 {
			gPairs = append(gPairs, gPair{name: gn, items: items})
		}
	}
	sort.Slice(gPairs, func(i, j int) bool {
		if len(gPairs[i].items) != len(gPairs[j].items) {
			return len(gPairs[i].items) > len(gPairs[j].items)
		}
		return gPairs[i].name < gPairs[j].name
	})
	genreRows := make([]GenreLibraryRow, 0, 4)
	for i, gp := range gPairs {
		if i >= 4 {
			break
		}
		items := gp.items
		if len(items) > 18 {
			items = items[:18]
		}
		genreRows = append(genreRows, GenreLibraryRow{Genre: gp.name, Items: items})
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
			wpCopy := wp
			li.WatchProgress = &wpCopy
			continueWatching = append(continueWatching, ContinueWatchingItem{
				Item:        *li,
				Progress:    wp,
				ProgressPct: pct,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"continue_watching":  continueWatching,
		"recent_movies":      recentMovies,
		"recent_tv":          recentTV,
		"top_rated":          topRated,
		"genre_rows":         genreRows,
		"movies_total":       len(allMovies),
		"shows_total":        len(allShows),
		"activities":         activities,
		"watchlist_ready":    readyWatchlist,
		"watchlist_upcoming": upcomingWatchlist,
		"quick_picks":        quickPicks,
	})
}

func (s *Service) handleMediaTrailer(w http.ResponseWriter, r *http.Request) {
	mediaType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("media_type")))
	if mediaType != "tv" {
		mediaType = "movie"
	}
	tmdbID, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("tmdb_id")))
	if err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "valid tmdb_id required")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	if s.discoverCache != nil {
		info, err := s.discoverCache.Trailer(r.Context(), mediaType, tmdbID)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, info)
		return
	}
	writeJSON(w, http.StatusOK, TrailerInfo{MediaType: mediaType, TMDBID: tmdbID})
}

func (s *Service) handleMediaTrailerResolve(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if !rxYouTubeKey.MatchString(key) {
		writeJSONError(w, http.StatusBadRequest, "valid youtube trailer key required")
		return
	}
	if s.trailerStream == nil || !s.trailerStream.Available() {
		writeJSON(w, http.StatusOK, map[string]any{
			"key":       key,
			"available": false,
		})
		return
	}
	res, err := s.trailerStream.Resolve(r.Context(), key)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"key":       key,
			"available": false,
		})
		return
	}
	streamURL := "/api/media/trailer/stream?key=" + url.QueryEscape(key)
	if tok := extractTVToken(r); tok != "" {
		streamURL += "&tv_token=" + url.QueryEscape(tok)
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"key":        key,
		"available":  true,
		"stream_url": streamURL,
		"width":      res.Width,
		"height":     res.Height,
	})
}

func (s *Service) handleMediaTrailerStream(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if !rxYouTubeKey.MatchString(key) {
		writeJSONError(w, http.StatusBadRequest, "valid youtube trailer key required")
		return
	}
	if s.trailerStream == nil || !s.trailerStream.Available() {
		writeJSONError(w, http.StatusServiceUnavailable, "native trailer streamer unavailable")
		return
	}
	s.trailerStream.Stream(w, r, key)
}

func (s *Service) handleTMDBImageProxy(w http.ResponseWriter, r *http.Request) {
	if s.imgCache == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "image cache unavailable")
		return
	}
	size := strings.TrimSpace(r.URL.Query().Get("size"))
	if size == "" {
		size = "w185"
	}
	imgPath := strings.TrimSpace(r.URL.Query().Get("path"))
	data, ct, err := s.imgCache.Fetch(r.Context(), size, imgPath)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Service) handleDiscoverPerson(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	personID, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("id")))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if personID <= 0 && name == "" {
		writeJSONError(w, http.StatusBadRequest, "id or name required")
		return
	}

	var credits *PersonCreditsResult
	if s.discoverCache != nil {
		credits, _ = s.discoverCache.PersonCredits(ctx, personID, name)
	}
	if credits == nil {
		credits = &PersonCreditsResult{
			Person: PersonProfile{ID: personID, Name: name},
			Items:  []DiscoverItem{},
		}
	}
	if credits.Person.Name == "" {
		credits.Person.Name = name
	}

	if s.crossRef != nil && len(credits.Items) > 0 {
		s.crossRef.EnrichItems(credits.Items)
	}

	// Build sets of TMDB IDs from the actor's filmography to catch ALL library matches
	// even on movies whose cast_json hasn't been backfilled yet.
	movieTMDBSet := make(map[int]bool)
	tvTMDBSet := make(map[int]bool)
	for _, item := range credits.Items {
		if item.MediaType == "tv" {
			tvTMDBSet[item.TMDBID] = true
		} else {
			movieTMDBSet[item.TMDBID] = true
		}
	}

	normActor := strings.ToLower(strings.TrimSpace(credits.Person.Name))
	hasCastMatch := func(cast []CastMember) bool {
		for _, c := range cast {
			if credits.Person.ID > 0 && c.ID > 0 && c.ID == credits.Person.ID {
				return true
			}
			if normActor != "" && strings.EqualFold(strings.TrimSpace(c.Name), normActor) {
				return true
			}
		}
		return false
	}

	wpMap := s.loadWatchProgressMap(r)
	allMovies, allTVEps, _ := s.loadCachedLibrarySnapshot(ctx)
	attachWatchProgressToItems(allMovies, wpMap)
	attachWatchProgressToItems(allTVEps, wpMap)
	allShows := GroupTVShows(allTVEps)
	attachWatchProgressToShows(allShows, wpMap)

	libMovies := make([]CinemaLibraryItem, 0)
	ownedMovieTMDB := make(map[int]bool)
	for _, m := range allMovies {
		if (m.TMDBID > 0 && movieTMDBSet[m.TMDBID]) || hasCastMatch(m.Cast) {
			libMovies = append(libMovies, m)
			if m.TMDBID > 0 {
				ownedMovieTMDB[m.TMDBID] = true
			}
		}
	}

	libShows := make([]TVShowGroup, 0)
	ownedTVTMDB := make(map[int]bool)
	for _, sh := range allShows {
		if (sh.TMDBID > 0 && tvTMDBSet[sh.TMDBID]) || hasCastMatch(sh.Cast) {
			libShows = append(libShows, sh)
			if sh.TMDBID > 0 {
				ownedTVTMDB[sh.TMDBID] = true
			}
		}
	}

	discoverOther := make([]DiscoverItem, 0, len(credits.Items))
	for _, item := range credits.Items {
		if item.MediaType == "movie" && ownedMovieTMDB[item.TMDBID] {
			continue
		}
		if item.MediaType == "tv" && ownedTVTMDB[item.TMDBID] {
			continue
		}
		discoverOther = append(discoverOther, item)
	}

	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"person":         credits.Person,
		"library_movies": libMovies,
		"library_shows":  libShows,
		"discover_items": discoverOther,
	})
}

func (s *Service) handleGetUIPrefs(w http.ResponseWriter, r *http.Request) {
	uid := userIDFromReq(r)
	prefs, err := s.store.GetUserUIPrefs(r.Context(), uid)
	if err != nil || prefs == nil {
		prefs = &UserUIPrefs{
			UserID:           uid,
			AutoplayTrailers: true,
			TrailerDelaySec:  5,
			GridColumns:      6,
		}
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (s *Service) handlePutUIPrefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AutoplayTrailers *bool `json:"autoplay_trailers"`
		TrailerDelaySec  *int  `json:"trailer_delay_sec"`
		GridColumns      *int  `json:"grid_columns"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid UI prefs payload")
		return
	}
	uid := userIDFromReq(r)
	cur, err := s.store.GetUserUIPrefs(r.Context(), uid)
	if err != nil || cur == nil {
		cur = &UserUIPrefs{
			UserID:           uid,
			AutoplayTrailers: true,
			TrailerDelaySec:  5,
			GridColumns:      6,
		}
	}
	if in.AutoplayTrailers != nil {
		cur.AutoplayTrailers = *in.AutoplayTrailers
	}
	if in.TrailerDelaySec != nil {
		d := *in.TrailerDelaySec
		if d < 1 {
			d = 1
		}
		if d > 30 {
			d = 30
		}
		cur.TrailerDelaySec = d
	}
	if in.GridColumns != nil {
		c := *in.GridColumns
		if c < 4 {
			c = 4
		}
		if c > 8 {
			c = 8
		}
		cur.GridColumns = c
	}
	if err := s.store.UpsertUserUIPrefs(r.Context(), cur); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cur)
}

func (s *Service) handleLibraryAll(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	wpMap := s.loadWatchProgressMap(r)
	var (
		movies []CinemaLibraryItem
		eps    []CinemaLibraryItem
		err    error
	)
	if q == "" {
		movies, eps, err = s.loadCachedLibrarySnapshot(r.Context())
	} else {
		movies, err = s.store.ListLibraryItems(r.Context(), "movie", q, 10000)
		if err == nil {
			eps, err = s.store.ListLibraryItems(r.Context(), "tv", q, 25000)
		}
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	attachWatchProgressToItems(movies, wpMap)
	attachWatchProgressToItems(eps, wpMap)
	shows := GroupTVShows(eps)
	attachWatchProgressToShows(shows, wpMap)
	writeJSON(w, http.StatusOK, map[string]any{
		"movies":       movies,
		"movies_total": len(movies),
		"shows":        shows,
		"shows_total":  len(shows),
		"episodes":     len(eps),
	})
}

func (s *Service) handleLibraryMovies(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	wpMap := s.loadWatchProgressMap(r)
	var (
		movies []CinemaLibraryItem
		err    error
	)
	if q == "" {
		movies, _, err = s.loadCachedLibrarySnapshot(r.Context())
	} else {
		movies, err = s.store.ListLibraryItems(r.Context(), "movie", q, 10000)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	attachWatchProgressToItems(movies, wpMap)
	writeJSON(w, http.StatusOK, map[string]any{
		"movies": movies,
		"total":  len(movies),
	})
}

func (s *Service) handleLibraryTV(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	wpMap := s.loadWatchProgressMap(r)
	var (
		eps []CinemaLibraryItem
		err error
	)
	if q == "" {
		_, eps, err = s.loadCachedLibrarySnapshot(r.Context())
	} else {
		eps, err = s.store.ListLibraryItems(r.Context(), "tv", q, 25000)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	attachWatchProgressToItems(eps, wpMap)
	shows := GroupTVShows(eps)
	attachWatchProgressToShows(shows, wpMap)
	writeJSON(w, http.StatusOK, map[string]any{
		"shows": shows,
		"total": len(shows),
	})
}

func (s *Service) handleLibraryScanStart(w http.ResponseWriter, r *http.Request) {
	s.invalidateLibraryCache()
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

func (s *Service) handleDeleteActivity(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "activity id required")
		return
	}
	if err := s.pipeline.DismissActivity(r.Context(), id); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "activity not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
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
