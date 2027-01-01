package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	discoverFreshTTL = 4 * time.Hour
	discoverStaleTTL = 24 * time.Hour
	genresFreshTTL   = 12 * time.Hour
	genresStaleTTL   = 48 * time.Hour
	detailsFreshTTL  = 4 * time.Hour
	detailsStaleTTL  = 24 * time.Hour
	trailerFreshTTL  = 30 * 24 * time.Hour
	trailerStaleTTL  = 60 * 24 * time.Hour
)

// crossRefSnapshot is an immutable in-memory index used by Discover so enrichment
// resolves 100% natively from local PostgreSQL state (<1ms, zero external HTTP calls).
type crossRefSnapshot struct {
	libByTMDB      map[string]string // "movie:123" -> library_item_id
	libByTitleYear map[string]string // normalized title|year -> library_item_id
	watchlistKeys  map[string]bool   // "movie:123" -> true
	activeDLKeys   map[string]string // "movie:123" -> detail
	reqMap         map[string]MediaRequest
	updatedAt      time.Time
}

// LibraryCrossRefIndex maintains a background-refreshed in-memory cross-reference snapshot
// backed 100% natively by core.library_items, core.usenet_jobs, core.download_activities, and core.watchlist_items.
type LibraryCrossRefIndex struct {
	store  Store
	logger *slog.Logger

	mu      sync.RWMutex
	snap    *crossRefSnapshot
	localMu sync.Mutex
}

// NewLibraryCrossRefIndex constructs an empty in-memory native cross-reference index.
func NewLibraryCrossRefIndex(store Store, logger *slog.Logger) *LibraryCrossRefIndex {
	if logger == nil {
		logger = slog.Default()
	}
	return &LibraryCrossRefIndex{
		store:  store,
		logger: logger,
		snap: &crossRefSnapshot{
			libByTMDB:      make(map[string]string),
			libByTitleYear: make(map[string]string),
			watchlistKeys:  make(map[string]bool),
			activeDLKeys:   make(map[string]string),
			reqMap:         make(map[string]MediaRequest),
		},
	}
}

// Start launches periodic 2-minute background refresh of the native local DB snapshot.
func (idx *LibraryCrossRefIndex) Start(ctx context.Context) {
	go func() {
		idx.RefreshLocal(ctx)

		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				idx.RefreshLocal(ctx)
			}
		}
	}()
}

// InvalidateLocal immediately refreshes the fast DB-backed index in the background.
func (idx *LibraryCrossRefIndex) InvalidateLocal() {
	go idx.RefreshLocal(context.Background())
}

// RefreshLocal rebuilds the native index (library_items, usenet_jobs, download_activities, watchlist, requests) in milliseconds.
func (idx *LibraryCrossRefIndex) RefreshLocal(ctx context.Context) {
	idx.localMu.Lock()
	defer idx.localMu.Unlock()

	items, _ := idx.store.ListLibraryItems(ctx, "all", "", 20000)
	wl, _ := idx.store.ListWatchlistItems(ctx, "all")
	acts, _ := idx.store.ListDownloadActivities(ctx, 100)
	usenetJobs, _ := idx.store.ListUsenetJobs(ctx, 100)
	reqs, _ := idx.store.ListRequests(ctx, 200)

	libByTMDB := make(map[string]string, len(items))
	libByTY := make(map[string]string, len(items))
	for _, li := range items {
		if li.TMDBID > 0 {
			libByTMDB[li.MediaType+":"+strconv.Itoa(li.TMDBID)] = li.ID
		}
		if li.Title != "" {
			libByTY[normalizeTitleYearKey(li.MediaType, li.Title, li.Year)] = li.ID
			libByTY[normalizeTitleYearKey(li.MediaType, li.Title, 0)] = li.ID
		}
	}
	wlKeys := make(map[string]bool, len(wl))
	for _, w := range wl {
		wlKeys[w.MediaType+":"+strconv.Itoa(w.TMDBID)] = true
	}
	activeDL := make(map[string]string)
	for _, j := range usenetJobs {
		if j.TMDBID > 0 && j.Status != "completed" && j.Status != "failed" && j.Status != "cancelled" {
			activeDL[j.MediaType+":"+strconv.Itoa(j.TMDBID)] = "Native Usenet: " + j.Status
		}
	}
	for _, a := range acts {
		if a.TMDBID > 0 && a.Stage != "ready" && a.Stage != "failed" && a.Stage != "cancelled" {
			activeDL[a.MediaType+":"+strconv.Itoa(a.TMDBID)] = "Pipeline: " + a.Stage
		}
	}
	reqMap := make(map[string]MediaRequest, len(reqs))
	for _, r := range reqs {
		reqMap[r.MediaType+":"+strconv.Itoa(r.TMDBID)] = r
	}

	idx.mu.Lock()
	next := &crossRefSnapshot{
		libByTMDB:      libByTMDB,
		libByTitleYear: libByTY,
		watchlistKeys:  wlKeys,
		activeDLKeys:   activeDL,
		reqMap:         reqMap,
		updatedAt:      time.Now().UTC(),
	}
	idx.snap = next
	idx.mu.Unlock()
}

func normalizeTitleYearKey(mediaType, title string, year int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return fmt.Sprintf("%s|%s|%d", strings.ToLower(strings.TrimSpace(mediaType)), b.String(), year)
}

func (idx *LibraryCrossRefIndex) snapshot() *crossRefSnapshot {
	idx.mu.RLock()
	s := idx.snap
	idx.mu.RUnlock()
	return s
}

// EnrichItems annotates DiscoverItems strictly from the in-memory snapshot (<1ms, zero HTTP calls).
func (idx *LibraryCrossRefIndex) EnrichItems(items []DiscoverItem) {
	if len(items) == 0 {
		return
	}
	s := idx.snapshot()
	for i := range items {
		st, detail, _ := s.resolve(items[i].MediaType, items[i].TMDBID, items[i].Title, items[i].Year)
		items[i].LocalStatus = st
		items[i].LocalDetail = detail
	}
}

// EnrichDetails annotates a TitleDetails struct strictly from the in-memory snapshot.
func (idx *LibraryCrossRefIndex) EnrichDetails(d *TitleDetails) {
	if d == nil {
		return
	}
	s := idx.snapshot()
	st, detail, libID := s.resolve(d.MediaType, d.TMDBID, d.Title, d.Year)
	d.LocalStatus = st
	d.LocalDetail = detail
	if libID != "" {
		d.LibraryItemID = libID
	}
	d.InWatchlist = s.watchlistKeys[d.MediaType+":"+strconv.Itoa(d.TMDBID)]
}

func (s *crossRefSnapshot) resolve(mediaType string, tmdbID int, title string, year int) (status, detail, libItemID string) {
	key := mediaType + ":" + strconv.Itoa(tmdbID)

	// 1. Local indexed Cinema library (instant)
	if tmdbID > 0 {
		if id, ok := s.libByTMDB[key]; ok {
			return LocalStatusInLibrary, "Ready in local Cinema library", id
		}
	}
	if title != "" {
		if id, ok := s.libByTitleYear[normalizeTitleYearKey(mediaType, title, year)]; ok {
			return LocalStatusInLibrary, "Ready in local Cinema library", id
		}
	}

	// 2. Active Native Usenet / download pipeline
	if detail, ok := s.activeDLKeys[key]; ok {
		return LocalStatusDownloading, detail, ""
	}

	// 3. Auto-download watchlist
	if s.watchlistKeys[key] {
		return LocalStatusMonitored, "On Auto-Download Watchlist", ""
	}

	// 4. Local MediaRequest record fallback
	if r, ok := s.reqMap[key]; ok {
		switch r.Status {
		case "available", "ready":
			return LocalStatusInLibrary, "Available in local library", ""
		case "downloading", "searching", "unpacking", "transcoding", "moving":
			return LocalStatusDownloading, "Downloading via Native Usenet", ""
		}
	}

	return LocalStatusNotInLibrary, "", ""
}

// DiscoverCacheManager provides 2-tier (in-memory + PostgreSQL core.discover_cache)
// stale-while-revalidate caching and personalized library-category background pre-warming.
type DiscoverCacheManager struct {
	store    Store
	catalog  CatalogProvider
	resolver *SettingsResolver
	logger   *slog.Logger

	mu         sync.RWMutex
	mem        map[string]DiscoverCacheEntry
	refreshing map[string]bool

	prewarmMu sync.Mutex
	prewarming bool
}

// NewDiscoverCacheManager constructs the persistent + in-memory Discover SWR cache manager.
func NewDiscoverCacheManager(store Store, catalog CatalogProvider, resolver *SettingsResolver, logger *slog.Logger) *DiscoverCacheManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &DiscoverCacheManager{
		store:      store,
		catalog:    catalog,
		resolver:   resolver,
		logger:     logger,
		mem:        make(map[string]DiscoverCacheEntry),
		refreshing: make(map[string]bool),
	}
}

func makeCacheKey(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(h[:16])
}

func (cm *DiscoverCacheManager) getEntry(ctx context.Context, key string) (*DiscoverCacheEntry, bool) {
	cm.mu.RLock()
	if ent, ok := cm.mem[key]; ok {
		cm.mu.RUnlock()
		return &ent, true
	}
	cm.mu.RUnlock()

	if cm.store != nil {
		if ent, err := cm.store.GetDiscoverCache(ctx, key); err == nil && ent != nil {
			cm.mu.Lock()
			cm.mem[key] = *ent
			cm.mu.Unlock()
			return ent, true
		}
	}
	return nil, false
}

func (cm *DiscoverCacheManager) putEntry(ctx context.Context, key, kind string, payload []byte, freshTTL, staleTTL time.Duration) {
	now := time.Now().UTC()
	ent := DiscoverCacheEntry{
		CacheKey:    key,
		Kind:        kind,
		PayloadJSON: append([]byte(nil), payload...),
		FetchedAt:   now,
		ExpiresAt:   now.Add(freshTTL),
		StaleUntil:  now.Add(staleTTL),
	}
	cm.mu.Lock()
	cm.mem[key] = ent
	cm.mu.Unlock()

	if cm.store != nil {
		_ = cm.store.UpsertDiscoverCache(ctx, &ent)
	}
}

func (cm *DiscoverCacheManager) getOrFetchSWR(
	ctx context.Context,
	key, kind string,
	freshTTL, staleTTL time.Duration,
	fetchFn func(context.Context) ([]byte, error),
) ([]byte, error) {
	now := time.Now().UTC()
	if ent, ok := cm.getEntry(ctx, key); ok {
		if now.Before(ent.ExpiresAt) {
			return ent.PayloadJSON, nil
		}
		if now.Before(ent.StaleUntil) {
			// Serve stale immediately (<5ms) and refresh asynchronously in background
			cm.triggerAsyncRefresh(key, kind, freshTTL, staleTTL, fetchFn)
			return ent.PayloadJSON, nil
		}
	}

	raw, err := fetchFn(ctx)
	if err != nil {
		return nil, err
	}
	cm.putEntry(ctx, key, kind, raw, freshTTL, staleTTL)
	return raw, nil
}

func (cm *DiscoverCacheManager) triggerAsyncRefresh(
	key, kind string,
	freshTTL, staleTTL time.Duration,
	fetchFn func(context.Context) ([]byte, error),
) {
	cm.mu.Lock()
	if cm.refreshing[key] {
		cm.mu.Unlock()
		return
	}
	cm.refreshing[key] = true
	cm.mu.Unlock()

	go func() {
		defer func() {
			cm.mu.Lock()
			delete(cm.refreshing, key)
			cm.mu.Unlock()
		}()
		rCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if raw, err := fetchFn(rCtx); err == nil && len(raw) > 0 {
			cm.putEntry(rCtx, key, kind, raw, freshTTL, staleTTL)
		}
	}()
}

func (cm *DiscoverCacheManager) discoverCacheKey(ctx context.Context, req DiscoverQuery) (string, string, int) {
	region := strings.ToUpper(strings.TrimSpace(req.Region))
	if region == "" && cm.resolver != nil {
		region = strings.ToUpper(strings.TrimSpace(cm.resolver.Resolve(ctx).TMDBRegion))
	}
	if region == "" {
		region = "US"
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	pids := make([]string, 0, len(req.ProviderIDs))
	for _, id := range req.ProviderIDs {
		pids = append(pids, strconv.Itoa(id))
	}
	key := makeCacheKey(
		"discover_v3",
		strings.ToLower(strings.TrimSpace(req.Section)),
		strings.ToLower(strings.TrimSpace(req.MediaType)),
		strings.ToLower(strings.TrimSpace(req.ReleaseFilter)),
		strconv.Itoa(req.ProviderID),
		strings.Join(pids, ","),
		strconv.FormatBool(req.IncludeCinema),
		strconv.Itoa(req.GenreID),
		region,
		strings.ToLower(strings.TrimSpace(req.OrigLanguage)),
		strings.ToUpper(strings.TrimSpace(req.OriginCountry)),
		strconv.FormatBool(req.MajorOnly),
		req.FlowHash,
		strconv.Itoa(page),
		strings.ToLower(strings.TrimSpace(req.Query)),
	)
	return key, region, page
}

// DiscoverCachedOnly returns an instant cached DiscoverResult from memory or core.discover_cache
// without EVER blocking on a live TMDB HTTP request. On cache miss or stale hit, it triggers a
// non-blocking background refresh so subsequent loads are warm.
func (cm *DiscoverCacheManager) DiscoverCachedOnly(ctx context.Context, req DiscoverQuery) (*DiscoverResult, bool) {
	if cm == nil || cm.catalog == nil || !cm.catalog.Configured(ctx) {
		return nil, false
	}
	key, region, page := cm.discoverCacheKey(ctx, req)
	reqCopy := req
	reqCopy.Region = region
	reqCopy.Page = page

	freshTTL := discoverFreshTTL
	staleTTL := discoverStaleTTL
	if strings.TrimSpace(req.Query) != "" {
		freshTTL = 30 * time.Minute
		staleTTL = 4 * time.Hour
	}

	fetchFn := func(fCtx context.Context) ([]byte, error) {
		res, err := cm.catalog.Discover(fCtx, reqCopy)
		if err != nil {
			return nil, err
		}
		return json.Marshal(res)
	}

	now := time.Now().UTC()
	if ent, ok := cm.getEntry(ctx, key); ok {
		var out DiscoverResult
		if err := json.Unmarshal(ent.PayloadJSON, &out); err == nil {
			if now.After(ent.ExpiresAt) {
				cm.triggerAsyncRefresh(key, "discover", freshTTL, staleTTL, fetchFn)
			}
			return &out, true
		}
	}

	cm.triggerAsyncRefresh(key, "discover", freshTTL, staleTTL, fetchFn)
	return nil, false
}

// Discover returns a cached (4h fresh / 24h SWR) DiscoverResult.
func (cm *DiscoverCacheManager) Discover(ctx context.Context, req DiscoverQuery) (*DiscoverResult, error) {
	if !cm.catalog.Configured(ctx) {
		return cm.catalog.Discover(ctx, req)
	}
	key, _, _ := cm.discoverCacheKey(ctx, req)

	freshTTL := discoverFreshTTL
	staleTTL := discoverStaleTTL
	if strings.TrimSpace(req.Query) != "" {
		// Free-text searches cached 30m fresh / 4h stale
		freshTTL = 30 * time.Minute
		staleTTL = 4 * time.Hour
	}

	raw, err := cm.getOrFetchSWR(ctx, key, "discover", freshTTL, staleTTL, func(fCtx context.Context) ([]byte, error) {
		res, err := cm.catalog.Discover(fCtx, req)
		if err != nil {
			return nil, err
		}
		return json.Marshal(res)
	})
	if err != nil {
		return nil, err
	}
	var out DiscoverResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Details returns cached (4h fresh / 24h SWR) TitleDetails including YouTube trailer metadata.
func (cm *DiscoverCacheManager) Details(ctx context.Context, mediaType string, tmdbID int) (*TitleDetails, error) {
	if !cm.catalog.Configured(ctx) {
		return cm.catalog.Details(ctx, mediaType, tmdbID)
	}
	key := makeCacheKey("details", mediaType, strconv.Itoa(tmdbID))
	raw, err := cm.getOrFetchSWR(ctx, key, "details", detailsFreshTTL, detailsStaleTTL, func(fCtx context.Context) ([]byte, error) {
		det, err := cm.catalog.Details(fCtx, mediaType, tmdbID)
		if err != nil {
			return nil, err
		}
		return json.Marshal(det)
	})
	if err != nil {
		return nil, err
	}
	var out TitleDetails
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.AvailabilityLabel == "" {
		out.AvailabilityLabel = computeAvailabilityLabel(&out)
	}
	return &out, nil
}

// Genres returns cached (12h fresh / 48h SWR) TMDB genre list for "movie" or "tv".
func (cm *DiscoverCacheManager) Genres(ctx context.Context, mediaType string) ([]Genre, error) {
	if !cm.catalog.Configured(ctx) {
		return cm.catalog.Genres(ctx, mediaType)
	}
	key := makeCacheKey("genres", mediaType)
	raw, err := cm.getOrFetchSWR(ctx, key, "genres", genresFreshTTL, genresStaleTTL, func(fCtx context.Context) ([]byte, error) {
		gs, err := cm.catalog.Genres(fCtx, mediaType)
		if err != nil {
			return nil, err
		}
		return json.Marshal(gs)
	})
	if err != nil {
		return nil, err
	}
	var out []Genre
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Trailer resolves a privacy-enhanced YouTube trailer embed URL for any movie or TV show,
// cached for 30 days in core.discover_cache (zero downloaded trailer files).
func (cm *DiscoverCacheManager) Trailer(ctx context.Context, mediaType string, tmdbID int) (*TrailerInfo, error) {
	if mediaType != "tv" {
		mediaType = "movie"
	}
	if tmdbID <= 0 || !cm.catalog.Configured(ctx) {
		return &TrailerInfo{MediaType: mediaType, TMDBID: tmdbID}, nil
	}
	key := makeCacheKey("trailer_v2", mediaType, strconv.Itoa(tmdbID))
	raw, err := cm.getOrFetchSWR(ctx, key, "trailer", trailerFreshTTL, trailerStaleTTL, func(fCtx context.Context) ([]byte, error) {
		det, err := cm.Details(fCtx, mediaType, tmdbID)
		if err != nil {
			return nil, err
		}
		avail := det.AvailabilityLabel
		if avail == "" {
			avail = computeAvailabilityLabel(det)
		}
		info := TrailerInfo{
			MediaType:         mediaType,
			TMDBID:            tmdbID,
			TrailerKey:        det.TrailerKey,
			TrailerName:       det.TrailerName,
			WatchProviders:    det.WatchProviders,
			AvailabilityLabel: avail,
		}
		if det.TrailerKey != "" {
			info.EmbedURL = "https://www.youtube-nocookie.com/embed/" + det.TrailerKey + "?autoplay=1&controls=0&rel=0&modestbranding=1&playsinline=1"
		}
		return json.Marshal(info)
	})
	if err != nil {
		return nil, err
	}
	var out TrailerInfo
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PersonCredits returns cached (12h fresh / 48h SWR) actor credits from TMDB.
func (cm *DiscoverCacheManager) PersonCredits(ctx context.Context, personID int, name string) (*PersonCreditsResult, error) {
	prov, ok := cm.catalog.(PersonCreditsProvider)
	if !ok || !cm.catalog.Configured(ctx) {
		return &PersonCreditsResult{
			Person: PersonProfile{ID: personID, Name: strings.TrimSpace(name)},
			Items:  []DiscoverItem{},
		}, nil
	}
	normName := strings.ToLower(strings.TrimSpace(name))
	key := makeCacheKey("person_credits", strconv.Itoa(personID), normName)
	raw, err := cm.getOrFetchSWR(ctx, key, "person_credits", genresFreshTTL, genresStaleTTL, func(fCtx context.Context) ([]byte, error) {
		res, err := prov.PersonCredits(fCtx, personID, name)
		if err != nil {
			return nil, err
		}
		return json.Marshal(res)
	})
	if err != nil {
		return nil, err
	}
	var out PersonCreditsResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ComputeTopLibraryGenres tallies genres_json across core.library_items and maps them to canonical TMDB genre IDs.
func (cm *DiscoverCacheManager) ComputeTopLibraryGenres(ctx context.Context) (movieGenres []LibraryGenreStat, tvGenres []LibraryGenreStat) {
	items, err := cm.store.ListLibraryItems(ctx, "all", "", 20000)
	if err != nil || len(items) == 0 {
		return []LibraryGenreStat{}, []LibraryGenreStat{}
	}

	movieCounts := make(map[string]int)
	tvCounts := make(map[string]int)
	tvSeenShows := make(map[string]bool)

	for _, it := range items {
		if len(it.Genres) == 0 {
			continue
		}
		if it.MediaType == "tv" {
			// Count each TV show once (not 20x per episode) so show categories stay balanced
			showKey := strings.ToLower(strings.TrimSpace(it.Title))
			if it.TMDBID > 0 {
				showKey = fmt.Sprintf("tmdb:%d", it.TMDBID)
			}
			if tvSeenShows[showKey] {
				continue
			}
			tvSeenShows[showKey] = true
			for _, g := range it.Genres {
				if gn := strings.TrimSpace(g); gn != "" {
					tvCounts[gn]++
				}
			}
		} else {
			for _, g := range it.Genres {
				if gn := strings.TrimSpace(g); gn != "" {
					movieCounts[gn]++
				}
			}
		}
	}

	resolve := func(mediaType string, counts map[string]int) []LibraryGenreStat {
		if len(counts) == 0 {
			return []LibraryGenreStat{}
		}
		tmdbGenres, _ := cm.Genres(ctx, mediaType)
		byLower := make(map[string]Genre, len(tmdbGenres))
		for _, g := range tmdbGenres {
			byLower[strings.ToLower(strings.TrimSpace(g.Name))] = g
		}
		out := make([]LibraryGenreStat, 0, len(counts))
		for name, cnt := range counts {
			lower := strings.ToLower(name)
			if g, ok := byLower[lower]; ok {
				out = append(out, LibraryGenreStat{ID: g.ID, Name: g.Name, Count: cnt})
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Count != out[j].Count {
				return out[i].Count > out[j].Count
			}
			return out[i].Name < out[j].Name
		})
		if len(out) > 8 {
			out = out[:8]
		}
		return out
	}

	return resolve("movie", movieCounts), resolve("tv", tvCounts)
}

// Start launches the initial 10s delayed pre-warmer and 4-hour background refresh cycle.
func (cm *DiscoverCacheManager) Start(ctx context.Context) {
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
		cm.Prewarm(ctx)
	}()
}

// PrewarmAsync runs Prewarm in a background goroutine (safe to call after library scans).
func (cm *DiscoverCacheManager) PrewarmAsync() {
	go cm.Prewarm(context.Background())
}

// Prewarm politely warms default Discover views, top 8 streaming providers,
// and the user's top Movie & TV library genre categories.
func (cm *DiscoverCacheManager) Prewarm(ctx context.Context) {
	if cm.catalog == nil || !cm.catalog.Configured(ctx) {
		return
	}
	cm.prewarmMu.Lock()
	if cm.prewarming {
		cm.prewarmMu.Unlock()
		return
	}
	cm.prewarming = true
	cm.prewarmMu.Unlock()
	defer func() {
		cm.prewarmMu.Lock()
		cm.prewarming = false
		cm.prewarmMu.Unlock()
	}()

	region := "US"
	if cm.resolver != nil {
		if r := strings.ToUpper(strings.TrimSpace(cm.resolver.Resolve(ctx).TMDBRegion)); r != "" {
			region = r
		}
	}

	// Warm genres first so library-category mapping is instant
	_, _ = cm.Genres(ctx, "movie")
	_, _ = cm.Genres(ctx, "tv")

	queries := []DiscoverQuery{
		{MediaType: "movie", ReleaseFilter: "current", Region: region, Page: 1},
		{MediaType: "movie", ReleaseFilter: "future", Region: region, Page: 1},
		{MediaType: "tv", ReleaseFilter: "current", Region: region, Page: 1},
		{MediaType: "tv", ReleaseFilter: "future", Region: region, Page: 1},
		{Section: "trending", Region: region, Page: 1},
	}

	// Top 8 streaming providers (Movies Current + TV Current)
	providers := cm.catalog.Providers(ctx)
	if len(providers) > 8 {
		providers = providers[:8]
	}
	for _, prov := range providers {
		queries = append(queries,
			DiscoverQuery{MediaType: "movie", ReleaseFilter: "current", ProviderID: prov.ID, Region: region, Page: 1},
			DiscoverQuery{MediaType: "tv", ReleaseFilter: "current", ProviderID: prov.ID, Region: region, Page: 1},
		)
	}

	// Personalized top genres from user's actual Movie & TV library categories
	topMovieGenres, topTVGenres := cm.ComputeTopLibraryGenres(ctx)
	if len(topMovieGenres) > 6 {
		topMovieGenres = topMovieGenres[:6]
	}
	if len(topTVGenres) > 6 {
		topTVGenres = topTVGenres[:6]
	}
	for _, mg := range topMovieGenres {
		queries = append(queries, DiscoverQuery{MediaType: "movie", ReleaseFilter: "current", GenreID: mg.ID, Region: region, Page: 1})
	}
	for _, tg := range topTVGenres {
		queries = append(queries, DiscoverQuery{MediaType: "tv", ReleaseFilter: "current", GenreID: tg.ID, Region: region, Page: 1})
	}

	warmed := 0
	for _, q := range queries {
		if ctx.Err() != nil {
			return
		}
		if _, err := cm.Discover(ctx, q); err == nil {
			warmed++
		}
		// Polite pacing between TMDB API requests (cached hits return in <1ms)
		select {
		case <-ctx.Done():
			return
		case <-time.After(120 * time.Millisecond):
		}
	}

	if cm.store != nil {
		_, _ = cm.store.PruneExpiredDiscoverCache(ctx)
	}
	cm.logger.Info("discover cache pre-warm completed", "queries_warmed", warmed, "movie_genres", len(topMovieGenres), "tv_genres", len(topTVGenres))
}
