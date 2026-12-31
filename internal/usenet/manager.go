package usenet

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// JobStatus values persisted in core.usenet_jobs.
const (
	StatusQueued         = "queued"
	StatusDownloading    = "downloading"
	StatusPaused         = "paused"
	StatusVerifying      = "verifying"
	StatusUnpacking      = "unpacking"
	StatusPostprocessing = "postprocessing"
	StatusCompleted      = "completed"
	StatusFailed         = "failed"
	StatusCancelled      = "cancelled"
)

// Job represents one persistent Usenet download item.
type Job struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	Category        string     `json:"category"` // Movies | TV | Other
	MediaType       string     `json:"media_type"`
	TMDBID          int        `json:"tmdb_id"`
	SeasonNumber    int        `json:"season_number,omitempty"`
	EpisodeNumber   int        `json:"episode_number,omitempty"`
	ActivityID      string     `json:"activity_id,omitempty"`
	NZBURL          string     `json:"-"`
	NZBXMLPath      string     `json:"nzb_xml_path,omitempty"`
	NZBPassword     string     `json:"-"`
	Status          string     `json:"status"`
	Priority        int        `json:"priority"`
	TotalBytes      int64      `json:"total_bytes"`
	DownloadedBytes int64      `json:"downloaded_bytes"`
	ProgressPct     float64    `json:"progress_pct"`
	FailedArticles  int        `json:"failed_articles"`
	TotalArticles   int        `json:"total_articles"`
	SpeedBPS        int64      `json:"speed_bps"`
	ETASec          int        `json:"eta_sec"`
	IndexerName     string     `json:"indexer_name,omitempty"`
	ReleaseTitle    string     `json:"release_title,omitempty"`
	OutputPath      string     `json:"output_path,omitempty"`
	ErrorMessage    string     `json:"error_message,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
}

// ComputeProgress calculates completion percentage [0, 100].
func (j *Job) ComputeProgress() float64 {
	if j == nil {
		return 0
	}
	if j.Status == StatusCompleted {
		return 100
	}
	if j.TotalBytes > 0 {
		pct := (float64(j.DownloadedBytes) / float64(j.TotalBytes)) * 100
		if pct > 99.9 && j.Status == StatusDownloading {
			pct = 99.9
		}
		if pct < 0 {
			pct = 0
		}
		return float64(int(pct*10)) / 10
	}
	if j.TotalArticles > 0 {
		pct := (float64(j.FailedArticles) / float64(j.TotalArticles)) * 100
		if pct > 100 {
			pct = 100
		}
		return pct
	}
	return 0
}

// QueueStats summarizes real-time downloader throughput, connections, and queue status.
type QueueStats struct {
	Paused              bool  `json:"paused"`
	SpeedBPS            int64 `json:"speed_bps"`
	SpeedLimitKBPS      int64 `json:"speed_limit_kbps"`
	ActiveConnections   int   `json:"active_connections"`
	MaxConnections      int   `json:"max_connections"`
	QueueRemainingBytes int64 `json:"queue_remaining_bytes"`
	ETASec              int   `json:"eta_sec"`
	ActiveJobs          int   `json:"active_jobs"`
	QueuedJobs          int   `json:"queued_jobs"`
	ServersCount        int   `json:"servers_count"`
}

// JobStore abstracts persistence for Usenet jobs (backed by Postgres or MemoryStore).
type JobStore interface {
	UpsertUsenetJob(ctx context.Context, job *Job) error
	GetUsenetJob(ctx context.Context, id string) (*Job, error)
	ListUsenetJobs(ctx context.Context, limit int) ([]Job, error)
	DeleteUsenetJob(ctx context.Context, id string) error
}

// ManagerCallbacks integrates the native Usenet Manager with SSE and CinemaPipeline.
type ManagerCallbacks struct {
	OnEvent        func(eventType string, data any)
	OnJobProgress  func(job *Job)
	OnJobCompleted func(ctx context.Context, job *Job, res *PostProcessResult) error
	OnJobFailed    func(ctx context.Context, job *Job, reason string)
}

// ManagerOptions configures the native Usenet Manager.
type ManagerOptions struct {
	Pool          *Pool
	Store         JobStore
	DownloadsRoot string
	MaxActiveJobs int
	HTTPClient    *http.Client
	Callbacks     ManagerCallbacks
	Logger        *slog.Logger
}

type activeRun struct {
	cancel context.CancelFunc
	pause  atomic.Bool
}

// Manager runs the persistent concurrent Usenet download queue with PAR2/unpack post-processing.
type Manager struct {
	pool          *Pool
	store         JobStore
	downloadsRoot string
	maxActive     int
	httpClient    *http.Client
	cb            ManagerCallbacks
	logger        *slog.Logger

	mu           sync.Mutex
	globalPaused bool
	activeRuns   map[string]*activeRun
	speedBPS     atomic.Int64
	wakeCh       chan struct{}
	stopCh       chan struct{}
	started      bool
}

// NewManager constructs a native Usenet download queue manager.
func NewManager(opts ManagerOptions) *Manager {
	dlRoot := strings.TrimSpace(opts.DownloadsRoot)
	if dlRoot == "" {
		dlRoot = "/downloads"
	}
	maxActive := opts.MaxActiveJobs
	if maxActive <= 0 {
		maxActive = 1
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	pool := opts.Pool
	if pool == nil {
		pool = NewPool(nil, 0)
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		pool:          pool,
		store:         opts.Store,
		downloadsRoot: dlRoot,
		maxActive:     maxActive,
		httpClient:    hc,
		cb:            opts.Callbacks,
		logger:        logger,
		activeRuns:    make(map[string]*activeRun),
		wakeCh:        make(chan struct{}, 4),
		stopCh:        make(chan struct{}),
	}
}

// Pool returns the underlying multi-server NNTP Pool.
func (m *Manager) Pool() *Pool {
	return m.pool
}

// Start launches the queue scheduler loop and resumes interrupted downloading jobs as queued.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()

	// Recover any jobs left in transient states after restart
	if m.store != nil {
		if jobs, err := m.store.ListUsenetJobs(ctx, 200); err == nil {
			for i := range jobs {
				j := jobs[i]
				switch j.Status {
				case StatusDownloading, StatusVerifying, StatusUnpacking, StatusPostprocessing:
					j.Status = StatusQueued
					j.SpeedBPS = 0
					j.ETASec = 0
					_ = m.store.UpsertUsenetJob(ctx, &j)
				}
			}
		}
	}

	go m.schedulerLoop(ctx)
}

// Close shuts down active downloads and closes NNTP pools.
func (m *Manager) Close() {
	m.mu.Lock()
	for _, r := range m.activeRuns {
		r.cancel()
	}
	m.mu.Unlock()
	select {
	case <-m.stopCh:
	default:
		close(m.stopCh)
	}
	m.pool.Close()
}

func (m *Manager) wake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) schedulerLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		m.dispatchNext(ctx)
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-m.wakeCh:
		case <-ticker.C:
		}
	}
}

func (m *Manager) dispatchNext(ctx context.Context) {
	m.mu.Lock()
	if m.globalPaused || len(m.activeRuns) >= m.maxActive {
		m.mu.Unlock()
		return
	}
	slots := m.maxActive - len(m.activeRuns)
	m.mu.Unlock()

	if m.store == nil || slots <= 0 {
		return
	}
	jobs, err := m.store.ListUsenetJobs(ctx, 200)
	if err != nil {
		return
	}

	queued := make([]Job, 0)
	for _, j := range jobs {
		if j.Status == StatusQueued {
			queued = append(queued, j)
		}
	}
	sort.Slice(queued, func(i, j int) bool {
		if queued[i].Priority != queued[j].Priority {
			return queued[i].Priority < queued[j].Priority
		}
		return queued[i].CreatedAt.Before(queued[j].CreatedAt)
	})

	for i := 0; i < len(queued) && i < slots; i++ {
		job := queued[i]
		m.mu.Lock()
		if _, exists := m.activeRuns[job.ID]; exists || m.globalPaused || len(m.activeRuns) >= m.maxActive {
			m.mu.Unlock()
			continue
		}
		runCtx, cancel := context.WithCancel(ctx)
		run := &activeRun{cancel: cancel}
		m.activeRuns[job.ID] = run
		m.mu.Unlock()

		go m.executeJob(runCtx, job, run)
	}
}

// EnqueueNZBBytes saves NZB XML to disk, parses size/article counts, persists the job, and wakes the runner.
func (m *Manager) EnqueueNZBBytes(ctx context.Context, job *Job, nzbData []byte) (*Job, error) {
	parsed, err := ParseNZBBytes(nzbData)
	if err != nil {
		return nil, err
	}
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if strings.TrimSpace(job.Title) == "" {
		if parsed.Title != "" {
			job.Title = parsed.Title
		} else if len(parsed.Files) > 0 {
			job.Title = strings.TrimSuffix(parsed.Files[0].Filename, filepath.Ext(parsed.Files[0].Filename))
		} else {
			job.Title = "Usenet Download " + job.ID[:8]
		}
	}
	if job.Category == "" {
		if job.MediaType == "tv" {
			job.Category = "TV"
		} else if job.MediaType == "movie" {
			job.Category = "Movies"
		} else {
			job.Category = "Other"
		}
	}
	if job.MediaType == "" {
		if strings.EqualFold(job.Category, "TV") {
			job.MediaType = "tv"
		} else {
			job.MediaType = "movie"
		}
	}
	if job.Priority <= 0 {
		job.Priority = 50
	}
	if job.NZBPassword == "" && parsed.Password != "" {
		job.NZBPassword = parsed.Password
	}

	nzbDir := filepath.Join(m.downloadsRoot, "nzb")
	if err := os.MkdirAll(nzbDir, 0o755); err != nil {
		return nil, fmt.Errorf("create nzb dir: %w", err)
	}
	nzbPath := filepath.Join(nzbDir, job.ID+".nzb")
	if err := os.WriteFile(nzbPath, nzbData, 0o600); err != nil {
		return nil, fmt.Errorf("save nzb file: %w", err)
	}

	job.NZBXMLPath = nzbPath
	job.Status = StatusQueued
	job.TotalBytes = parsed.TotalBytes
	job.TotalArticles = parsed.TotalSegments
	job.DownloadedBytes = 0
	job.FailedArticles = 0
	job.ProgressPct = 0
	job.ErrorMessage = ""
	if job.CreatedAt.IsZero() {
		job.CreatedAt = time.Now().UTC()
	}

	if m.store != nil {
		if err := m.store.UpsertUsenetJob(ctx, job); err != nil {
			return nil, err
		}
	}
	m.emitQueueUpdate(ctx)
	m.wake()
	return job, nil
}

// EnqueueNZBURL fetches an NZB document from an indexer URL and enqueues it.
func (m *Manager) EnqueueNZBURL(ctx context.Context, job *Job, nzbURL string) (*Job, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(nzbURL), nil)
	if err != nil {
		return nil, fmt.Errorf("build nzb request: %w", err)
	}
	req.Header.Set("Accept", "application/x-nzb, application/xml, text/xml, */*")
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch nzb: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch nzb HTTP %d", resp.StatusCode)
	}

	var reader io.Reader = io.LimitReader(resp.Body, 32<<20)
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, gzErr := gzip.NewReader(reader)
		if gzErr != nil {
			return nil, fmt.Errorf("decompress nzb gzip: %w", gzErr)
		}
		defer gz.Close()
		reader = io.LimitReader(gz, 64<<20)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read nzb body: %w", err)
	}
	job.NZBURL = strings.TrimSpace(nzbURL)
	return m.EnqueueNZBBytes(ctx, job, data)
}

func (m *Manager) executeJob(ctx context.Context, job Job, run *activeRun) {
	defer func() {
		m.mu.Lock()
		delete(m.activeRuns, job.ID)
		if len(m.activeRuns) == 0 {
			m.speedBPS.Store(0)
		}
		m.mu.Unlock()
		m.wake()
	}()

	failJob := func(reason string) {
		if errors.Is(ctx.Err(), context.Canceled) {
			// Check if job was paused or cancelled rather than failed
			if run.pause.Load() {
				job.Status = StatusPaused
				job.SpeedBPS = 0
				job.ETASec = 0
				if m.store != nil {
					_ = m.store.UpsertUsenetJob(context.Background(), &job)
				}
				m.emitQueueUpdate(context.Background())
				return
			}
			if m.store != nil {
				if cur, err := m.store.GetUsenetJob(context.Background(), job.ID); err == nil && cur != nil {
					if cur.Status == StatusPaused || cur.Status == StatusCancelled {
						m.emitQueueUpdate(context.Background())
						return
					}
				}
			}
			job.Status = StatusCancelled
			job.SpeedBPS = 0
			job.ETASec = 0
			if m.store != nil {
				_ = m.store.UpsertUsenetJob(context.Background(), &job)
			}
			m.emitQueueUpdate(context.Background())
			return
		}

		now := time.Now().UTC()
		job.Status = StatusFailed
		job.SpeedBPS = 0
		job.ETASec = 0
		job.ErrorMessage = reason
		job.CompletedAt = &now
		if m.store != nil {
			_ = m.store.UpsertUsenetJob(context.Background(), &job)
		}
		m.emitQueueUpdate(context.Background())
		if m.cb.OnJobFailed != nil {
			m.cb.OnJobFailed(context.Background(), &job, reason)
		}
	}

	if m.pool.ServerCount() == 0 {
		failJob("No enabled Usenet NNTP servers configured")
		return
	}

	nzbRaw, err := os.ReadFile(job.NZBXMLPath)
	if err != nil {
		failJob("Failed to read saved NZB file: " + err.Error())
		return
	}
	nzb, err := ParseNZBBytes(nzbRaw)
	if err != nil {
		failJob("Invalid NZB XML: " + err.Error())
		return
	}
	if job.NZBPassword == "" && nzb.Password != "" {
		job.NZBPassword = nzb.Password
	}

	workDir := filepath.Join(m.downloadsRoot, "intermediate", job.ID)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		failJob("Create intermediate download dir failed: " + err.Error())
		return
	}

	job.Status = StatusDownloading
	job.TotalBytes = nzb.TotalBytes
	job.TotalArticles = nzb.TotalSegments
	job.ErrorMessage = ""
	if m.store != nil {
		_ = m.store.UpsertUsenetJob(ctx, &job)
	}
	m.emitQueueUpdate(ctx)

	// Open file handles for lock-free positioned WriteAt
	fileHandles := make([]*os.File, len(nzb.Files))
	defer func() {
		for _, fh := range fileHandles {
			if fh != nil {
				_ = fh.Close()
			}
		}
	}()
	for i, f := range nzb.Files {
		fp := filepath.Join(workDir, f.Filename)
		fh, openErr := os.OpenFile(fp, os.O_CREATE|os.O_RDWR, 0o644)
		if openErr != nil {
			failJob("Open target file failed: " + openErr.Error())
			return
		}
		fileHandles[i] = fh
	}

	type segTask struct {
		fileIdx int
		seg     NZBSegment
	}
	tasks := make(chan segTask, 256)

	var (
		dlBytes        atomic.Int64
		intervalBytes  atomic.Int64
		failedArticles atomic.Int64
		doneArticles   atomic.Int64
		abortedErr     atomic.Value
	)

	hasPar2 := len(nzb.Par2Files()) > 0
	maxMissing := int64(float64(nzb.TotalSegments) * 0.12)
	if !hasPar2 {
		maxMissing = int64(float64(nzb.TotalSegments) * 0.02)
	}
	if maxMissing < 2 {
		maxMissing = 2
	}

	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()

	// Progress & speed ticker (updates every 1s)
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		var emaBPS float64
		for {
			select {
			case <-dlCtx.Done():
				return
			case <-ticker.C:
				ib := intervalBytes.Swap(0)
				if emaBPS == 0 {
					emaBPS = float64(ib)
				} else {
					emaBPS = emaBPS*0.65 + float64(ib)*0.35
				}
				bps := int64(emaBPS)
				m.speedBPS.Store(bps)

				got := dlBytes.Load()
				rem := job.TotalBytes - got
				if rem < 0 {
					rem = 0
				}
				eta := 0
				if bps > 0 && rem > 0 {
					eta = int(rem / bps)
				}
				job.DownloadedBytes = got
				job.FailedArticles = int(failedArticles.Load())
				job.SpeedBPS = bps
				job.ETASec = eta
				job.ProgressPct = job.ComputeProgress()
				if m.store != nil {
					_ = m.store.UpsertUsenetJob(context.Background(), &job)
				}
				if m.cb.OnJobProgress != nil {
					cp := job
					m.cb.OnJobProgress(&cp)
				}
				m.emitQueueUpdate(context.Background())
			}
		}
	}()

	// Determine concurrent worker goroutines bounded by configured NNTP connections
	workers := m.pool.MaxConnections()
	if workers <= 0 {
		workers = 4
	}
	if workers > 32 {
		workers = 32
	}

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range tasks {
				if dlCtx.Err() != nil {
					return
				}
				body, fetchErr := m.pool.FetchArticle(dlCtx, t.seg.MessageID, func(n int) {
					intervalBytes.Add(int64(n))
				})
				if fetchErr != nil {
					if dlCtx.Err() != nil {
						return
					}
					missed := failedArticles.Add(1)
					doneArticles.Add(1)
					if missed > maxMissing {
						abortedErr.Store(fmt.Sprintf("too many missing/failed articles (%d/%d): %v", missed, nzb.TotalSegments, fetchErr))
						dlCancel()
						return
					}
					continue
				}

				part, decErr := DecodeYEnc(body)
				if decErr != nil {
					missed := failedArticles.Add(1)
					doneArticles.Add(1)
					if missed > maxMissing {
						abortedErr.Store(fmt.Sprintf("yEnc decode/CRC failures exceeded threshold (%d/%d): %v", missed, nzb.TotalSegments, decErr))
						dlCancel()
						return
					}
					continue
				}

				if len(part.Data) > 0 {
					if _, wErr := fileHandles[t.fileIdx].WriteAt(part.Data, part.Offset()); wErr != nil {
						abortedErr.Store("disk WriteAt failed: " + wErr.Error())
						dlCancel()
						return
					}
					dlBytes.Add(int64(len(part.Data)))
				}
				doneArticles.Add(1)
			}
		}()
	}

	// Feed all segments to workers
feedLoop:
	for fIdx, f := range nzb.Files {
		for _, seg := range f.Segments {
			select {
			case <-dlCtx.Done():
				break feedLoop
			case tasks <- segTask{fileIdx: fIdx, seg: seg}:
			}
		}
	}
	close(tasks)
	wg.Wait()
	dlCancel()
	<-progressDone

	// Flush & close file handles before PAR2 / Unpack
	for i, fh := range fileHandles {
		if fh != nil {
			_ = fh.Sync()
			_ = fh.Close()
			fileHandles[i] = nil
		}
	}

	job.DownloadedBytes = dlBytes.Load()
	job.FailedArticles = int(failedArticles.Load())
	job.SpeedBPS = 0
	job.ETASec = 0
	m.speedBPS.Store(0)

	if errMsg, ok := abortedErr.Load().(string); ok && errMsg != "" {
		failJob(errMsg)
		return
	}
	if ctx.Err() != nil {
		failJob(ctx.Err().Error())
		return
	}

	// Post-process: PAR2 verify/repair + archive unpack + cleanup
	ppRes, ppErr := PostProcess(ctx, workDir, job.NZBPassword, func(stage string) {
		job.Status = stage
		job.ProgressPct = job.ComputeProgress()
		if m.store != nil {
			_ = m.store.UpsertUsenetJob(context.Background(), &job)
		}
		if m.cb.OnJobProgress != nil {
			cp := job
			m.cb.OnJobProgress(&cp)
		}
		m.emitQueueUpdate(context.Background())
	})
	if ppErr != nil {
		failJob(ppErr.Error())
		return
	}

	job.OutputPath = ppRes.PrimaryVideo
	job.Status = StatusPostprocessing
	if m.store != nil {
		_ = m.store.UpsertUsenetJob(context.Background(), &job)
	}
	m.emitQueueUpdate(context.Background())

	// Invoke CinemaPipeline import hook (QSV 5.1, mkvpropedit, atomic move to /media, library index, notification)
	if m.cb.OnJobCompleted != nil {
		if err := m.cb.OnJobCompleted(context.Background(), &job, ppRes); err != nil {
			failJob("Post-import failed: " + err.Error())
			return
		}
	}

	now := time.Now().UTC()
	job.Status = StatusCompleted
	job.ProgressPct = 100
	job.CompletedAt = &now
	job.ErrorMessage = ""
	if m.store != nil {
		_ = m.store.UpsertUsenetJob(context.Background(), &job)
	}
	// Clean up intermediate folder once imported (keep output if callback did not move it out)
	if job.OutputPath != "" && !strings.HasPrefix(job.OutputPath, workDir) {
		_ = os.RemoveAll(workDir)
	}
	m.emitQueueUpdate(context.Background())
}

// PauseAll pauses global queue execution and suspends active downloads.
func (m *Manager) PauseAll(ctx context.Context) {
	m.mu.Lock()
	m.globalPaused = true
	for _, r := range m.activeRuns {
		r.pause.Store(true)
		r.cancel()
	}
	m.mu.Unlock()
	m.emitQueueUpdate(ctx)
}

// ResumeAll resumes global queue execution and re-queues paused jobs.
func (m *Manager) ResumeAll(ctx context.Context) {
	m.mu.Lock()
	m.globalPaused = false
	m.mu.Unlock()

	if m.store != nil {
		if jobs, err := m.store.ListUsenetJobs(ctx, 200); err == nil {
			for i := range jobs {
				if jobs[i].Status == StatusPaused {
					jobs[i].Status = StatusQueued
					_ = m.store.UpsertUsenetJob(ctx, &jobs[i])
				}
			}
		}
	}
	m.emitQueueUpdate(ctx)
	m.wake()
}

// SetSpeedLimitKBPS dynamically updates the global NNTP download speed limit (0 = unlimited).
func (m *Manager) SetSpeedLimitKBPS(ctx context.Context, kbps int64) {
	m.pool.SpeedLimiter().SetLimitKBPS(kbps)
	m.emitQueueUpdate(ctx)
}

// PauseJob pauses a single queued or downloading job.
func (m *Manager) PauseJob(ctx context.Context, id string) (*Job, error) {
	if m.store == nil {
		return nil, errors.New("store unavailable")
	}
	job, err := m.store.GetUsenetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if r, ok := m.activeRuns[id]; ok {
		r.pause.Store(true)
		r.cancel()
	}
	m.mu.Unlock()

	job.Status = StatusPaused
	job.SpeedBPS = 0
	job.ETASec = 0
	if err := m.store.UpsertUsenetJob(ctx, job); err != nil {
		return nil, err
	}
	m.emitQueueUpdate(ctx)
	return job, nil
}

// ResumeJob moves a paused job back to queued and wakes the runner.
func (m *Manager) ResumeJob(ctx context.Context, id string) (*Job, error) {
	if m.store == nil {
		return nil, errors.New("store unavailable")
	}
	job, err := m.store.GetUsenetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	job.Status = StatusQueued
	job.ErrorMessage = ""
	if err := m.store.UpsertUsenetJob(ctx, job); err != nil {
		return nil, err
	}
	m.emitQueueUpdate(ctx)
	m.wake()
	return job, nil
}

// RetryJob resets a failed/cancelled job and re-queues it from scratch.
func (m *Manager) RetryJob(ctx context.Context, id string) (*Job, error) {
	if m.store == nil {
		return nil, errors.New("store unavailable")
	}
	job, err := m.store.GetUsenetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	// Clean stale intermediate files
	_ = os.RemoveAll(filepath.Join(m.downloadsRoot, "intermediate", job.ID))

	job.Status = StatusQueued
	job.DownloadedBytes = 0
	job.FailedArticles = 0
	job.ProgressPct = 0
	job.SpeedBPS = 0
	job.ETASec = 0
	job.ErrorMessage = ""
	job.CompletedAt = nil
	if err := m.store.UpsertUsenetJob(ctx, job); err != nil {
		return nil, err
	}
	m.emitQueueUpdate(ctx)
	m.wake()
	return job, nil
}

// CancelJob cancels an active or queued job and cleans up its intermediate directory.
func (m *Manager) CancelJob(ctx context.Context, id string) (*Job, error) {
	if m.store == nil {
		return nil, errors.New("store unavailable")
	}
	job, err := m.store.GetUsenetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if r, ok := m.activeRuns[id]; ok {
		r.pause.Store(false)
		r.cancel()
	}
	m.mu.Unlock()

	now := time.Now().UTC()
	job.Status = StatusCancelled
	job.SpeedBPS = 0
	job.ETASec = 0
	job.CompletedAt = &now
	if err := m.store.UpsertUsenetJob(ctx, job); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(m.downloadsRoot, "intermediate", job.ID))
	m.emitQueueUpdate(ctx)
	return job, nil
}

// DeleteJob cancels (if active), removes intermediate/NZB files, and deletes the DB row.
func (m *Manager) DeleteJob(ctx context.Context, id string) error {
	if m.store == nil {
		return errors.New("store unavailable")
	}
	m.mu.Lock()
	if r, ok := m.activeRuns[id]; ok {
		r.cancel()
	}
	m.mu.Unlock()

	if job, err := m.store.GetUsenetJob(ctx, id); err == nil && job != nil {
		if job.NZBXMLPath != "" {
			_ = os.Remove(job.NZBXMLPath)
		}
	}
	_ = os.RemoveAll(filepath.Join(m.downloadsRoot, "intermediate", id))
	if err := m.store.DeleteUsenetJob(ctx, id); err != nil {
		return err
	}
	m.emitQueueUpdate(ctx)
	return nil
}

// ReorderJob adjusts job priority ("top", "up", "down", or explicit numeric priority).
func (m *Manager) ReorderJob(ctx context.Context, id string, action string, explicitPriority *int) (*Job, error) {
	if m.store == nil {
		return nil, errors.New("store unavailable")
	}
	job, err := m.store.GetUsenetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if explicitPriority != nil {
		job.Priority = *explicitPriority
	} else {
		switch strings.ToLower(strings.TrimSpace(action)) {
		case "top":
			jobs, _ := m.store.ListUsenetJobs(ctx, 200)
			minP := job.Priority
			for _, j := range jobs {
				if j.Status == StatusQueued && j.Priority < minP {
					minP = j.Priority
				}
			}
			job.Priority = minP - 10
		case "up":
			job.Priority -= 10
		case "down":
			job.Priority += 10
		}
	}
	if err := m.store.UpsertUsenetJob(ctx, job); err != nil {
		return nil, err
	}
	m.emitQueueUpdate(ctx)
	return job, nil
}

// StatusSnapshot returns live QueueStats plus active queue and completed/failed history slices.
func (m *Manager) StatusSnapshot(ctx context.Context) (QueueStats, []Job, []Job) {
	m.mu.Lock()
	paused := m.globalPaused
	activeCount := len(m.activeRuns)
	m.mu.Unlock()

	var all []Job
	if m.store != nil {
		all, _ = m.store.ListUsenetJobs(ctx, 200)
	}

	queue := make([]Job, 0)
	history := make([]Job, 0)
	var remBytes int64
	queuedCount := 0

	for _, j := range all {
		j.ProgressPct = j.ComputeProgress()
		switch j.Status {
		case StatusQueued, StatusDownloading, StatusPaused, StatusVerifying, StatusUnpacking, StatusPostprocessing:
			queue = append(queue, j)
			rem := j.TotalBytes - j.DownloadedBytes
			if rem > 0 {
				remBytes += rem
			}
			if j.Status == StatusQueued {
				queuedCount++
			}
		default:
			history = append(history, j)
		}
	}

	sort.Slice(queue, func(i, j int) bool {
		ai := isRunningStatus(queue[i].Status)
		aj := isRunningStatus(queue[j].Status)
		if ai != aj {
			return ai
		}
		if queue[i].Priority != queue[j].Priority {
			return queue[i].Priority < queue[j].Priority
		}
		return queue[i].CreatedAt.Before(queue[j].CreatedAt)
	})

	bps := m.speedBPS.Load()
	eta := 0
	if bps > 0 && remBytes > 0 {
		eta = int(remBytes / bps)
	}

	stats := QueueStats{
		Paused:              paused,
		SpeedBPS:            bps,
		SpeedLimitKBPS:      m.pool.SpeedLimiter().LimitKBPS(),
		ActiveConnections:   m.pool.ActiveConnections(),
		MaxConnections:      m.pool.MaxConnections(),
		QueueRemainingBytes: remBytes,
		ETASec:              eta,
		ActiveJobs:          activeCount,
		QueuedJobs:          queuedCount,
		ServersCount:        m.pool.ServerCount(),
	}
	return stats, queue, history
}

func isRunningStatus(st string) bool {
	switch st {
	case StatusDownloading, StatusVerifying, StatusUnpacking, StatusPostprocessing:
		return true
	default:
		return false
	}
}

func (m *Manager) emitQueueUpdate(ctx context.Context) {
	if m.cb.OnEvent == nil {
		return
	}
	stats, queue, history := m.StatusSnapshot(ctx)
	if len(history) > 30 {
		history = history[:30]
	}
	m.cb.OnEvent("usenet_queue_update", map[string]any{
		"stats":   stats,
		"queue":   queue,
		"history": history,
	})
}
