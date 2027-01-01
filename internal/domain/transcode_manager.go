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
	"time"

	"github.com/google/uuid"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

var mediaVideoExtensions = map[string]bool{
	".mkv":  true,
	".mp4":  true,
	".m4v":  true,
	".avi":  true,
	".mov":  true,
	".ts":   true,
	".m2ts": true,
	".wmv":  true,
	".webm": true,
}

// WorkerState describes the current state of the transcode worker pool and library scanner.
type WorkerState struct {
	Paused       bool   `json:"paused"`
	Concurrency  int    `json:"concurrency"`
	ActiveCount  int    `json:"active_count"`
	Scanning     bool   `json:"scanning"`
	ScanScanned  int    `json:"scan_scanned"`
	ScanTotal    int    `json:"scan_total"`
	ScanLastNote string `json:"scan_last_note,omitempty"`
}

// TranscodeManager coordinates library scanning, queued transcode workers, cancellation, and SSE updates.
type TranscodeManager struct {
	store         Store
	resolver      *SettingsResolver
	engine        TranscodeEngine
	broker        *sse.Broker
	logger        *slog.Logger
	onFileUpdated func(file *MediaFile)

	mu          sync.Mutex
	paused      bool
	concurrency int
	activeJobs  map[string]context.CancelFunc
	scanning    bool
	scanScanned int
	scanTotal   int
	scanNote    string
	wakeCh      chan struct{}
}

// NewTranscodeManager builds a TranscodeManager.
func NewTranscodeManager(
	store Store,
	resolver *SettingsResolver,
	engine TranscodeEngine,
	broker *sse.Broker,
	logger *slog.Logger,
) *TranscodeManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &TranscodeManager{
		store:       store,
		resolver:    resolver,
		engine:      engine,
		broker:      broker,
		logger:      logger,
		concurrency: 1,
		activeJobs:  make(map[string]context.CancelFunc),
		wakeCh:      make(chan struct{}, 1),
	}
}

// SetOnFileUpdated registers a native post-transcode callback to sync core.library_items & cross-ref cache.
func (m *TranscodeManager) SetOnFileUpdated(fn func(file *MediaFile)) {
	m.onFileUpdated = fn
}

func (m *TranscodeManager) State() WorkerState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return WorkerState{
		Paused:       m.paused,
		Concurrency:  m.concurrency,
		ActiveCount:  len(m.activeJobs),
		Scanning:     m.scanning,
		ScanScanned:  m.scanScanned,
		ScanTotal:    m.scanTotal,
		ScanLastNote: m.scanNote,
	}
}

func (m *TranscodeManager) SetPaused(paused bool) WorkerState {
	m.mu.Lock()
	m.paused = paused
	m.mu.Unlock()
	if !paused {
		m.Wake()
	}
	st := m.State()
	m.broadcast("transcode.worker_state", st)
	return st
}

func (m *TranscodeManager) SetConcurrency(n int) WorkerState {
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	m.mu.Lock()
	m.concurrency = n
	m.mu.Unlock()
	m.Wake()
	st := m.State()
	m.broadcast("transcode.worker_state", st)
	return st
}

func (m *TranscodeManager) Wake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *TranscodeManager) broadcast(eventType string, data any) {
	if m.broker != nil {
		m.broker.Broadcast(sse.Event{Type: eventType, Data: data})
	}
}

// Start runs the background dispatch loop until ctx is cancelled.
func (m *TranscodeManager) Start(ctx context.Context) {
	cfg := m.resolver.Resolve(ctx)
	m.SetConcurrency(cfg.TranscodeConcurrency)

	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.wakeCh:
				m.dispatchAvailable(ctx)
			case <-ticker.C:
				m.dispatchAvailable(ctx)
			}
		}
	}()
}

func (m *TranscodeManager) dispatchAvailable(ctx context.Context) {
	for {
		m.mu.Lock()
		if m.paused || len(m.activeJobs) >= m.concurrency {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()

		job, err := m.store.NextQueuedTranscodeJob(ctx)
		if err != nil || job == nil {
			return
		}

		now := time.Now().UTC()
		job.Status = JobStatusRunning
		job.StartedAt = &now
		if err := m.store.UpdateTranscodeJob(ctx, job); err != nil {
			return
		}

		jobCtx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		m.activeJobs[job.ID] = cancel
		m.mu.Unlock()

		m.broadcast("transcode.job_updated", job)
		go m.runJob(jobCtx, job, cancel)
	}
}

func (m *TranscodeManager) runJob(ctx context.Context, job *TranscodeJob, cancel context.CancelFunc) {
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.activeJobs, job.ID)
		m.mu.Unlock()
		m.Wake()
		m.broadcast("transcode.worker_state", m.State())
	}()

	var (
		file    *MediaFile
		profile *TranscodeProfile
		err     error
	)
	if job.FileID != "" {
		file, err = m.store.GetMediaFile(ctx, job.FileID)
	}
	if file == nil {
		file, err = m.store.GetMediaFileByPath(ctx, job.FilePath)
	}
	if err != nil || file == nil {
		m.finishJobFailed(ctx, job, fmt.Errorf("media file record not found for %s", job.FilePath))
		return
	}

	if job.ProfileID != "" {
		profile, _ = m.store.GetTranscodeProfile(ctx, job.ProfileID)
	}
	if profile == nil {
		profile, _ = m.store.GetDefaultTranscodeProfile(ctx)
	}

	lastPersist := time.Time{}
	outcome, err := m.engine.Execute(ctx, job, file, profile, func(prog TranscodeProgress) {
		job.ProgressPct = prog.ProgressPct
		job.FPS = prog.FPS
		job.ETASeconds = prog.ETASeconds
		m.broadcast("transcode.progress", prog)
		if time.Since(lastPersist) >= 2*time.Second {
			_ = m.store.UpdateTranscodeJob(context.Background(), job)
			lastPersist = time.Now()
		}
	})
	if err != nil {
		if ctx.Err() != nil {
			now := time.Now().UTC()
			job.Status = JobStatusCancelled
			job.CompletedAt = &now
			job.ErrorMessage = "Cancelled by user"
			_ = m.store.UpdateTranscodeJob(context.Background(), job)
			m.broadcast("transcode.job_updated", job)
			return
		}
		m.finishJobFailed(ctx, job, err)
		return
	}

	now := time.Now().UTC()
	job.EncoderUsed = outcome.EncoderUsed
	job.PlannedAction = outcome.PlannedAction
	job.FFmpegCommand = outcome.CommandString
	job.OriginalBytes = outcome.OriginalBytes
	job.OutputBytes = outcome.OutputBytes
	job.BytesSaved = outcome.BytesSaved
	job.ProgressPct = 100
	job.ETASeconds = 0
	job.CompletedAt = &now
	if outcome.Skipped {
		job.Status = JobStatusSkipped
		job.ErrorMessage = outcome.SkipReason
	} else {
		job.Status = JobStatusCompleted
	}
	_ = m.store.UpdateTranscodeJob(context.Background(), job)
	m.broadcast("transcode.job_updated", job)

	// Re-index updated file natively into core.media_files & core.library_items on transcode completion.
	if job.Mode == JobModeExecute && !outcome.Skipped && outcome.UpdatedProbe != nil {
		oldPath := file.FilePath
		file.FilePath = outcome.OutputPath
		file.FileName = filepath.Base(outcome.OutputPath)
		file.SizeBytes = outcome.OutputBytes
		file.Container = outcome.UpdatedProbe.Container
		file.DurationSec = outcome.UpdatedProbe.DurationSec
		file.VideoCodec = outcome.UpdatedProbe.VideoCodec
		file.VideoProfile = outcome.UpdatedProbe.VideoProfile
		file.Width = outcome.UpdatedProbe.Width
		file.Height = outcome.UpdatedProbe.Height
		file.HDR = outcome.UpdatedProbe.HDR
		file.AudioCodec = outcome.UpdatedProbe.AudioCodec
		file.AudioProfile = outcome.UpdatedProbe.AudioProfile
		file.AudioChannels = outcome.UpdatedProbe.AudioChannels
		file.AudioDefaultOK = outcome.UpdatedProbe.AudioDefaultOK
		file.AudioStreams = outcome.UpdatedProbe.AudioStreams
		file.ProbeJSON = outcome.UpdatedProbe.RawJSON
		flags, needs := ComputeComplianceFlags(file, profile)
		file.ComplianceFlags = flags
		file.NeedsTranscode = needs
		_ = m.store.UpsertMediaFile(context.Background(), file)

		// Directly update matching local core.library_items entry
		matchedTitle := file.FileName
		matchedMediaType := "movie"
		if strings.Contains(strings.ToLower(file.LibraryFolder), "tv") {
			matchedMediaType = "tv"
		}
		matchedTMDB := 0
		if items, err := m.store.ListLibraryItems(context.Background(), "all", "", 50000); err == nil {
			for i := range items {
				if items[i].FilePath == oldPath || items[i].FilePath == outcome.OutputPath || (items[i].FileID != "" && items[i].FileID == file.ID) {
					items[i].FileID = file.ID
					items[i].FilePath = file.FilePath
					items[i].SizeBytes = file.SizeBytes
					items[i].DurationSec = file.DurationSec
					items[i].VideoCodec = file.VideoCodec
					items[i].Width = file.Width
					items[i].Height = file.Height
					items[i].HDR = file.HDR
					items[i].AudioCodec = file.AudioCodec
					items[i].AudioChannels = file.AudioChannels
					_ = m.store.UpsertLibraryItem(context.Background(), &items[i])
					matchedTitle = formatLibraryItemDisplayTitle(&items[i])
					matchedMediaType = items[i].MediaType
					matchedTMDB = items[i].TMDBID
					break
				}
			}
		}
		if m.onFileUpdated != nil {
			m.onFileUpdated(file)
		}
		_ = m.store.RecordActivity(context.Background(), &ActivityLogEntry{
			UserID:     job.CreatedBy,
			ActionType: ActivityTranscodeCompleted,
			MediaType:  matchedMediaType,
			Title:      matchedTitle,
			TMDBID:     matchedTMDB,
			Summary:    fmt.Sprintf("Transcode completed for %s", matchedTitle),
			Details: map[string]any{
				"job_id":      job.ID,
				"file_name":   file.FileName,
				"video_codec": file.VideoCodec,
				"audio_codec": file.AudioCodec,
				"size_bytes":  file.SizeBytes,
			},
		})
	}
}

func (m *TranscodeManager) finishJobFailed(ctx context.Context, job *TranscodeJob, err error) {
	now := time.Now().UTC()
	job.Status = JobStatusFailed
	job.CompletedAt = &now
	job.ErrorMessage = err.Error()
	_ = m.store.UpdateTranscodeJob(context.Background(), job)
	m.broadcast("transcode.job_updated", job)
}

// CancelJob cancels an active or queued transcode job.
func (m *TranscodeManager) CancelJob(ctx context.Context, jobID string) (*TranscodeJob, error) {
	m.mu.Lock()
	cancel, active := m.activeJobs[jobID]
	m.mu.Unlock()
	if active {
		cancel()
	}
	job, err := m.store.GetTranscodeJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if job.Status == JobStatusQueued || job.Status == JobStatusPaused {
		now := time.Now().UTC()
		job.Status = JobStatusCancelled
		job.CompletedAt = &now
		if err := m.store.UpdateTranscodeJob(ctx, job); err != nil {
			return nil, err
		}
		m.broadcast("transcode.job_updated", job)
	}
	return job, nil
}

// RetryJob re-queues a failed or cancelled job.
func (m *TranscodeManager) RetryJob(ctx context.Context, jobID string) (*TranscodeJob, error) {
	job, err := m.store.GetTranscodeJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	job.Status = JobStatusQueued
	job.ProgressPct = 0
	job.FPS = 0
	job.ETASeconds = 0
	job.ErrorMessage = ""
	job.StartedAt = nil
	job.CompletedAt = nil
	if err := m.store.UpdateTranscodeJob(ctx, job); err != nil {
		return nil, err
	}
	m.broadcast("transcode.job_updated", job)
	m.Wake()
	return job, nil
}

// EnqueueFiles queues one or more indexed files with the chosen profile and mode (execute | dry_run).
func (m *TranscodeManager) EnqueueFiles(ctx context.Context, fileIDs []string, profileID string, mode string, userID string) ([]TranscodeJob, error) {
	if mode != JobModeDryRun {
		mode = JobModeExecute
	}
	var profile *TranscodeProfile
	if profileID != "" {
		profile, _ = m.store.GetTranscodeProfile(ctx, profileID)
	}
	if profile == nil {
		profile, _ = m.store.GetDefaultTranscodeProfile(ctx)
	}
	caps := m.engine.Capabilities(ctx)

	created := make([]TranscodeJob, 0, len(fileIDs))
	for _, fid := range fileIDs {
		f, err := m.store.GetMediaFile(ctx, fid)
		if err != nil {
			continue
		}
		plan := m.engine.EvaluateFile(f, profile, caps)
		pid := ""
		if profile != nil {
			pid = profile.ID
		}
		job := TranscodeJob{
			ID:            uuid.NewString(),
			FileID:        f.ID,
			FilePath:      f.FilePath,
			ProfileID:     pid,
			Status:        JobStatusQueued,
			Mode:          mode,
			PlannedAction: plan.Summary,
			FFmpegCommand: plan.CommandString,
			EncoderUsed:   plan.EncoderUsed,
			OriginalBytes: f.SizeBytes,
			CreatedBy:     userID,
		}
		if err := m.store.CreateTranscodeJob(ctx, &job); err != nil {
			return created, err
		}
		created = append(created, job)
		m.broadcast("transcode.job_updated", job)
	}
	if len(created) > 0 {
		m.Wake()
	}
	return created, nil
}

// ScanLibrary walks MEDIA_ROOT (and optional configured subfolders), probes media files via ffprobe, and indexes them.
func (m *TranscodeManager) ScanLibrary(ctx context.Context) (int, error) {
	m.mu.Lock()
	if m.scanning {
		m.mu.Unlock()
		return 0, fmt.Errorf("library scan already in progress")
	}
	m.scanning = true
	m.scanScanned = 0
	m.scanTotal = 0
	m.scanNote = "Discovering media files..."
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.scanning = false
		m.mu.Unlock()
		m.broadcast("transcode.worker_state", m.State())
	}()

	cfg := m.resolver.Resolve(ctx)
	root := cfg.MediaRoot
	if root == "" {
		root = "/media"
	}

	roots := []string{root}
	if len(cfg.MediaSubfolders) > 0 {
		roots = make([]string, 0, len(cfg.MediaSubfolders))
		for _, sub := range cfg.MediaSubfolders {
			roots = append(roots, filepath.Join(root, sub))
		}
	}

	type candidate struct {
		path      string
		relPath   string
		folder    string
		sizeBytes int64
		mtimeUnix int64
	}
	candidates := make([]candidate, 0)
	for _, r := range roots {
		if _, err := os.Stat(r); err != nil {
			continue
		}
		_ = filepath.WalkDir(r, func(path string, d fs.DirEntry, err error) error {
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
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				rel = d.Name()
			}
			folder := ""
			if parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) > 1 {
				folder = parts[0]
			}
			candidates = append(candidates, candidate{
				path:      path,
				relPath:   filepath.ToSlash(rel),
				folder:    folder,
				sizeBytes: info.Size(),
				mtimeUnix: info.ModTime().Unix(),
			})
			return nil
		})
	}

	m.mu.Lock()
	m.scanTotal = len(candidates)
	m.scanNote = fmt.Sprintf("Probing %d media files...", len(candidates))
	m.mu.Unlock()
	m.broadcast("transcode.worker_state", m.State())

	defaultProfile, _ := m.store.GetDefaultTranscodeProfile(ctx)
	seen := make(map[string]struct{}, len(candidates))
	indexed := 0

	for _, c := range candidates {
		if ctx.Err() != nil {
			return indexed, ctx.Err()
		}
		seen[c.path] = struct{}{}

		// Incremental skip if mtime and size unchanged.
		if existing, err := m.store.GetMediaFileByPath(ctx, c.path); err == nil && existing != nil {
			if existing.MtimeUnix == c.mtimeUnix && existing.SizeBytes == c.sizeBytes && existing.VideoCodec != "" {
				indexed++
				m.mu.Lock()
				m.scanScanned = indexed
				m.mu.Unlock()
				continue
			}
		}

		probe, err := m.engine.ProbeFile(ctx, c.path)
		if err != nil {
			m.logger.Warn("ffprobe failed during library scan", "path", c.path, "err", err)
			continue
		}
		mf := &MediaFile{
			FilePath:       c.path,
			RelPath:        c.relPath,
			LibraryFolder:  c.folder,
			FileName:       filepath.Base(c.path),
			Container:      probe.Container,
			SizeBytes:      c.sizeBytes,
			MtimeUnix:      c.mtimeUnix,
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

		if err := m.store.UpsertMediaFile(ctx, mf); err != nil {
			m.logger.Warn("failed to upsert scanned file", "path", c.path, "err", err)
			continue
		}
		indexed++
		m.mu.Lock()
		m.scanScanned = indexed
		m.mu.Unlock()
		if indexed%10 == 0 || indexed == len(candidates) {
			m.broadcast("transcode.scan_progress", map[string]any{
				"scanned": indexed,
				"total":   len(candidates),
			})
		}
	}

	if _, err := m.store.DeleteMissingMediaFiles(ctx, seen); err != nil {
		m.logger.Warn("cleanup missing media files failed", "err", err)
	}

	m.mu.Lock()
	m.scanNote = fmt.Sprintf("Indexed %d files from %s", indexed, root)
	m.mu.Unlock()
	return indexed, nil
}
