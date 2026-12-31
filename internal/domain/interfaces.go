package domain

import (
	"context"

	"github.com/jaymart1983/media/internal/usenet"
)

// CatalogProvider abstracts external movie/TV discovery & metadata catalogs.
// V1 implements TMDB Watch Providers; Phase 2 can add alternative catalogs without UI/DB changes.
type CatalogProvider interface {
	Name() string
	Configured(ctx context.Context) bool
	Discover(ctx context.Context, req DiscoverQuery) (*DiscoverResult, error)
	Search(ctx context.Context, query string, mediaType string, page int) (*DiscoverResult, error)
	Details(ctx context.Context, mediaType string, tmdbID int) (*TitleDetails, error)
	Providers(ctx context.Context) []StreamingProvider
	Genres(ctx context.Context, mediaType string) ([]Genre, error)
}

// LibraryProvider abstracts the media server library (V1: Plex; Phase 2: native HLS / Jellyfin).
type LibraryProvider interface {
	Name() string
	Configured(ctx context.Context) bool
	Health(ctx context.Context) LibraryHealth
	Inventory(ctx context.Context) (*LibraryInventory, error)
	RefreshLibrary(ctx context.Context, sectionKey string) error
	ProxyPoster(ctx context.Context, plexPath string) ([]byte, string, error)
}

// AcquisitionProvider abstracts title requests, downloaders, and *arr queues.
// V1 implements Radarr + Sonarr + NZBGet; Phase 2 can plug in direct Newznab/Prowlarr.
type AcquisitionProvider interface {
	Name() string
	Configured(ctx context.Context) bool
	StatusSnapshot(ctx context.Context) (*AcquisitionSnapshot, error)
	ListProfilesAndFolders(ctx context.Context, mediaType string) (*ArrOptions, error)
	RequestTitle(ctx context.Context, req RequestTitleInput) (*RequestTitleResult, error)
	TriggerSearch(ctx context.Context, service string, externalID int) error
	TriggerRefresh(ctx context.Context, service string, path string) error
	BlocklistAndReplace(ctx context.Context, service string, externalID int, fileID int) (string, error)
	NZBGetAction(ctx context.Context, action string, nzbID int) error
}

// TranscodeEngine abstracts file probing, rule evaluation, and hardware/CPU transcoding.
// V1 implements ffmpeg/ffprobe with Intel QSV (hevc_qsv) and CPU libx265 fallback.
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
	ListLibraryItems(ctx context.Context, mediaType string, query string, limit int) ([]CinemaLibraryItem, error)
	DeleteMissingLibraryItems(ctx context.Context, seenPaths map[string]struct{}) (int, error)

	UpsertWatchlistItem(ctx context.Context, item *WatchlistItem) error
	ListWatchlistItems(ctx context.Context, status string) ([]WatchlistItem, error)
	DeleteWatchlistItem(ctx context.Context, id string) error

	CreateDownloadActivity(ctx context.Context, act *DownloadActivity) error
	UpdateDownloadActivity(ctx context.Context, act *DownloadActivity) error
	GetDownloadActivity(ctx context.Context, id string) (*DownloadActivity, error)
	ListDownloadActivities(ctx context.Context, limit int) ([]DownloadActivity, error)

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

	// Phase 5 (PR #7): Persisted Cinema UI Preferences
	GetUserUIPrefs(ctx context.Context, userID string) (*UserUIPrefs, error)
	UpsertUserUIPrefs(ctx context.Context, prefs *UserUIPrefs) error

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
	DeleteUsenetJob(ctx context.Context, id string) error

	ListMonitoredSeries(ctx context.Context) ([]MonitoredSeries, error)
	GetMonitoredSeries(ctx context.Context, tmdbID int) (*MonitoredSeries, error)
	UpsertMonitoredSeries(ctx context.Context, ms *MonitoredSeries) error
}
