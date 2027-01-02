package domain

import (
	"context"

	"github.com/jaymart1983/media/internal/usenet"
)

// CatalogProvider abstracts external movie/TV discovery & metadata catalogs.
type CatalogProvider interface {
	Name() string
	Configured(ctx context.Context) bool
	Discover(ctx context.Context, req DiscoverQuery) (*DiscoverResult, error)
	Search(ctx context.Context, query string, mediaType string, page int) (*DiscoverResult, error)
	Details(ctx context.Context, mediaType string, tmdbID int) (*TitleDetails, error)
	Providers(ctx context.Context) []StreamingProvider
	Genres(ctx context.Context, mediaType string) ([]Genre, error)
}

// TranscodeEngine abstracts file probing, rule evaluation, and hardware/CPU transcoding.
// Implements ffmpeg/ffprobe with Intel QSV (hevc_qsv) and CPU libx265 fallback.
type TranscodeEngine interface {
	Name() string
	Capabilities(ctx context.Context) TranscodeCapabilities
	ProbeFile(ctx context.Context, path string) (*ProbeResult, error)
	EvaluateFile(file *MediaFile, profile *TranscodeProfile, caps TranscodeCapabilities) TranscodePlan
	Execute(ctx context.Context, job *TranscodeJob, file *MediaFile, profile *TranscodeProfile, onProgress func(TranscodeProgress)) (*TranscodeOutcome, error)
}

// AuditEngine abstracts scheduled/on-demand media health audits and AI triage + 1-click fixes.
type AuditEngine interface {
	Name() string
	RunAudit(ctx context.Context, trigger string, userID string) (*AuditRunDetail, error)
	ApplyFix(ctx context.Context, finding *AuditFinding, userID string) (*FixResult, error)
}

// Store persists all Media domain state in PostgreSQL (or in-memory for tests/dev).
type Store interface {
	// Integration settings
	ListSettings(ctx context.Context) ([]SettingRecord, error)
	UpsertSetting(ctx context.Context, rec SettingRecord) error
	DeleteSetting(ctx context.Context, key string) error

	// Media requests
	CreateRequest(ctx context.Context, req *MediaRequest) error
	ListRequests(ctx context.Context, limit int) ([]MediaRequest, error)

	// Media files
	UpsertMediaFile(ctx context.Context, f *MediaFile) error
	GetMediaFile(ctx context.Context, id string) (*MediaFile, error)
	GetMediaFileByPath(ctx context.Context, filePath string) (*MediaFile, error)
	ListMediaFiles(ctx context.Context, filter string, query string, limit int, offset int) ([]MediaFile, int, error)
	DeleteMissingMediaFiles(ctx context.Context, seenPaths map[string]struct{}) (int, error)

	// Transcode profiles
	ListTranscodeProfiles(ctx context.Context) ([]TranscodeProfile, error)
	GetTranscodeProfile(ctx context.Context, id string) (*TranscodeProfile, error)
	GetDefaultTranscodeProfile(ctx context.Context) (*TranscodeProfile, error)
	UpsertTranscodeProfile(ctx context.Context, p *TranscodeProfile) error
	DeleteTranscodeProfile(ctx context.Context, id string) error

	// Transcode jobs
	CreateTranscodeJob(ctx context.Context, j *TranscodeJob) error
	GetTranscodeJob(ctx context.Context, id string) (*TranscodeJob, error)
	UpdateTranscodeJob(ctx context.Context, j *TranscodeJob) error
	ListTranscodeJobs(ctx context.Context, status string, limit int) ([]TranscodeJob, error)
	NextQueuedTranscodeJob(ctx context.Context) (*TranscodeJob, error)
	GetTranscodeStats(ctx context.Context) (TranscodeStats, error)

	// Audits
	CreateAuditRun(ctx context.Context, run *AuditRun) error
	UpdateAuditRun(ctx context.Context, run *AuditRun) error
	InsertAuditFindings(ctx context.Context, findings []AuditFinding) error
	GetAuditRun(ctx context.Context, id string) (*AuditRunDetail, error)
	GetLatestAuditRun(ctx context.Context) (*AuditRunDetail, error)
	ListAuditRuns(ctx context.Context, limit int) ([]AuditRun, error)
	GetAuditFinding(ctx context.Context, id string) (*AuditFinding, error)
	ResolveAuditFinding(ctx context.Context, id string) error

	// Phase 2: Newznab indexers, Cinema library items, Watchlist & Download activities
	ListNewznabIndexers(ctx context.Context) ([]NewznabIndexer, error)
	UpsertNewznabIndexer(ctx context.Context, idx *NewznabIndexer) error
	DeleteNewznabIndexer(ctx context.Context, id string) error

	UpsertLibraryItem(ctx context.Context, item *CinemaLibraryItem) error
	GetLibraryItem(ctx context.Context, id string) (*CinemaLibraryItem, error)
	DeleteLibraryItem(ctx context.Context, id string) error
	ListLibraryItems(ctx context.Context, mediaType string, query string, limit int) ([]CinemaLibraryItem, error)
	DeleteMissingLibraryItems(ctx context.Context, seenPaths map[string]struct{}) (int, error)

	UpsertWatchlistItem(ctx context.Context, item *WatchlistItem) error
	ListWatchlistItems(ctx context.Context, status string) ([]WatchlistItem, error)
	DeleteWatchlistItem(ctx context.Context, id string) error

	CreateDownloadActivity(ctx context.Context, act *DownloadActivity) error
	UpdateDownloadActivity(ctx context.Context, act *DownloadActivity) error
	GetDownloadActivity(ctx context.Context, id string) (*DownloadActivity, error)
	ListDownloadActivities(ctx context.Context, limit int) ([]DownloadActivity, error)
	DeleteDownloadActivity(ctx context.Context, id string) error

	// Phase 2/3: Watch Progress & 6-Char TV Pairing
	UpsertWatchProgress(ctx context.Context, wp *WatchProgress) error
	GetWatchProgress(ctx context.Context, userID string, libraryItemID string) (*WatchProgress, error)
	ListWatchProgress(ctx context.Context, userID string, limit int) ([]WatchProgress, error)

	CreateTVPairingCode(ctx context.Context, pc *TVPairingCode) error
	GetTVPairingCode(ctx context.Context, code string) (*TVPairingCode, error)
	UpdateTVPairingCode(ctx context.Context, pc *TVPairingCode) error

	CreateTVDevice(ctx context.Context, dev *TVDevice) error
	GetTVDeviceByTokenHash(ctx context.Context, tokenHash string) (*TVDevice, error)
	ListTVDevices(ctx context.Context, userID string) ([]TVDevice, error)
	TouchTVDevice(ctx context.Context, id string) error
	RevokeTVDevice(ctx context.Context, id string, userID string) error

	// Phase 3B: 4-Digit Code-Gated TV APK Downloads
	CreateTVAppDownloadCode(ctx context.Context, c *TVAppDownloadCode) error
	GetActiveTVAppDownloadCodeByHash(ctx context.Context, codeHash string) (*TVAppDownloadCode, error)
	ListTVAppDownloadCodes(ctx context.Context, userID string, limit int) ([]TVAppDownloadCode, error)
	UpdateTVAppDownloadCode(ctx context.Context, c *TVAppDownloadCode) error
	IncrementFailedTVAppDownloadCodes(ctx context.Context, maxFailures int) error
	RevokeTVAppDownloadCode(ctx context.Context, id string, userID string) error

	// Phase 4 (PR #6): Persistent Discover SWR Cache
	GetDiscoverCache(ctx context.Context, key string) (*DiscoverCacheEntry, error)
	UpsertDiscoverCache(ctx context.Context, entry *DiscoverCacheEntry) error
	PruneExpiredDiscoverCache(ctx context.Context) (int, error)

	// Phase 5 (PR #7): Persisted Cinema UI Preferences (per-surface: web | mobile | tv)
	GetUserUIPrefs(ctx context.Context, userID string) (*UserUIPrefs, error)
	GetUserSurfaceUIPrefs(ctx context.Context, userID, surface string) (*UserUIPrefs, error)
	UpsertUserUIPrefs(ctx context.Context, prefs *UserUIPrefs) error

	// Phase 7: Household Viewer Profiles & Contextual "For You" Watch Events
	ListHouseholdViewers(ctx context.Context) ([]HouseholdViewer, error)
	GetHouseholdViewer(ctx context.Context, id string) (*HouseholdViewer, error)
	CreateHouseholdViewer(ctx context.Context, v *HouseholdViewer) error
	UpdateHouseholdViewer(ctx context.Context, v *HouseholdViewer) error
	DeleteHouseholdViewer(ctx context.Context, id string) error
	RecordViewerWatchEvent(ctx context.Context, ev *ViewerWatchEvent) error
	ListViewerWatchEvents(ctx context.Context, viewerID string, limit int) ([]ViewerWatchEvent, error)

	// Per-Viewer Watch Progress, Group Roll-Down & Branching
	UpsertViewerWatchProgress(ctx context.Context, p *ViewerWatchProgress) error
	GetViewerWatchProgress(ctx context.Context, viewerID, libraryItemID string) (*ViewerWatchProgress, error)
	ListViewerWatchProgressByItem(ctx context.Context, libraryItemID string) ([]ViewerWatchProgress, error)
	ListAllViewerWatchProgress(ctx context.Context) ([]ViewerWatchProgress, error)

	// Phase 6: Native Go Usenet Engine, Quality Profiles, Blocklist & TV Monitoring
	ListUsenetServers(ctx context.Context) ([]UsenetServerRecord, error)
	UpsertUsenetServer(ctx context.Context, srv *UsenetServerRecord) error
	DeleteUsenetServer(ctx context.Context, id string) error

	ListQualityProfiles(ctx context.Context) ([]QualityProfile, error)
	GetQualityProfile(ctx context.Context, id string) (*QualityProfile, error)
	GetDefaultQualityProfile(ctx context.Context) (*QualityProfile, error)
	UpsertQualityProfile(ctx context.Context, p *QualityProfile) error
	DeleteQualityProfile(ctx context.Context, id string) error

	ListReleaseBlocklist(ctx context.Context, limit int) ([]ReleaseBlocklistEntry, error)
	AddReleaseBlocklist(ctx context.Context, entry *ReleaseBlocklistEntry) error
	DeleteReleaseBlocklist(ctx context.Context, id string) error

	UpsertUsenetJob(ctx context.Context, job *usenet.Job) error
	GetUsenetJob(ctx context.Context, id string) (*usenet.Job, error)
	ListUsenetJobs(ctx context.Context, limit int) ([]usenet.Job, error)

	// Phase 8: Visual Node-RED Media Flows & Rule Engine
	ListMediaFlows(ctx context.Context) ([]MediaFlowRecord, error)
	GetMediaFlow(ctx context.Context, id string) (*MediaFlowRecord, error)
	UpsertMediaFlow(ctx context.Context, f *MediaFlowRecord) error
	DeleteMediaFlow(ctx context.Context, id string) error
	RecordMediaFlowRun(ctx context.Context, run *MediaFlowRunRecord) error
	ListMediaFlowRuns(ctx context.Context, flowID string, limit int) ([]MediaFlowRunRecord, error)
	DeleteUsenetJob(ctx context.Context, id string) error

	ListMonitoredSeries(ctx context.Context) ([]MonitoredSeries, error)
	GetMonitoredSeries(ctx context.Context, tmdbID int) (*MonitoredSeries, error)
	UpsertMonitoredSeries(ctx context.Context, ms *MonitoredSeries) error

	// Phase 9: NZB Blocklist, Hidden Non-Library Media & Human-Readable Activity Log
	ListNZBBlocklist(ctx context.Context, limit int) ([]NZBBlocklistEntry, error)
	AddNZBBlocklist(ctx context.Context, entry *NZBBlocklistEntry) error
	DeleteNZBBlocklist(ctx context.Context, id string) error

	ListHiddenMedia(ctx context.Context) ([]HiddenMediaItem, error)
	UpsertHiddenMedia(ctx context.Context, item *HiddenMediaItem) error
	DeleteHiddenMedia(ctx context.Context, mediaType string, tmdbID int) (*HiddenMediaItem, error)

	RecordActivity(ctx context.Context, entry *ActivityLogEntry) error
	ListActivityLog(ctx context.Context, category string, query string, limit int) ([]ActivityLogEntry, error)

	// Phase 10: Cross-App Continue Watching (MediaSession + WatchNext)
	UpsertExternalWatchProgress(ctx context.Context, p *ExternalWatchProgress) error
	ListExternalWatchProgress(ctx context.Context, userID string, limit int) ([]ExternalWatchProgress, error)
	DeleteExternalWatchProgress(ctx context.Context, userID, id string) error

	// Parental Alerts & Media Markers (0021)
	CreateParentalAlert(ctx context.Context, a *ParentalAlert) error
	ListParentalAlerts(ctx context.Context, includeDismissed bool, limit int) ([]ParentalAlert, error)
	DismissParentalAlert(ctx context.Context, id string) error
	DismissAllParentalAlerts(ctx context.Context) error
	UpsertMediaMarkers(ctx context.Context, m *MediaMarkers) error
	GetMediaMarkers(ctx context.Context, libraryItemID string) (*MediaMarkers, error)
	ListMediaMarkers(ctx context.Context) ([]MediaMarkers, error)
}
