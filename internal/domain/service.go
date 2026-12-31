package domain

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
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

// Options wires all dependencies into the Media domain Service.
type Options struct {
	Config      *config.Config
	Store       Store
	AuthSvc     *auth.Service
	SecretBox   *SecretBox
	Broker      *sse.Broker
	NotifySvc   *notify.Service
	Scheduler   *jobs.Scheduler
	Logger      *slog.Logger
	Catalog     CatalogProvider
	Library     LibraryProvider
	Acquisition AcquisitionProvider
	Engine      TranscodeEngine
	Audit       AuditEngine
}

// Service owns all Media domain HTTP APIs, background jobs, and MCP tools.
type Service struct {
	cfg         *config.Config
	store       Store
	authSvc     *auth.Service
	box         *SecretBox
	resolver    *SettingsResolver
	catalog     CatalogProvider
	library     LibraryProvider
	acquisition AcquisitionProvider
	newznab        *NewznabClient
	usenetMgr      *usenet.Manager
	tvSeasonsCache *tmdbTVSeasonsCache
	engine         TranscodeEngine
	transcoder    *TranscodeManager
	pipeline      *CinemaPipeline
	streamEngine  *StreamEngine
	crossRef      *LibraryCrossRefIndex
	discoverCache *DiscoverCacheManager
	libScanner    *LibraryScanner
	trailerStream *TrailerStreamResolver
	imgCache      *TMDBImageCache
	libCacheMu    sync.RWMutex
	libCacheAt    time.Time
	libMoviesSnap []CinemaLibraryItem
	libTVEpsSnap  []CinemaLibraryItem
	appLimiter    *appRedeemRateLimiter
	adbJobs       *adbJobStore
	audit         AuditEngine
	broker      *sse.Broker
	notifySvc   *notify.Service
	scheduler   *jobs.Scheduler
	logger      *slog.Logger
}

// NewService constructs the Media domain Service with pluggable V1/V2 defaults.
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
	library := opts.Library
	if library == nil {
		library = NewPlexLibraryProvider(resolver, nil)
	}
	acquisition := opts.Acquisition
	if acquisition == nil {
		acquisition = NewArrAcquisitionProvider(resolver, nil)
	}
	engine := opts.Engine
	if engine == nil {
		engine = NewFFmpegTranscodeEngine(resolver)
	}
	newznab := NewNewznabClient(store, resolver, opts.SecretBox, nil)
	transcoder := NewTranscodeManager(store, resolver, engine, library, acquisition, opts.Broker, logger)
	pipeline := NewCinemaPipeline(store, resolver, catalog, library, acquisition, newznab, engine, opts.Broker, opts.NotifySvc, logger)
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
	crossRef := NewLibraryCrossRefIndex(store, library, acquisition, logger)
	discoverCache := NewDiscoverCacheManager(store, catalog, resolver, logger)
	libScanner := NewLibraryScanner(store, resolver, catalog, discoverCache, crossRef, engine, opts.Broker, logger)
	tempDir := initCfg.TranscodeTempDir
	trailerStream := NewTrailerStreamResolver(tempDir, logger)
	imgCache := NewTMDBImageCache(tempDir)

	audit := opts.Audit
	if audit == nil {
		audit = NewMediaAuditEngine(store, resolver, library, acquisition, transcoder, opts.Broker, nil)
	}

	return &Service{
		cfg:         opts.Config,
		store:          store,
		authSvc:        opts.AuthSvc,
		box:            opts.SecretBox,
		resolver:       resolver,
		catalog:        catalog,
		library:        library,
		acquisition:    acquisition,
		newznab:        newznab,
		usenetMgr:      usenetMgr,
		tvSeasonsCache: newTMDBTVSeasonsCache(),
		engine:         engine,
		transcoder:    transcoder,
		pipeline:      pipeline,
		streamEngine:  streamEngine,
		crossRef:      crossRef,
		discoverCache: discoverCache,
		libScanner:    libScanner,
		trailerStream: trailerStream,
		imgCache:      imgCache,
		appLimiter:    newAppRedeemRateLimiter(),
		adbJobs:       newADBJobStore(),
		audit:         audit,
		broker:      opts.Broker,
		notifySvc:   opts.NotifySvc,
		scheduler:   opts.Scheduler,
		logger:      logger,
	}
}

// Start launches background workers and registers scheduled daily media audits & watchlist auto-grab.
func (s *Service) Start(ctx context.Context) {
	s.transcoder.Start(ctx)
	s.pipeline.Start(ctx)
	if s.usenetMgr != nil {
		s.RefreshUsenetPool(ctx)
		s.usenetMgr.Start(ctx)
	}
	if s.streamEngine != nil {
		s.streamEngine.Start(ctx)
	}
	if s.crossRef != nil {
		s.crossRef.Start(ctx)
	}
	if s.discoverCache != nil {
		s.discoverCache.Start(ctx)
	}
	if s.libScanner != nil {
		s.libScanner.StartStartupCheck(ctx)
	}
	if s.scheduler != nil {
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

	// Discover & Requests (Streaming Explorer + Plex Poster Proxy; accessible to paired TVs)
	mux.Handle("GET /api/discover/meta", s.requireMediaOrTVAuth(s.handleDiscoverMeta))
	mux.Handle("GET /api/discover", s.requireMediaOrTVAuth(s.handleDiscover))
	mux.Handle("GET /api/discover/{mediaType}/{tmdbId}", s.requireMediaOrTVAuth(s.handleDiscoverDetails))
	mux.Handle("GET /api/poster", s.requireMediaOrTVAuth(s.handlePosterProxy))
	mux.Handle("GET /api/requests", reqAuth(s.handleListRequests))
	mux.Handle("POST /api/requests", reqAuth(s.handleCreateRequest))

	// Transcoder (Native Tdarr Replacement + Zero-Remux MKV Subtitle Fix)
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

// enrichDiscoverItems annotates items strictly from the in-memory cross-reference snapshot
// (zero live HTTP calls to Plex, Sonarr, or Radarr on the Discover request path).
func (s *Service) enrichDiscoverItems(_ context.Context, items []DiscoverItem) {
	if len(items) == 0 {
		return
	}
	if s.crossRef != nil {
		s.crossRef.EnrichItems(items)
	}
}

func resolveLocalStatus(
	mediaType string,
	tmdbID int,
	title string,
	year int,
	inv *LibraryInventory,
	acq *AcquisitionSnapshot,
	reqMap map[string]MediaRequest,
) (string, string) {
	// 1. Plex library match
	if inv != nil {
		if mediaType == "movie" {
			if _, ok := inv.MoviesByTMDB[tmdbID]; ok {
				return LocalStatusInLibrary, "Available on Plex"
			}
		} else {
			if _, ok := inv.TVByTMDB[tmdbID]; ok {
				return LocalStatusInLibrary, "Available on Plex"
			}
		}
		if _, ok := inv.ByTitleYear[normalizeTitleYearKey(mediaType, title, year)]; ok {
			return LocalStatusInLibrary, "Available on Plex"
		}
	}

	// 2. Radarr / Sonarr live status
	if acq != nil {
		var st ArrItemStatus
		var ok bool
		if mediaType == "movie" {
			st, ok = acq.MoviesByTMDB[tmdbID]
		} else {
			st, ok = acq.TVByTMDB[tmdbID]
		}
		if ok {
			if st.HasFile && st.MissingCount == 0 {
				return LocalStatusInLibrary, "On disk via " + st.Service
			}
			if st.Downloading {
				return LocalStatusDownloading, "Downloading in " + st.Service
			}
			if st.HasFile {
				return LocalStatusInLibrary, "Partially available in " + st.Service
			}
			if st.Monitored {
				return LocalStatusMonitored, "Monitored in " + st.Service
			}
		}
	}

	// 3. Local MediaRequest fallback
	if r, ok := reqMap[mediaType+":"+strconv.Itoa(tmdbID)]; ok {
		switch r.Status {
		case "available":
			return LocalStatusInLibrary, "Fulfilled request"
		case "downloading":
			return LocalStatusDownloading, "Downloading"
		default:
			return LocalStatusMonitored, "Requested via " + r.TargetService
		}
	}

	return LocalStatusNotInLibrary, ""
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
	writeJSON(w, http.StatusOK, map[string]any{
		"tmdb_configured":      s.catalog.Configured(ctx),
		"plex_configured":      s.library.Configured(ctx),
		"radarr_configured":    cfg.RadarrURL != "" && cfg.RadarrAPIKey != "",
		"sonarr_configured":    cfg.SonarrURL != "" && cfg.SonarrAPIKey != "",
		"plex_web_url":         cfg.PlexWebURL,
		"radarr_web_url":       cfg.RadarrWebURL,
		"sonarr_web_url":       cfg.SonarrWebURL,
		"region":               cfg.TMDBRegion,
		"providers":            s.catalog.Providers(ctx),
		"movie_genres":         movieGenres,
		"tv_genres":            tvGenres,
		"library_movie_genres": libMovieGenres,
		"library_tv_genres":    libTVGenres,
	})
}

func (s *Service) handlePosterProxy(w http.ResponseWriter, r *http.Request) {
	plexPath := r.URL.Query().Get("path")
	if strings.TrimSpace(plexPath) == "" {
		writeJSONError(w, http.StatusBadRequest, "path query parameter required")
		return
	}
	data, contentType, err := s.library.ProxyPoster(r.Context(), plexPath)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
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

	req := DiscoverQuery{
		Section:       q.Get("section"),
		MediaType:     q.Get("media_type"),
		ReleaseFilter: q.Get("release"),
		ProviderID:    providerID,
		GenreID:       genreID,
		Region:        q.Get("region"),
		Page:          page,
		Query:         q.Get("q"),
	}
	var (
		res *DiscoverResult
		err error
	)
	if s.discoverCache != nil {
		res, err = s.discoverCache.Discover(r.Context(), req)
	} else {
		res, err = s.catalog.Discover(r.Context(), req)
	}
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.enrichDiscoverItems(r.Context(), res.Items)
	writeJSON(w, http.StatusOK, res)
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
	cfg := s.resolver.Resolve(ctx)
	arrConfigured := (mediaType == "movie" && cfg.RadarrURL != "" && cfg.RadarrAPIKey != "") ||
		(mediaType == "tv" && cfg.SonarrURL != "" && cfg.SonarrAPIKey != "")
	if hasNewznab {
		details.RequestService = "newznab"
		details.CanRequest = details.LocalStatus == LocalStatusNotInLibrary
	} else if arrConfigured {
		if mediaType == "movie" {
			details.RequestService = "radarr"
		} else {
			details.RequestService = "sonarr"
		}
		details.CanRequest = details.LocalStatus == LocalStatusNotInLibrary
	}
	writeJSON(w, http.StatusOK, details)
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
	if !in.SearchNow {
		in.SearchNow = true
	}

	res, err := s.acquisition.RequestTitle(r.Context(), in)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	mr := &MediaRequest{
		UserID:           userIDFromReq(r),
		TMDBID:           in.TMDBID,
		MediaType:        in.MediaType,
		Title:            in.Title,
		Year:             in.Year,
		PosterPath:       in.PosterURL,
		TargetService:    res.Service,
		ExternalID:       res.ExternalID,
		QualityProfileID: in.QualityProfileID,
		RootFolderPath:   in.RootFolderPath,
		Status:           res.Status,
	}
	if err := s.store.CreateRequest(r.Context(), mr); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"request": mr,
		"result":  res,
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
	results := s.resolver.TestIntegrations(r.Context(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
