package domain

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
	"github.com/jaymart1983/media/internal/usenet"
)

// CinemaPipeline coordinates 100% native Newznab + Built-in Go Usenet NNTP downloads,
// auto-retry with blocklisting, atomic /downloads -> /temp -> /media post-processing,
// Future Watchlist auto-grabbing, local library indexing into core.library_items & core.media_files,
// and Ready-to-Watch notifications.
type CinemaPipeline struct {
	store            Store
	resolver         *SettingsResolver
	catalog          CatalogProvider
	newznab          *NewznabClient
	usenetMgr        *usenet.Manager
	engine           TranscodeEngine
	broker           *sse.Broker
	notifySvc        *notify.Service
	logger           *slog.Logger
	onLibraryUpdated func()

	mu       sync.Mutex
	indexing bool
	postBusy map[string]bool
}

// NewCinemaPipeline constructs the 100% native acquisition & library pipeline.
func NewCinemaPipeline(
	store Store,
	resolver *SettingsResolver,
	catalog CatalogProvider,
	newznab *NewznabClient,
	engine TranscodeEngine,
	broker *sse.Broker,
	notifySvc *notify.Service,
	logger *slog.Logger,
) *CinemaPipeline {
	if logger == nil {
		logger = slog.Default()
	}
	return &CinemaPipeline{
		store:     store,
		resolver:  resolver,
		catalog:   catalog,
		newznab:   newznab,
		engine:    engine,
		broker:    broker,
		notifySvc: notifySvc,
		logger:    logger,
		postBusy:  make(map[string]bool),
	}
}

// SetUsenetManager attaches the built-in native Go Usenet downloader to CinemaPipeline.
func (p *CinemaPipeline) SetUsenetManager(mgr *usenet.Manager) {
	p.usenetMgr = mgr
}

// SetOnLibraryUpdated registers a callback invoked after a newly imported media file is indexed.
func (p *CinemaPipeline) SetOnLibraryUpdated(fn func()) {
	p.onLibraryUpdated = fn
}

func (p *CinemaPipeline) broadcast(eventType string, data any) {
	if p.broker != nil {
		p.broker.Broadcast(sse.Event{Type: eventType, Data: data})
	}
}

// Start reconciles any orphaned pre-native legacy download activities on startup.
func (p *CinemaPipeline) Start(ctx context.Context) {
	p.ReconcileOrphanedActivities(ctx)
}

func isLegacyPreNativeIndexer(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "radarr", "sonarr", "nzbget":
		return true
	default:
		return false
	}
}

func isActivityActiveStage(stage string) bool {
	switch strings.ToLower(strings.TrimSpace(stage)) {
	case "ready", "failed", "cancelled":
		return false
	default:
		return true
	}
}

// ReconcileOrphanedActivities cleans up any legacy pre-native active download_activities
// (from radarr/sonarr/nzbget) so orphaned jobs can never stay stuck in the UI or cross-ref index.
func (p *CinemaPipeline) ReconcileOrphanedActivities(ctx context.Context) int {
	acts, err := p.store.ListDownloadActivities(ctx, 200)
	if err != nil || len(acts) == 0 {
		return 0
	}
	cleaned := 0
	for _, a := range acts {
		if !isLegacyPreNativeIndexer(a.IndexerName) || !isActivityActiveStage(a.Stage) {
			continue
		}
		if err := p.store.DeleteDownloadActivity(ctx, a.ID); err == nil {
			cleaned++
			p.broadcast("activity.deleted", map[string]any{
				"id":    a.ID,
				"stage": "cancelled",
			})
		}
	}
	if cleaned > 0 && p.logger != nil {
		p.logger.Info("cleaned up orphaned pre-native download activities", "count", cleaned)
	}
	return cleaned
}

// DismissActivity cancels any linked active native Usenet job, removes the activity record,
// and broadcasts an SSE deletion event so all open tabs clear it immediately.
func (p *CinemaPipeline) DismissActivity(ctx context.Context, id string) error {
	if p.usenetMgr != nil {
		if jobs, err := p.store.ListUsenetJobs(ctx, 100); err == nil {
			for _, j := range jobs {
				if j.ActivityID == id && j.Status != usenet.StatusCompleted && j.Status != usenet.StatusFailed && j.Status != usenet.StatusCancelled {
					_, _ = p.usenetMgr.CancelJob(ctx, j.ID)
				}
			}
		}
	}
	if err := p.store.DeleteDownloadActivity(ctx, id); err != nil {
		return err
	}
	p.broadcast("activity.deleted", map[string]any{
		"id":    id,
		"stage": "cancelled",
	})
	return nil
}

// StartDownload triggers a non-blocking download pipeline using 100% native Newznab + Built-in Go Usenet NNTP.
func (p *CinemaPipeline) StartDownload(ctx context.Context, in RequestTitleInput, userID string) (*DownloadActivity, error) {
	act := &DownloadActivity{
		ID:          uuid.NewString(),
		UserID:      userID,
		TMDBID:      in.TMDBID,
		MediaType:   in.MediaType,
		Title:       in.Title,
		Year:        in.Year,
		PosterURL:   in.PosterURL,
		Stage:       "searching",
		ProgressPct: 5,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	if err := p.store.CreateDownloadActivity(ctx, act); err != nil {
		return nil, err
	}
	_ = p.store.RecordActivity(ctx, &ActivityLogEntry{
		UserID:     userID,
		ActionType: ActivityDownloadQueued,
		MediaType:  in.MediaType,
		Title:      in.Title,
		TMDBID:     in.TMDBID,
		Summary:    fmt.Sprintf("Queued download for %s", in.Title),
		Details: map[string]any{
			"activity_id":    act.ID,
			"season_number":  in.SeasonNumber,
			"episode_number": in.EpisodeNumber,
		},
	})
	p.broadcast("activity.updated", act)

	actCopy := *act
	go p.executeGrab(context.Background(), &actCopy, in)
	return act, nil
}

// GrabReleaseInput describes a manual 1-click grab from Interactive NZB Release Picker.
type GrabReleaseInput struct {
	Title         string
	ReleaseTitle  string
	NZBURL        string
	IndexerName   string
	MediaType     string
	Category      string
	TMDBID        int
	Year          int
	PosterURL     string
	SeasonNumber  int
	EpisodeNumber int
	UserID        string
}

// GrabSpecificRelease routes a chosen NZB release exclusively through the Built-in Native Go Usenet Engine.
func (p *CinemaPipeline) GrabSpecificRelease(ctx context.Context, in GrabReleaseInput) (*DownloadActivity, *usenet.Job, error) {
	cat := strings.TrimSpace(in.Category)
	if cat == "" {
		if in.MediaType == "tv" {
			cat = "TV"
		} else {
			cat = "Movies"
		}
	}
	act := &DownloadActivity{
		ID:          uuid.NewString(),
		UserID:      in.UserID,
		TMDBID:      in.TMDBID,
		MediaType:   in.MediaType,
		Title:       in.Title,
		Year:        in.Year,
		PosterURL:   in.PosterURL,
		Stage:       "downloading",
		ProgressPct: 5,
		NZBName:     in.ReleaseTitle,
		IndexerName: in.IndexerName,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	if err := p.store.CreateDownloadActivity(ctx, act); err != nil {
		return nil, nil, err
	}

	if p.usenetMgr == nil || p.usenetMgr.Pool().ServerCount() == 0 {
		err := fmt.Errorf("no Usenet NNTP server configured — add one under Downloads -> Usenet Servers & Indexers")
		act.Stage = "failed"
		act.ErrorMessage = err.Error()
		_ = p.store.UpdateDownloadActivity(ctx, act)
		p.broadcast("activity.updated", act)
		return act, nil, err
	}

	job, err := p.usenetMgr.EnqueueNZBURL(ctx, &usenet.Job{
		Title:         in.Title,
		ReleaseTitle:  in.ReleaseTitle,
		Category:      cat,
		MediaType:     in.MediaType,
		TMDBID:        in.TMDBID,
		SeasonNumber:  in.SeasonNumber,
		EpisodeNumber: in.EpisodeNumber,
		ActivityID:    act.ID,
		IndexerName:   in.IndexerName,
	}, in.NZBURL)
	if err != nil {
		act.Stage = "failed"
		act.ErrorMessage = err.Error()
		_ = p.store.UpdateDownloadActivity(ctx, act)
		p.broadcast("activity.updated", act)
		return act, nil, err
	}
	_ = p.store.RecordActivity(ctx, &ActivityLogEntry{
		UserID:     in.UserID,
		ActionType: ActivityDownloadQueued,
		MediaType:  in.MediaType,
		Title:      in.Title,
		TMDBID:     in.TMDBID,
		Summary:    fmt.Sprintf("Queued NZB download for %s", in.Title),
		Details: map[string]any{
			"activity_id":   act.ID,
			"release_title": in.ReleaseTitle,
			"indexer":       in.IndexerName,
		},
	})
	p.broadcast("activity.updated", act)
	return act, job, nil
}

func (p *CinemaPipeline) executeGrab(ctx context.Context, act *DownloadActivity, in RequestTitleInput) {
	prof, _ := p.store.GetDefaultQualityProfile(ctx)
	blEntries, _ := p.store.ListReleaseBlocklist(ctx, 500)

	candidates, err := p.newznab.SearchInteractive(ctx, InteractiveSearchParams{
		Query:     strings.TrimSpace(act.Title),
		Year:      act.Year,
		MediaType: act.MediaType,
		TMDBID:    act.TMDBID,
		Season:    in.SeasonNumber,
		Episode:   in.EpisodeNumber,
	}, prof, blEntries, act.BlacklistedReleases)

	var best *InteractiveRelease
	if err == nil {
		for i := range candidates {
			if !candidates[i].Rejected && !candidates[i].IsBlocklisted {
				best = &candidates[i]
				break
			}
		}
	}

	if best != nil {
		cat := "Movies"
		if act.MediaType == "tv" {
			cat = "TV"
		}
		if p.usenetMgr == nil || p.usenetMgr.Pool().ServerCount() == 0 {
			act.Stage = "failed"
			act.ErrorMessage = "No Usenet NNTP server configured — add one under Downloads -> Usenet Servers & Indexers."
			_ = p.store.UpdateDownloadActivity(ctx, act)
			p.broadcast("activity.updated", act)
			return
		}
		_, enqErr := p.usenetMgr.EnqueueNZBURL(ctx, &usenet.Job{
			Title:         act.Title,
			ReleaseTitle:  best.Title,
			Category:      cat,
			MediaType:     act.MediaType,
			TMDBID:        act.TMDBID,
			SeasonNumber:  in.SeasonNumber,
			EpisodeNumber: in.EpisodeNumber,
			ActivityID:    act.ID,
			IndexerName:   best.IndexerName,
		}, best.NZBURL)
		if enqErr == nil {
			act.Stage = "downloading"
			act.ProgressPct = 10
			act.NZBName = best.Title
			act.IndexerName = best.IndexerName
			act.ErrorMessage = ""
			_ = p.store.UpdateDownloadActivity(ctx, act)
			p.broadcast("activity.updated", act)
			return
		}
		err = enqErr
	}

	act.Stage = "failed"
	if err != nil {
		act.ErrorMessage = err.Error()
	} else {
		act.ErrorMessage = "No Usenet releases found on configured Newznab indexers yet"
	}
	_ = p.store.UpdateDownloadActivity(ctx, act)
	p.broadcast("activity.updated", act)
}

// HandleUsenetJobProgress syncs native Usenet download progress into DownloadActivity + SSE.
func (p *CinemaPipeline) HandleUsenetJobProgress(job *usenet.Job) {
	if job == nil || job.ActivityID == "" {
		return
	}
	ctx := context.Background()
	act, err := p.store.GetDownloadActivity(ctx, job.ActivityID)
	if err != nil || act == nil {
		return
	}
	stage := "downloading"
	switch job.Status {
	case usenet.StatusVerifying, usenet.StatusUnpacking:
		stage = "unpacking"
	case usenet.StatusPostprocessing:
		stage = "transcoding"
	}
	act.Stage = stage
	act.ProgressPct = job.ComputeProgress()
	act.SpeedBPS = job.SpeedBPS
	act.ETASeconds = job.ETASec
	_ = p.store.UpdateDownloadActivity(ctx, act)
	p.broadcast("activity.updated", act)
}

// HandleUsenetJobCompleted runs QSV 5.1 / mkvpropedit / atomic move / library index / Ready notification.
func (p *CinemaPipeline) HandleUsenetJobCompleted(ctx context.Context, job *usenet.Job, pp *usenet.PostProcessResult) error {
	if job == nil || pp == nil {
		return nil
	}
	var act *DownloadActivity
	if job.ActivityID != "" {
		act, _ = p.store.GetDownloadActivity(ctx, job.ActivityID)
	}
	if act == nil {
		act = &DownloadActivity{
			ID:          uuid.NewString(),
			TMDBID:      job.TMDBID,
			MediaType:   job.MediaType,
			Title:       job.Title,
			Stage:       "transcoding",
			ProgressPct: 75,
			NZBName:     job.ReleaseTitle,
			IndexerName: job.IndexerName,
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
		}
		if act.MediaType != "tv" {
			act.MediaType = "movie"
		}
		_ = p.store.CreateDownloadActivity(ctx, act)
	}

	finalPath := p.postProcessCompletedDownloadWithHint(ctx, *act, pp.WorkDir, pp.PrimaryVideo, job.SeasonNumber, job.EpisodeNumber)
	if finalPath != "" {
		job.OutputPath = finalPath
		_ = p.store.RecordActivity(ctx, &ActivityLogEntry{
			UserID:     act.UserID,
			ActionType: ActivityDownloadCompleted,
			MediaType:  act.MediaType,
			Title:      act.Title,
			TMDBID:     act.TMDBID,
			Summary:    fmt.Sprintf("Download completed for %s", act.Title),
			Details: map[string]any{
				"job_id":        job.ID,
				"release_title": job.ReleaseTitle,
				"indexer":       job.IndexerName,
				"output_path":   finalPath,
			},
		})
	}
	return nil
}

// HandleUsenetJobFailed auto-blocklists the failed NZB release and retries the next best release.
func (p *CinemaPipeline) HandleUsenetJobFailed(ctx context.Context, job *usenet.Job, reason string) {
	if job == nil {
		return
	}
	relTitle := job.ReleaseTitle
	if relTitle == "" {
		relTitle = job.Title
	}
	if relTitle != "" {
		_ = p.store.AddReleaseBlocklist(ctx, &ReleaseBlocklistEntry{
			MediaType:    job.MediaType,
			TMDBID:       job.TMDBID,
			Season:       job.SeasonNumber,
			Episode:      job.EpisodeNumber,
			ReleaseTitle: relTitle,
			IndexerName:  job.IndexerName,
			Reason:       reason,
		})
	}
	if job.ActivityID == "" {
		return
	}
	act, err := p.store.GetDownloadActivity(ctx, job.ActivityID)
	if err != nil || act == nil {
		return
	}
	if relTitle != "" {
		act.BlacklistedReleases = append(act.BlacklistedReleases, relTitle)
	}
	if act.RetryCount < 3 && (act.TMDBID > 0 || act.Title != "") {
		act.RetryCount++
		act.Stage = "searching"
		act.ProgressPct = 5
		act.SpeedBPS = 0
		act.ETASeconds = 0
		act.ErrorMessage = fmt.Sprintf("Previous NZB failed (%s); blocklisted & retrying #%d", reason, act.RetryCount)
		_ = p.store.UpdateDownloadActivity(ctx, act)
		p.broadcast("activity.updated", act)
		go p.executeGrab(context.Background(), act, RequestTitleInput{
			TMDBID:        act.TMDBID,
			MediaType:     act.MediaType,
			Title:         act.Title,
			Year:          act.Year,
			PosterURL:     act.PosterURL,
			SeasonNumber:  job.SeasonNumber,
			EpisodeNumber: job.EpisodeNumber,
		})
		return
	}

	act.Stage = "failed"
	act.SpeedBPS = 0
	act.ETASeconds = 0
	act.ErrorMessage = "Usenet download failed: " + reason
	_ = p.store.UpdateDownloadActivity(ctx, act)
	p.broadcast("activity.updated", act)
}

func (p *CinemaPipeline) postProcessCompletedDownloadWithHint(ctx context.Context, act DownloadActivity, destDir string, hintedVideo string, hintedSeason int, hintedEpisode int) string {
	defer func() {
		p.mu.Lock()
		delete(p.postBusy, act.ID)
		p.mu.Unlock()
	}()

	cfg := p.resolver.Resolve(ctx)
	dlRoot := cfg.DownloadsRoot
	if dlRoot == "" {
		dlRoot = "/downloads"
	}

	mainFile := hintedVideo
	searchDir := destDir
	if mainFile == "" || !pathExists(mainFile) {
		baseName := filepath.Base(destDir)
		catSub := "movies"
		if act.MediaType == "tv" {
			catSub = "tv"
		}
		candidates := []string{
			destDir,
			filepath.Join(dlRoot, "completed", catSub, baseName),
			filepath.Join(dlRoot, "completed", baseName),
			filepath.Join(dlRoot, baseName),
			filepath.Join(dlRoot, "completed", catSub),
			filepath.Join(dlRoot, "completed"),
			dlRoot,
		}
		searchDir = ""
		for _, cand := range candidates {
			if cand != "" && pathExists(cand) {
				if findLargestVideoFile(cand) != "" {
					searchDir = cand
					break
				}
			}
		}
		if searchDir == "" {
			searchDir = dlRoot
		}
		mainFile = findLargestVideoFile(searchDir)
	}
	if mainFile == "" {
		act.Stage = "failed"
		act.ErrorMessage = "No playable video file found in completed download directory " + searchDir
		_ = p.store.UpdateDownloadActivity(ctx, &act)
		p.broadcast("activity.updated", &act)
		return ""
	}

	// Stage: transcoding / 5.1 audio / subtitle header hygiene
	act.Stage = "transcoding"
	act.ProgressPct = 75
	_ = p.store.UpdateDownloadActivity(ctx, &act)
	p.broadcast("activity.updated", &act)

	prof, _ := p.store.GetDefaultTranscodeProfile(ctx)
	probe, _ := p.engine.ProbeFile(ctx, mainFile)
	workingFile := mainFile
	if probe != nil {
		info, _ := os.Stat(mainFile)
		sz := int64(0)
		if info != nil {
			sz = info.Size()
		}
		mf := &MediaFile{
			FilePath:       mainFile,
			FileName:       filepath.Base(mainFile),
			SizeBytes:      sz,
			DurationSec:    probe.DurationSec,
			VideoCodec:     probe.VideoCodec,
			AudioCodec:     probe.AudioCodec,
			AudioProfile:   probe.AudioProfile,
			AudioChannels:  probe.AudioChannels,
			AudioDefaultOK: probe.AudioDefaultOK,
			AudioStreams:   probe.AudioStreams,
			ProbeJSON:      probe.RawJSON,
		}
		caps := p.engine.Capabilities(ctx)
		plan := p.engine.EvaluateFile(mf, prof, caps)
		if plan.NeedsWork && caps.FFmpegAvailable {
			tempJob := &TranscodeJob{ID: uuid.NewString(), FilePath: mainFile, Mode: JobModeExecute}
			if outcome, err := p.engine.Execute(ctx, tempJob, mf, prof, nil); err == nil && outcome != nil && outcome.OutputPath != "" {
				workingFile = outcome.OutputPath
				if outcome.UpdatedProbe != nil {
					probe = outcome.UpdatedProbe
				}
			}
		}
		if len(probe.SubtitleStreams) > 0 && strings.EqualFold(filepath.Ext(workingFile), ".mkv") {
			_, _ = FixMKVSubtitleFlags(ctx, "mkvpropedit", workingFile, probe.SubtitleStreams)
		}
	}

	// Stage: clean rename & atomic move into /media/Movies/... or /media/TV/...
	act.Stage = "moving"
	act.ProgressPct = 92
	_ = p.store.UpdateDownloadActivity(ctx, &act)
	p.broadcast("activity.updated", &act)

	mediaRoot := cfg.MediaRoot
	if mediaRoot == "" {
		mediaRoot = "/media"
	}
	ext := filepath.Ext(workingFile)
	if ext == "" {
		ext = ".mkv"
	}
	safeTitle := sanitizeFilename(act.Title)
	var finalPath string
	seasonNum, epNum := 0, 0
	if act.MediaType == "tv" {
		seasonNum, epNum = parseSeasonEpisode(filepath.Base(workingFile))
		if seasonNum == 0 && act.NZBName != "" {
			seasonNum, epNum = parseSeasonEpisode(act.NZBName)
		}
		if seasonNum == 0 && hintedSeason > 0 {
			seasonNum = hintedSeason
		}
		if epNum == 0 && hintedEpisode > 0 {
			epNum = hintedEpisode
		}
		if seasonNum == 0 {
			seasonNum = 1
		}
		if epNum == 0 {
			epNum = 1
		}
		finalDir := filepath.Join(mediaRoot, "TV", safeTitle, fmt.Sprintf("Season %02d", seasonNum))
		_ = os.MkdirAll(finalDir, 0o755)
		finalPath = filepath.Join(finalDir, fmt.Sprintf("%s - S%02dE%02d%s", safeTitle, seasonNum, epNum, ext))
	} else {
		folderName := safeTitle
		if act.Year > 0 {
			folderName = fmt.Sprintf("%s (%d)", safeTitle, act.Year)
		}
		finalDir := filepath.Join(mediaRoot, "Movies", folderName)
		_ = os.MkdirAll(finalDir, 0o755)
		finalPath = filepath.Join(finalDir, folderName+ext)
	}

	if err := atomicReplaceMediaFile(workingFile, workingFile, finalPath, false); err != nil {
		act.Stage = "failed"
		act.ErrorMessage = "Atomic move to library failed: " + err.Error()
		_ = p.store.UpdateDownloadActivity(ctx, &act)
		p.broadcast("activity.updated", &act)
		return ""
	}
	if workingFile != mainFile {
		_ = os.Remove(mainFile)
	}

	// Index natively into core.media_files & core.library_items and invalidate cross-ref cache
	fileID := ""
	if probe != nil {
		info, _ := os.Stat(finalPath)
		sz := probe.SizeBytes
		mtime := time.Now().UTC().Unix()
		if info != nil {
			sz = info.Size()
			mtime = info.ModTime().Unix()
		}
		relPath, _ := filepath.Rel(mediaRoot, finalPath)
		folder := ""
		if parts := strings.Split(filepath.ToSlash(relPath), "/"); len(parts) > 1 {
			folder = parts[0]
		}
		mf := &MediaFile{
			FilePath:       finalPath,
			RelPath:        filepath.ToSlash(relPath),
			LibraryFolder:  folder,
			FileName:       filepath.Base(finalPath),
			Container:      probe.Container,
			SizeBytes:      sz,
			MtimeUnix:      mtime,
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
		flags, needs := ComputeComplianceFlags(mf, prof)
		mf.ComplianceFlags = flags
		mf.NeedsTranscode = needs
		if err := p.store.UpsertMediaFile(ctx, mf); err == nil {
			fileID = mf.ID
		}
	}
	libItem := p.buildLibraryItem(ctx, act.MediaType, act.TMDBID, act.Title, act.Year, seasonNum, epNum, finalPath, probe)
	libItem.FileID = fileID
	_ = p.store.UpsertLibraryItem(ctx, libItem)

	if p.onLibraryUpdated != nil {
		p.onLibraryUpdated()
	}

	// Mark watchlist item ready if present
	if wl, err := p.store.ListWatchlistItems(ctx, "all"); err == nil {
		for _, w := range wl {
			if w.TMDBID == act.TMDBID && w.MediaType == act.MediaType {
				w.Status = "ready"
				w.LibraryItemID = libItem.ID
				w.LastNote = "Ready to watch!"
				_ = p.store.UpsertWatchlistItem(ctx, &w)
			}
		}
	}

	// Stage: ready! Broadcast SSE toast + push/in-app notification
	act.Stage = "ready"
	act.ProgressPct = 100
	act.SpeedBPS = 0
	act.ETASeconds = 0
	act.LibraryItemID = libItem.ID
	_ = p.store.UpdateDownloadActivity(ctx, &act)
	p.broadcast("activity.updated", &act)
	p.broadcast("activity.ready", map[string]any{
		"activity_id":     act.ID,
		"library_item_id": libItem.ID,
		"media_type":      act.MediaType,
		"title":           act.Title,
		"poster_url":      libItem.PosterURL,
		"watch_url":       watchLinkForItem(libItem),
	})

	if p.notifySvc != nil && act.UserID != "" {
		p.notifySvc.Send(ctx, notify.Notification{
			UserID:  act.UserID,
			Title:   act.Title + " is ready to watch!",
			Body:    "Download, 5.1 audio & library indexing completed. Tap to watch now.",
			LinkURL: watchLinkForItem(libItem),
			Level:   "ok",
		})
	}
	return finalPath
}

func watchLinkForItem(it *CinemaLibraryItem) string {
	if it == nil {
		return "/"
	}
	if it.MediaType == "tv" {
		return "/tv-shows?play=" + it.ID
	}
	return "/movies?play=" + it.ID
}

// RunWatchlistAutoGrab checks watchlisted Future/ongoing titles whose release date has arrived
// and automatically queues downloads exclusively via Newznab + Built-in Native Go Usenet Engine.
func (p *CinemaPipeline) RunWatchlistAutoGrab(ctx context.Context) (int, error) {
	items, err := p.store.ListWatchlistItems(ctx, "watching")
	if err != nil {
		return 0, err
	}
	prof, _ := p.store.GetDefaultQualityProfile(ctx)
	blEntries, _ := p.store.ListReleaseBlocklist(ctx, 500)
	today := time.Now().UTC().Format("2006-01-02")
	grabbed := 0
	for _, w := range items {
		if !w.AutoDownload {
			continue
		}
		if w.ReleaseDate != "" && w.ReleaseDate > today {
			continue
		}
		now := time.Now().UTC()
		w.LastCheckedAt = &now
		rels, err := p.newznab.SearchInteractive(ctx, InteractiveSearchParams{
			Query:     w.Title,
			Year:      w.Year,
			MediaType: w.MediaType,
			TMDBID:    w.TMDBID,
		}, prof, blEntries, nil)
		var best *InteractiveRelease
		if err == nil {
			for i := range rels {
				if !rels[i].Rejected && !rels[i].IsBlocklisted {
					best = &rels[i]
					break
				}
			}
		}
		if best == nil {
			w.LastNote = "Checked " + today + " — no Usenet release on configured Newznab indexers yet"
			_ = p.store.UpsertWatchlistItem(ctx, &w)
			continue
		}
		w.Status = "downloading"
		w.LastNote = "Auto-grabbed: " + best.Title
		_ = p.store.UpsertWatchlistItem(ctx, &w)
		_, _ = p.StartDownload(ctx, RequestTitleInput{
			TMDBID:    w.TMDBID,
			MediaType: w.MediaType,
			Title:     w.Title,
			Year:      w.Year,
			PosterURL: w.PosterURL,
		}, w.UserID)
		grabbed++
	}
	return grabbed, nil
}

// IndexLocalLibrary walks MEDIA_ROOT, parses Movies and TV episodes, enriches via TMDB metadata/posters,
// and upserts them into core.library_items so Home, TV, and Movies show the real library immediately.
func (p *CinemaPipeline) IndexLocalLibrary(ctx context.Context) (int, error) {
	p.mu.Lock()
	if p.indexing {
		p.mu.Unlock()
		return 0, fmt.Errorf("library index already running")
	}
	p.indexing = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.indexing = false
		p.mu.Unlock()
	}()

	cfg := p.resolver.Resolve(ctx)
	root := cfg.MediaRoot
	if root == "" {
		root = "/media"
	}
	if _, err := os.Stat(root); err != nil {
		return 0, nil
	}

	seen := make(map[string]struct{})
	tmdbCache := make(map[string]*DiscoverItem)
	indexed := 0

	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !mediaVideoExtensions[ext] {
			return nil
		}
		seen[path] = struct{}{}

		rel, _ := filepath.Rel(root, path)
		slashRel := filepath.ToSlash(rel)
		mediaType, title, year, season, ep := inferMediaFromPath(slashRel)

		var probe *ProbeResult
		if existing, err := p.store.GetMediaFileByPath(ctx, path); err == nil && existing != nil {
			probe = &ProbeResult{
				SizeBytes:     existing.SizeBytes,
				DurationSec:   existing.DurationSec,
				VideoCodec:    existing.VideoCodec,
				Width:         existing.Width,
				Height:        existing.Height,
				HDR:           existing.HDR,
				AudioCodec:    existing.AudioCodec,
				AudioChannels: existing.AudioChannels,
			}
		} else if p.engine != nil {
			probe, _ = p.engine.ProbeFile(ctx, path)
		}

		// TMDB artwork/overview enrichment (deduplicated per show/movie title)
		cacheKey := fmt.Sprintf("%s:%s:%d", mediaType, strings.ToLower(title), year)
		meta, hasCached := tmdbCache[cacheKey]
		if !hasCached && p.catalog != nil && p.catalog.Configured(ctx) && title != "" {
			if sr, err := p.catalog.Search(ctx, title, mediaType, 1); err == nil && sr != nil && len(sr.Items) > 0 {
				best := sr.Items[0]
				if year > 0 {
					for _, cand := range sr.Items {
						if cand.Year == year {
							best = cand
							break
						}
					}
				}
				meta = &best
			}
			tmdbCache[cacheKey] = meta
		}

		tmdbID := 0
		posterURL, backdropURL, overview := "", "", ""
		voteAvg := 0.0
		if meta != nil {
			tmdbID = meta.TMDBID
			if meta.Title != "" {
				title = meta.Title
			}
			if year == 0 && meta.Year > 0 {
				year = meta.Year
			}
			posterURL = meta.PosterURL
			backdropURL = meta.BackdropURL
			overview = meta.Overview
			voteAvg = meta.VoteAverage
		}

		item := p.buildLibraryItem(ctx, mediaType, tmdbID, title, year, season, ep, path, probe)
		if posterURL != "" {
			item.PosterURL = posterURL
		}
		if backdropURL != "" {
			item.BackdropURL = backdropURL
		}
		if overview != "" {
			item.Overview = overview
		}
		if voteAvg > 0 {
			item.VoteAverage = voteAvg
		}
		if err := p.store.UpsertLibraryItem(ctx, item); err == nil {
			indexed++
		}
		return nil
	})

	_, _ = p.store.DeleteMissingLibraryItems(ctx, seen)
	p.broadcast("library.updated", map[string]any{"indexed": indexed})
	return indexed, nil
}

func (p *CinemaPipeline) buildLibraryItem(
	ctx context.Context,
	mediaType string,
	tmdbID int,
	title string,
	year int,
	season int,
	episode int,
	filePath string,
	probe *ProbeResult,
) *CinemaLibraryItem {
	info, _ := os.Stat(filePath)
	sz := int64(0)
	addedAt := time.Now().UTC()
	if info != nil {
		sz = info.Size()
		addedAt = info.ModTime().UTC()
	}
	item := &CinemaLibraryItem{
		MediaType:     mediaType,
		TMDBID:        tmdbID,
		Title:         title,
		SortTitle:     strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(title, "The "), "A ")),
		Year:          year,
		SeasonNumber:  season,
		EpisodeNumber: episode,
		FilePath:      filePath,
		SizeBytes:     sz,
		AddedAt:       addedAt,
	}
	if probe != nil {
		if probe.SizeBytes > 0 {
			item.SizeBytes = probe.SizeBytes
		}
		item.DurationSec = probe.DurationSec
		item.VideoCodec = probe.VideoCodec
		item.Width = probe.Width
		item.Height = probe.Height
		item.HDR = probe.HDR
		item.AudioCodec = probe.AudioCodec
		item.AudioChannels = probe.AudioChannels
	}
	if tmdbID > 0 && p.catalog != nil && p.catalog.Configured(ctx) {
		if det, err := p.catalog.Details(ctx, mediaType, tmdbID); err == nil && det != nil {
			if det.PosterURL != "" {
				item.PosterURL = det.PosterURL
			}
			if det.BackdropURL != "" {
				item.BackdropURL = det.BackdropURL
			}
			if det.Overview != "" {
				item.Overview = det.Overview
			}
			item.VoteAverage = det.VoteAverage
			for _, g := range det.Genres {
				item.Genres = append(item.Genres, g.Name)
			}
		}
	}
	return item
}

// GroupTVShows organizes flat TV episode library items into Show -> Seasons -> Episodes.
func GroupTVShows(items []CinemaLibraryItem) []TVShowGroup {
	byShow := make(map[string]*TVShowGroup)
	for _, it := range items {
		if it.MediaType != "tv" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(it.Title))
		if it.TMDBID > 0 {
			key = fmt.Sprintf("tmdb:%d", it.TMDBID)
		}
		grp, ok := byShow[key]
		if !ok {
			grp = &TVShowGroup{
				Key:         key,
				TMDBID:      it.TMDBID,
				Title:       it.Title,
				Year:        it.Year,
				Overview:    it.Overview,
				PosterURL:   it.PosterURL,
				BackdropURL: it.BackdropURL,
				VoteAverage: it.VoteAverage,
				Genres:      it.Genres,
				TrailerKey:  it.TrailerKey,
				Director:    it.Director,
				Cast:        it.Cast,
				Similar:     it.Similar,
				LatestAdded: it.AddedAt,
			}
			byShow[key] = grp
		}
		if grp.TrailerKey == "" && it.TrailerKey != "" {
			grp.TrailerKey = it.TrailerKey
		}
		if grp.Director == "" && it.Director != "" {
			grp.Director = it.Director
		}
		if len(grp.Genres) == 0 && len(it.Genres) > 0 {
			grp.Genres = it.Genres
		}
		if len(grp.Cast) == 0 && len(it.Cast) > 0 {
			grp.Cast = it.Cast
		}
		if len(grp.Similar) == 0 && len(it.Similar) > 0 {
			grp.Similar = it.Similar
		}
		if it.AddedAt.After(grp.LatestAdded) {
			grp.LatestAdded = it.AddedAt
		}
		if grp.PosterURL == "" && it.PosterURL != "" {
			grp.PosterURL = it.PosterURL
		}
		if grp.BackdropURL == "" && it.BackdropURL != "" {
			grp.BackdropURL = it.BackdropURL
		}
		grp.EpisodeCount++

		sNum := it.SeasonNumber
		if sNum <= 0 {
			sNum = 1
		}
		var seasonPtr *TVSeasonGroup
		for i := range grp.Seasons {
			if grp.Seasons[i].SeasonNumber == sNum {
				seasonPtr = &grp.Seasons[i]
				break
			}
		}
		if seasonPtr == nil {
			grp.Seasons = append(grp.Seasons, TVSeasonGroup{SeasonNumber: sNum})
			seasonPtr = &grp.Seasons[len(grp.Seasons)-1]
		}
		seasonPtr.Episodes = append(seasonPtr.Episodes, it)
	}

	out := make([]TVShowGroup, 0, len(byShow))
	for _, g := range byShow {
		sort.Slice(g.Seasons, func(i, j int) bool {
			return g.Seasons[i].SeasonNumber < g.Seasons[j].SeasonNumber
		})
		for i := range g.Seasons {
			sort.Slice(g.Seasons[i].Episodes, func(a, b int) bool {
				return g.Seasons[i].Episodes[a].EpisodeNumber < g.Seasons[i].Episodes[b].EpisodeNumber
			})
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LatestAdded.After(out[j].LatestAdded)
	})
	return out
}

var (
	rxSeasonEp  = regexp.MustCompile(`(?i)S(\d{1,2})E(\d{1,3})`)
	rxAltEp     = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{1,3})\b`)
	rxYearParen = regexp.MustCompile(`\(?((?:19|20)\d{2})\)?`)
	rxJunkTags  = regexp.MustCompile(`(?i)\b(2160p|1080p|720p|480p|4k|uhd|web-?dl|webrip|bluray|bdrip|remux|hevc|x265|h265|x264|h264|ddp5\.?1|eac3|ac3|hdr10?|dv|proper|repack)\b.*$`)
)

func parseSeasonEpisode(name string) (int, int) {
	if m := rxSeasonEp.FindStringSubmatch(name); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e
	}
	if m := rxAltEp.FindStringSubmatch(name); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e
	}
	return 0, 0
}

func inferMediaFromPath(relSlash string) (mediaType, title string, year, season, episode int) {
	parts := strings.Split(relSlash, "/")
	base := strings.TrimSuffix(filepath.Base(relSlash), filepath.Ext(relSlash))
	season, episode = parseSeasonEpisode(base)

	topLower := ""
	if len(parts) > 1 {
		topLower = strings.ToLower(parts[0])
	}
	if season > 0 || episode > 0 || strings.Contains(topLower, "tv") || strings.Contains(topLower, "show") || strings.Contains(topLower, "series") {
		mediaType = "tv"
		if len(parts) >= 3 && (strings.Contains(topLower, "tv") || strings.Contains(topLower, "show")) {
			title = cleanTitleName(parts[1])
		} else {
			cut := rxSeasonEp.Split(base, 2)[0]
			title = cleanTitleName(cut)
		}
		if m := rxYearParen.FindStringSubmatch(title); len(m) == 2 {
			year, _ = strconv.Atoi(m[1])
			title = strings.TrimSpace(strings.ReplaceAll(title, m[0], ""))
		}
		return mediaType, title, year, season, episode
	}

	mediaType = "movie"
	rawName := base
	if len(parts) >= 3 && strings.Contains(topLower, "movie") {
		rawName = parts[1]
	}
	if m := rxYearParen.FindStringSubmatch(rawName); len(m) == 2 {
		year, _ = strconv.Atoi(m[1])
		idx := strings.Index(rawName, m[0])
		if idx > 0 {
			rawName = rawName[:idx]
		}
	}
	title = cleanTitleName(rawName)
	return mediaType, title, year, 0, 0
}

func cleanTitleName(raw string) string {
	s := rxJunkTags.ReplaceAllString(raw, "")
	s = strings.NewReplacer(".", " ", "_", " ", "  ", " ").Replace(s)
	s = strings.Trim(s, " -._[]()")
	if s == "" {
		return strings.TrimSpace(raw)
	}
	return s
}

func sanitizeFilename(name string) string {
	repl := strings.NewReplacer("/", "-", "\\", "-", ":", " -", "*", "", "?", "", "\"", "", "<", "", ">", "", "|", "")
	s := strings.TrimSpace(repl.Replace(name))
	if s == "" {
		return "Untitled"
	}
	return s
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func findLargestVideoFile(dir string) string {
	var bestPath string
	var bestSize int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !mediaVideoExtensions[strings.ToLower(filepath.Ext(d.Name()))] {
			return nil
		}
		if strings.Contains(strings.ToLower(d.Name()), "sample") {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Size() > bestSize {
			bestSize = info.Size()
			bestPath = path
		}
		return nil
	})
	return bestPath
}
