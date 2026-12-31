package domain

import "time"

// Local availability statuses computed by cross-referencing Plex + Sonarr + Radarr + local requests.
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

// Audit fix actions.
const (
	FixActionNone           = "none"
	FixActionQueueTranscode = "queue_transcode"
	FixActionFixSubtitles   = "fix_subtitles"
	FixActionReplaceRelease = "act_replace"
	FixActionSonarrSearch   = "sonarr_search"
	FixActionRadarrSearch   = "radarr_search"
	FixActionNZBGetResume   = "nzbget_resume"
	FixActionNZBGetRetry    = "nzbget_retry"
	FixActionPlexScan       = "plex_scan"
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
	Section       string // trending | new | blockbusters | movies | tv
	MediaType     string // all | movie | tv
	ReleaseFilter string // current | future | all
	ProviderID    int    // TMDB watch provider ID (0 = all)
	GenreID       int
	Region        string // ISO-3166-1 alpha-2, default US
	Page          int
	Query         string
}

// DiscoverItem is a single movie or TV show card enriched with local library status.
type DiscoverItem struct {
	TMDBID        int      `json:"tmdb_id"`
	MediaType     string   `json:"media_type"` // movie | tv
	Title         string   `json:"title"`
	Year          int      `json:"year,omitempty"`
	ReleaseDate   string   `json:"release_date,omitempty"`
	Overview      string   `json:"overview,omitempty"`
	PosterURL     string   `json:"poster_url,omitempty"`
	BackdropURL   string   `json:"backdrop_url,omitempty"`
	VoteAverage   float64  `json:"vote_average"`
	Popularity    float64  `json:"popularity,omitempty"`
	GenreIDs      []int    `json:"genre_ids,omitempty"`
	LocalStatus   string   `json:"local_status"` // in_library | downloading | monitored | not_in_library
	LocalDetail   string   `json:"local_detail,omitempty"`
	ProviderNames []string `json:"provider_names,omitempty"`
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
	ID       int    `json:"id"`
	Name     string `json:"name"`
	LogoURL  string `json:"logo_url,omitempty"`
	Category string `json:"category"` // flatrate | free | ads | rent | buy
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
	Director        string               `json:"director,omitempty"`
	Cast            []CastMember         `json:"cast,omitempty"`
	Similar           []DiscoverItem       `json:"similar,omitempty"`
	WatchProviders    []WatchProviderBadge `json:"watch_providers,omitempty"`
	AvailabilityLabel string               `json:"availability_label,omitempty"`
	LocalStatus       string               `json:"local_status"`
	LocalDetail    string               `json:"local_detail,omitempty"`
	CanRequest      bool                 `json:"can_request"`
	RequestService  string               `json:"request_service,omitempty"` // newznab | radarr | sonarr
	ArrOptions      *ArrOptions          `json:"arr_options,omitempty"`
	TrailerKey      string               `json:"trailer_key,omitempty"`
	TrailerName     string               `json:"trailer_name,omitempty"`
	TrailerEmbedURL string               `json:"trailer_embed_url,omitempty"`
	InWatchlist     bool                 `json:"in_watchlist"`
	LibraryItemID   string               `json:"library_item_id,omitempty"`
	WatchProgress   *WatchProgress       `json:"watch_progress,omitempty"`
}

// ArrQualityProfile represents a Radarr or Sonarr quality profile.
type ArrQualityProfile struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ArrRootFolder represents a Radarr or Sonarr root folder.
type ArrRootFolder struct {
	ID        int    `json:"id"`
	Path      string `json:"path"`
	FreeSpace int64  `json:"free_space"`
}

// ArrOptions holds available profiles and root folders for 1-tap requests.
type ArrOptions struct {
	Service         string              `json:"service"` // radarr | sonarr
	Configured      bool                `json:"configured"`
	QualityProfiles []ArrQualityProfile `json:"quality_profiles"`
	RootFolders     []ArrRootFolder     `json:"root_folders"`
}

// RequestTitleInput is the payload for requesting a movie or TV series.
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

// RequestTitleResult is returned by AcquisitionProvider.RequestTitle.
type RequestTitleResult struct {
	Service    string `json:"service"`
	ExternalID int    `json:"external_id"`
	Status     string `json:"status"`
	Message    string `json:"message"`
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

// LibraryHealth summarizes Plex connection and library status.
type LibraryHealth struct {
	Configured    bool             `json:"configured"`
	Reachable     bool             `json:"reachable"`
	ServerName    string           `json:"server_name,omitempty"`
	Version       string           `json:"version,omitempty"`
	TotalItems    int              `json:"total_items"`
	Sections      []LibrarySection `json:"sections,omitempty"`
	RecentlyAdded []LibraryItem    `json:"recently_added,omitempty"`
	Error         string           `json:"error,omitempty"`
}

// LibrarySection describes one Plex library section.
type LibrarySection struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Type  string `json:"type"` // movie | show
	Count int    `json:"count"`
}

// LibraryItem represents a movie or show known to Plex.
type LibraryItem struct {
	RatingKey       string `json:"rating_key"`
	Title           string `json:"title"`
	Year            int    `json:"year"`
	Type            string `json:"type"` // movie | tv
	TMDBID          int    `json:"tmdb_id,omitempty"`
	IMDBID          string `json:"imdb_id,omitempty"`
	AddedAt         int64  `json:"added_at,omitempty"`
	DurationMinutes int    `json:"duration_minutes,omitempty"`
	ThumbPath       string `json:"thumb_path,omitempty"`
	PosterURL       string `json:"poster_url,omitempty"`
}

// LibraryInventory is an indexed snapshot of Plex holdings for fast lookup.
type LibraryInventory struct {
	MoviesByTMDB map[int]LibraryItem
	TVByTMDB     map[int]LibraryItem
	ByTitleYear  map[string]LibraryItem
	Health       LibraryHealth
}

// ArrItemStatus holds Radarr/Sonarr status for one TMDB title.
type ArrItemStatus struct {
	TMDBID          int
	ExternalID      int
	Title           string
	Monitored       bool
	HasFile         bool
	Downloading     bool
	MissingCount    int
	Service         string // radarr | sonarr
	Path            string
	Status          string // announced | inCinemas | released
	InCinemas       string
	DigitalRelease  string
	PhysicalRelease string
	RuntimeMinutes  int
	MovieFileID     int
	FilePath        string
	ReleaseGroup    string
	QualityName     string
	VideoCodec      string
}

// QueueProblem represents a stuck, failed, or stalled queue/history item.
type QueueProblem struct {
	Service   string `json:"service"` // nzbget | sonarr | radarr
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
	FixAction string `json:"fix_action"`
}

// HealthIssue represents a Radarr/Sonarr health check or root folder warning.
type HealthIssue struct {
	Service string `json:"service"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

// AcquisitionSnapshot aggregates Radarr, Sonarr, and NZBGet state for discovery cross-ref and auditing.
type AcquisitionSnapshot struct {
	RadarrConfigured  bool                     `json:"radarr_configured"`
	RadarrReachable   bool                     `json:"radarr_reachable"`
	RadarrError       string                   `json:"radarr_error,omitempty"`
	RadarrMovieCount  int                      `json:"radarr_movie_count"`
	RadarrMissing     int                      `json:"radarr_missing"`
	SonarrConfigured  bool                     `json:"sonarr_configured"`
	SonarrReachable   bool                     `json:"sonarr_reachable"`
	SonarrError       string                   `json:"sonarr_error,omitempty"`
	SonarrSeriesCount int                      `json:"sonarr_series_count"`
	SonarrMissing     int                      `json:"sonarr_missing"`
	NZBGetConfigured  bool                     `json:"nzbget_configured"`
	NZBGetReachable   bool                     `json:"nzbget_reachable"`
	NZBGetError       string                   `json:"nzbget_error,omitempty"`
	NZBGetPaused      bool                     `json:"nzbget_paused"`
	NZBGetQueueCount  int                      `json:"nzbget_queue_count"`
	MoviesByTMDB      map[int]ArrItemStatus    `json:"-"`
	TVByTMDB          map[int]ArrItemStatus    `json:"-"`
	QueueProblems     []QueueProblem           `json:"queue_problems,omitempty"`
	HealthIssues      []HealthIssue            `json:"health_issues,omitempty"`
	MissingMovies     []ArrItemStatus          `json:"missing_movies,omitempty"`
	MissingSeries     []ArrItemStatus          `json:"missing_series,omitempty"`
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
	Category   string         `json:"category"` // transcode | nzbget | sonarr | radarr | plex | system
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
	PlexURL              string
	PlexToken            string
	PlexWebURL           string
	SonarrURL            string
	SonarrAPIKey         string
	SonarrWebURL         string
	RadarrURL            string
	RadarrAPIKey         string
	RadarrWebURL         string
	NZBGetURL            string
	NZBGetUsername       string
	NZBGetPassword       string
	GeminiAPIKey         string
	GeminiModel          string
	MediaRoot            string
	MediaSubfolders      []string
	DownloadsRoot        string
	TranscodeTempDir     string
	TranscodeConcurrency int
	TranscodeKeepBackup  bool
	NewznabIndexersJSON  string
	DownloadEngine       string // native_usenet | nzbget | arr | "" (auto)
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
	AudioChannels int            `json:"audio_channels,omitempty"`
	WatchProgress *WatchProgress `json:"watch_progress,omitempty"`
	AddedAt       time.Time      `json:"added_at"`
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
	WatchProgress *WatchProgress  `json:"watch_progress,omitempty"`
	EpisodeCount  int             `json:"episode_count"`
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

// UserUIPrefs stores persisted Cinema UI preferences shared across /tv, Web UI & PWA.
type UserUIPrefs struct {
	UserID           string    `json:"user_id,omitempty"`
	AutoplayTrailers bool      `json:"autoplay_trailers"`
	TrailerDelaySec  int       `json:"trailer_delay_sec"`
	GridColumns      int       `json:"grid_columns"`
	UpdatedAt        time.Time `json:"updated_at,omitempty"`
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
