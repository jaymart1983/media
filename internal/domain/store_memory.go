package domain

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jaymart1983/media/internal/usenet"
)

var ErrNotFound = errors.New("not found")

// MemoryStore is an in-memory Store implementation for unit tests and DB-less dev runs.
type MemoryStore struct {
	mu           sync.RWMutex
	settings     map[string]SettingRecord
	requests     []MediaRequest
	files        map[string]MediaFile
	profiles     map[string]TranscodeProfile
	jobs         map[string]TranscodeJob
	runs         map[string]AuditRun
	findings     map[string]AuditFinding
	indexers     map[string]NewznabIndexer
	libraryItems map[string]CinemaLibraryItem
	watchlist    map[string]WatchlistItem
	activities   map[string]DownloadActivity
	progress     map[string]WatchProgress
	pairCodes    map[string]TVPairingCode
	tvDevices     map[string]TVDevice
	appCodes      map[string]TVAppDownloadCode
	discoverCache   map[string]DiscoverCacheEntry
	uiPrefs         map[string]UserUIPrefs
	usenetServers   map[string]UsenetServerRecord
	qualityProfiles map[string]QualityProfile
	blocklist       map[string]ReleaseBlocklistEntry
	usenetJobs      map[string]usenet.Job
	monitoredSeries map[int]MonitoredSeries
	viewers         map[string]HouseholdViewer
	viewerEvents    []ViewerWatchEvent
	viewerProgress  map[string]ViewerWatchProgress
	parentalAlerts  map[string]ParentalAlert
	mediaMarkers    map[string]MediaMarkers
	mediaFlows      map[string]MediaFlowRecord
	mediaFlowRuns   []MediaFlowRunRecord
	nzbBlocklist    map[string]NZBBlocklistEntry
	hiddenMedia     map[string]HiddenMediaItem
	activityLog     []ActivityLogEntry
	externalWatch   map[string]ExternalWatchProgress
}

// NewMemoryStore initializes a MemoryStore seeded with the default TranscodeProfile.
func NewMemoryStore() *MemoryStore {
	now := time.Now().UTC()
	defaultID := uuid.NewString()
	m := &MemoryStore{
		settings:     make(map[string]SettingRecord),
		files:        make(map[string]MediaFile),
		profiles:     make(map[string]TranscodeProfile),
		jobs:         make(map[string]TranscodeJob),
		runs:         make(map[string]AuditRun),
		findings:     make(map[string]AuditFinding),
		indexers:     make(map[string]NewznabIndexer),
		libraryItems: make(map[string]CinemaLibraryItem),
		watchlist:    make(map[string]WatchlistItem),
		activities:   make(map[string]DownloadActivity),
		progress:     make(map[string]WatchProgress),
		pairCodes:    make(map[string]TVPairingCode),
		tvDevices:     make(map[string]TVDevice),
		appCodes:      make(map[string]TVAppDownloadCode),
		discoverCache:   make(map[string]DiscoverCacheEntry),
		uiPrefs:         make(map[string]UserUIPrefs),
		usenetServers:   make(map[string]UsenetServerRecord),
		qualityProfiles: make(map[string]QualityProfile),
		blocklist:       make(map[string]ReleaseBlocklistEntry),
		usenetJobs:      make(map[string]usenet.Job),
		monitoredSeries: make(map[int]MonitoredSeries),
		viewerProgress:  make(map[string]ViewerWatchProgress),
		parentalAlerts:  make(map[string]ParentalAlert),
		mediaMarkers:    make(map[string]MediaMarkers),
		mediaFlows:      make(map[string]MediaFlowRecord),
		nzbBlocklist:    make(map[string]NZBBlocklistEntry),
		hiddenMedia:     make(map[string]HiddenMediaItem),
	}
	qpID := uuid.NewString()
	m.qualityProfiles[qpID] = QualityProfile{
		ID:                   qpID,
		Name:                 "4K/1080p HEVC + 5.1 Surround",
		IsDefault:            true,
		AllowedResolutions:   []string{"2160p", "1080p", "720p"},
		PreferredResolutions: []string{"2160p", "1080p"},
		PreferHEVC:           true,
		PreferEAC351:         true,
		PenalizeHEAAC:        true,
		RejectCAMTS:          true,
		MinSizeMB:            250,
		MaxSizeMB:            45000,
		MustContain:          []string{},
		MustNotContain:       []string{"cam", "hdcam", "telesync", "ts", "hdts", "korsub", "sample", "3d", "sbs"},
		CutoffScore:          175,
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	m.profiles[defaultID] = TranscodeProfile{
		ID:                         defaultID,
		Name:                       "Balanced QSV HEVC + EAC3 5.1",
		Description:                "Convert non-HEVC video to HEVC via Intel QSV (CPU libx265 fallback), normalize incompatible 5.1+ audio (HE-AAC 5.1, Opus 5.1, DTS, TrueHD) to EAC3 5.1 @ 384 kbps, and enforce disposition:a:0 default on the primary English track.",
		IsDefault:                  true,
		Enabled:                    true,
		TargetVideoCodec:           "hevc",
		PreferQSV:                  true,
		CPUFallback:                true,
		VideoCRF:                   22,
		QSVGlobalQuality:           23,
		SkipIfHEVC:                 true,
		NormalizeAudio:             true,
		TargetAudioCodec:           "eac3",
		TargetAudioBitrate:         "384k",
		TargetAudioChannels:        6,
		IncompatibleAudioCodecs:    []string{"he-aac", "aac_he", "aac_he_v2", "opus", "dts", "truehd"},
		EnforceEnglishDefaultAudio: true,
		KeepBackup:                 false,
		OutputContainer:            "mkv",
		CreatedAt:                  now,
		UpdatedAt:                  now,
	}
	return m
}

func (m *MemoryStore) ListSettings(_ context.Context) ([]SettingRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]SettingRecord, 0, len(m.settings))
	for _, s := range m.settings {
		out = append(out, s)
	}
	return out, nil
}

func (m *MemoryStore) UpsertSetting(_ context.Context, rec SettingRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	m.settings[rec.Key] = rec
	return nil
}

func (m *MemoryStore) DeleteSetting(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.settings, key)
	return nil
}

func (m *MemoryStore) CreateRequest(_ context.Context, req *MediaRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if req.ID == "" {
		req.ID = uuid.NewString()
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = now
	}
	req.UpdatedAt = now
	m.requests = append([]MediaRequest{*req}, m.requests...)
	return nil
}

func (m *MemoryStore) ListRequests(_ context.Context, limit int) ([]MediaRequest, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 || limit > len(m.requests) {
		limit = len(m.requests)
	}
	out := make([]MediaRequest, limit)
	copy(out, m.requests[:limit])
	return out, nil
}

func (m *MemoryStore) UpsertMediaFile(_ context.Context, f *MediaFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for id, existing := range m.files {
		if existing.FilePath == f.FilePath {
			f.ID = id
			if f.CreatedAt.IsZero() {
				f.CreatedAt = existing.CreatedAt
			}
			break
		}
	}
	if f.ID == "" {
		f.ID = uuid.NewString()
		f.CreatedAt = now
	}
	f.UpdatedAt = now
	if f.LastScannedAt.IsZero() {
		f.LastScannedAt = now
	}
	m.files[f.ID] = *f
	return nil
}

func (m *MemoryStore) GetMediaFile(_ context.Context, id string) (*MediaFile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	f, ok := m.files[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &f, nil
}

func (m *MemoryStore) GetMediaFileByPath(_ context.Context, filePath string) (*MediaFile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, f := range m.files {
		if f.FilePath == filePath {
			cp := f
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) ListMediaFiles(_ context.Context, filter string, query string, limit int, offset int) ([]MediaFile, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	filtered := make([]MediaFile, 0, len(m.files))
	for _, f := range m.files {
		if !matchesFileFilter(f, filter) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(f.RelPath), q) && !strings.Contains(strings.ToLower(f.FileName), q) {
			continue
		}
		filtered = append(filtered, f)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].NeedsTranscode != filtered[j].NeedsTranscode {
			return filtered[i].NeedsTranscode
		}
		return filtered[i].SizeBytes > filtered[j].SizeBytes
	})
	total := len(filtered)
	if offset >= total {
		return []MediaFile{}, total, nil
	}
	if limit <= 0 {
		limit = 100
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return filtered[offset:end], total, nil
}

func matchesFileFilter(f MediaFile, filter string) bool {
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "", "all":
		return true
	case "needs_transcode":
		return f.NeedsTranscode
	case FlagNonHEVC, FlagHEAAC51, FlagIncompatibleAudio, FlagMissingDefaultAudio:
		for _, fl := range f.ComplianceFlags {
			if fl == filter {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func (m *MemoryStore) DeleteMissingMediaFiles(_ context.Context, seenPaths map[string]struct{}) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	removed := 0
	for id, f := range m.files {
		if _, ok := seenPaths[f.FilePath]; !ok {
			delete(m.files, id)
			removed++
		}
	}
	return removed, nil
}

func (m *MemoryStore) ListTranscodeProfiles(_ context.Context) ([]TranscodeProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TranscodeProfile, 0, len(m.profiles))
	for _, p := range m.profiles {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (m *MemoryStore) GetTranscodeProfile(_ context.Context, id string) (*TranscodeProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.profiles[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (m *MemoryStore) GetDefaultTranscodeProfile(_ context.Context) (*TranscodeProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.profiles {
		if p.IsDefault {
			cp := p
			return &cp, nil
		}
	}
	for _, p := range m.profiles {
		cp := p
		return &cp, nil
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) UpsertTranscodeProfile(_ context.Context, p *TranscodeProfile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = uuid.NewString()
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.IsDefault {
		for id, existing := range m.profiles {
			if id != p.ID && existing.IsDefault {
				existing.IsDefault = false
				m.profiles[id] = existing
			}
		}
	}
	m.profiles[p.ID] = *p
	return nil
}

func (m *MemoryStore) DeleteTranscodeProfile(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.profiles, id)
	return nil
}

func (m *MemoryStore) CreateTranscodeJob(_ context.Context, j *TranscodeJob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if j.ID == "" {
		j.ID = uuid.NewString()
	}
	if j.CreatedAt.IsZero() {
		j.CreatedAt = now
	}
	j.UpdatedAt = now
	m.jobs[j.ID] = *j
	return nil
}

func (m *MemoryStore) GetTranscodeJob(_ context.Context, id string) (*TranscodeJob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &j, nil
}

func (m *MemoryStore) UpdateTranscodeJob(_ context.Context, j *TranscodeJob) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[j.ID]; !ok {
		return ErrNotFound
	}
	j.UpdatedAt = time.Now().UTC()
	m.jobs[j.ID] = *j
	return nil
}

func (m *MemoryStore) ListTranscodeJobs(_ context.Context, status string, limit int) ([]TranscodeJob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TranscodeJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		if status != "" && status != "all" && j.Status != status {
			continue
		}
		out = append(out, j)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) NextQueuedTranscodeJob(_ context.Context) (*TranscodeJob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var best *TranscodeJob
	for _, j := range m.jobs {
		if j.Status != JobStatusQueued {
			continue
		}
		cp := j
		if best == nil || cp.CreatedAt.Before(best.CreatedAt) {
			best = &cp
		}
	}
	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

func (m *MemoryStore) GetTranscodeStats(_ context.Context) (TranscodeStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var st TranscodeStats
	for _, f := range m.files {
		st.TotalFiles++
		st.TotalLibraryBytes += f.SizeBytes
		if f.NeedsTranscode {
			st.NeedsTranscodeCount++
		}
		for _, fl := range f.ComplianceFlags {
			switch fl {
			case FlagNonHEVC:
				st.NonHEVCCount++
			case FlagHEAAC51:
				st.HEAAC51Count++
			case FlagMissingDefaultAudio:
				st.MissingDefaultCount++
			}
		}
	}
	for _, j := range m.jobs {
		switch j.Status {
		case JobStatusQueued:
			st.QueuedJobs++
		case JobStatusRunning:
			st.RunningJobs++
		case JobStatusCompleted:
			st.CompletedJobs++
			if j.Mode == JobModeExecute {
				st.TotalBytesSaved += j.BytesSaved
				st.TotalOriginalEncoded += j.OriginalBytes
			}
		case JobStatusFailed:
			st.FailedJobs++
		}
	}
	return st, nil
}

func (m *MemoryStore) CreateAuditRun(_ context.Context, run *AuditRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	m.runs[run.ID] = *run
	return nil
}

func (m *MemoryStore) UpdateAuditRun(_ context.Context, run *AuditRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[run.ID] = *run
	return nil
}

func (m *MemoryStore) InsertAuditFindings(_ context.Context, findings []AuditFinding) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for i := range findings {
		if findings[i].ID == "" {
			findings[i].ID = uuid.NewString()
		}
		if findings[i].CreatedAt.IsZero() {
			findings[i].CreatedAt = now
		}
		m.findings[findings[i].ID] = findings[i]
	}
	return nil
}

func (m *MemoryStore) GetAuditRun(_ context.Context, id string) (*AuditRunDetail, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	run, ok := m.runs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return m.buildRunDetail(run), nil
}

func (m *MemoryStore) GetLatestAuditRun(_ context.Context) (*AuditRunDetail, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var latest *AuditRun
	for _, r := range m.runs {
		cp := r
		if latest == nil || cp.StartedAt.After(latest.StartedAt) {
			latest = &cp
		}
	}
	if latest == nil {
		return nil, ErrNotFound
	}
	return m.buildRunDetail(*latest), nil
}

func (m *MemoryStore) buildRunDetail(run AuditRun) *AuditRunDetail {
	fs := make([]AuditFinding, 0)
	for _, f := range m.findings {
		if f.RunID == run.ID {
			fs = append(fs, f)
		}
	}
	sort.Slice(fs, func(i, j int) bool {
		si, sj := severityRank(fs[i].Severity), severityRank(fs[j].Severity)
		if si != sj {
			return si < sj
		}
		return fs[i].CreatedAt.Before(fs[j].CreatedAt)
	})
	return &AuditRunDetail{Run: run, Findings: fs}
}

func severityRank(s string) int {
	switch s {
	case "critical":
		return 0
	case "warning":
		return 1
	default:
		return 2
	}
}

func (m *MemoryStore) ListAuditRuns(_ context.Context, limit int) ([]AuditRun, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]AuditRun, 0, len(m.runs))
	for _, r := range m.runs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) GetAuditFinding(_ context.Context, id string) (*AuditFinding, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	f, ok := m.findings[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &f, nil
}

func (m *MemoryStore) ResolveAuditFinding(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.findings[id]
	if !ok {
		return ErrNotFound
	}
	now := time.Now().UTC()
	f.Resolved = true
	f.ResolvedAt = &now
	m.findings[id] = f
	return nil
}
