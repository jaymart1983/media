package domain

import (
	"strings"
	"time"
)

// Local availability statuses computed natively from core.library_items, core.usenet_jobs, and core.watchlist_items.
const (
	LocalStatusInLibrary    = "in_library"
	LocalStatusDownloading  = "downloading"
	LocalStatusMonitored    = "monitored"
	LocalStatusNotInLibrary = "not_in_library"
)

// Transcode job statuses.
const (
	JobStatusQueued    = "queued"
	JobStatusRunning   = "running"
	JobStatusPaused    = "paused"
	JobStatusCompleted = "completed"
	JobStatusFailed    = "failed"
	JobStatusCancelled = "cancelled"
	JobStatusSkipped   = "skipped"
)

// Transcode job execution modes.
const (
	JobModeExecute = "execute"
	JobModeDryRun  = "dry_run"
)

// Compliance flags detected on scanned local media files.
const (
	FlagNonHEVC             = "non_hevc"
	FlagHEAAC51             = "he_aac_51"
	FlagIncompatibleAudio   = "incompatible_audio"
	FlagMissingDefaultAudio = "missing_default_audio"
	FlagSubtitleMismatch    = "subtitle_flag_mismatch"
	FlagSuspectedCAM        = "suspected_cam_ts"
	FlagCorruptFile         = "corrupt_file"
)

// Audit fix actions (100% native).
const (
	FixActionNone                  = "none"
	FixActionQueueTranscode        = "queue_transcode"
	FixActionFixSubtitles          = "fix_subtitles"
	FixActionUsenetRetry           = "usenet_retry"
	FixActionUsenetBlocklistRegrab = "usenet_blocklist_regrab"
	FixActionUsenetResume          = "usenet_resume"
)

// StreamingProvider represents a TMDB Watch Provider filter chip.
type StreamingProvider struct {
	ID    int    `json:"id"`
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Genre represents a TMDB movie or TV genre.
type Genre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// DiscoverQuery configures a browse or search request against CatalogProvider.
type DiscoverQuery struct {
	Section       string // trending | popular | recent | upcoming | new | blockbusters | movies | tv
	MediaType     string // all | movie | tv
	ReleaseFilter string // current | future | all
	ProviderID    int    // TMDB watch provider ID (0 = all / flow-configured)
	ProviderIDs   []int  // Multi-provider OR filter from Non-Library Flow Sources node
	IncludeCinema bool   // Include US theatrical / in-theaters titles alongside streaming providers
	GenreID       int
	Region        string // ISO-3166-1 alpha-2, default US (or ALL)
	OrigLanguage  string // ISO-639-1 original language filter (e.g. en, es, ja, all)
	OriginCountry string // ISO-3166-1 origin country bias/filter (e.g. US, GB, ALL)
	MajorOnly     bool   // prioritize mainstream/higher-budget releases via vote/popularity thresholds
	FlowHash      string // compiled Non-Library flow hash for cache busting
	Page          int
	Query         string
}

// DiscoverItem is a single movie or TV show card enriched with local library status.
type DiscoverItem struct {
	TMDBID           int      `json:"tmdb_id"`
	MediaType        string   `json:"media_type"` // movie | tv
	Title            string   `json:"title"`
	Year             int      `json:"year,omitempty"`
	ReleaseDate      string   `json:"release_date,omitempty"`
	Overview         string   `json:"overview,omitempty"`
	PosterURL        string   `json:"poster_url,omitempty"`
	BackdropURL      string   `json:"backdrop_url,omitempty"`
	VoteAverage      float64  `json:"vote_average"`
	VoteCount        int      `json:"vote_count,omitempty"`
	Popularity       float64  `json:"popularity,omitempty"`
	OriginalLanguage string   `json:"original_language,omitempty"`
	OriginCountry    []string `json:"origin_country,omitempty"`
	GenreIDs         []int    `json:"genre_ids,omitempty"`
	LocalStatus      string   `json:"local_status"` // in_library | downloading | monitored | not_in_library
	LocalDetail      string   `json:"local_detail,omitempty"`
	LibraryItemID    string   `json:"library_item_id,omitempty"`
	ProviderNames    []string `json:"provider_names,omitempty"`
}

// DiscoverResult is a paginated catalog response.
type DiscoverResult struct {
	Section      string         `json:"section"`
	Region       string         `json:"region"`
	Page         int            `json:"page"`
	TotalPages   int            `json:"total_pages"`
	TotalResults int            `json:"total_results"`
	Configured   bool           `json:"configured"`
	Notice       string         `json:"notice,omitempty"`
	Items        []DiscoverItem `json:"items"`
}

// CastMember is a top-billed actor in TitleDetails.
type CastMember struct {
	ID         int    `json:"id,omitempty"`
	Name       string `json:"name"`
	Character  string `json:"character,omitempty"`
	ProfileURL string `json:"profile_url,omitempty"`
}

// PersonProfile summarizes a TMDB actor/person.
type PersonProfile struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	ProfileURL string `json:"profile_url,omitempty"`
}

// PersonCreditsResult holds an actor's profile and combined TMDB filmography.
type PersonCreditsResult struct {
	Person PersonProfile  `json:"person"`
	Items  []DiscoverItem `json:"items"`
}

// WatchProviderBadge represents streaming/rent/buy availability for a title.
type WatchProviderBadge struct {
	ID               int    `json:"id"`
	Name             string `json:"name"`
	LogoURL          string `json:"logo_url,omitempty"`
	Category         string `json:"category"` // flatrate | free | ads | rent | buy
	AndroidTVPackage string `json:"android_tv_package,omitempty"`
	AndroidTVURL     string `json:"android_tv_url,omitempty"`
	WebURL           string `json:"web_url,omitempty"`
}

// TitleDetails is the full modal/drawer payload for a movie or TV show.
type TitleDetails struct {
	TMDBID         int                  `json:"tmdb_id"`
	MediaType      string               `json:"media_type"`
	Title          string               `json:"title"`
	Tagline        string               `json:"tagline,omitempty"`
	Year           int                  `json:"year,omitempty"`
	ReleaseDate    string               `json:"release_date,omitempty"`
	Overview       string               `json:"overview,omitempty"`
	PosterURL      string               `json:"poster_url,omitempty"`
	BackdropURL    string               `json:"backdrop_url,omitempty"`
	VoteAverage    float64              `json:"vote_average"`
	RuntimeMinutes int                  `json:"runtime_minutes,omitempty"`
	SeasonCount    int                  `json:"season_count,omitempty"`
	EpisodeCount   int                  `json:"episode_count,omitempty"`
	Status         string               `json:"status,omitempty"`
	IMDBID         string               `json:"imdb_id,omitempty"`
	TVDBID         int                  `json:"tvdb_id,omitempty"`
	Genres          []Genre              `json:"genres,omitempty"`
	Certification   string               `json:"certification,omitempty"`
	CollectionID    int                  `json:"collection_id,omitempty"`
	CollectionName  string               `json:"collection_name,omitempty"`
	Director        string               `json:"director,omitempty"`
	Cast            []CastMember         `json:"cast,omitempty"`
	Similar           []DiscoverItem       `json:"similar,omitempty"`
	WatchProviders    []WatchProviderBadge `json:"watch_providers,omitempty"`
	AvailabilityLabel string               `json:"availability_label,omitempty"`
	LocalStatus       string               `json:"local_status"`
	LocalDetail    string               `json:"local_detail,omitempty"`
	CanRequest      bool                 `json:"can_request"`
	RequestService  string               `json:"request_service,omitempty"` // native_usenet
	TrailerKey      string               `json:"trailer_key,omitempty"`
	TrailerName     string               `json:"trailer_name,omitempty"`
	TrailerEmbedURL string               `json:"trailer_embed_url,omitempty"`
	InWatchlist     bool                 `json:"in_watchlist"`
	LibraryItemID   string               `json:"library_item_id,omitempty"`
	WatchProgress   *WatchProgress       `json:"watch_progress,omitempty"`
}

// RequestTitleInput is the payload for requesting a movie or TV series via Native Usenet.
type RequestTitleInput struct {
	TMDBID           int    `json:"tmdb_id"`
	MediaType        string `json:"media_type"` // movie | tv
	Title            string `json:"title"`
	Year             int    `json:"year"`
	PosterURL        string `json:"poster_url"`
	SeasonNumber     int    `json:"season_number,omitempty"`
	EpisodeNumber    int    `json:"episode_number,omitempty"`
	QualityProfileID int    `json:"quality_profile_id"`
	RootFolderPath   string `json:"root_folder_path"`
	SearchNow        bool   `json:"search_now"`
}

// MediaRequest is a persisted request row in core.media_requests.
type MediaRequest struct {
	ID               string    `json:"id"`
	UserID           string    `json:"user_id"`
	TMDBID           int       `json:"tmdb_id"`
	MediaType        string    `json:"media_type"`
	Title            string    `json:"title"`
	Year             int       `json:"year"`
	PosterPath       string    `json:"poster_path,omitempty"`
	TargetService    string    `json:"target_service"`
	ExternalID       int       `json:"external_id"`
	QualityProfileID int       `json:"quality_profile_id"`
	RootFolderPath   string    `json:"root_folder_path"`
	Status           string    `json:"status"`
	ErrorMessage     string    `json:"error_message,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// AudioStreamInfo describes one audio stream parsed from ffprobe.
type AudioStreamInfo struct {
	StreamIndex int    `json:"stream_index"` // absolute stream index
	AudioIndex  int    `json:"audio_index"`  // 0-based audio track index
	Codec       string `json:"codec"`
	Profile     string `json:"profile,omitempty"`
	Channels    int    `json:"channels"`
	ChannelLayout string `json:"channel_layout,omitempty"`
	Bitrate     int64  `json:"bitrate,omitempty"`
	Language    string `json:"language,omitempty"`
	Title       string `json:"title,omitempty"`
	IsDefault   bool   `json:"is_default"`
	IsHEAAC     bool   `json:"is_he_aac"`
}

// MediaFile represents an indexed local media file.
type MediaFile struct {
	ID              string            `json:"id"`
	FilePath        string            `json:"file_path"`
	RelPath         string            `json:"rel_path"`
	LibraryFolder   string            `json:"library_folder"`
	FileName        string            `json:"file_name"`
	Container       string            `json:"container"`
	SizeBytes       int64             `json:"size_bytes"`
	MtimeUnix       int64             `json:"mtime_unix"`
	DurationSec     float64           `json:"duration_sec"`
	VideoCodec      string            `json:"video_codec"`
	VideoProfile    string            `json:"video_profile,omitempty"`
	Width           int               `json:"width"`
	Height          int               `json:"height"`
	HDR             bool              `json:"hdr"`
	AudioCodec      string            `json:"audio_codec"`
	AudioProfile    string            `json:"audio_profile,omitempty"`
	AudioChannels   int               `json:"audio_channels"`
	AudioDefaultOK  bool              `json:"audio_default_ok"`
	AudioStreams    []AudioStreamInfo `json:"audio_streams"`
	ProbeJSON       map[string]any    `json:"probe_json,omitempty"`
	ComplianceFlags []string          `json:"compliance_flags"`
	NeedsTranscode  bool              `json:"needs_transcode"`
	LastScannedAt   time.Time         `json:"last_scanned_at"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// SubtitleStreamInfo describes one subtitle stream parsed from ffprobe.
type SubtitleStreamInfo struct {
	StreamIndex int    `json:"stream_index"` // absolute stream index
	SubIndex    int    `json:"sub_index"`    // 0-based subtitle track index (mkvpropedit uses sub_index+1)
	Codec       string `json:"codec"`
	Language    string `json:"language,omitempty"`
	Title       string `json:"title,omitempty"`
	IsDefault   bool   `json:"is_default"`
	IsForced    bool   `json:"is_forced"`
	IsSDH       bool   `json:"is_sdh"`
}

// IntegrityCheckResult captures deep integrity validation of a media file.
type IntegrityCheckResult struct {
	FilePath          string   `json:"file_path"`
	Exists            bool     `json:"exists"`
	SizeBytes         int64    `json:"size_bytes"`
	AllZeroSuspected  bool     `json:"all_zero_suspected"`
	FFprobeError      string   `json:"ffprobe_error,omitempty"`
	DecodeErrors      []string `json:"decode_errors,omitempty"`
	RuntimeRatio      float64  `json:"runtime_ratio,omitempty"`
	Truncated         bool     `json:"truncated"`
	Healthy           bool     `json:"healthy"`
	Summary           string   `json:"summary"`
}

// ProbeResult is the structured output of ffprobe on a media file.
type ProbeResult struct {
	Container       string
	SizeBytes       int64
	DurationSec     float64
	VideoCodec      string
	VideoProfile    string
	Width           int
	Height          int
	HDR             bool
	AudioCodec      string
	AudioProfile    string
	AudioChannels   int
	AudioDefaultOK  bool
	AudioStreams    []AudioStreamInfo
	SubtitleStreams []SubtitleStreamInfo
	RawJSON         map[string]any
}

// TranscodeProfile defines configurable video/audio encoding rules.
type TranscodeProfile struct {
	ID                         string    `json:"id"`
	Name                       string    `json:"name"`
	Description                string    `json:"description"`
	IsDefault                  bool      `json:"is_default"`
	Enabled                    bool      `json:"enabled"`
	TargetVideoCodec           string    `json:"target_video_codec"`
	PreferQSV                  bool      `json:"prefer_qsv"`
	CPUFallback                bool      `json:"cpu_fallback"`
	VideoCRF                   int       `json:"video_crf"`
	QSVGlobalQuality           int       `json:"qsv_global_quality"`
	SkipIfHEVC                 bool      `json:"skip_if_hevc"`
	NormalizeAudio             bool      `json:"normalize_audio"`
	TargetAudioCodec           string    `json:"target_audio_codec"`
	TargetAudioBitrate         string    `json:"target_audio_bitrate"`
	TargetAudioChannels        int       `json:"target_audio_channels"`
	IncompatibleAudioCodecs    []string  `json:"incompatible_audio_codecs"`
	EnforceEnglishDefaultAudio bool      `json:"enforce_english_default_audio"`
	KeepBackup                 bool      `json:"keep_backup"`
	OutputContainer            string    `json:"output_container"`
	CreatedAt                  time.Time `json:"created_at"`
	UpdatedAt                  time.Time `json:"updated_at"`
}

// TranscodeCapabilities reports ffmpeg, ffprobe, mkvpropedit, and Intel QSV/VAAPI hardware availability.
type TranscodeCapabilities struct {
	FFmpegAvailable      bool   `json:"ffmpeg_available"`
	FFprobeAvailable     bool   `json:"ffprobe_available"`
	MkvpropeditAvailable bool   `json:"mkvpropedit_available"`
	DRIAvailable         bool   `json:"dri_available"`
	DRIDevice            string `json:"dri_device,omitempty"`
	QSVAvailable         bool   `json:"qsv_available"`
	ActiveEncoder        string `json:"active_encoder"` // hevc_qsv | libx265 | unavailable
	FFmpegVersion        string `json:"ffmpeg_version,omitempty"`
}

// TranscodePlan describes the exact action and ffmpeg argv computed for a file + profile.
type TranscodePlan struct {
	NeedsWork       bool     `json:"needs_work"`
	SkipReason      string   `json:"skip_reason,omitempty"`
	VideoAction     string   `json:"video_action"` // hevc_qsv | libx265 | copy
	AudioAction     string   `json:"audio_action"` // normalize_eac3 | fix_default_only | copy
	PrimaryAudioIdx int      `json:"primary_audio_idx"`
	Summary         string   `json:"summary"`
	EncoderUsed     string   `json:"encoder_used"`
	OutputExt       string   `json:"output_ext"`
	Args            []string `json:"args"`
	CommandString   string   `json:"command_string"`
}

// TranscodeProgress is emitted during an active ffmpeg job.
type TranscodeProgress struct {
	JobID       string  `json:"job_id"`
	ProgressPct float64 `json:"progress_pct"`
	FPS         float64 `json:"fps"`
	ETASeconds  int     `json:"eta_seconds"`
	Status      string  `json:"status"`
}

// TranscodeOutcome is returned by TranscodeEngine.Execute.
type TranscodeOutcome struct {
	Skipped       bool
	SkipReason    string
	EncoderUsed   string
	PlannedAction string
	CommandString string
	OriginalBytes int64
	OutputBytes   int64
	BytesSaved    int64
	OutputPath    string
	UpdatedProbe  *ProbeResult
}

// TranscodeJob is a persisted queue/history record.
type TranscodeJob struct {
	ID            string     `json:"id"`
	FileID        string     `json:"file_id,omitempty"`
	FilePath      string     `json:"file_path"`
	ProfileID     string     `json:"profile_id,omitempty"`
	Status        string     `json:"status"`
	Mode          string     `json:"mode"`
	PlannedAction string     `json:"planned_action"`
	FFmpegCommand string     `json:"ffmpeg_command"`
	EncoderUsed   string     `json:"encoder_used"`
	ProgressPct   float64    `json:"progress_pct"`
	FPS           float64    `json:"fps"`
	ETASeconds    int        `json:"eta_seconds"`
	OriginalBytes int64      `json:"original_bytes"`
	OutputBytes   int64      `json:"output_bytes"`
	BytesSaved    int64      `json:"bytes_saved"`
	ErrorMessage  string     `json:"error_message,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
	CreatedBy     string     `json:"created_by,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// TranscodeStats summarizes storage savings and compliance counts.
type TranscodeStats struct {
	TotalFiles           int   `json:"total_files"`
	NeedsTranscodeCount  int   `json:"needs_transcode_count"`
	NonHEVCCount         int   `json:"non_hevc_count"`
	HEAAC51Count         int   `json:"he_aac_51_count"`
	MissingDefaultCount  int   `json:"missing_default_count"`
	TotalLibraryBytes    int64 `json:"total_library_bytes"`
	QueuedJobs           int   `json:"queued_jobs"`
	RunningJobs          int   `json:"running_jobs"`
	CompletedJobs        int   `json:"completed_jobs"`
	FailedJobs           int   `json:"failed_jobs"`
	TotalBytesSaved      int64 `json:"total_bytes_saved"`
	TotalOriginalEncoded int64 `json:"total_original_encoded"`
}

// AuditRun is a persisted media health audit summary.
type AuditRun struct {
	ID               string         `json:"id"`
	Trigger          string         `json:"trigger"`
	Status           string         `json:"status"`
	AIProvider       string         `json:"ai_provider"`
	ExecutiveSummary string         `json:"executive_summary"`
	Recommendations  []string       `json:"recommendations"`
	Metrics          map[string]any `json:"metrics"`
	FindingsCount    int            `json:"findings_count"`
	CriticalCount    int            `json:"critical_count"`
	WarningCount     int            `json:"warning_count"`
	TriggeredBy      string         `json:"triggered_by,omitempty"`
	StartedAt        time.Time      `json:"started_at"`
	CompletedAt      *time.Time     `json:"completed_at,omitempty"`
}

// AuditFinding is a single actionable finding inside an AuditRun.
type AuditFinding struct {
	ID         string         `json:"id"`
	RunID      string         `json:"run_id"`
	Category   string         `json:"category"` // library | usenet | transcode | subtitles | integrity | system
	Severity   string         `json:"severity"` // critical | warning | info
	Title      string         `json:"title"`
	Detail     string         `json:"detail"`
	TargetRef  string         `json:"target_ref,omitempty"`
	FixAction  string         `json:"fix_action"`
	FixPayload map[string]any `json:"fix_payload,omitempty"`
	Resolved   bool           `json:"resolved"`
	ResolvedAt *time.Time     `json:"resolved_at,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// AuditRunDetail combines a run with all of its findings.
type AuditRunDetail struct {
	Run      AuditRun       `json:"run"`
	Findings []AuditFinding `json:"findings"`
}

// FixResult describes the outcome of a 1-click audit remediation action.
type FixResult struct {
	FindingID string `json:"finding_id"`
	Action    string `json:"action"`
	Success   bool   `json:"success"`
	Message   string `json:"message"`
}

// SettingRecord is a raw persisted row in core.integration_settings.
type SettingRecord struct {
	Key       string
	ValueEnc  string
	IsSecret  bool
	UpdatedBy string
	UpdatedAt time.Time
}

// SettingView is the safe UI representation of an integration setting (secrets masked).
type SettingView struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Group      string `json:"group"`
	IsSecret   bool   `json:"is_secret"`
	Configured bool   `json:"configured"`
	Source     string `json:"source"` // db | env | default | unset
	Value      string `json:"value"`  // raw if non-secret, masked if secret
	EnvVar     string `json:"env_var"`
	Placeholder string `json:"placeholder,omitempty"`
}

// IntegrationConfig holds resolved runtime values (env vars + encrypted DB overrides).
type IntegrationConfig struct {
	TMDBAPIKey           string
	TMDBRegion           string
	GeminiAPIKey         string
	GeminiModel          string
	MediaRoot            string
	MediaSubfolders      []string
	DownloadsRoot        string
	TranscodeTempDir     string
	TranscodeConcurrency int
	TranscodeKeepBackup  bool
	NewznabIndexersJSON  string
	UsenetSpeedLimitKBPS int64
	UsenetServersJSON    string
}

// NewznabIndexer represents a configured Usenet Newznab indexer.
type NewznabIndexer struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	BaseURL    string    `json:"base_url"`
	APIKey     string    `json:"-"`
	APIKeyMask string    `json:"api_key_mask,omitempty"`
	Categories string    `json:"categories"`
	Priority   int       `json:"priority"`
	Enabled    bool      `json:"enabled"`
	Source     string    `json:"source,omitempty"` // db | env
	CreatedAt  time.Time `json:"created_at,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
}

// NewznabRelease represents a scored Usenet release candidate returned from Newznab search.
type NewznabRelease struct {
	GUID        string   `json:"guid"`
	Title       string   `json:"title"`
	Link        string   `json:"link"`
	IndexerName string   `json:"indexer_name"`
	SizeBytes   int64    `json:"size_bytes"`
	PubDate     string   `json:"pub_date,omitempty"`
	Resolution  string   `json:"resolution"`
	VideoCodec  string   `json:"video_codec"`
	AudioCodec  string   `json:"audio_codec"`
	HDR         bool     `json:"hdr"`
	Score       int      `json:"score"`
	Rejected    bool     `json:"rejected"`
	Reasons     []string `json:"reasons,omitempty"`
}

// CinemaLibraryItem represents a playable local movie or TV episode in core.library_items.
type CinemaLibraryItem struct {
	ID            string    `json:"id"`
	MediaType     string    `json:"media_type"` // movie | tv
	TMDBID        int       `json:"tmdb_id"`
	Title         string    `json:"title"`
	SortTitle     string    `json:"sort_title"`
	Year          int       `json:"year"`
	Overview      string    `json:"overview,omitempty"`
	PosterURL     string    `json:"poster_url,omitempty"`
	BackdropURL   string    `json:"backdrop_url,omitempty"`
	VoteAverage   float64        `json:"vote_average"`
	Genres        []string       `json:"genres,omitempty"`
	Certification string         `json:"certification,omitempty"`
	CollectionID  int            `json:"collection_id,omitempty"`
	CollectionName string        `json:"collection_name,omitempty"`
	TrailerKey    string         `json:"trailer_key,omitempty"`
	Director      string         `json:"director,omitempty"`
	Cast          []CastMember   `json:"cast,omitempty"`
	Similar       []DiscoverItem `json:"similar,omitempty"`
	SeasonNumber  int            `json:"season_number,omitempty"`
	EpisodeNumber int       `json:"episode_number,omitempty"`
	EpisodeTitle  string    `json:"episode_title,omitempty"`
	FileID        string    `json:"file_id,omitempty"`
	FilePath      string    `json:"file_path,omitempty"`
	SizeBytes     int64     `json:"size_bytes"`
	DurationSec   float64   `json:"duration_sec"`
	VideoCodec    string    `json:"video_codec,omitempty"`
	Width         int       `json:"width,omitempty"`
	Height        int       `json:"height,omitempty"`
	HDR           bool      `json:"hdr"`
	AudioCodec    string    `json:"audio_codec,omitempty"`
	AudioChannels  int                 `json:"audio_channels,omitempty"`
	WatchProgress  *WatchProgress      `json:"watch_progress,omitempty"`
	ViewerStatuses []ViewerStatusBadge `json:"viewer_statuses,omitempty"`
	AddedAt        time.Time           `json:"added_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

// TVShowGroup aggregates local episodes into Show -> Seasons -> Episodes for the TV tab.
type TVShowGroup struct {
	Key           string          `json:"key"`
	TMDBID        int             `json:"tmdb_id"`
	Title         string          `json:"title"`
	Year          int             `json:"year"`
	Overview      string          `json:"overview,omitempty"`
	PosterURL     string          `json:"poster_url,omitempty"`
	BackdropURL   string          `json:"backdrop_url,omitempty"`
	VoteAverage   float64         `json:"vote_average"`
	Genres        []string        `json:"genres,omitempty"`
	TrailerKey    string          `json:"trailer_key,omitempty"`
	Director      string          `json:"director,omitempty"`
	Cast          []CastMember    `json:"cast,omitempty"`
	Similar       []DiscoverItem  `json:"similar,omitempty"`
	WatchProgress  *WatchProgress      `json:"watch_progress,omitempty"`
	ViewerStatuses []ViewerStatusBadge `json:"viewer_statuses,omitempty"`
	EpisodeCount   int                 `json:"episode_count"`
	LatestAdded   time.Time       `json:"latest_added"`
	Seasons       []TVSeasonGroup `json:"seasons"`
}

// TVSeasonGroup holds ordered episodes for one season.
type TVSeasonGroup struct {
	SeasonNumber int                 `json:"season_number"`
	Episodes     []CinemaLibraryItem `json:"episodes"`
}

// WatchlistItem tracks an upcoming or ongoing title slated for auto-download.
type WatchlistItem struct {
	ID               string     `json:"id"`
	UserID           string     `json:"user_id,omitempty"`
	TMDBID           int        `json:"tmdb_id"`
	MediaType        string     `json:"media_type"` // movie | tv
	Title            string     `json:"title"`
	Year             int        `json:"year"`
	ReleaseDate      string     `json:"release_date,omitempty"`
	PosterURL        string     `json:"poster_url,omitempty"`
	BackdropURL      string     `json:"backdrop_url,omitempty"`
	Status           string     `json:"status"` // watching | searching | downloading | post_processing | ready | failed
	AutoDownload     bool       `json:"auto_download"`
	PreferredQuality string     `json:"preferred_quality"`
	LibraryItemID    string     `json:"library_item_id,omitempty"`
	LastCheckedAt    *time.Time `json:"last_checked_at,omitempty"`
	LastNote         string     `json:"last_note,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// DownloadActivity tracks live non-blocking download -> unpack -> transcode -> ready progress.
type DownloadActivity struct {
	ID                  string    `json:"id"`
	UserID              string    `json:"user_id,omitempty"`
	TMDBID              int       `json:"tmdb_id"`
	MediaType           string    `json:"media_type"`
	Title               string    `json:"title"`
	Year                int       `json:"year"`
	PosterURL           string    `json:"poster_url,omitempty"`
	Stage               string    `json:"stage"` // searching | downloading | unpacking | transcoding | moving | ready | failed
	ProgressPct         float64   `json:"progress_pct"`
	SpeedBPS            int64     `json:"speed_bps"`
	ETASeconds          int       `json:"eta_seconds"`
	NZBID               int       `json:"nzb_id,omitempty"`
	NZBName             string    `json:"nzb_name,omitempty"`
	IndexerName         string    `json:"indexer_name,omitempty"`
	BlacklistedReleases []string  `json:"blacklisted_releases,omitempty"`
	RetryCount          int       `json:"retry_count"`
	LibraryItemID       string    `json:"library_item_id,omitempty"`
	ErrorMessage        string    `json:"error_message,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// WatchProgress records a user's playback resume position for a library item.
type WatchProgress struct {
	UserID        string    `json:"user_id"`
	LibraryItemID string    `json:"library_item_id"`
	PositionSec   float64   `json:"position_sec"`
	DurationSec   float64   `json:"duration_sec"`
	Completed     bool      `json:"completed"`
	AudioTrack    int       `json:"audio_track"`
	SubtitleTrack int       `json:"subtitle_track"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ContinueWatchingItem pairs a CinemaLibraryItem with the user's WatchProgress.
type ContinueWatchingItem struct {
	Item        CinemaLibraryItem `json:"item"`
	Progress    WatchProgress     `json:"progress"`
	ProgressPct float64           `json:"progress_pct"`
}

// TVPairingCode represents an active 6-character TV pairing request.
type TVPairingCode struct {
	Code             string    `json:"code"`
	PollSecretHash   string    `json:"-"`
	DeviceName       string    `json:"device_name"`
	Status           string    `json:"status"` // pending | approved | redeemed | expired
	ApprovedUserID   string    `json:"approved_user_id,omitempty"`
	ApprovedTokenEnc string    `json:"-"`
	ExpiresAt        time.Time `json:"expires_at"`
	CreatedAt        time.Time `json:"created_at"`
}

// TVDevice represents a long-lived paired 10-foot TV session.
type TVDevice struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	DeviceName string     `json:"device_name"`
	TokenHash  string     `json:"-"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// StreamTrackOption describes a selectable audio or subtitle track for the Cinema Player.
type StreamTrackOption struct {
	Index    int    `json:"index"`
	Language string `json:"language"`
	Label    string `json:"label"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels,omitempty"`
	Default  bool   `json:"default"`
	Forced   bool   `json:"forced,omitempty"`
	URL      string `json:"url,omitempty"` // populated for WebVTT subtitle tracks
}

// StreamInfo is returned by GET /api/stream/{id}/info for PWA, Cast, AirPlay, and Android TV ExoPlayer.
type StreamInfo struct {
	Item           CinemaLibraryItem   `json:"item"`
	DirectPlayURL  string              `json:"direct_play_url"`
	HLSURL         string              `json:"hls_url"`
	PreferDirect   bool                `json:"prefer_direct"`
	AudioTracks    []StreamTrackOption `json:"audio_tracks"`
	SubtitleTracks []StreamTrackOption `json:"subtitle_tracks"`
	Progress       *WatchProgress      `json:"progress,omitempty"`
	NextEpisode    *CinemaLibraryItem  `json:"next_episode,omitempty"`
	Markers        *MediaMarkers       `json:"markers,omitempty"`
	ParentalAlert  *ParentalAlert      `json:"parental_alert,omitempty"`
}

// TVAppDownloadCode represents a hashed, single-use, 10-minute 4-digit code gating /app APK downloads.
type TVAppDownloadCode struct {
	ID             string     `json:"id"`
	UserID         string     `json:"user_id"`
	CodeHash       string     `json:"-"`
	FailedAttempts int        `json:"failed_attempts"`
	Status         string     `json:"status"` // active | used | revoked | invalidated | expired
	ExpiresAt      time.Time  `json:"expires_at"`
	UsedAt         *time.Time `json:"used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// ADBPushJob tracks live status of an admin 1-click LAN ADB APK push to a Chromecast / Google TV.
type ADBPushJob struct {
	ID        string    `json:"id"`
	Target    string    `json:"target"`
	Stage     string    `json:"stage"` // preparing | connecting | authorizing | installing | installed | failed
	Message   string    `json:"message"`
	Output    string    `json:"output,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DiscoverCacheEntry stores a persisted TMDB response for instant stale-while-revalidate Discover loads.
type DiscoverCacheEntry struct {
	CacheKey    string    `json:"cache_key"`
	Kind        string    `json:"kind"`
	PayloadJSON []byte    `json:"payload_json"`
	FetchedAt   time.Time `json:"fetched_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	StaleUntil  time.Time `json:"stale_until"`
}

// LibraryGenreStat summarizes a top genre present in the user's local Cinema library.
type LibraryGenreStat struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// LibraryScanStatus tracks live progress of the async concurrent background library scanner.
type LibraryScanStatus struct {
	Running     bool       `json:"running"`
	Phase       string     `json:"phase"` // idle | walking | scanning | finalizing | done | failed
	Scanned     int        `json:"scanned"`
	Total       int        `json:"total"`
	Skipped     int        `json:"skipped"`
	Added       int        `json:"added"`
	Updated     int        `json:"updated"`
	Failed      int        `json:"failed"`
	MoviesCount int        `json:"movies_count"`
	TVCount     int        `json:"tv_count"`
	CurrentItem string     `json:"current_item,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
}

// UserUIPrefs stores persisted Cinema UI preferences scoped per surface (web, mobile, tv).
type UserUIPrefs struct {
	UserID             string    `json:"user_id,omitempty"`
	Surface            string    `json:"surface,omitempty"`
	AutoplayTrailers   bool      `json:"autoplay_trailers"`
	TrailerDelaySec    int       `json:"trailer_delay_sec"`
	GridColumns        int       `json:"grid_columns"`
	ThemeID            string    `json:"theme_id,omitempty"`
	PromptViewerOnPlay bool      `json:"prompt_viewer_on_play"`
	UpdatedAt          time.Time `json:"updated_at,omitempty"`
}

// HouseholdViewer is an admin-managed viewer profile (individual or group)
// used by "Who's Watching?", Parental Controls, Auto-Play Next, and the "For You" tab.
type HouseholdViewer struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	AvatarColor     string    `json:"avatar_color"`
	MaxRating       string    `json:"max_rating"`
	MaxMovieRating  string    `json:"max_movie_rating"`
	MaxTVRating     string    `json:"max_tv_rating"`
	AllowedGenres   []string  `json:"allowed_genres"`
	BlockedGenres   []string  `json:"blocked_genres"`
	SortOrder       int       `json:"sort_order"`
	MemberViewerIDs []string  `json:"member_viewer_ids"`
	WatchCount      int       `json:"watch_count,omitempty"`
	CreatedAt       time.Time `json:"created_at,omitempty"`
	UpdatedAt       time.Time `json:"updated_at,omitempty"`
}

// ParentalAlert records an out-of-policy playback event for a restricted viewer profile.
type ParentalAlert struct {
	ID            string    `json:"id"`
	ViewerID      string    `json:"viewer_id"`
	ViewerName    string    `json:"viewer_name"`
	LibraryItemID string    `json:"library_item_id"`
	Title         string    `json:"title"`
	MediaType     string    `json:"media_type"`
	Certification string    `json:"certification"`
	Genres        []string  `json:"genres"`
	Reason        string    `json:"reason"`
	Dismissed     bool      `json:"dismissed"`
	CreatedAt     time.Time `json:"created_at"`
}

// PostCreditScene represents a detected mid-credit or post-credit scene window.
type PostCreditScene struct {
	StartSec float64 `json:"start_sec"`
	EndSec   float64 `json:"end_sec"`
	Label    string  `json:"label"`
}

// MediaMarkers stores detected intro, credits, and post-credit scene timestamps for a library item.
type MediaMarkers struct {
	LibraryItemID    string            `json:"library_item_id"`
	IntroStartSec    float64           `json:"intro_start_sec"`
	IntroEndSec      float64           `json:"intro_end_sec"`
	CreditsStartSec  float64           `json:"credits_start_sec"`
	HasPostCredits   bool              `json:"has_post_credits"`
	PostCreditScenes []PostCreditScene `json:"post_credit_scenes"`
	DetectionSource  string            `json:"detection_source"`
	AnalyzedAt       time.Time         `json:"analyzed_at"`
}

// UpNextRecommendation represents the next episode, sequel, or viewer-safe movie to auto-play.
type UpNextRecommendation struct {
	LibraryItemID string  `json:"library_item_id"`
	TMDBID        int     `json:"tmdb_id"`
	MediaType     string  `json:"media_type"`
	Title         string  `json:"title"`
	Subtitle      string  `json:"subtitle,omitempty"`
	Year          int     `json:"year,omitempty"`
	PosterURL     string  `json:"poster_url,omitempty"`
	BackdropURL   string  `json:"backdrop_url,omitempty"`
	Certification string  `json:"certification,omitempty"`
	DurationSec   float64 `json:"duration_sec,omitempty"`
	Reason        string  `json:"reason"`
	ViewerID      string  `json:"viewer_id,omitempty"`
	ViewerName    string  `json:"viewer_name,omitempty"`
}

// MarkerScanStatus tracks background intro/credits/post-credit analysis progress.
type MarkerScanStatus struct {
	Running     bool       `json:"running"`
	Phase       string     `json:"phase"`
	Scanned     int        `json:"scanned"`
	Total       int        `json:"total"`
	Detected    int        `json:"detected"`
	Skipped     int        `json:"skipped"`
	Failed      int        `json:"failed"`
	CurrentItem string     `json:"current_item,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
}

// ViewerWatchEvent records who watched what and when (day of week, hour of day, date)
// to power seasonal, time-aware, and taste-aware "For You" picks.
type ViewerWatchEvent struct {
	ID            string    `json:"id"`
	ViewerID      string    `json:"viewer_id"`
	TMDBID        int       `json:"tmdb_id"`
	MediaType     string    `json:"media_type"`
	LibraryItemID string    `json:"library_item_id,omitempty"`
	Title         string    `json:"title"`
	Genres        []string  `json:"genres,omitempty"`
	SeasonNumber  int       `json:"season_number,omitempty"`
	EpisodeNumber int       `json:"episode_number,omitempty"`
	Source        string    `json:"source,omitempty"`
	DayOfWeek     int       `json:"day_of_week"`
	HourOfDay     int       `json:"hour_of_day"`
	Completed     bool      `json:"completed"`
	WatchedAt     time.Time `json:"watched_at"`
}

// ForYouSection is a curated recommendation shelf on the "For You" tab.
type ForYouSection struct {
	ID    string         `json:"id"`
	Title string         `json:"title"`
	Items []DiscoverItem `json:"items"`
}

// ForYouResponse is returned by GET /api/for-you.
type ForYouResponse struct {
	Viewer       HouseholdViewer `json:"viewer"`
	ContextLabel string          `json:"context_label"`
	HolidayLabel string          `json:"holiday_label,omitempty"`
	Sections     []ForYouSection `json:"sections"`
	GeneratedAt  time.Time       `json:"generated_at"`
}

// NormalizeUISurface returns a canonical UI profile surface ("web", "mobile", or "tv").
func NormalizeUISurface(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tv":
		return "tv"
	case "mobile":
		return "mobile"
	default:
		return "web"
	}
}

// TrailerInfo is returned by GET /api/media/trailer (cached 30 days in core.discover_cache).
type TrailerInfo struct {
	MediaType         string               `json:"media_type"`
	TMDBID            int                  `json:"tmdb_id"`
	TrailerKey        string               `json:"trailer_key"`
	TrailerName       string               `json:"trailer_name,omitempty"`
	EmbedURL          string               `json:"embed_url,omitempty"`
	StreamURL         string               `json:"stream_url,omitempty"`
	Width             int                  `json:"width,omitempty"`
	Height            int                  `json:"height,omitempty"`
	WatchProviders    []WatchProviderBadge `json:"watch_providers,omitempty"`
	AvailabilityLabel string               `json:"availability_label,omitempty"`
}

// GenreLibraryRow groups local movies/TV shows under a top user library genre on Home.
type GenreLibraryRow struct {
	Genre string              `json:"genre"`
	Items []CinemaLibraryItem `json:"items"`
}

// HomeOverview is the unified response for GET /api/home and GET /api/tv/home.
type HomeOverview struct {
	ContinueWatching         []ContinueWatchingItem  `json:"continue_watching"`
	ExternalContinueWatching []ExternalWatchProgress `json:"external_continue_watching,omitempty"`
	PopularUnwatched         []CinemaLibraryItem     `json:"popular_unwatched"`
	PopularDiscover   []DiscoverItem         `json:"popular_discover"`
	RecentMovies      []CinemaLibraryItem    `json:"recent_movies"`
	RecentTV          []TVShowGroup          `json:"recent_tv"`
	TopRated          []CinemaLibraryItem    `json:"top_rated"`
	GenreRows         []GenreLibraryRow      `json:"genre_rows"`
	MoviesTotal       int                    `json:"movies_total"`
	ShowsTotal        int                    `json:"shows_total"`
	Activities        []DownloadActivity     `json:"activities"`
	WatchlistReady    []WatchlistItem        `json:"watchlist_ready"`
	WatchlistUpcoming []WatchlistItem        `json:"watchlist_upcoming"`
	QuickPicks        []DiscoverItem         `json:"quick_picks"`
}
