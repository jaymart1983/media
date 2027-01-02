package domain

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

// shouldSkipMediaDir returns true for recycle bins, Synology metadata, transcoder caches,
// and any hidden/hash-prefixed directories so library scans never descend into junk trees.
func shouldSkipMediaDir(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "#") {
		return true
	}
	lower := strings.ToLower(name)
	switch lower {
	case "@eadir", "recycle", "$recycle.bin", "system volume information", "lost+found":
		return true
	}
	if strings.HasPrefix(lower, ".trash") || strings.Contains(lower, "recycle") {
		return true
	}
	return false
}

type tmdbTitleMeta struct {
	tmdbID         int
	title          string
	year           int
	posterURL      string
	backdropURL    string
	overview       string
	voteAverage    float64
	genres         []string
	certification  string
	collectionID   int
	collectionName string
	trailerKey     string
	director       string
	cast           []CastMember
	similar        []DiscoverItem
}

// LibraryScanner performs fast, incremental, concurrent background scanning of MEDIA_ROOT
// with detached context (never tied to HTTP request timeouts), recycle/hidden directory skipping,
// deduplicated TMDB metadata/genre enrichment, dual upsert into core.library_items & core.media_files,
// and live throttled SSE progress updates.
type LibraryScanner struct {
	store         Store
	resolver      *SettingsResolver
	catalog       CatalogProvider
	discoverCache *DiscoverCacheManager
	crossRef      *LibraryCrossRefIndex
	engine        TranscodeEngine
	broker        *sse.Broker
	logger        *slog.Logger
	workers       int

	mu            sync.Mutex
	status        LibraryScanStatus
	cancel        context.CancelFunc
	lastEmitAt    time.Time
	lastEmitCount int
}

// NewLibraryScanner constructs the async concurrent library scanner.
func NewLibraryScanner(
	store Store,
	resolver *SettingsResolver,
	catalog CatalogProvider,
	discoverCache *DiscoverCacheManager,
	crossRef *LibraryCrossRefIndex,
	engine TranscodeEngine,
	broker *sse.Broker,
	logger *slog.Logger,
) *LibraryScanner {
	if logger == nil {
		logger = slog.Default()
	}
	return &LibraryScanner{
		store:         store,
		resolver:      resolver,
		catalog:       catalog,
		discoverCache: discoverCache,
		crossRef:      crossRef,
		engine:        engine,
		broker:        broker,
		logger:        logger,
		workers:       4,
		status: LibraryScanStatus{
			Phase: "idle",
		},
	}
}

// Status returns a snapshot of the current or most recent library scan.
func (ls *LibraryScanner) Status() LibraryScanStatus {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.status
}

// StartStartupCheck runs a smart check 10s after server start:
// if core.library_items count is significantly below the video file count on MEDIA_ROOT
// (excluding recycle/hidden dirs) OR tv count is 0 while /media/TV has files, starts the async scan.
func (ls *LibraryScanner) StartStartupCheck(ctx context.Context) {
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
		if ls.NeedsStartupScan(ctx) {
			ls.StartScan(false)
		}
	}()
}

// NeedsStartupScan checks whether MEDIA_ROOT has noticeably more video files than core.library_items
// or has unindexed TV files under MEDIA_ROOT/TV.
func (ls *LibraryScanner) NeedsStartupScan(ctx context.Context) bool {
	cfg := ls.resolver.Resolve(ctx)
	root := cfg.MediaRoot
	if root == "" {
		root = "/media"
	}
	if _, err := os.Stat(root); err != nil {
		return false
	}

	diskTotal := 0
	diskTV := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && shouldSkipMediaDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if !mediaVideoExtensions[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}
		diskTotal++
		if rel, rErr := filepath.Rel(root, path); rErr == nil {
			mt, _, _, _, _ := inferMediaFromPath(filepath.ToSlash(rel))
			if mt == "tv" {
				diskTV++
			}
		}
		return nil
	})
	if diskTotal == 0 {
		return false
	}

	allItems, _ := ls.store.ListLibraryItems(ctx, "all", "", 50000)
	if len(allItems) == 0 {
		return true
	}
	dbTV := 0
	for _, it := range allItems {
		if it.MediaType == "tv" {
			dbTV++
		}
	}
	if diskTV > 0 && dbTV == 0 {
		return true
	}
	// Trigger if indexed count is <90% of disk video count
	return len(allItems)*10 < diskTotal*9
}

// StartScan launches a detached async background scan (safe dedupe if already running).
// Returns the current status and started=true if a new scan was started.
func (ls *LibraryScanner) StartScan(force bool) (LibraryScanStatus, bool) {
	ls.mu.Lock()
	if ls.status.Running {
		st := ls.status
		ls.mu.Unlock()
		return st, false
	}
	now := time.Now().UTC()
	scanCtx, cancel := context.WithCancel(context.Background())
	ls.cancel = cancel
	ls.status = LibraryScanStatus{
		Running:   true,
		Phase:     "walking",
		StartedAt: &now,
	}
	ls.lastEmitAt = time.Time{}
	ls.lastEmitCount = 0
	st := ls.status
	ls.mu.Unlock()

	ls.emitProgress(true)
	go ls.runScan(scanCtx, force)
	return st, true
}

// RunScanSync executes a scan and waits until completion (used by unit tests & ?sync=1).
func (ls *LibraryScanner) RunScanSync(ctx context.Context, force bool) (LibraryScanStatus, error) {
	if _, started := ls.StartScan(force); !started {
		// Wait for in-progress scan
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		st := ls.Status()
		if !st.Running {
			if st.LastError != "" {
				return st, fmt.Errorf("%s", st.LastError)
			}
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-ticker.C:
		}
	}
}

// CancelScan stops an active library scan if running.
func (ls *LibraryScanner) CancelScan() {
	ls.mu.Lock()
	cancel := ls.cancel
	ls.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (ls *LibraryScanner) emitProgress(force bool) {
	ls.mu.Lock()
	now := time.Now()
	if !force && now.Sub(ls.lastEmitAt) < 500*time.Millisecond && (ls.status.Scanned-ls.lastEmitCount) < 5 {
		ls.mu.Unlock()
		return
	}
	ls.lastEmitAt = now
	ls.lastEmitCount = ls.status.Scanned
	st := ls.status
	ls.mu.Unlock()

	if ls.broker != nil {
		ls.broker.Broadcast(sse.Event{Type: "library_scan_progress", Data: st})
	}
}

type scanCandidate struct {
	path      string
	relPath   string
	folder    string
	sizeBytes int64
	mtimeUnix int64
	modTime   time.Time
}

func (ls *LibraryScanner) runScan(ctx context.Context, force bool) {
	defer func() {
		ls.mu.Lock()
		now := time.Now().UTC()
		ls.status.Running = false
		ls.status.FinishedAt = &now
		if ls.status.Phase != "failed" {
			ls.status.Phase = "done"
		}
		ls.status.CurrentItem = ""
		ls.cancel = nil
		finalSt := ls.status
		ls.mu.Unlock()

		ls.emitProgress(true)
		if ls.broker != nil {
			ls.broker.Broadcast(sse.Event{Type: "library.updated", Data: map[string]any{
				"scanned":      finalSt.Scanned,
				"total":        finalSt.Total,
				"added":        finalSt.Added,
				"updated":      finalSt.Updated,
				"skipped":      finalSt.Skipped,
				"movies_count": finalSt.MoviesCount,
				"tv_count":     finalSt.TVCount,
			}})
		}
		if ls.crossRef != nil {
			ls.crossRef.RefreshLocal(context.Background())
		}
		if ls.discoverCache != nil && (finalSt.Added > 0 || finalSt.Updated > 0 || finalSt.Total > 0) {
			ls.discoverCache.PrewarmAsync()
		}
	}()

	cfg := ls.resolver.Resolve(ctx)
	root := cfg.MediaRoot
	if root == "" {
		root = "/media"
	}
	if _, err := os.Stat(root); err != nil {
		ls.mu.Lock()
		ls.status.Phase = "done"
		ls.status.LastError = fmt.Sprintf("MEDIA_ROOT %s unavailable: %v", root, err)
		ls.mu.Unlock()
		return
	}

	roots := []string{root}
	if len(cfg.MediaSubfolders) > 0 {
		roots = make([]string, 0, len(cfg.MediaSubfolders))
		for _, sub := range cfg.MediaSubfolders {
			if !shouldSkipMediaDir(sub) {
				roots = append(roots, filepath.Join(root, sub))
			}
		}
	}

	// Phase 1: Fast Walk — discover all video files & skip recycle/hidden/cache directories
	candidates := make([]scanCandidate, 0, 256)
	seen := make(map[string]struct{}, 256)
	for _, r := range roots {
		if _, err := os.Stat(r); err != nil {
			continue
		}
		_ = filepath.WalkDir(r, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != r && shouldSkipMediaDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if !mediaVideoExtensions[ext] {
				return nil
			}
			info, infoErr := d.Info()
			if infoErr != nil {
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = d.Name()
			}
			slashRel := filepath.ToSlash(rel)
			folder := ""
			if parts := strings.Split(slashRel, "/"); len(parts) > 1 {
				folder = parts[0]
			}
			seen[path] = struct{}{}
			candidates = append(candidates, scanCandidate{
				path:      path,
				relPath:   slashRel,
				folder:    folder,
				sizeBytes: info.Size(),
				mtimeUnix: info.ModTime().Unix(),
				modTime:   info.ModTime().UTC(),
			})
			return nil
		})
	}

	// Preload existing library_items + media_files for O(1) incremental diffing
	existingItems, _ := ls.store.ListLibraryItems(ctx, "all", "", 50000)
	existingByPath := make(map[string]CinemaLibraryItem, len(existingItems))
	for _, it := range existingItems {
		if it.FilePath != "" {
			existingByPath[it.FilePath] = it
		}
	}
	defaultProfile, _ := ls.store.GetDefaultTranscodeProfile(ctx)

	ls.mu.Lock()
	ls.status.Phase = "scanning"
	ls.status.Total = len(candidates)
	ls.mu.Unlock()
	ls.emitProgress(true)

	// Deduplicated TMDB metadata cache shared across workers (singleflight per movie/show title)
	type metaFuture struct {
		done chan struct{}
		val  *tmdbTitleMeta
	}
	var metaMu sync.Mutex
	metaFlights := make(map[string]*metaFuture)

	resolveTMDBMeta := func(wCtx context.Context, mediaType, title string, year int) *tmdbTitleMeta {
		if ls.catalog == nil || !ls.catalog.Configured(wCtx) || strings.TrimSpace(title) == "" {
			return nil
		}
		key := fmt.Sprintf("%s:%s:%d", mediaType, strings.ToLower(strings.TrimSpace(title)), year)
		metaMu.Lock()
		if fut, ok := metaFlights[key]; ok {
			metaMu.Unlock()
			select {
			case <-fut.done:
				return fut.val
			case <-wCtx.Done():
				return nil
			}
		}
		fut := &metaFuture{done: make(chan struct{})}
		metaFlights[key] = fut
		metaMu.Unlock()

		var res *tmdbTitleMeta
		if sr, err := ls.catalog.Search(wCtx, title, mediaType, 1); err == nil && sr != nil && len(sr.Items) > 0 {
			best := sr.Items[0]
			if year > 0 {
				for _, cand := range sr.Items {
					if cand.Year == year {
						best = cand
						break
					}
				}
			}
			res = &tmdbTitleMeta{
				tmdbID:      best.TMDBID,
				title:       best.Title,
				year:        best.Year,
				posterURL:   best.PosterURL,
				backdropURL: best.BackdropURL,
				overview:    best.Overview,
				voteAverage: best.VoteAverage,
			}
			// Fetch Details (cached in DiscoverCacheManager!) to persist canonical genres_json
			if best.TMDBID > 0 {
				var det *TitleDetails
				if ls.discoverCache != nil {
					det, _ = ls.discoverCache.Details(wCtx, mediaType, best.TMDBID)
				} else {
					det, _ = ls.catalog.Details(wCtx, mediaType, best.TMDBID)
				}
				if det != nil {
					if det.PosterURL != "" {
						res.posterURL = det.PosterURL
					}
					if det.BackdropURL != "" {
						res.backdropURL = det.BackdropURL
					}
					if det.Overview != "" {
						res.overview = det.Overview
					}
					if det.VoteAverage > 0 {
						res.voteAverage = det.VoteAverage
					}
					for _, g := range det.Genres {
						if g.Name != "" {
							res.genres = append(res.genres, g.Name)
						}
					}
					res.certification = det.Certification
					res.collectionID = det.CollectionID
					res.collectionName = det.CollectionName
					res.trailerKey = det.TrailerKey
					res.director = det.Director
					res.cast = det.Cast
					res.similar = det.Similar
				}
			}
		}
		fut.val = res
		close(fut.done)
		return res
	}

	// Phase 2: Concurrent worker pool (default 4 workers)
	workerCount := ls.workers
	if workerCount < 1 {
		workerCount = 4
	}
	jobsCh := make(chan scanCandidate, workerCount*2)
	var wg sync.WaitGroup
	var scannedCtr, skippedCtr, addedCtr, updatedCtr, failedCtr, moviesCtr, tvCtr atomic.Int64
	syncCounts := func(currentItem string) {
		ls.mu.Lock()
		ls.status.Scanned = int(scannedCtr.Load())
		ls.status.Skipped = int(skippedCtr.Load())
		ls.status.Added = int(addedCtr.Load())
		ls.status.Updated = int(updatedCtr.Load())
		ls.status.Failed = int(failedCtr.Load())
		ls.status.MoviesCount = int(moviesCtr.Load())
		ls.status.TVCount = int(tvCtr.Load())
		if currentItem != "" {
			ls.status.CurrentItem = currentItem
		}
		ls.mu.Unlock()
	}

	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for cand := range jobsCh {
				if ctx.Err() != nil {
					return
				}
				mediaType, title, year, season, ep := inferMediaFromPath(cand.relPath)
				if mediaType == "tv" {
					tvCtr.Add(1)
				} else {
					moviesCtr.Add(1)
				}

				existingItem, hasExisting := existingByPath[cand.path]
				if !force && hasExisting && existingItem.SizeBytes == cand.sizeBytes {
					// Fast incremental skip when file_path & size_bytes unchanged and already enriched
					if existingItem.VideoCodec != "" && (len(existingItem.Genres) > 0 || !ls.catalog.Configured(ctx)) {
						skippedCtr.Add(1)
						scannedCtr.Add(1)
						syncCounts(title)
						ls.emitProgress(false)
						continue
					}
				}

				// Reuse existing MediaFile ffprobe if size & mtime unchanged (unless force)
				var probe *ProbeResult
				var existingMF *MediaFile
				if mf, err := ls.store.GetMediaFileByPath(ctx, cand.path); err == nil && mf != nil {
					existingMF = mf
					if !force && mf.SizeBytes == cand.sizeBytes && mf.MtimeUnix == cand.mtimeUnix && mf.VideoCodec != "" {
						probe = &ProbeResult{
							Container:      mf.Container,
							SizeBytes:      mf.SizeBytes,
							DurationSec:    mf.DurationSec,
							VideoCodec:     mf.VideoCodec,
							VideoProfile:   mf.VideoProfile,
							Width:          mf.Width,
							Height:         mf.Height,
							HDR:            mf.HDR,
							AudioCodec:     mf.AudioCodec,
							AudioProfile:   mf.AudioProfile,
							AudioChannels:  mf.AudioChannels,
							AudioDefaultOK: mf.AudioDefaultOK,
							AudioStreams:   mf.AudioStreams,
							RawJSON:        mf.ProbeJSON,
						}
					}
				}
				if probe == nil && ls.engine != nil {
					if pRes, err := ls.engine.ProbeFile(ctx, cand.path); err == nil && pRes != nil {
						probe = pRes
					}
				}

				// Upsert into core.media_files so transcoder/audit stay 100% in sync
				fileID := ""
				if existingMF != nil {
					fileID = existingMF.ID
				}
				if probe != nil {
					mf := &MediaFile{
						ID:             fileID,
						FilePath:       cand.path,
						RelPath:        cand.relPath,
						LibraryFolder:  cand.folder,
						FileName:       filepath.Base(cand.path),
						Container:      probe.Container,
						SizeBytes:      cand.sizeBytes,
						MtimeUnix:      cand.mtimeUnix,
						DurationSec:    probe.DurationSec,
						VideoCodec:     probe.VideoCodec,
						VideoProfile:   probe.VideoProfile,
						Width:          probe.Width,
						Height:         probe.Height,
						HDR:            probe.HDR,
						AudioCodec:     probe.AudioCodec,
						AudioProfile:   probe.AudioProfile,
						AudioChannels:  probe.AudioChannels,
						AudioDefaultOK: probe.AudioDefaultOK,
						AudioStreams:   probe.AudioStreams,
						ProbeJSON:      probe.RawJSON,
						LastScannedAt:  time.Now().UTC(),
					}
					flags, needs := ComputeComplianceFlags(mf, defaultProfile)
					mf.ComplianceFlags = flags
					mf.NeedsTranscode = needs
					if err := ls.store.UpsertMediaFile(ctx, mf); err == nil {
						fileID = mf.ID
					}
				}

				// Deduplicated TMDB metadata + genres_json enrichment
				meta := resolveTMDBMeta(ctx, mediaType, title, year)
				finalTitle := title
				finalYear := year
				tmdbID := 0
				posterURL, backdropURL, overview := "", "", ""
				voteAvg := 0.0
				certification, collectionName := "", ""
				collectionID := 0
				trailerKey, director := "", ""
				var genres []string
				var cast []CastMember
				var similar []DiscoverItem
				if meta != nil {
					tmdbID = meta.tmdbID
					if meta.title != "" {
						finalTitle = meta.title
					}
					if finalYear == 0 && meta.year > 0 {
						finalYear = meta.year
					}
					posterURL = meta.posterURL
					backdropURL = meta.backdropURL
					overview = meta.overview
					voteAvg = meta.voteAverage
					genres = append([]string(nil), meta.genres...)
					certification = meta.certification
					collectionID = meta.collectionID
					collectionName = meta.collectionName
					trailerKey = meta.trailerKey
					director = meta.director
					cast = append([]CastMember(nil), meta.cast...)
					similar = append([]DiscoverItem(nil), meta.similar...)
				}

				item := &CinemaLibraryItem{
					MediaType:      mediaType,
					TMDBID:         tmdbID,
					Title:          finalTitle,
					SortTitle:      strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(finalTitle, "The "), "A ")),
					Year:           finalYear,
					Overview:       overview,
					PosterURL:      posterURL,
					BackdropURL:    backdropURL,
					VoteAverage:    voteAvg,
					Genres:         genres,
					Certification:  certification,
					CollectionID:   collectionID,
					CollectionName: collectionName,
					TrailerKey:     trailerKey,
					Director:      director,
					Cast:          cast,
					Similar:       similar,
					SeasonNumber:  season,
					EpisodeNumber: ep,
					FileID:        fileID,
					FilePath:      cand.path,
					SizeBytes:     cand.sizeBytes,
					AddedAt:       cand.modTime,
				}
				if probe != nil {
					item.DurationSec = probe.DurationSec
					item.VideoCodec = probe.VideoCodec
					item.Width = probe.Width
					item.Height = probe.Height
					item.HDR = probe.HDR
					item.AudioCodec = probe.AudioCodec
					item.AudioChannels = probe.AudioChannels
				}

				if err := ls.store.UpsertLibraryItem(ctx, item); err != nil {
					failedCtr.Add(1)
					ls.logger.Warn("library scanner upsert failed", "path", cand.path, "err", err)
				} else if hasExisting {
					updatedCtr.Add(1)
				} else {
					addedCtr.Add(1)
				}

				scannedCtr.Add(1)
				syncCounts(finalTitle)
				ls.emitProgress(false)
			}
		}()
	}

	for _, cand := range candidates {
		select {
		case <-ctx.Done():
			break
		case jobsCh <- cand:
		}
	}
	close(jobsCh)
	wg.Wait()
	syncCounts("")

	// Phase 3: Finalize — prune deleted files when walk wasn't cancelled
	if ctx.Err() == nil {
		ls.mu.Lock()
		ls.status.Phase = "finalizing"
		ls.mu.Unlock()
		ls.emitProgress(true)

		_, _ = ls.store.DeleteMissingLibraryItems(ctx, seen)
		_, _ = ls.store.DeleteMissingMediaFiles(ctx, seen)
	}
}
