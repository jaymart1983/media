package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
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
	mux.Handle("DELETE /api/library/items/{id}", reqCinemaAuth(s.handleDeleteLibraryItem))
	mux.Handle("POST /api/library/{id}/redownload", reqCinemaAuth(s.handleRedownloadLibraryItem))
	mux.Handle("POST /api/library/items/{id}/redownload", reqCinemaAuth(s.handleRedownloadLibraryItem))
	mux.Handle("POST /api/library/{id}/unmonitor-delete", reqCinemaAuth(s.handleUnmonitorDeleteLibraryItem))
	mux.Handle("POST /api/library/items/{id}/unmonitor-delete", reqCinemaAuth(s.handleUnmonitorDeleteLibraryItem))
	mux.Handle("POST /api/library/{id}/post-watch", reqCinemaAuth(s.handlePostWatchDecision))
	mux.Handle("POST /api/library/items/{id}/post-watch", reqCinemaAuth(s.handlePostWatchDecision))

	// Hidden non-library media & Human-readable Activity Log & NZB Blocklist
	mux.Handle("GET /api/hidden", reqCinemaAuth(s.handleListHiddenMedia))
	mux.Handle("POST /api/hidden", reqCinemaAuth(s.handleHideMedia))
	mux.Handle("DELETE /api/hidden/{mediaType}/{tmdbId}", reqCinemaAuth(s.handleUnhideMedia))
	mux.Handle("GET /api/activity-log", reqCinemaAuth(s.handleListActivityLog))
	mux.Handle("GET /api/nzb-blocklist", reqCinemaAuth(s.handleListNZBBlocklist))
	mux.Handle("DELETE /api/nzb-blocklist/{id}", reqAuth(s.handleDeleteNZBBlocklist))
	mux.Handle("GET /api/tv/{tmdbId}/monitor", reqCinemaAuth(s.handleGetTVMonitor))
	mux.Handle("PUT /api/tv/{tmdbId}/monitor", reqCinemaAuth(s.handlePutTVMonitor))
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

	// Household Viewer Profiles ("Who's Watching?") & Contextual "For You" Recommendations
	mux.Handle("GET /api/viewers", reqCinemaAuth(s.handleListHouseholdViewers))
	mux.Handle("POST /api/viewers", reqAdmin(s.handleCreateHouseholdViewer))
	mux.Handle("PUT /api/viewers/{id}", reqAdmin(s.handleUpdateHouseholdViewer))
	mux.Handle("DELETE /api/viewers/{id}", reqAdmin(s.handleDeleteHouseholdViewer))
	mux.Handle("POST /api/viewers/watch-event", reqCinemaAuth(s.handleRecordViewerWatchEvent))
	mux.Handle("GET /api/for-you", reqCinemaAuth(s.handleForYou))

	// Watchlist / My List (Smart Add-to-List + Auto-Download)
	mux.Handle("GET /api/watchlist", reqCinemaAuth(s.handleListWatchlist))
	mux.Handle("POST /api/watchlist", reqCinemaAuth(s.handleAddWatchlist))
	mux.Handle("POST /api/list/add", reqCinemaAuth(s.handleSmartAddToList))
	mux.Handle("GET /api/media/nzb-check", reqCinemaAuth(s.handleCheckNZBAvailability))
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

func isWatchCompleted(wp *WatchProgress, fallbackDur float64) bool {
	if wp == nil {
		return false
	}
	if wp.Completed {
		return true
	}
	dur := wp.DurationSec
	if dur <= 0 {
		dur = fallbackDur
	}
	return dur > 0 && (wp.PositionSec/dur) >= 0.92
}

func interleaveDiscoverLists(primary, secondary, fallback []DiscoverItem, limit int) []DiscoverItem {
	out := make([]DiscoverItem, 0, limit)
	seen := make(map[string]bool, limit*2)
	add := func(it DiscoverItem) bool {
		if len(out) >= limit {
			return false
		}
		if it.TMDBID <= 0 {
			return true
		}
		key := strings.ToLower(it.MediaType) + ":" + strconv.Itoa(it.TMDBID)
		if seen[key] {
			return true
		}
		seen[key] = true
		out = append(out, it)
		return len(out) < limit
	}

	maxLen := len(primary)
	if len(secondary) > maxLen {
		maxLen = len(secondary)
	}
	for i := 0; i < maxLen && len(out) < limit; i++ {
		if i < len(primary) && !add(primary[i]) {
			break
		}
		if i < len(secondary) && !add(secondary[i]) {
			break
		}
	}
	for _, it := range fallback {
		if !add(it) {
			break
		}
	}
	return out
}

func (s *Service) handleHomeOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wpMap := s.loadWatchProgressMap(r)
	allViewers, _ := s.store.ListHouseholdViewers(ctx)
	vsMap := s.buildViewerStatusMap(ctx)
	allMovies, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
	attachWatchProgressToItems(allMovies, wpMap)
	attachWatchProgressToItems(tvEps, wpMap)
	attachViewerStatusesToItems(allMovies, vsMap)
	attachViewerStatusesToItems(tvEps, vsMap)
	allShows := GroupTVShows(tvEps)
	attachWatchProgressToShows(allShows, wpMap)
	attachViewerStatusesToShows(allShows, allViewers, vsMap)

	recentMovies := allMovies
	if len(recentMovies) > 48 {
		recentMovies = recentMovies[:48]
	}
	recentTV := allShows
	if len(recentTV) > 48 {
		recentTV = recentTV[:48]
	}

	// Top Rated in Your Library + Popular Unwatched (grouped once per movie / once per TV show)
	ratedPool := make([]CinemaLibraryItem, 0, len(allMovies)+len(allShows))
	unwatchedPool := make([]CinemaLibraryItem, 0, len(allMovies)+len(allShows))

	for _, m := range allMovies {
		ratedPool = append(ratedPool, m)
		if !isWatchCompleted(m.WatchProgress, m.DurationSec) {
			unwatchedPool = append(unwatchedPool, m)
		}
	}

	for _, sh := range allShows {
		if len(sh.Seasons) == 0 || len(sh.Seasons[0].Episodes) == 0 {
			continue
		}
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
		if sh.LatestAdded.After(rep.AddedAt) {
			rep.AddedAt = sh.LatestAdded
		}
		ratedPool = append(ratedPool, rep)

		// Include the TV series once if at least one episode is unwatched / not completed (< 92%).
		var bestInProgress *CinemaLibraryItem
		var firstUnwatched *CinemaLibraryItem
		for sei := range sh.Seasons {
			for ei := range sh.Seasons[sei].Episodes {
				ep := sh.Seasons[sei].Episodes[ei]
				if isWatchCompleted(ep.WatchProgress, ep.DurationSec) {
					continue
				}
				if firstUnwatched == nil {
					epCopy := ep
					firstUnwatched = &epCopy
				}
				if ep.WatchProgress != nil && ep.WatchProgress.PositionSec >= 10 {
					if bestInProgress == nil || ep.WatchProgress.UpdatedAt.After(bestInProgress.WatchProgress.UpdatedAt) {
						epCopy := ep
						bestInProgress = &epCopy
					}
				}
			}
		}
		chosen := bestInProgress
		if chosen == nil {
			chosen = firstUnwatched
		}
		if chosen != nil {
			item := *chosen
			item.VoteAverage = sh.VoteAverage
			if sh.PosterURL != "" {
				item.PosterURL = sh.PosterURL
			}
			if sh.BackdropURL != "" {
				item.BackdropURL = sh.BackdropURL
			}
			if item.TrailerKey == "" {
				item.TrailerKey = sh.TrailerKey
			}
			if len(item.Genres) == 0 {
				item.Genres = sh.Genres
			}
			if item.Overview == "" {
				item.Overview = sh.Overview
			}
			if sh.LatestAdded.After(item.AddedAt) {
				item.AddedAt = sh.LatestAdded
			}
			unwatchedPool = append(unwatchedPool, item)
		}
	}

	sortByRatingAdded := func(items []CinemaLibraryItem) {
		sort.Slice(items, func(i, j int) bool {
			if items[i].VoteAverage != items[j].VoteAverage {
				return items[i].VoteAverage > items[j].VoteAverage
			}
			if !items[i].AddedAt.Equal(items[j].AddedAt) {
				return items[i].AddedAt.After(items[j].AddedAt)
			}
			return items[i].Title < items[j].Title
		})
	}

	sortByRatingAdded(ratedPool)
	topRated := ratedPool
	if len(topRated) > 24 {
		topRated = topRated[:24]
	}

	sortByRatingAdded(unwatchedPool)
	popularUnwatched := unwatchedPool
	if len(popularUnwatched) > 24 {
		popularUnwatched = popularUnwatched[:24]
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
	hiddenSet := s.loadHiddenSet(ctx)
	watchlist, _ := s.store.ListWatchlistItems(ctx, "all")
	watchlist = filterHiddenWatchlistItems(watchlist, hiddenSet)
	readyWatchlist := make([]WatchlistItem, 0)
	upcomingWatchlist := make([]WatchlistItem, 0)
	for _, wItem := range watchlist {
		if wItem.Status == "ready" {
			readyWatchlist = append(readyWatchlist, wItem)
		} else {
			upcomingWatchlist = append(upcomingWatchlist, wItem)
		}
	}

	// Curated Popular on Discover + Quick Picks directly from pre-warmed core.discover_cache
	// (ZERO live TMDB blocking calls on Home load!).
	popularDiscover := make([]DiscoverItem, 0)
	quickPicks := make([]DiscoverItem, 0)
	if s.catalog != nil && s.catalog.Configured(ctx) && s.discoverCache != nil {
		policy := s.ActiveNonLibraryPolicy(ctx)
		region := policy.PrimaryRegion
		if region == "" && s.resolver != nil {
			if reg := strings.ToUpper(strings.TrimSpace(s.resolver.Resolve(ctx).TMDBRegion)); reg != "" {
				region = reg
			}
		}
		if region == "" {
			region = "US"
		}
		var movieItems, tvItems, trendingItems []DiscoverItem
		if res, ok := s.discoverCache.DiscoverCachedOnly(ctx, DiscoverQuery{
			MediaType:     "movie",
			ReleaseFilter: "current",
			Region:        region,
			OrigLanguage:  policy.PrimaryLanguage,
			ProviderIDs:   policy.ProviderIDs,
			IncludeCinema: policy.IncludeCinema,
			MajorOnly:     true,
			FlowHash:      policy.PolicyHash,
			Page:          1,
		}); ok && res != nil {
			movieItems = res.Items
		} else if res, ok := s.discoverCache.DiscoverCachedOnly(ctx, DiscoverQuery{
			MediaType:     "movie",
			ReleaseFilter: "current",
			Region:        region,
			Page:          1,
		}); ok && res != nil {
			movieItems = res.Items
		}
		if res, ok := s.discoverCache.DiscoverCachedOnly(ctx, DiscoverQuery{
			MediaType:     "tv",
			ReleaseFilter: "current",
			Region:        region,
			OrigLanguage:  policy.PrimaryLanguage,
			ProviderIDs:   policy.ProviderIDs,
			MajorOnly:     true,
			FlowHash:      policy.PolicyHash,
			Page:          1,
		}); ok && res != nil {
			tvItems = res.Items
		} else if res, ok := s.discoverCache.DiscoverCachedOnly(ctx, DiscoverQuery{
			MediaType:     "tv",
			ReleaseFilter: "current",
			Region:        region,
			Page:          1,
		}); ok && res != nil {
			tvItems = res.Items
		}
		if res, ok := s.discoverCache.DiscoverCachedOnly(ctx, DiscoverQuery{
			Section:      "trending",
			Region:       region,
			OrigLanguage: policy.PrimaryLanguage,
			MajorOnly:    true,
			FlowHash:     policy.PolicyHash,
			Page:         1,
		}); ok && res != nil {
			trendingItems = res.Items
		} else if res, ok := s.discoverCache.DiscoverCachedOnly(ctx, DiscoverQuery{
			Section: "trending",
			Region:  region,
			Page:    1,
		}); ok && res != nil {
			trendingItems = res.Items
		}

		popularDiscover = interleaveDiscoverLists(movieItems, tvItems, trendingItems, 48)
		s.enrichDiscoverItems(ctx, popularDiscover)
		unownedPopular := make([]DiscoverItem, 0, 24)
		for _, it := range popularDiscover {
			if it.LocalStatus == LocalStatusInLibrary {
				continue
			}
			if it.TMDBID > 0 && hiddenSet[hiddenMediaKey(it.MediaType, it.TMDBID)] {
				continue
			}
			if policy.Enabled && policy.FeedDiscover {
				if ok, _ := policy.MatchesItem(it, false); !ok {
					continue
				}
			}
			unownedPopular = append(unownedPopular, it)
			if len(unownedPopular) >= 24 {
				break
			}
		}
		popularDiscover = unownedPopular

		if len(trendingItems) > 0 {
			quickCandidates := make([]DiscoverItem, len(trendingItems))
			copy(quickCandidates, trendingItems)
			s.enrichDiscoverItems(ctx, quickCandidates)
			for _, it := range quickCandidates {
				if it.LocalStatus == LocalStatusInLibrary {
					continue
				}
				if it.TMDBID > 0 && hiddenSet[hiddenMediaKey(it.MediaType, it.TMDBID)] {
					continue
				}
				if policy.Enabled && policy.FeedDiscover {
					if ok, _ := policy.MatchesItem(it, false); !ok {
						continue
					}
				}
				quickPicks = append(quickPicks, it)
				if len(quickPicks) >= 10 {
					break
				}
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
			if badges, ok := vsMap[li.ID]; ok {
				li.ViewerStatuses = badges
			}
			continueWatching = append(continueWatching, ContinueWatchingItem{
				Item:        *li,
				Progress:    wp,
				ProgressPct: pct,
			})
		}
	}

	externalCW, _ := s.store.ListExternalWatchProgress(ctx, userIDFromReq(r), 16)

	writeJSON(w, http.StatusOK, HomeOverview{
		ContinueWatching:         continueWatching,
		ExternalContinueWatching: externalCW,
		PopularUnwatched:         popularUnwatched,
		PopularDiscover:   popularDiscover,
		RecentMovies:      recentMovies,
		RecentTV:          recentTV,
		TopRated:          topRated,
		GenreRows:         genreRows,
		MoviesTotal:       len(allMovies),
		ShowsTotal:        len(allShows),
		Activities:        activities,
		WatchlistReady:    readyWatchlist,
		WatchlistUpcoming: upcomingWatchlist,
		QuickPicks:        quickPicks,
	})
}

func (s *Service) handleMediaTrailer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mediaType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("media_type")))
	if mediaType != "tv" {
		mediaType = "movie"
	}
	tmdbID, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("tmdb_id")))
	if err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "valid tmdb_id required")
		return
	}

	// Enforce parental trailer gating ONLY when a restricted viewer_id is explicitly active
	viewerID := strings.TrimSpace(r.URL.Query().Get("viewer_id"))
	if viewerID != "" {
		if viewer, verr := s.store.GetHouseholdViewer(ctx, viewerID); verr == nil && ViewerHasParentalRestrictions(viewer) {
			cert := ""
			var genres []string
			if s.discoverCache != nil {
				if det, derr := s.discoverCache.Details(ctx, mediaType, tmdbID); derr == nil && det != nil {
					cert = det.Certification
					for _, g := range det.Genres {
						if g.Name != "" {
							genres = append(genres, g.Name)
						}
					}
				}
			}
			if cert == "" && len(genres) == 0 {
				if allItems, lerr := s.store.ListLibraryItems(ctx, mediaType, "", 2000); lerr == nil {
					for _, it := range allItems {
						if it.TMDBID == tmdbID {
							cert = it.Certification
							genres = it.Genres
							break
						}
					}
				}
			}
			if allowed, reason := CheckParentalPolicy(viewer, mediaType, cert, genres, true); !allowed {
				w.Header().Set("Cache-Control", "no-store")
				writeJSON(w, http.StatusOK, map[string]any{
					"media_type":          mediaType,
					"tmdb_id":             tmdbID,
					"trailer_key":         "",
					"embed_url":           "",
					"blocked_by_parental": true,
					"parental_reason":     reason,
				})
				return
			}
		}
	}

	w.Header().Set("Cache-Control", "private, max-age=300")
	if s.discoverCache != nil {
		info, err := s.discoverCache.Trailer(ctx, mediaType, tmdbID)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		if info != nil && len(info.WatchProviders) > 0 {
			cp := *info
			wps := make([]WatchProviderBadge, len(info.WatchProviders))
			copy(wps, info.WatchProviders)
			for i := range wps {
				if wps[i].AndroidTVPackage == "" {
					wps[i].AndroidTVPackage = StreamingProviderAndroidPackage(wps[i].ID, wps[i].Name)
				}
			}
			cp.WatchProviders = wps
			writeJSON(w, http.StatusOK, &cp)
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
	allViewers, _ := s.store.ListHouseholdViewers(ctx)
	vsMap := s.buildViewerStatusMap(ctx)
	allMovies, allTVEps, _ := s.loadCachedLibrarySnapshot(ctx)
	attachWatchProgressToItems(allMovies, wpMap)
	attachWatchProgressToItems(allTVEps, wpMap)
	attachViewerStatusesToItems(allMovies, vsMap)
	attachViewerStatusesToItems(allTVEps, vsMap)
	allShows := GroupTVShows(allTVEps)
	attachWatchProgressToShows(allShows, wpMap)
	attachViewerStatusesToShows(allShows, allViewers, vsMap)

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

	hiddenSet := s.loadHiddenSet(ctx)
	discoverOther := make([]DiscoverItem, 0, len(credits.Items))
	for _, item := range credits.Items {
		if item.MediaType == "movie" && ownedMovieTMDB[item.TMDBID] {
			continue
		}
		if item.MediaType == "tv" && ownedTVTMDB[item.TMDBID] {
			continue
		}
		if item.TMDBID > 0 && hiddenSet[hiddenMediaKey(item.MediaType, item.TMDBID)] {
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

func surfaceFromReq(r *http.Request, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return NormalizeUISurface(s)
	}
	if s := strings.TrimSpace(r.URL.Query().Get("surface")); s != "" {
		return NormalizeUISurface(s)
	}
	if strings.HasPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ") {
		return "tv"
	}
	return "web"
}

func defaultSurfaceUIPrefs(uid, surf string) *UserUIPrefs {
	cols := 6
	promptViewer := false
	if surf == "mobile" {
		cols = 3
	} else if surf == "tv" {
		promptViewer = true
	}
	return &UserUIPrefs{
		UserID:             uid,
		Surface:            surf,
		AutoplayTrailers:   true,
		TrailerDelaySec:    5,
		GridColumns:        cols,
		ThemeID:            "midnight",
		PromptViewerOnPlay: promptViewer,
	}
}

func (s *Service) handleGetUIPrefs(w http.ResponseWriter, r *http.Request) {
	uid := userIDFromReq(r)
	surf := surfaceFromReq(r, "")
	prefs, err := s.store.GetUserSurfaceUIPrefs(r.Context(), uid, surf)
	if err != nil || prefs == nil {
		prefs = defaultSurfaceUIPrefs(uid, surf)
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (s *Service) handlePutUIPrefs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Surface            string `json:"surface"`
		AutoplayTrailers   *bool  `json:"autoplay_trailers"`
		TrailerDelaySec    *int   `json:"trailer_delay_sec"`
		GridColumns        *int   `json:"grid_columns"`
		ThemeID            string `json:"theme_id"`
		PromptViewerOnPlay *bool  `json:"prompt_viewer_on_play"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid UI prefs payload")
		return
	}
	uid := userIDFromReq(r)
	surf := surfaceFromReq(r, in.Surface)
	cur, err := s.store.GetUserSurfaceUIPrefs(r.Context(), uid, surf)
	if err != nil || cur == nil {
		cur = defaultSurfaceUIPrefs(uid, surf)
	}
	cur.Surface = surf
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
		minCols := 4
		maxCols := 8
		if surf == "mobile" {
			minCols = 2
			maxCols = 6
		}
		if c < minCols {
			c = minCols
		}
		if c > maxCols {
			c = maxCols
		}
		cur.GridColumns = c
	}
	if t := strings.TrimSpace(in.ThemeID); t != "" && len(t) <= 40 {
		cur.ThemeID = t
	}
	if in.PromptViewerOnPlay != nil {
		cur.PromptViewerOnPlay = *in.PromptViewerOnPlay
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
	allViewers, _ := s.store.ListHouseholdViewers(r.Context())
	vsMap := s.buildViewerStatusMap(r.Context())
	attachWatchProgressToItems(movies, wpMap)
	attachWatchProgressToItems(eps, wpMap)
	attachViewerStatusesToItems(movies, vsMap)
	attachViewerStatusesToItems(eps, vsMap)
	shows := GroupTVShows(eps)
	attachWatchProgressToShows(shows, wpMap)
	attachViewerStatusesToShows(shows, allViewers, vsMap)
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
	vsMap := s.buildViewerStatusMap(r.Context())
	attachWatchProgressToItems(movies, wpMap)
	attachViewerStatusesToItems(movies, vsMap)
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
	allViewers, _ := s.store.ListHouseholdViewers(r.Context())
	vsMap := s.buildViewerStatusMap(r.Context())
	attachWatchProgressToItems(eps, wpMap)
	attachViewerStatusesToItems(eps, vsMap)
	shows := GroupTVShows(eps)
	attachWatchProgressToShows(shows, wpMap)
	attachViewerStatusesToShows(shows, allViewers, vsMap)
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

func (s *Service) handleDeleteLibraryItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, id)
	if err != nil || item == nil {
		writeJSONError(w, http.StatusNotFound, "library item not found")
		return
	}

	// Safely remove the underlying file only if strictly inside configured MediaRoot
	fileDeleted := s.safeDeleteMediaFile(ctx, item.FilePath)

	if err := s.store.DeleteLibraryItem(ctx, id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateLibraryCache()
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "library.updated", Data: map[string]any{"deleted_id": id}})
	}
	dispTitle := formatLibraryItemDisplayTitle(item)
	reason := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("reason")))
	if reason == "watched" {
		s.logActivityFromReq(r, ActivityDeleteWatched, item.MediaType, dispTitle, item.TMDBID, fmt.Sprintf("Deleted %s after watching", dispTitle), map[string]any{"library_item_id": id, "file_deleted": fileDeleted})
	} else {
		s.logActivityFromReq(r, ActivityUnmonitorDelete, item.MediaType, dispTitle, item.TMDBID, fmt.Sprintf("Deleted %s from library", dispTitle), map[string]any{"library_item_id": id, "file_deleted": fileDeleted})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"id":           id,
		"file_deleted": fileDeleted,
	})
}

func (s *Service) handleListWatchlist(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	items, err := s.store.ListWatchlistItems(r.Context(), status)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if r.URL.Query().Get("include_hidden") != "1" {
		items = filterHiddenWatchlistItems(items, s.loadHiddenSet(r.Context()))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type nzbCheckCacheEntry struct {
	hasNZB    bool
	count     int
	expiresAt time.Time
}

func (s *Service) checkNZBAvailability(ctx context.Context, mediaType string, tmdbID int, title string, year int) (bool, int) {
	return s.checkNZBAvailabilityWithEpisode(ctx, mediaType, tmdbID, title, year, 0, 0)
}

func (s *Service) checkNZBAvailabilityWithEpisode(ctx context.Context, mediaType string, tmdbID int, title string, year, season, episode int) (bool, int) {
	if s.newznab == nil || len(s.newznab.ResolveIndexers(ctx)) == 0 {
		return false, 0
	}
	mt := "movie"
	if strings.EqualFold(mediaType, "tv") {
		mt = "tv"
	}
	cacheKey := mt + ":" + strconv.Itoa(tmdbID) + ":" + strconv.Itoa(season) + ":" + strconv.Itoa(episode)
	now := time.Now()
	s.nzbCheckMu.RLock()
	if ent, ok := s.nzbCheckCache[cacheKey]; ok && now.Before(ent.expiresAt) {
		s.nzbCheckMu.RUnlock()
		return ent.hasNZB, ent.count
	}
	s.nzbCheckMu.RUnlock()

	searchCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	prof, _ := s.store.GetDefaultQualityProfile(searchCtx)
	bl, _ := s.store.ListReleaseBlocklist(searchCtx, 500)
	rels, err := s.newznab.SearchInteractive(searchCtx, InteractiveSearchParams{
		Query:     strings.TrimSpace(title),
		Year:      year,
		MediaType: mt,
		TMDBID:    tmdbID,
		Season:    season,
		Episode:   episode,
	}, prof, bl, nil)

	count := 0
	if err == nil {
		for _, r := range rels {
			if !r.Rejected && !r.IsBlocklisted {
				count++
			}
		}
	}
	hasNZB := count > 0

	s.nzbCheckMu.Lock()
	if s.nzbCheckCache == nil {
		s.nzbCheckCache = make(map[string]nzbCheckCacheEntry)
	}
	s.nzbCheckCache[cacheKey] = nzbCheckCacheEntry{
		hasNZB:    hasNZB,
		count:     count,
		expiresAt: now.Add(5 * time.Minute),
	}
	s.nzbCheckMu.Unlock()
	return hasNZB, count
}

func (s *Service) handleCheckNZBAvailability(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mt := strings.ToLower(strings.TrimSpace(q.Get("media_type")))
	if mt != "tv" {
		mt = "movie"
	}
	tmdbID, _ := strconv.Atoi(strings.TrimSpace(q.Get("tmdb_id")))
	year, _ := strconv.Atoi(strings.TrimSpace(q.Get("year")))
	season, _ := strconv.Atoi(strings.TrimSpace(q.Get("season")))
	episode, _ := strconv.Atoi(strings.TrimSpace(q.Get("episode")))
	title := strings.TrimSpace(q.Get("title"))
	if tmdbID <= 0 && title == "" {
		writeJSONError(w, http.StatusBadRequest, "tmdb_id or title required")
		return
	}
	hasNZB, count := s.checkNZBAvailabilityWithEpisode(r.Context(), mt, tmdbID, title, year, season, episode)
	writeJSON(w, http.StatusOK, map[string]any{
		"has_nzb":   hasNZB,
		"nzb_count": count,
	})
}

func (s *Service) handleSmartAddToList(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TMDBID           int    `json:"tmdb_id"`
		MediaType        string `json:"media_type"`
		Title            string `json:"title"`
		Year             int    `json:"year"`
		ReleaseDate      string `json:"release_date"`
		PosterURL        string `json:"poster_url"`
		BackdropURL      string `json:"backdrop_url"`
		OnInstalledApp   bool   `json:"on_installed_app"`
		InstalledAppName string `json:"installed_app_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid list payload")
		return
	}
	if in.TMDBID <= 0 || (in.MediaType != "movie" && in.MediaType != "tv") {
		writeJSONError(w, http.StatusBadRequest, "tmdb_id and media_type (movie|tv) required")
		return
	}

	ctx := r.Context()
	uid := userIDFromReq(r)

	// Check NZB availability for smart routing (fast cached lookup)
	hasNZB, nzbCount := s.checkNZBAvailability(ctx, in.MediaType, in.TMDBID, in.Title, in.Year)

	wl := WatchlistItem{
		UserID:       uid,
		TMDBID:       in.TMDBID,
		MediaType:    in.MediaType,
		Title:        in.Title,
		Year:         in.Year,
		ReleaseDate:  in.ReleaseDate,
		PosterURL:    in.PosterURL,
		BackdropURL:  in.BackdropURL,
		Status:       "watching",
		AutoDownload: !in.OnInstalledApp,
	}
	if in.OnInstalledApp && in.InstalledAppName != "" {
		wl.LastNote = "Available on " + in.InstalledAppName
	}

	var (
		downloaded bool
		activity   *DownloadActivity
		message    string
	)

	if !in.OnInstalledApp && hasNZB {
		// Not on any installed app AND NZB is available -> start downloading automatically!
		act, dlErr := s.pipeline.StartDownload(ctx, RequestTitleInput{
			TMDBID:    in.TMDBID,
			MediaType: in.MediaType,
			Title:     in.Title,
			Year:      in.Year,
			PosterURL: in.PosterURL,
			SearchNow: true,
		}, uid)
		if dlErr == nil && act != nil {
			downloaded = true
			activity = act
			wl.Status = "downloading"
			wl.LastNote = "Auto-download started from List"
			message = "Added to List — NZB found, downloading now!"
		} else {
			message = "Added to List — will auto-download when ready."
		}
	} else if in.OnInstalledApp {
		if hasNZB {
			if in.InstalledAppName != "" {
				message = "Added to List (on " + in.InstalledAppName + "). Download is also available if you want a local copy."
			} else {
				message = "Added to List. Download is also available if you want a local copy."
			}
		} else if in.InstalledAppName != "" {
			message = "Added " + in.Title + " to your List (available on " + in.InstalledAppName + ")."
		} else {
			message = "Added " + in.Title + " to your List."
		}
	} else {
		message = "Added " + in.Title + " to your List — will download automatically when an NZB is available."
	}

	if err := s.store.UpsertWatchlistItem(ctx, &wl); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.logActivityFromReq(r, ActivityWatchlistAdd, wl.MediaType, wl.Title, wl.TMDBID, fmt.Sprintf("Added %s to Watchlist", wl.Title), map[string]any{"auto_download": wl.AutoDownload, "downloaded": downloaded})
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"item":                 wl,
		"in_list":              true,
		"downloaded":           downloaded,
		"activity":             activity,
		"has_nzb":              hasNZB,
		"nzb_count":            nzbCount,
		"show_download_button": in.OnInstalledApp && hasNZB,
		"message":              message,
	})
}

func (s *Service) handleAddWatchlist(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		WatchlistItem
		AutoDownloadPtr *bool `json:"auto_download"`
	}
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid watchlist payload")
		return
	}
	in := raw.WatchlistItem
	if in.TMDBID <= 0 || (in.MediaType != "movie" && in.MediaType != "tv") {
		writeJSONError(w, http.StatusBadRequest, "tmdb_id and media_type (movie|tv) required")
		return
	}
	in.UserID = userIDFromReq(r)
	if in.Status == "" {
		in.Status = "watching"
	}
	if raw.AutoDownloadPtr != nil {
		in.AutoDownload = *raw.AutoDownloadPtr
	} else {
		in.AutoDownload = true
	}
	if err := s.store.UpsertWatchlistItem(r.Context(), &in); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	wlSummary := fmt.Sprintf("Saved %s to Watchlist", in.Title)
	if in.AutoDownload {
		wlSummary = fmt.Sprintf("Added %s to Watchlist & Monitor", in.Title)
	}
	s.logActivityFromReq(r, ActivityWatchlistAdd, in.MediaType, in.Title, in.TMDBID, wlSummary, map[string]any{"auto_download": in.AutoDownload})
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": in})
}

func (s *Service) handleDeleteWatchlist(w http.ResponseWriter, r *http.Request) {
	delID := strings.TrimSpace(r.PathValue("id"))
	var removedTitle, removedMT string
	var removedTMDB int
	if wlItems, err := s.store.ListWatchlistItems(r.Context(), "all"); err == nil {
		for _, wl := range wlItems {
			if wl.ID == delID {
				removedTitle = wl.Title
				removedMT = wl.MediaType
				removedTMDB = wl.TMDBID
				break
			}
		}
	}
	if err := s.store.DeleteWatchlistItem(r.Context(), delID); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if removedTitle != "" {
		s.logActivityFromReq(r, ActivityWatchlistRemove, removedMT, removedTitle, removedTMDB, fmt.Sprintf("Removed %s from Watchlist", removedTitle), nil)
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
