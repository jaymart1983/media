package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/jobs"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
	"github.com/jaymart1983/media/internal/usenet"
)

// Options wires all dependencies into the 100% native Media domain Service.
type Options struct {
	Config    *config.Config
	Store     Store
	AuthSvc   *auth.Service
	SecretBox *SecretBox
	Broker    *sse.Broker
	NotifySvc *notify.Service
	Scheduler *jobs.Scheduler
	Logger    *slog.Logger
	Catalog   CatalogProvider
	Engine    TranscodeEngine
	Audit     AuditEngine
}

// Service owns all Media domain HTTP APIs, background jobs, and MCP tools.
type Service struct {
	cfg            *config.Config
	store          Store
	authSvc        *auth.Service
	box            *SecretBox
	resolver       *SettingsResolver
	catalog        CatalogProvider
	newznab        *NewznabClient
	usenetMgr      *usenet.Manager
	tvSeasonsCache *tmdbTVSeasonsCache
	engine         TranscodeEngine
	transcoder     *TranscodeManager
	pipeline       *CinemaPipeline
	streamEngine   *StreamEngine
	crossRef       *LibraryCrossRefIndex
	discoverCache  *DiscoverCacheManager
	libScanner     *LibraryScanner
	markerScanner  *MarkerScanner
	trailerStream  *TrailerStreamResolver
	imgCache       *TMDBImageCache
	deepLinks      *DeepLinkResolver
	nzbCheckMu     sync.RWMutex
	nzbCheckCache  map[string]nzbCheckCacheEntry
	libCacheMu           sync.RWMutex
	libCacheAt           time.Time
	libMoviesSnap        []CinemaLibraryItem
	libTVEpsSnap         []CinemaLibraryItem
	flowsMu              sync.RWMutex
	cachedNonLibPolicy   *NonLibraryFlowPolicy
	cachedDownloadPolicy *DownloadFlowPolicy
	cachedPoliciesAt     time.Time
	activeViewerMu       sync.RWMutex
	activeViewerByKey    map[string]string
	appLimiter      *appRedeemRateLimiter
	provisionClaims *tvProvisionStore
	adbJobs         *adbJobStore
	audit          AuditEngine
	broker         *sse.Broker
	notifySvc      *notify.Service
	scheduler      *jobs.Scheduler
	logger         *slog.Logger
}

// NewService constructs the 100% native Media domain Service.
func NewService(opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	store := opts.Store
	if store == nil {
		store = NewMemoryStore()
	}
	resolver := NewSettingsResolver(store, opts.SecretBox)

	catalog := opts.Catalog
	if catalog == nil {
		catalog = NewTMDBProvider(resolver, nil)
	}
	engine := opts.Engine
	if engine == nil {
		engine = NewFFmpegTranscodeEngine(resolver)
	}
	newznab := NewNewznabClient(store, resolver, opts.SecretBox, nil)
	transcoder := NewTranscodeManager(store, resolver, engine, opts.Broker, logger)
	pipeline := NewCinemaPipeline(store, resolver, catalog, newznab, engine, opts.Broker, opts.NotifySvc, logger)
	initCfg := resolver.Resolve(context.Background())
	initServers := resolveUsenetServersFromStore(context.Background(), store, resolver, opts.SecretBox)
	usenetPool := usenet.NewPool(toUsenetPoolConfigs(initServers), initCfg.UsenetSpeedLimitKBPS)
	usenetMgr := usenet.NewManager(usenet.ManagerOptions{
		Pool:          usenetPool,
		Store:         &encryptedUsenetJobStore{store: store, box: opts.SecretBox},
		DownloadsRoot: initCfg.DownloadsRoot,
		MaxActiveJobs: 1,
		Logger:        logger,
		Callbacks: usenet.ManagerCallbacks{
			OnEvent: func(eventType string, data any) {
				if opts.Broker != nil {
					opts.Broker.Broadcast(sse.Event{Type: eventType, Data: data})
				}
			},
			OnJobProgress:  pipeline.HandleUsenetJobProgress,
			OnJobCompleted: pipeline.HandleUsenetJobCompleted,
			OnJobFailed:    pipeline.HandleUsenetJobFailed,
		},
	})
	pipeline.SetUsenetManager(usenetMgr)
	streamEngine := NewStreamEngine(store, resolver, engine, logger)
	crossRef := NewLibraryCrossRefIndex(store, logger)
	discoverCache := NewDiscoverCacheManager(store, catalog, resolver, logger)
	libScanner := NewLibraryScanner(store, resolver, catalog, discoverCache, crossRef, engine, opts.Broker, logger)
	markerScanner := NewMarkerScanner(store, resolver, opts.Broker, logger)
	tempDir := initCfg.TranscodeTempDir
	trailerStream := NewTrailerStreamResolver(tempDir, logger)
	imgCache := NewTMDBImageCache(tempDir)
	deepLinks := NewDeepLinkResolver()

	audit := opts.Audit
	if audit == nil {
		audit = NewMediaAuditEngine(store, resolver, transcoder, usenetMgr, pipeline, opts.Broker, nil)
	}

	svc := &Service{
		cfg:            opts.Config,
		store:          store,
		authSvc:        opts.AuthSvc,
		box:            opts.SecretBox,
		resolver:       resolver,
		catalog:        catalog,
		newznab:        newznab,
		usenetMgr:      usenetMgr,
		tvSeasonsCache: newTMDBTVSeasonsCache(),
		engine:         engine,
		transcoder:     transcoder,
		pipeline:       pipeline,
		streamEngine:   streamEngine,
		crossRef:       crossRef,
		discoverCache:  discoverCache,
		libScanner:     libScanner,
		markerScanner:  markerScanner,
		trailerStream:  trailerStream,
		imgCache:       imgCache,
		deepLinks:      deepLinks,
		nzbCheckCache:  make(map[string]nzbCheckCacheEntry),
		appLimiter:      newAppRedeemRateLimiter(),
		provisionClaims: newTVProvisionStore(),
		adbJobs:         newADBJobStore(),
		audit:          audit,
		broker:         opts.Broker,
		notifySvc:      opts.NotifySvc,
		scheduler:      opts.Scheduler,
		logger:         logger,
	}
	onNativeLibraryChange := func() {
		svc.invalidateLibraryCache()
		if svc.crossRef != nil {
			svc.crossRef.InvalidateLocal()
		}
	}
	pipeline.SetOnLibraryUpdated(onNativeLibraryChange)
	transcoder.SetOnFileUpdated(func(_ *MediaFile) {
		onNativeLibraryChange()
	})
	return svc
}

// Start launches background workers and registers scheduled daily media audits & watchlist auto-grab.
// Set MEDIA_DISABLE_WORKERS=true on read-only staging replicas so they never claim or mutate
// production Usenet downloads, transcode jobs, or scheduled watchlist sweeps.
func (s *Service) Start(ctx context.Context) {
	disableWorkers := strings.EqualFold(strings.TrimSpace(os.Getenv("MEDIA_DISABLE_WORKERS")), "true") ||
		strings.TrimSpace(os.Getenv("MEDIA_DISABLE_WORKERS")) == "1"
	if !disableWorkers {
		s.transcoder.Start(ctx)
		s.pipeline.Start(ctx)
		if s.usenetMgr != nil {
			s.RefreshUsenetPool(ctx)
			s.usenetMgr.Start(ctx)
		}
	}
	if s.streamEngine != nil {
		s.streamEngine.Start(ctx)
	}
	if s.crossRef != nil && !disableWorkers {
		s.crossRef.Start(ctx)
	}
	if s.discoverCache != nil {
		s.discoverCache.Start(ctx)
	}
	if s.libScanner != nil && !disableWorkers {
		s.libScanner.StartStartupCheck(ctx)
	}
	if s.scheduler != nil && !disableWorkers {
		s.scheduler.Register(jobs.Job{
			Name:     "daily_media_audit",
			Interval: 24 * time.Hour,
			Run: func(jobCtx context.Context) error {
				_, err := s.audit.RunAudit(jobCtx, "scheduled", "system")
				return err
			},
		})
		s.scheduler.Register(jobs.Job{
			Name:     "watchlist_auto_grab",
			Interval: 6 * time.Hour,
			Run: func(jobCtx context.Context) error {
				_, err := s.pipeline.RunWatchlistAutoGrab(jobCtx)
				_, _ = s.runMonitoredSeriesAutoGrab(jobCtx)
				return err
			},
		})
		s.scheduler.Register(jobs.Job{
			Name:     "library_auto_scan",
			Interval: 6 * time.Hour,
			Run: func(_ context.Context) error {
				if s.libScanner != nil {
					s.libScanner.StartScan(false)
				}
				return nil
			},
		})
		s.scheduler.Register(jobs.Job{
			Name:     "discover_cache_prewarm",
			Interval: 4 * time.Hour,
			Run: func(jobCtx context.Context) error {
				if s.discoverCache != nil {
					s.discoverCache.Prewarm(jobCtx)
				}
				s.prewarmLibraryTVSeasons(jobCtx)
				return nil
			},
		})
	}
}

// Register mounts all domain HTTP routes and MCP tools.
func (s *Service) Register(mux *http.ServeMux, mcpSrv *mcp.Server) {
	reqAuth := func(h http.HandlerFunc) http.Handler {
		if s.authSvc != nil {
			return s.authSvc.RequireAuth(h)
		}
		return h
	}
	reqAdmin := func(h http.HandlerFunc) http.Handler {
		return reqAuth(func(w http.ResponseWriter, r *http.Request) {
			if u, ok := auth.UserFromContext(r.Context()); ok && u.Role != "admin" {
				writeJSONError(w, http.StatusForbidden, "admin role required")
				return
			}
			h(w, r)
		})
	}

	// Discover & Native Requests (Streaming Explorer; accessible to paired TVs)
	mux.Handle("GET /api/discover/meta", s.requireMediaOrTVAuth(s.handleDiscoverMeta))
	mux.Handle("GET /api/discover", s.requireMediaOrTVAuth(s.handleDiscover))
	mux.Handle("GET /api/discover/{mediaType}/{tmdbId}", s.requireMediaOrTVAuth(s.handleDiscoverDetails))

	// Visual Node-RED Media Flows & Rule Engine
	mux.Handle("GET /api/flows", reqAuth(s.handleListMediaFlows))
	mux.Handle("POST /api/flows", reqAdmin(s.handleCreateMediaFlow))
	mux.Handle("PUT /api/flows/{id}", reqAdmin(s.handleUpdateMediaFlow))
	mux.Handle("DELETE /api/flows/{id}", reqAdmin(s.handleDeleteMediaFlow))
	mux.Handle("POST /api/flows/{id}/reset", reqAdmin(s.handleResetMediaFlow))
	mux.Handle("POST /api/flows/{id}/simulate", reqAuth(s.handleSimulateMediaFlow))

	// Cross-App Continue Watching (Android TV MediaSession + WatchNext)
	mux.Handle("GET /api/continue-watching/external", s.requireMediaOrTVAuth(s.handleListExternalContinueWatching))
	mux.Handle("POST /api/continue-watching/external", s.requireMediaOrTVAuth(s.handleUpsertExternalContinueWatching))
	mux.Handle("DELETE /api/continue-watching/external/{id}", s.requireMediaOrTVAuth(s.handleDeleteExternalContinueWatching))
	mux.Handle("GET /api/requests", reqAuth(s.handleListRequests))
	mux.Handle("POST /api/requests", reqAuth(s.handleCreateRequest))

	// Transcoder (Native Intel QSV HEVC + 5.1 Audio + Zero-Remux MKV Subtitle Fix)
	mux.Handle("GET /api/transcode/overview", reqAuth(s.handleTranscodeOverview))
	mux.Handle("GET /api/transcode/files", reqAuth(s.handleListFiles))
	mux.Handle("GET /api/transcode/files/{id}", reqAuth(s.handleGetFile))
	mux.Handle("POST /api/transcode/files/{id}/fix-subtitles", reqAuth(s.handleFixSubtitles))
	mux.Handle("POST /api/transcode/scan", reqAuth(s.handleScanLibrary))
	mux.Handle("GET /api/transcode/profiles", reqAuth(s.handleListProfiles))
	mux.Handle("POST /api/transcode/profiles", reqAuth(s.handleUpsertProfile))
	mux.Handle("PATCH /api/transcode/profiles/{id}", reqAuth(s.handleUpsertProfile))
	mux.Handle("DELETE /api/transcode/profiles/{id}", reqAuth(s.handleDeleteProfile))
	mux.Handle("GET /api/transcode/jobs", reqAuth(s.handleListJobs))
	mux.Handle("POST /api/transcode/jobs", reqAuth(s.handleEnqueueJobs))
	mux.Handle("POST /api/transcode/jobs/{id}/cancel", reqAuth(s.handleCancelJob))
	mux.Handle("POST /api/transcode/jobs/{id}/retry", reqAuth(s.handleRetryJob))
	mux.Handle("POST /api/transcode/worker", reqAuth(s.handleWorkerControl))

	// AI Media Audit (Integrity, CAM/TS Contact Sheets, Blocklist & Replace)
	mux.Handle("GET /api/audit/latest", reqAuth(s.handleAuditLatest))
	mux.Handle("GET /api/audit/runs", reqAuth(s.handleAuditRuns))
	mux.Handle("GET /api/audit/runs/{id}", reqAuth(s.handleAuditRunByID))
	mux.Handle("GET /api/audit/contact-sheet", reqAuth(s.handleAuditContactSheet))
	mux.Handle("POST /api/audit/run", reqAuth(s.handleAuditRunNow))
	mux.Handle("POST /api/audit/findings/{id}/fix", reqAuth(s.handleAuditApplyFix))

	// Integration Settings (Admin encrypted DB overrides + env fallback)
	mux.Handle("GET /api/settings/integrations", reqAuth(s.handleGetIntegrations))
	mux.Handle("PUT /api/settings/integrations", reqAdmin(s.handlePutIntegrations))
	mux.Handle("POST /api/settings/integrations/test", reqAdmin(s.handleTestIntegrations))

	// Phase 2 Cinema Library, Watchlist, Newznab & Live Download Activities
	s.registerCinemaRoutes(mux, s.requireMediaOrTVAuth, reqAuth, reqAdmin)

	// Phase 6 Built-in Native Go Usenet Engine, Interactive Search, Quality Profiles, Blocklist, Calendar & TV Monitor
	s.registerUsenetRoutes(mux, reqAuth, reqAdmin)

	// Phase 3 Built-in Streaming Engine (HTTP 206 Direct Play, QSV HLS, WebVTT, Watch Progress) & 6-Char TV Pairing
	s.registerStreamingRoutes(mux)
	s.registerTVPairingRoutes(mux, reqAuth)
	s.registerTVAppRoutes(mux, reqAuth, reqAdmin)

	if mcpSrv != nil {
		s.registerMCPTools(mcpSrv)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func userIDFromReq(r *http.Request) string {
	if tvUID, ok := r.Context().Value(tvUserCtxKey{}).(string); ok && tvUID != "" {
		return tvUID
	}
	if u, ok := auth.UserFromContext(r.Context()); ok {
		return u.ID
	}
	return "anonymous"
}

// enrichDiscoverItems annotates items strictly from the 100% native in-memory cross-reference snapshot.
func (s *Service) enrichDiscoverItems(_ context.Context, items []DiscoverItem) {
	if len(items) == 0 {
		return
	}
	if s.crossRef != nil {
		s.crossRef.EnrichItems(items)
	}
}

func (s *Service) handleDiscoverMeta(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := s.resolver.Resolve(ctx)
	var movieGenres, tvGenres []Genre
	var libMovieGenres, libTVGenres []LibraryGenreStat
	if s.discoverCache != nil {
		movieGenres, _ = s.discoverCache.Genres(ctx, "movie")
		tvGenres, _ = s.discoverCache.Genres(ctx, "tv")
		libMovieGenres, libTVGenres = s.discoverCache.ComputeTopLibraryGenres(ctx)
	} else {
		movieGenres, _ = s.catalog.Genres(ctx, "movie")
		tvGenres, _ = s.catalog.Genres(ctx, "tv")
	}
	policy := s.ActiveNonLibraryPolicy(ctx)
	providers := s.catalog.Providers(ctx)
	if policy.Enabled && len(policy.StreamingProviders) > 0 {
		providers = policy.StreamingProviders
	}
	region := cfg.TMDBRegion
	if policy.Enabled && policy.PrimaryRegion != "" {
		region = policy.PrimaryRegion
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tmdb_configured":      s.catalog.Configured(ctx),
		"usenet_configured":    s.usenetMgr != nil && s.usenetMgr.Pool().ServerCount() > 0,
		"newznab_configured":   len(s.newznab.ResolveIndexers(ctx)) > 0,
		"region":               region,
		"providers":            providers,
		"movie_genres":         movieGenres,
		"tv_genres":            tvGenres,
		"library_movie_genres": libMovieGenres,
		"library_tv_genres":    libTVGenres,
		"flow_policy":          policy,
	})
}

func (s *Service) handleFixSubtitles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, err := s.store.GetMediaFile(ctx, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "file not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	subs := ExtractSubtitleStreamsFromProbe(f.ProbeJSON)
	msg, err := FixMKVSubtitleFlags(ctx, "mkvpropedit", f.FilePath, subs)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Re-probe to refresh stored flags
	if probe, err := s.engine.ProbeFile(ctx, f.FilePath); err == nil && probe != nil {
		f.ProbeJSON = probe.RawJSON
		prof, _ := s.store.GetDefaultTranscodeProfile(ctx)
		flags, needs := ComputeComplianceFlags(f, prof)
		f.ComplianceFlags = flags
		f.NeedsTranscode = needs
		_ = s.store.UpsertMediaFile(ctx, f)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg, "file": f})
}

func (s *Service) handleAuditContactSheet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := s.resolver.Resolve(ctx)
	mediaRoot := cfg.MediaRoot
	if mediaRoot == "" {
		mediaRoot = "/media"
	}

	var targetPath string
	var durSec float64
	if fid := strings.TrimSpace(r.URL.Query().Get("file_id")); fid != "" {
		f, err := s.store.GetMediaFile(ctx, fid)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, "media file not found")
			return
		}
		targetPath = f.FilePath
		durSec = f.DurationSec
	} else if rawPath := strings.TrimSpace(r.URL.Query().Get("path")); rawPath != "" {
		cleanRoot := strings.TrimRight(mediaRoot, "/") + "/"
		if !strings.HasPrefix(rawPath, cleanRoot) || strings.Contains(rawPath, "..") {
			writeJSONError(w, http.StatusBadRequest, "path must reside inside MEDIA_ROOT")
			return
		}
		targetPath = rawPath
	} else {
		writeJSONError(w, http.StatusBadRequest, "file_id or path required")
		return
	}

	jpegBytes, err := GenerateContactSheetJPEG(ctx, "ffmpeg", targetPath, durSec)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(jpegBytes)
}

func (s *Service) handleDiscover(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	providerID, _ := strconv.Atoi(q.Get("provider"))
	genreID, _ := strconv.Atoi(q.Get("genre"))
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	pagesCount, _ := strconv.Atoi(q.Get("pages"))
	if pagesCount < 1 {
		pagesCount = 1
	}
	if pagesCount > 3 {
		pagesCount = 3
	}
	policy := s.ActiveNonLibraryPolicy(r.Context())
	majorOnly := q.Get("major_only") == "1" || strings.EqualFold(q.Get("major_only"), "true")
	rawExcludeOwned := strings.TrimSpace(q.Get("exclude_owned"))
	excludeOwned := rawExcludeOwned == "1" || strings.EqualFold(rawExcludeOwned, "true")
	explicitIncludeOwned := rawExcludeOwned == "0" || strings.EqualFold(rawExcludeOwned, "false")
	if !explicitIncludeOwned && policy.Enabled && policy.ExcludeOwned && strings.TrimSpace(q.Get("q")) == "" {
		excludeOwned = true
	}

	reqRegion := strings.TrimSpace(q.Get("region"))
	reqOrigLang := strings.TrimSpace(q.Get("orig_lang"))
	reqOriginCountry := strings.TrimSpace(q.Get("origin_country"))
	var flowProviderIDs []int
	includeCinema := false
	flowHash := ""
	if policy.Enabled && policy.FeedDiscover && strings.TrimSpace(q.Get("q")) == "" {
		flowHash = policy.PolicyHash
		if reqRegion == "" {
			reqRegion = policy.PrimaryRegion
		}
		if reqOrigLang == "" && (policy.NoDubbedForeign || policy.NoSubtitledOnly) {
			reqOrigLang = policy.PrimaryLanguage
		}
		if reqOriginCountry == "" && policy.StrictOriginCountry && len(policy.Regions) == 1 {
			reqOriginCountry = policy.PrimaryRegion
		}
		if providerID == 0 && len(policy.ProviderIDs) > 0 {
			flowProviderIDs = policy.ProviderIDs
			includeCinema = policy.IncludeCinema
		}
		if policy.MinVoteCount >= 30 {
			majorOnly = true
		}
	}

	baseReq := DiscoverQuery{
		Section:       q.Get("section"),
		MediaType:     q.Get("media_type"),
		ReleaseFilter: q.Get("release"),
		ProviderID:    providerID,
		ProviderIDs:   flowProviderIDs,
		IncludeCinema: includeCinema,
		GenreID:       genreID,
		Region:        reqRegion,
		OrigLanguage:  reqOrigLang,
		OriginCountry: reqOriginCountry,
		MajorOnly:     majorOnly,
		FlowHash:      flowHash,
		Page:          page,
		Query:         q.Get("q"),
	}

	fetchOne := func(p int) (*DiscoverResult, error) {
		req := baseReq
		req.Page = p
		if s.discoverCache != nil {
			return s.discoverCache.Discover(r.Context(), req)
		}
		return s.catalog.Discover(r.Context(), req)
	}

	var res *DiscoverResult
	if pagesCount == 1 {
		var err error
		res, err = fetchOne(page)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
	} else {
		results := make([]*DiscoverResult, pagesCount)
		errs := make([]error, pagesCount)
		var wg sync.WaitGroup
		for i := 0; i < pagesCount; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				results[idx], errs[idx] = fetchOne(page + idx)
			}(i)
		}
		wg.Wait()
		if results[0] == nil {
			errMsg := "discover failed"
			if errs[0] != nil {
				errMsg = errs[0].Error()
			}
			writeJSONError(w, http.StatusBadGateway, errMsg)
			return
		}
		cp := *results[0]
		seen := make(map[string]bool)
		merged := make([]DiscoverItem, 0, pagesCount*20)
		for _, part := range results {
			if part == nil {
				continue
			}
			for _, it := range part.Items {
				k := it.MediaType + ":" + strconv.Itoa(it.TMDBID)
				if seen[k] {
					continue
				}
				seen[k] = true
				merged = append(merged, it)
			}
		}
		cp.Items = merged
		res = &cp
	}

	// Copy slice before enriching/filtering so cached in-memory slices are never mutated
	itemsCopy := make([]DiscoverItem, len(res.Items))
	copy(itemsCopy, res.Items)
	s.enrichDiscoverItems(r.Context(), itemsCopy)
	hiddenSet := s.loadHiddenSet(r.Context())
	applyFlowFilter := policy.Enabled && policy.FeedDiscover && strings.TrimSpace(q.Get("q")) == ""
	if excludeOwned || applyFlowFilter || len(hiddenSet) > 0 {
		filtered := make([]DiscoverItem, 0, len(itemsCopy))
		for _, it := range itemsCopy {
			isOwned := it.LocalStatus == LocalStatusInLibrary
			if !isOwned && it.TMDBID > 0 && hiddenSet[hiddenMediaKey(it.MediaType, it.TMDBID)] {
				continue
			}
			if excludeOwned && isOwned {
				continue
			}
			if applyFlowFilter {
				if ok, _ := policy.MatchesItem(it, isOwned && !explicitIncludeOwned); !ok {
					continue
				}
			}
			filtered = append(filtered, it)
		}
		itemsCopy = filtered
	}
	out := *res
	out.Items = itemsCopy
	writeJSON(w, http.StatusOK, &out)
}

func (s *Service) handleDiscoverDetails(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mediaType := r.PathValue("mediaType")
	if mediaType != "movie" && mediaType != "tv" {
		writeJSONError(w, http.StatusBadRequest, "mediaType must be movie or tv")
		return
	}
	tmdbID, err := strconv.Atoi(r.PathValue("tmdbId"))
	if err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid tmdbId")
		return
	}
	var details *TitleDetails
	if s.discoverCache != nil {
		details, err = s.discoverCache.Details(ctx, mediaType, tmdbID)
	} else {
		details, err = s.catalog.Details(ctx, mediaType, tmdbID)
	}
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}

	if s.crossRef != nil {
		s.crossRef.EnrichDetails(details)
	}
	if details.LibraryItemID != "" {
		if wp, wpErr := s.store.GetWatchProgress(ctx, userIDFromReq(r), details.LibraryItemID); wpErr == nil && wp != nil {
			wpCopy := *wp
			details.WatchProgress = &wpCopy
		}
	}
	hasNewznab := len(s.newznab.ResolveIndexers(ctx)) > 0
	if hasNewznab {
		details.RequestService = "native_usenet"
		details.CanRequest = details.LocalStatus == LocalStatusNotInLibrary
	}

	// Enrich WatchProviders with Android TV package names & JustWatch deep links (cached 6h)
	outDetails := *details
	if len(outDetails.WatchProviders) > 0 && s.deepLinks != nil {
		region := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("region")))
		if region == "" || region == "ALL" {
			region = "US"
		}
		outDetails.WatchProviders = s.deepLinks.EnrichWatchProviders(
			ctx, outDetails.MediaType, outDetails.TMDBID, outDetails.Title, outDetails.Year, region, outDetails.WatchProviders,
		)
	}
	writeJSON(w, http.StatusOK, &outDetails)
}

func (s *Service) handleListRequests(w http.ResponseWriter, r *http.Request) {
	reqs, err := s.store.ListRequests(r.Context(), 50)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": reqs})
}

func (s *Service) handleCreateRequest(w http.ResponseWriter, r *http.Request) {
	var in RequestTitleInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request payload")
		return
	}
	if in.TMDBID <= 0 || (in.MediaType != "movie" && in.MediaType != "tv") {
		writeJSONError(w, http.StatusBadRequest, "tmdb_id and valid media_type (movie|tv) required")
		return
	}
	in.SearchNow = true

	uid := userIDFromReq(r)
	act, err := s.pipeline.StartDownload(r.Context(), in, uid)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	mr := &MediaRequest{
		UserID:           uid,
		TMDBID:           in.TMDBID,
		MediaType:        in.MediaType,
		Title:            in.Title,
		Year:             in.Year,
		PosterPath:       in.PosterURL,
		TargetService:    "native_usenet",
		QualityProfileID: in.QualityProfileID,
		RootFolderPath:   in.RootFolderPath,
		Status:           act.Stage,
	}
	if err := s.store.CreateRequest(r.Context(), mr); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"request":  mr,
		"activity": act,
	})
}

func (s *Service) handleTranscodeOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	stats, err := s.store.GetTranscodeStats(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	caps := s.engine.Capabilities(ctx)
	cfg := s.resolver.Resolve(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":        stats,
		"capabilities": caps,
		"worker":       s.transcoder.State(),
		"media_root":   cfg.MediaRoot,
		"temp_dir":     cfg.TranscodeTempDir,
	})
}

func (s *Service) handleListFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 {
		limit = 100
	}
	files, total, err := s.store.ListMediaFiles(r.Context(), q.Get("filter"), q.Get("q"), limit, offset)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"files": files,
		"total": total,
	})
}

func (s *Service) handleGetFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f, err := s.store.GetMediaFile(ctx, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "file not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	profile, _ := s.store.GetDefaultTranscodeProfile(ctx)
	plan := s.engine.EvaluateFile(f, profile, s.engine.Capabilities(ctx))
	writeJSON(w, http.StatusOK, map[string]any{
		"file":    f,
		"plan":    plan,
		"profile": profile,
	})
}

func (s *Service) handleScanLibrary(w http.ResponseWriter, r *http.Request) {
	syncMode := r.URL.Query().Get("sync") == "1"
	if syncMode {
		count, err := s.transcoder.ScanLibrary(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "indexed": count})
		return
	}
	if s.transcoder.State().Scanning {
		writeJSONError(w, http.StatusConflict, "library scan already in progress")
		return
	}
	go func() {
		_, _ = s.transcoder.ScanLibrary(context.Background())
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "status": "scanning"})
}

func (s *Service) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.store.ListTranscodeProfiles(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": profiles})
}

func (s *Service) handleUpsertProfile(w http.ResponseWriter, r *http.Request) {
	var p TranscodeProfile
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid profile payload")
		return
	}
	if id := r.PathValue("id"); id != "" {
		p.ID = id
	}
	if strings.TrimSpace(p.Name) == "" {
		writeJSONError(w, http.StatusBadRequest, "profile name required")
		return
	}
	if p.TargetVideoCodec == "" {
		p.TargetVideoCodec = "hevc"
	}
	if p.TargetAudioCodec == "" {
		p.TargetAudioCodec = "eac3"
	}
	if p.TargetAudioBitrate == "" {
		p.TargetAudioBitrate = "384k"
	}
	if p.TargetAudioChannels <= 0 {
		p.TargetAudioChannels = 6
	}
	if p.OutputContainer == "" {
		p.OutputContainer = "mkv"
	}
	if err := s.store.UpsertTranscodeProfile(r.Context(), &p); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (s *Service) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTranscodeProfile(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleListJobs(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	jobsList, err := s.store.ListTranscodeJobs(r.Context(), status, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobsList})
}

func (s *Service) handleEnqueueJobs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		FileIDs            []string `json:"file_ids"`
		AllNonCompliant    bool     `json:"all_non_compliant"`
		ProfileID          string   `json:"profile_id"`
		Mode               string   `json:"mode"` // execute | dry_run
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid enqueue payload")
		return
	}
	ids := in.FileIDs
	if in.AllNonCompliant && len(ids) == 0 {
		files, _, err := s.store.ListMediaFiles(r.Context(), "needs_transcode", "", 500, 0)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, f := range files {
			ids = append(ids, f.ID)
		}
	}
	if len(ids) == 0 {
		writeJSONError(w, http.StatusBadRequest, "no media files selected")
		return
	}
	created, err := s.transcoder.EnqueueFiles(r.Context(), ids, in.ProfileID, in.Mode, userIDFromReq(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"jobs": created, "count": len(created)})
}

func (s *Service) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.transcoder.CancelJob(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleRetryJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.transcoder.RetryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleWorkerControl(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action      string `json:"action"` // pause | resume | concurrency
		Concurrency int    `json:"concurrency"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid worker command")
		return
	}
	switch in.Action {
	case "pause":
		writeJSON(w, http.StatusOK, map[string]any{"worker": s.transcoder.SetPaused(true)})
	case "resume":
		writeJSON(w, http.StatusOK, map[string]any{"worker": s.transcoder.SetPaused(false)})
	case "concurrency":
		writeJSON(w, http.StatusOK, map[string]any{"worker": s.transcoder.SetConcurrency(in.Concurrency)})
	default:
		writeJSONError(w, http.StatusBadRequest, "action must be pause, resume, or concurrency")
	}
}

func (s *Service) handleAuditLatest(w http.ResponseWriter, r *http.Request) {
	detail, err := s.store.GetLatestAuditRun(r.Context())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"run": nil, "findings": []AuditFinding{}})
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Service) handleAuditRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.store.ListAuditRuns(r.Context(), 30)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Service) handleAuditRunByID(w http.ResponseWriter, r *http.Request) {
	detail, err := s.store.GetAuditRun(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "audit run not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Service) handleAuditRunNow(w http.ResponseWriter, r *http.Request) {
	detail, err := s.audit.RunAudit(r.Context(), "manual", userIDFromReq(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Service) handleAuditApplyFix(w http.ResponseWriter, r *http.Request) {
	finding, err := s.store.GetAuditFinding(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "finding not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := s.audit.ApplyFix(r.Context(), finding, userIDFromReq(r))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleGetIntegrations(w http.ResponseWriter, r *http.Request) {
	isAdmin := true
	if u, ok := auth.UserFromContext(r.Context()); ok {
		isAdmin = u.Role == "admin"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"is_admin": isAdmin,
		"settings": s.resolver.MaskedViews(r.Context()),
	})
}

func (s *Service) handlePutIntegrations(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Updates   map[string]string `json:"updates"`
		ClearKeys []string          `json:"clear_keys"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid settings payload")
		return
	}
	if err := s.resolver.SaveOverrides(r.Context(), in.Updates, in.ClearKeys, userIDFromReq(r)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg := s.resolver.Resolve(r.Context())
	s.transcoder.SetConcurrency(cfg.TranscodeConcurrency)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"settings": s.resolver.MaskedViews(r.Context()),
	})
}

func (s *Service) handleTestIntegrations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	results := s.resolver.TestIntegrations(ctx, nil)

	// Append Native Usenet NNTP summary
	srvs := s.ResolveUsenetServers(ctx)
	enabledSrvs := 0
	for _, srv := range srvs {
		if srv.Enabled {
			enabledSrvs++
		}
	}
	if enabledSrvs == 0 {
		results = append(results, IntegrationTestResult{
			Service:    "usenet",
			Configured: false,
			OK:         false,
			Message:    "No NNTP servers configured (add in Downloads -> Usenet Servers & Indexers)",
		})
	} else {
		results = append(results, IntegrationTestResult{
			Service:    "usenet",
			Configured: true,
			OK:         true,
			Message:    fmt.Sprintf("%d enabled NNTP server(s) ready in Native Go Usenet Engine", enabledSrvs),
		})
	}

	// Append Newznab Indexers summary
	idxs := s.newznab.ResolveIndexers(ctx)
	enabledIdxs := 0
	for _, ix := range idxs {
		if ix.Enabled {
			enabledIdxs++
		}
	}
	if enabledIdxs == 0 {
		results = append(results, IntegrationTestResult{
			Service:    "newznab",
			Configured: false,
			OK:         false,
			Message:    "No Newznab indexers configured",
		})
	} else {
		results = append(results, IntegrationTestResult{
			Service:    "newznab",
			Configured: true,
			OK:         true,
			Message:    fmt.Sprintf("%d enabled Newznab indexer(s) configured", enabledIdxs),
		})
	}

	// Append Intel QSV Hardware status
	caps := s.engine.Capabilities(ctx)
	results = append(results, IntegrationTestResult{
		Service:    "qsv",
		Configured: caps.FFmpegAvailable,
		OK:         caps.FFmpegAvailable,
		Message:    fmt.Sprintf("Active encoder: %s (QSV=%v)", caps.ActiveEncoder, caps.QSVAvailable),
	})

	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
