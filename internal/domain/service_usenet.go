package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jaymart1983/media/internal/usenet"
)

// UsenetServerRecord represents a configured Usenet NNTP server persisted in core.usenet_servers
// or loaded from MEDIA_USENET_SERVERS_JSON.
type UsenetServerRecord struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Host          string    `json:"host"`
	Port          int       `json:"port"`
	TLS           bool      `json:"tls"`
	StartTLS      bool      `json:"starttls"`
	Username      string    `json:"-"`
	Password      string    `json:"-"`
	UsernameMask  string    `json:"username_mask,omitempty"`
	PasswordMask  string    `json:"password_mask,omitempty"`
	HasPassword   bool      `json:"has_password"`
	Connections   int       `json:"connections"`
	Priority      int       `json:"priority"`
	RetentionDays int       `json:"retention_days"`
	Enabled       bool      `json:"enabled"`
	Source        string    `json:"source,omitempty"` // db | env
	CreatedAt     time.Time `json:"created_at,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
}

// QualityProfile defines *arr-grade release scoring rules persisted in core.quality_profiles.
type QualityProfile struct {
	ID                   string    `json:"id"`
	Name                 string    `json:"name"`
	IsDefault            bool      `json:"is_default"`
	AllowedResolutions   []string  `json:"allowed_resolutions"`
	PreferredResolutions []string  `json:"preferred_resolutions"`
	PreferHEVC           bool      `json:"prefer_hevc"`
	PreferEAC351         bool      `json:"prefer_eac3_51"`
	PenalizeHEAAC        bool      `json:"penalize_he_aac"`
	RejectCAMTS          bool      `json:"reject_cam_ts"`
	MinSizeMB            int       `json:"min_size_mb"`
	MaxSizeMB            int       `json:"max_size_mb"`
	MustContain          []string  `json:"must_contain"`
	MustNotContain       []string  `json:"must_not_contain"`
	CutoffScore          int       `json:"cutoff_score"`
	CreatedAt            time.Time `json:"created_at,omitempty"`
	UpdatedAt            time.Time `json:"updated_at,omitempty"`
}

// ReleaseBlocklistEntry represents a blocklisted Usenet release in core.release_blocklist.
type ReleaseBlocklistEntry struct {
	ID           string    `json:"id"`
	MediaType    string    `json:"media_type"` // movie | tv | other
	TMDBID       int       `json:"tmdb_id"`
	Season       int       `json:"season"`
	Episode      int       `json:"episode"`
	ReleaseTitle string    `json:"release_title"`
	IndexerName  string    `json:"indexer_name"`
	NZBGUID      string    `json:"nzb_guid"`
	Reason       string    `json:"reason"`
	CreatedAt    time.Time `json:"created_at"`
}

// MonitoredSeasonState records per-season monitoring preferences.
type MonitoredSeasonState struct {
	SeasonNumber int  `json:"season_number"`
	Monitored    bool `json:"monitored"`
}

// MonitoredSeries tracks TV series monitoring state in core.monitored_series.
type MonitoredSeries struct {
	TMDBID           int                    `json:"tmdb_id"`
	Title            string                 `json:"title"`
	MonitorMode      string                 `json:"monitor_mode"` // all | future | missing | none
	QualityProfileID string                 `json:"quality_profile_id,omitempty"`
	Seasons          []MonitoredSeasonState `json:"seasons"`
	UpdatedAt        time.Time              `json:"updated_at,omitempty"`
}

// InteractiveSearchParams specifies filters for Native Newznab Interactive Release Search.
type InteractiveSearchParams struct {
	Query     string
	Year      int
	MediaType string // all | movie | tv
	TMDBID    int
	IMDBID    string
	TVDBID    int
	Season    int
	Episode   int
	Category  string
	ProfileID string
}

// InteractiveRelease is a richly scored candidate returned by GET /api/newznab/search.
type InteractiveRelease struct {
	GUID            string   `json:"guid"`
	Title           string   `json:"title"`
	Indexer         string   `json:"indexer"`
	IndexerName     string   `json:"indexer_name"`
	NZBURL          string   `json:"nzb_url"`
	Link            string   `json:"link"`
	SizeBytes       int64    `json:"size_bytes"`
	AgeDays         int      `json:"age_days"`
	PubDate         string   `json:"pub_date,omitempty"`
	Resolution      string   `json:"resolution"`
	Codec           string   `json:"codec"`
	VideoCodec      string   `json:"video_codec"`
	Audio           string   `json:"audio"`
	AudioCodec      string   `json:"audio_codec"`
	HDR             bool     `json:"hdr"`
	Score           int      `json:"score"`
	ScoreBreakdown  []string `json:"score_breakdown"`
	Reasons         []string `json:"reasons,omitempty"`
	Rejected        bool     `json:"rejected"`
	RejectedReasons []string `json:"rejected_reasons,omitempty"`
	IsBlocklisted   bool     `json:"is_blocklisted"`
}

// CalendarEvent represents an upcoming movie or monitored TV episode on the 60-day calendar.
type CalendarEvent struct {
	ID            string `json:"id"`
	MediaType     string `json:"media_type"` // movie | tv
	TMDBID        int    `json:"tmdb_id"`
	Title         string `json:"title"`
	Subtitle      string `json:"subtitle,omitempty"`
	SeasonNumber  int    `json:"season_number,omitempty"`
	EpisodeNumber int    `json:"episode_number,omitempty"`
	ReleaseDate   string `json:"release_date"`
	DaysUntil     int    `json:"days_until"`
	PosterURL     string `json:"poster_url,omitempty"`
	Status        string `json:"status"` // upcoming | aired | owned | downloading | watching
	InLibrary     bool   `json:"in_library"`
}

// TVEpisodeMonitorView merges TMDB episode metadata with local library ownership status.
type TVEpisodeMonitorView struct {
	SeasonNumber  int    `json:"season_number"`
	EpisodeNumber int    `json:"episode_number"`
	Name          string         `json:"name"`
	AirDate       string         `json:"air_date,omitempty"`
	Overview      string         `json:"overview,omitempty"`
	StillURL      string         `json:"still_url,omitempty"`
	Owned         bool           `json:"owned"`
	Aired         bool   `json:"aired"`
	LibraryItemID string `json:"library_item_id,omitempty"`
	VideoCodec    string         `json:"video_codec,omitempty"`
	Height        int            `json:"height,omitempty"`
	HDR           bool           `json:"hdr,omitempty"`
	AudioCodec    string         `json:"audio_codec,omitempty"`
	AudioChannels int            `json:"audio_channels,omitempty"`
	DurationSec    float64             `json:"duration_sec,omitempty"`
	SizeBytes      int64               `json:"size_bytes,omitempty"`
	WatchProgress  *WatchProgress      `json:"watch_progress,omitempty"`
	ViewerStatuses []ViewerStatusBadge `json:"viewer_statuses,omitempty"`
}

// TVSeasonMonitorView groups monitored and owned/missing/upcoming episodes for a season.
type TVSeasonMonitorView struct {
	SeasonNumber  int                    `json:"season_number"`
	Name          string                 `json:"name"`
	Overview      string                 `json:"overview,omitempty"`
	AirDate       string                 `json:"air_date,omitempty"`
	PosterURL     string                 `json:"poster_url,omitempty"`
	Monitored     bool                   `json:"monitored"`
	OwnedCount    int                    `json:"owned_count"`
	MissingCount  int                    `json:"missing_count"`
	UpcomingCount int                    `json:"upcoming_count"`
	NextAirDate   string                 `json:"next_air_date,omitempty"`
	TotalCount    int                    `json:"total_count"`
	Episodes      []TVEpisodeMonitorView `json:"episodes"`
}

// -----------------------------------------------------------------------------
// Default Quality Profile helper
// -----------------------------------------------------------------------------

func defaultQualityProfile() QualityProfile {
	return QualityProfile{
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
	}
}

// -----------------------------------------------------------------------------
// PostgresStore implementations for Phase 6 tables
// -----------------------------------------------------------------------------

func (s *PostgresStore) ListUsenetServers(ctx context.Context) ([]UsenetServerRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, host, port, tls, starttls, username_enc, password_enc,
		       connections, priority, retention_days, enabled, created_at, updated_at
		FROM core.usenet_servers
		ORDER BY priority ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UsenetServerRecord, 0)
	for rows.Next() {
		var r UsenetServerRecord
		if err := rows.Scan(
			&r.ID, &r.Name, &r.Host, &r.Port, &r.TLS, &r.StartTLS,
			&r.Username, &r.Password, &r.Connections, &r.Priority,
			&r.RetentionDays, &r.Enabled, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.Source = "db"
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertUsenetServer(ctx context.Context, srv *UsenetServerRecord) error {
	if srv.ID == "" {
		srv.ID = uuid.NewString()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.usenet_servers (
			id, name, host, port, tls, starttls, username_enc, password_enc,
			connections, priority, retention_days, enabled
		) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			host = EXCLUDED.host,
			port = EXCLUDED.port,
			tls = EXCLUDED.tls,
			starttls = EXCLUDED.starttls,
			username_enc = CASE WHEN EXCLUDED.username_enc <> '' THEN EXCLUDED.username_enc ELSE core.usenet_servers.username_enc END,
			password_enc = CASE WHEN EXCLUDED.password_enc <> '' THEN EXCLUDED.password_enc ELSE core.usenet_servers.password_enc END,
			connections = EXCLUDED.connections,
			priority = EXCLUDED.priority,
			retention_days = EXCLUDED.retention_days,
			enabled = EXCLUDED.enabled,
			updated_at = now()
		RETURNING id::text, created_at, updated_at`,
		srv.ID, srv.Name, srv.Host, srv.Port, srv.TLS, srv.StartTLS,
		srv.Username, srv.Password, srv.Connections, srv.Priority,
		srv.RetentionDays, srv.Enabled,
	).Scan(&srv.ID, &srv.CreatedAt, &srv.UpdatedAt)
}

func (s *PostgresStore) DeleteUsenetServer(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.usenet_servers WHERE id = $1::uuid`, id)
	return err
}

func scanQualityProfile(row pgx.Row) (*QualityProfile, error) {
	var p QualityProfile
	var allowedRaw, prefRaw, mustRaw, notRaw []byte
	err := row.Scan(
		&p.ID, &p.Name, &p.IsDefault, &allowedRaw, &prefRaw,
		&p.PreferHEVC, &p.PreferEAC351, &p.PenalizeHEAAC, &p.RejectCAMTS,
		&p.MinSizeMB, &p.MaxSizeMB, &mustRaw, &notRaw, &p.CutoffScore,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(allowedRaw, &p.AllowedResolutions)
	_ = json.Unmarshal(prefRaw, &p.PreferredResolutions)
	_ = json.Unmarshal(mustRaw, &p.MustContain)
	_ = json.Unmarshal(notRaw, &p.MustNotContain)
	if p.AllowedResolutions == nil {
		p.AllowedResolutions = []string{}
	}
	if p.PreferredResolutions == nil {
		p.PreferredResolutions = []string{}
	}
	if p.MustContain == nil {
		p.MustContain = []string{}
	}
	if p.MustNotContain == nil {
		p.MustNotContain = []string{}
	}
	return &p, nil
}

const qualityProfileColumns = `
	id::text, name, is_default, allowed_resolutions_json, preferred_resolutions_json,
	prefer_hevc, prefer_eac3_51, penalize_he_aac, reject_cam_ts,
	min_size_mb, max_size_mb, must_contain_json, must_not_contain_json, cutoff_score,
	created_at, updated_at`

func (s *PostgresStore) ListQualityProfiles(ctx context.Context) ([]QualityProfile, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+qualityProfileColumns+` FROM core.quality_profiles ORDER BY is_default DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QualityProfile, 0)
	for rows.Next() {
		p, err := scanQualityProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetQualityProfile(ctx context.Context, id string) (*QualityProfile, error) {
	return scanQualityProfile(s.pool.QueryRow(ctx, `SELECT `+qualityProfileColumns+` FROM core.quality_profiles WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) GetDefaultQualityProfile(ctx context.Context) (*QualityProfile, error) {
	p, err := scanQualityProfile(s.pool.QueryRow(ctx, `SELECT `+qualityProfileColumns+` FROM core.quality_profiles ORDER BY is_default DESC, created_at ASC LIMIT 1`))
	if err != nil {
		def := defaultQualityProfile()
		return &def, nil
	}
	return p, nil
}

func (s *PostgresStore) UpsertQualityProfile(ctx context.Context, p *QualityProfile) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	allowedJSON, _ := json.Marshal(p.AllowedResolutions)
	prefJSON, _ := json.Marshal(p.PreferredResolutions)
	mustJSON, _ := json.Marshal(p.MustContain)
	notJSON, _ := json.Marshal(p.MustNotContain)
	if p.IsDefault {
		_, _ = s.pool.Exec(ctx, `UPDATE core.quality_profiles SET is_default = FALSE WHERE id <> $1::uuid`, p.ID)
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.quality_profiles (
			id, name, is_default, allowed_resolutions_json, preferred_resolutions_json,
			prefer_hevc, prefer_eac3_51, penalize_he_aac, reject_cam_ts,
			min_size_mb, max_size_mb, must_contain_json, must_not_contain_json, cutoff_score
		) VALUES ($1::uuid,$2,$3,$4::jsonb,$5::jsonb,$6,$7,$8,$9,$10,$11,$12::jsonb,$13::jsonb,$14)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			is_default = EXCLUDED.is_default,
			allowed_resolutions_json = EXCLUDED.allowed_resolutions_json,
			preferred_resolutions_json = EXCLUDED.preferred_resolutions_json,
			prefer_hevc = EXCLUDED.prefer_hevc,
			prefer_eac3_51 = EXCLUDED.prefer_eac3_51,
			penalize_he_aac = EXCLUDED.penalize_he_aac,
			reject_cam_ts = EXCLUDED.reject_cam_ts,
			min_size_mb = EXCLUDED.min_size_mb,
			max_size_mb = EXCLUDED.max_size_mb,
			must_contain_json = EXCLUDED.must_contain_json,
			must_not_contain_json = EXCLUDED.must_not_contain_json,
			cutoff_score = EXCLUDED.cutoff_score,
			updated_at = now()
		RETURNING id::text, created_at, updated_at`,
		p.ID, p.Name, p.IsDefault, string(allowedJSON), string(prefJSON),
		p.PreferHEVC, p.PreferEAC351, p.PenalizeHEAAC, p.RejectCAMTS,
		p.MinSizeMB, p.MaxSizeMB, string(mustJSON), string(notJSON), p.CutoffScore,
	).Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt)
}

func (s *PostgresStore) DeleteQualityProfile(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.quality_profiles WHERE id = $1::uuid`, id)
	return err
}

func (s *PostgresStore) ListReleaseBlocklist(ctx context.Context, limit int) ([]ReleaseBlocklistEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, media_type, tmdb_id, season, episode, release_title, indexer_name, nzb_guid, reason, created_at
		FROM core.release_blocklist
		ORDER BY created_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ReleaseBlocklistEntry, 0)
	for rows.Next() {
		var e ReleaseBlocklistEntry
		if err := rows.Scan(&e.ID, &e.MediaType, &e.TMDBID, &e.Season, &e.Episode, &e.ReleaseTitle, &e.IndexerName, &e.NZBGUID, &e.Reason, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *PostgresStore) AddReleaseBlocklist(ctx context.Context, entry *ReleaseBlocklistEntry) error {
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.MediaType == "" {
		entry.MediaType = "movie"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.release_blocklist (id, media_type, tmdb_id, season, episode, release_title, indexer_name, nzb_guid, reason)
		VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING created_at`,
		entry.ID, entry.MediaType, entry.TMDBID, entry.Season, entry.Episode,
		entry.ReleaseTitle, entry.IndexerName, entry.NZBGUID, entry.Reason,
	).Scan(&entry.CreatedAt)
}

func (s *PostgresStore) DeleteReleaseBlocklist(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.release_blocklist WHERE id = $1::uuid`, id)
	return err
}

const usenetJobColumns = `
	id::text, title, category, media_type, tmdb_id, season_number, episode_number,
	COALESCE(activity_id::text, ''), nzb_url_enc, nzb_xml_path, status, priority,
	total_bytes, downloaded_bytes, failed_articles, total_articles, speed_bps, eta_sec,
	indexer_name, release_title, output_path, error_message, created_at, completed_at`

func scanUsenetJob(row pgx.Row) (*usenet.Job, error) {
	var j usenet.Job
	err := row.Scan(
		&j.ID, &j.Title, &j.Category, &j.MediaType, &j.TMDBID, &j.SeasonNumber, &j.EpisodeNumber,
		&j.ActivityID, &j.NZBURL, &j.NZBXMLPath, &j.Status, &j.Priority,
		&j.TotalBytes, &j.DownloadedBytes, &j.FailedArticles, &j.TotalArticles, &j.SpeedBPS, &j.ETASec,
		&j.IndexerName, &j.ReleaseTitle, &j.OutputPath, &j.ErrorMessage, &j.CreatedAt, &j.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	j.ProgressPct = j.ComputeProgress()
	return &j, nil
}

func (s *PostgresStore) UpsertUsenetJob(ctx context.Context, job *usenet.Job) error {
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if job.Category == "" {
		job.Category = "Movies"
	}
	if job.MediaType == "" {
		job.MediaType = "movie"
	}
	if job.Status == "" {
		job.Status = usenet.StatusQueued
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.usenet_jobs (
			id, title, category, media_type, tmdb_id, season_number, episode_number,
			activity_id, nzb_url_enc, nzb_xml_path, status, priority,
			total_bytes, downloaded_bytes, failed_articles, total_articles, speed_bps, eta_sec,
			indexer_name, release_title, output_path, error_message, completed_at
		) VALUES (
			$1::uuid,$2,$3,$4,$5,$6,$7,$8::uuid,$9,$10,$11,$12,
			$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23
		)
		ON CONFLICT (id) DO UPDATE SET
			title = EXCLUDED.title,
			category = EXCLUDED.category,
			status = EXCLUDED.status,
			priority = EXCLUDED.priority,
			total_bytes = EXCLUDED.total_bytes,
			downloaded_bytes = EXCLUDED.downloaded_bytes,
			failed_articles = EXCLUDED.failed_articles,
			total_articles = EXCLUDED.total_articles,
			speed_bps = EXCLUDED.speed_bps,
			eta_sec = EXCLUDED.eta_sec,
			output_path = EXCLUDED.output_path,
			error_message = EXCLUDED.error_message,
			completed_at = EXCLUDED.completed_at
		RETURNING created_at`,
		job.ID, job.Title, job.Category, job.MediaType, job.TMDBID, job.SeasonNumber, job.EpisodeNumber,
		nullableUUID(job.ActivityID), job.NZBURL, job.NZBXMLPath, job.Status, job.Priority,
		job.TotalBytes, job.DownloadedBytes, job.FailedArticles, job.TotalArticles, job.SpeedBPS, job.ETASec,
		job.IndexerName, job.ReleaseTitle, job.OutputPath, job.ErrorMessage, job.CompletedAt,
	).Scan(&job.CreatedAt)
}

func (s *PostgresStore) GetUsenetJob(ctx context.Context, id string) (*usenet.Job, error) {
	return scanUsenetJob(s.pool.QueryRow(ctx, `SELECT `+usenetJobColumns+` FROM core.usenet_jobs WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) ListUsenetJobs(ctx context.Context, limit int) ([]usenet.Job, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `SELECT `+usenetJobColumns+` FROM core.usenet_jobs ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]usenet.Job, 0)
	for rows.Next() {
		j, err := scanUsenetJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DeleteUsenetJob(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.usenet_jobs WHERE id = $1::uuid`, id)
	return err
}

func (s *PostgresStore) ListMonitoredSeries(ctx context.Context) ([]MonitoredSeries, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tmdb_id, title, monitor_mode, COALESCE(quality_profile_id::text, ''), seasons_json, updated_at
		FROM core.monitored_series
		ORDER BY title ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MonitoredSeries, 0)
	for rows.Next() {
		var ms MonitoredSeries
		var sRaw []byte
		if err := rows.Scan(&ms.TMDBID, &ms.Title, &ms.MonitorMode, &ms.QualityProfileID, &sRaw, &ms.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sRaw, &ms.Seasons)
		if ms.Seasons == nil {
			ms.Seasons = []MonitoredSeasonState{}
		}
		out = append(out, ms)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetMonitoredSeries(ctx context.Context, tmdbID int) (*MonitoredSeries, error) {
	var ms MonitoredSeries
	var sRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT tmdb_id, title, monitor_mode, COALESCE(quality_profile_id::text, ''), seasons_json, updated_at
		FROM core.monitored_series
		WHERE tmdb_id = $1`, tmdbID,
	).Scan(&ms.TMDBID, &ms.Title, &ms.MonitorMode, &ms.QualityProfileID, &sRaw, &ms.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(sRaw, &ms.Seasons)
	if ms.Seasons == nil {
		ms.Seasons = []MonitoredSeasonState{}
	}
	return &ms, nil
}

func (s *PostgresStore) UpsertMonitoredSeries(ctx context.Context, ms *MonitoredSeries) error {
	if ms.MonitorMode == "" {
		ms.MonitorMode = "all"
	}
	sJSON, _ := json.Marshal(ms.Seasons)
	if ms.Seasons == nil {
		sJSON = []byte("[]")
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.monitored_series (tmdb_id, title, monitor_mode, quality_profile_id, seasons_json)
		VALUES ($1,$2,$3,$4::uuid,$5::jsonb)
		ON CONFLICT (tmdb_id) DO UPDATE SET
			title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE core.monitored_series.title END,
			monitor_mode = EXCLUDED.monitor_mode,
			quality_profile_id = EXCLUDED.quality_profile_id,
			seasons_json = EXCLUDED.seasons_json,
			updated_at = now()
		RETURNING updated_at`,
		ms.TMDBID, ms.Title, ms.MonitorMode, nullableUUID(ms.QualityProfileID), string(sJSON),
	).Scan(&ms.UpdatedAt)
}

// -----------------------------------------------------------------------------
// MemoryStore implementations for Phase 6 tables
// -----------------------------------------------------------------------------

func (m *MemoryStore) ListUsenetServers(_ context.Context) ([]UsenetServerRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]UsenetServerRecord, 0, len(m.usenetServers))
	for _, s := range m.usenetServers {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (m *MemoryStore) UpsertUsenetServer(_ context.Context, srv *UsenetServerRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if srv.ID == "" {
		for id, ex := range m.usenetServers {
			if strings.EqualFold(ex.Name, srv.Name) {
				srv.ID = id
				srv.CreatedAt = ex.CreatedAt
				break
			}
		}
	}
	if srv.ID == "" {
		srv.ID = uuid.NewString()
		srv.CreatedAt = now
	} else if ex, ok := m.usenetServers[srv.ID]; ok {
		if srv.Username == "" {
			srv.Username = ex.Username
		}
		if srv.Password == "" {
			srv.Password = ex.Password
		}
		srv.CreatedAt = ex.CreatedAt
	}
	srv.UpdatedAt = now
	srv.Source = "db"
	m.usenetServers[srv.ID] = *srv
	return nil
}

func (m *MemoryStore) DeleteUsenetServer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.usenetServers, id)
	return nil
}

func (m *MemoryStore) ListQualityProfiles(_ context.Context) ([]QualityProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]QualityProfile, 0, len(m.qualityProfiles))
	for _, p := range m.qualityProfiles {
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

func (m *MemoryStore) GetQualityProfile(_ context.Context, id string) (*QualityProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.qualityProfiles[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (m *MemoryStore) GetDefaultQualityProfile(_ context.Context) (*QualityProfile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var first *QualityProfile
	for _, p := range m.qualityProfiles {
		cp := p
		if p.IsDefault {
			return &cp, nil
		}
		if first == nil {
			first = &cp
		}
	}
	if first != nil {
		return first, nil
	}
	def := defaultQualityProfile()
	return &def, nil
}

func (m *MemoryStore) UpsertQualityProfile(_ context.Context, p *QualityProfile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = uuid.NewString()
		p.CreatedAt = now
	}
	if p.IsDefault {
		for id, ex := range m.qualityProfiles {
			if id != p.ID && ex.IsDefault {
				ex.IsDefault = false
				m.qualityProfiles[id] = ex
			}
		}
	}
	p.UpdatedAt = now
	m.qualityProfiles[p.ID] = *p
	return nil
}

func (m *MemoryStore) DeleteQualityProfile(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.qualityProfiles, id)
	return nil
}

func (m *MemoryStore) ListReleaseBlocklist(_ context.Context, limit int) ([]ReleaseBlocklistEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ReleaseBlocklistEntry, 0, len(m.blocklist))
	for _, e := range m.blocklist {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) AddReleaseBlocklist(_ context.Context, entry *ReleaseBlocklistEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	m.blocklist[entry.ID] = *entry
	return nil
}

func (m *MemoryStore) DeleteReleaseBlocklist(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blocklist, id)
	return nil
}

func (m *MemoryStore) UpsertUsenetJob(_ context.Context, job *usenet.Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = time.Now().UTC()
	}
	m.usenetJobs[job.ID] = *job
	return nil
}

func (m *MemoryStore) GetUsenetJob(_ context.Context, id string) (*usenet.Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.usenetJobs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &j, nil
}

func (m *MemoryStore) ListUsenetJobs(_ context.Context, limit int) ([]usenet.Job, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]usenet.Job, 0, len(m.usenetJobs))
	for _, j := range m.usenetJobs {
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

func (m *MemoryStore) DeleteUsenetJob(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.usenetJobs, id)
	return nil
}

func (m *MemoryStore) ListMonitoredSeries(_ context.Context) ([]MonitoredSeries, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MonitoredSeries, 0, len(m.monitoredSeries))
	for _, ms := range m.monitoredSeries {
		out = append(out, ms)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Title < out[j].Title
	})
	return out, nil
}

func (m *MemoryStore) GetMonitoredSeries(_ context.Context, tmdbID int) (*MonitoredSeries, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ms, ok := m.monitoredSeries[tmdbID]
	if !ok {
		return nil, ErrNotFound
	}
	return &ms, nil
}

func (m *MemoryStore) UpsertMonitoredSeries(_ context.Context, ms *MonitoredSeries) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms.UpdatedAt = time.Now().UTC()
	m.monitoredSeries[ms.TMDBID] = *ms
	return nil
}

// -----------------------------------------------------------------------------
// Encrypted JobStore adapter for usenet.Manager
// -----------------------------------------------------------------------------

type encryptedUsenetJobStore struct {
	store Store
	box   *SecretBox
}

func (e *encryptedUsenetJobStore) UpsertUsenetJob(ctx context.Context, job *usenet.Job) error {
	cp := *job
	if cp.NZBURL != "" && !strings.HasPrefix(cp.NZBURL, encPrefix) && e.box != nil {
		if enc, err := e.box.Encrypt(cp.NZBURL); err == nil {
			cp.NZBURL = enc
		}
	}
	err := e.store.UpsertUsenetJob(ctx, &cp)
	if err == nil {
		job.ID = cp.ID
		job.CreatedAt = cp.CreatedAt
	}
	return err
}

func (e *encryptedUsenetJobStore) GetUsenetJob(ctx context.Context, id string) (*usenet.Job, error) {
	j, err := e.store.GetUsenetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(j.NZBURL, encPrefix) && e.box != nil {
		if dec, decErr := e.box.Decrypt(j.NZBURL); decErr == nil {
			j.NZBURL = dec
		}
	}
	return j, nil
}

func (e *encryptedUsenetJobStore) ListUsenetJobs(ctx context.Context, limit int) ([]usenet.Job, error) {
	jobs, err := e.store.ListUsenetJobs(ctx, limit)
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		if strings.HasPrefix(jobs[i].NZBURL, encPrefix) && e.box != nil {
			if dec, decErr := e.box.Decrypt(jobs[i].NZBURL); decErr == nil {
				jobs[i].NZBURL = dec
			}
		}
	}
	return jobs, nil
}

func (e *encryptedUsenetJobStore) DeleteUsenetJob(ctx context.Context, id string) error {
	return e.store.DeleteUsenetJob(ctx, id)
}

// -----------------------------------------------------------------------------
// Usenet Server Resolution (DB + MEDIA_USENET_SERVERS_JSON) & Engine Selection
// -----------------------------------------------------------------------------

// ResolveUsenetServers merges MEDIA_USENET_SERVERS_JSON env fallback and encrypted DB rows.
func (s *Service) ResolveUsenetServers(ctx context.Context) []UsenetServerRecord {
	return resolveUsenetServersFromStore(ctx, s.store, s.resolver, s.box)
}

func resolveUsenetServersFromStore(ctx context.Context, store Store, resolver *SettingsResolver, box *SecretBox) []UsenetServerRecord {
	byName := make(map[string]UsenetServerRecord)

	cfg := resolver.Resolve(ctx)
	if cfg.UsenetServersJSON != "" {
		var envList []struct {
			Name          string `json:"name"`
			Host          string `json:"host"`
			Port          int    `json:"port"`
			TLS           *bool  `json:"tls"`
			StartTLS      bool   `json:"starttls"`
			Username      string `json:"username"`
			Password      string `json:"password"`
			Connections   int    `json:"connections"`
			Priority      int    `json:"priority"`
			RetentionDays int    `json:"retention_days"`
			Enabled       *bool  `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(cfg.UsenetServersJSON), &envList); err == nil {
			for i, e := range envList {
				host := strings.TrimSpace(e.Host)
				if host == "" {
					continue
				}
				name := strings.TrimSpace(e.Name)
				if name == "" {
					name = fmt.Sprintf("Usenet Server %d", i+1)
				}
				useTLS := true
				if e.TLS != nil {
					useTLS = *e.TLS
				}
				port := e.Port
				if port <= 0 {
					if useTLS {
						port = 563
					} else {
						port = 119
					}
				}
				conns := e.Connections
				if conns <= 0 {
					conns = 20
				}
				enabled := true
				if e.Enabled != nil {
					enabled = *e.Enabled
				}
				byName[strings.ToLower(name)] = UsenetServerRecord{
					ID:            fmt.Sprintf("env-%d", i+1),
					Name:          name,
					Host:          host,
					Port:          port,
					TLS:           useTLS,
					StartTLS:      e.StartTLS,
					Username:      strings.TrimSpace(e.Username),
					Password:      e.Password,
					UsernameMask:  maskSecret(e.Username),
					PasswordMask:  maskSecret(e.Password),
					HasPassword:   e.Password != "",
					Connections:   conns,
					Priority:      e.Priority,
					RetentionDays: e.RetentionDays,
					Enabled:       enabled,
					Source:        "env",
				}
			}
		}
	}

	if store != nil {
		if dbList, err := store.ListUsenetServers(ctx); err == nil {
			for _, srv := range dbList {
				u := srv.Username
				if strings.HasPrefix(u, encPrefix) && box != nil {
					if dec, err := box.Decrypt(u); err == nil {
						u = dec
					} else {
						u = ""
					}
				}
				p := srv.Password
				if strings.HasPrefix(p, encPrefix) && box != nil {
					if dec, err := box.Decrypt(p); err == nil {
						p = dec
					} else {
						p = ""
					}
				}
				srv.Username = strings.TrimSpace(u)
				srv.Password = p
				srv.UsernameMask = maskSecret(srv.Username)
				srv.PasswordMask = maskSecret(srv.Password)
				srv.HasPassword = srv.Password != ""
				srv.Source = "db"
				byName[strings.ToLower(srv.Name)] = srv
			}
		}
	}

	out := make([]UsenetServerRecord, 0, len(byName))
	for _, r := range byName {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func toUsenetPoolConfigs(recs []UsenetServerRecord) []usenet.ServerConfig {
	out := make([]usenet.ServerConfig, 0, len(recs))
	for _, r := range recs {
		out = append(out, usenet.ServerConfig{
			ID:            r.ID,
			Name:          r.Name,
			Host:          r.Host,
			Port:          r.Port,
			TLS:           r.TLS,
			StartTLS:      r.StartTLS,
			Username:      r.Username,
			Password:      r.Password,
			Connections:   r.Connections,
			Priority:      r.Priority,
			RetentionDays: r.RetentionDays,
			Enabled:       r.Enabled,
		})
	}
	return out
}

// RefreshUsenetPool reloads configured NNTP servers and speed cap into the live usenet.Manager.
func (s *Service) RefreshUsenetPool(ctx context.Context) {
	if s.usenetMgr == nil {
		return
	}
	recs := s.ResolveUsenetServers(ctx)
	s.usenetMgr.Pool().UpdateServers(toUsenetPoolConfigs(recs))
	cfg := s.resolver.Resolve(ctx)
	s.usenetMgr.Pool().SpeedLimiter().SetLimitKBPS(cfg.UsenetSpeedLimitKBPS)
}

// ActiveDownloadEngine always returns "native_usenet" (100% Built-in Native Go Usenet Engine).
func (p *CinemaPipeline) ActiveDownloadEngine(_ context.Context) string {
	return "native_usenet"
}

// -----------------------------------------------------------------------------
// Enhanced Interactive Newznab Search + Profile-Aware Scoring
// -----------------------------------------------------------------------------

var rxPubDateFormats = []string{
	time.RFC1123Z,
	time.RFC1123,
	time.RFC822Z,
	time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	time.RFC3339,
}

func parseAgeDays(pubDate string) int {
	raw := strings.TrimSpace(pubDate)
	if raw == "" {
		return 0
	}
	for _, layout := range rxPubDateFormats {
		if t, err := time.Parse(layout, raw); err == nil {
			d := int(time.Since(t).Hours() / 24)
			if d < 0 {
				return 0
			}
			return d
		}
	}
	return 0
}

// ScoreReleaseWithProfile evaluates a release candidate against a QualityProfile & blocklist.
func ScoreReleaseWithProfile(rel NewznabRelease, prof *QualityProfile, blocklistSet map[string]bool) InteractiveRelease {
	if prof == nil {
		def := defaultQualityProfile()
		prof = &def
	}
	t := rel.Title
	lower := strings.ToLower(t)
	score := 100
	breakdown := make([]string, 0, 8)
	rejectedReasons := make([]string, 0, 3)

	isBlocklisted := ReleaseMatchesBlocklist(rel, blocklistSet)

	// CAM/TS hard rejection
	if prof.RejectCAMTS {
		if isCAM, reason := DetectCAMTSRelease(t, "", ""); isCAM {
			rejectedReasons = append(rejectedReasons, "CAM/TS rejected: "+reason)
		}
	}
	if rxBadRelease.MatchString(t) {
		rejectedReasons = append(rejectedReasons, "Sample/Screener/3D/Encrypted tag")
	}

	// Must-Not-Contain terms
	for _, term := range prof.MustNotContain {
		tr := strings.ToLower(strings.TrimSpace(term))
		if tr == "" {
			continue
		}
		rx, err := regexp.Compile(`(?i)\b` + regexp.QuoteMeta(tr) + `\b`)
		matched := false
		if err == nil {
			matched = rx.MatchString(t)
		} else {
			matched = strings.Contains(lower, tr)
		}
		if matched {
			rejectedReasons = append(rejectedReasons, "Blocked term: "+tr)
		}
	}

	// Must-Contain terms
	for _, term := range prof.MustContain {
		tr := strings.ToLower(strings.TrimSpace(term))
		if tr != "" && !strings.Contains(lower, tr) {
			rejectedReasons = append(rejectedReasons, "Missing required term: "+tr)
		}
	}

	// Size limits
	sizeMB := int(rel.SizeBytes / (1024 * 1024))
	if rel.SizeBytes > 0 {
		if prof.MinSizeMB > 0 && sizeMB < prof.MinSizeMB {
			rejectedReasons = append(rejectedReasons, fmt.Sprintf("Too small (%d MB < %d MB min)", sizeMB, prof.MinSizeMB))
		}
		if prof.MaxSizeMB > 0 && sizeMB > prof.MaxSizeMB {
			rejectedReasons = append(rejectedReasons, fmt.Sprintf("Too large (%d MB > %d MB max)", sizeMB, prof.MaxSizeMB))
		}
	}

	// Resolution detection & scoring
	res := "sd"
	switch {
	case strings.Contains(lower, "2160p") || strings.Contains(lower, "4k") || strings.Contains(lower, "uhd"):
		res = "2160p"
	case strings.Contains(lower, "1080p"):
		res = "1080p"
	case strings.Contains(lower, "720p"):
		res = "720p"
	}

	if len(prof.AllowedResolutions) > 0 && !containsStringFold(prof.AllowedResolutions, res) {
		rejectedReasons = append(rejectedReasons, "Resolution "+res+" not allowed by profile")
	}

	switch res {
	case "2160p":
		pts := 35
		if containsStringFold(prof.PreferredResolutions, "2160p") {
			pts = 50
		}
		score += pts
		breakdown = append(breakdown, fmt.Sprintf("+%d 2160p/4K", pts))
	case "1080p":
		pts := 30
		if containsStringFold(prof.PreferredResolutions, "1080p") {
			pts = 45
		}
		score += pts
		breakdown = append(breakdown, fmt.Sprintf("+%d 1080p", pts))
	case "720p":
		score += 12
		breakdown = append(breakdown, "+12 720p")
	default:
		score -= 40
		breakdown = append(breakdown, "-40 SD/Unknown res")
	}

	// Video codec
	vCodec := ""
	switch {
	case rxHEVC.MatchString(t):
		vCodec = "hevc"
		if prof.PreferHEVC {
			score += 35
			breakdown = append(breakdown, "+35 HEVC/x265")
		} else {
			score += 15
			breakdown = append(breakdown, "+15 HEVC/x265")
		}
	case rxH264.MatchString(t):
		vCodec = "h264"
		score += 10
		breakdown = append(breakdown, "+10 H.264")
	}

	hdr := rxHDR.MatchString(t)
	if hdr {
		score += 12
		breakdown = append(breakdown, "+12 HDR/DV")
	}

	// Audio scoring
	aCodec := ""
	switch {
	case rxDDPEAC3.MatchString(t):
		aCodec = "eac3"
		if prof.PreferEAC351 {
			score += 30
			breakdown = append(breakdown, "+30 DDP/EAC3 5.1")
		} else {
			score += 15
			breakdown = append(breakdown, "+15 DDP/EAC3")
		}
	case rxAC351.MatchString(t):
		aCodec = "ac3"
		score += 15
		breakdown = append(breakdown, "+15 AC3 5.1")
	case rxHEAAC.MatchString(t):
		aCodec = "he-aac"
		if prof.PenalizeHEAAC {
			score -= 45
			breakdown = append(breakdown, "-45 HE-AAC penalty")
		}
	}

	if strings.Contains(lower, "web-dl") || strings.Contains(lower, "webdl") || strings.Contains(lower, "bluray") || strings.Contains(lower, "remux") {
		score += 15
		breakdown = append(breakdown, "+15 WEB-DL/BluRay")
	}
	if strings.Contains(lower, "proper") || strings.Contains(lower, "repack") {
		score += 5
		breakdown = append(breakdown, "+5 PROPER/REPACK")
	}

	rejected := len(rejectedReasons) > 0
	if rejected {
		score -= 500
	}
	if isBlocklisted {
		score -= 800
		rejectedReasons = append(rejectedReasons, "Previously blocklisted")
	}

	return InteractiveRelease{
		GUID:            rel.GUID,
		Title:           rel.Title,
		Indexer:         rel.IndexerName,
		IndexerName:     rel.IndexerName,
		NZBURL:          rel.Link,
		Link:            rel.Link,
		SizeBytes:       rel.SizeBytes,
		AgeDays:         parseAgeDays(rel.PubDate),
		PubDate:         rel.PubDate,
		Resolution:      res,
		Codec:           vCodec,
		VideoCodec:      vCodec,
		Audio:           aCodec,
		AudioCodec:      aCodec,
		HDR:             hdr,
		Score:           score,
		ScoreBreakdown:  breakdown,
		Reasons:         breakdown,
		Rejected:        rejected,
		RejectedReasons: rejectedReasons,
		IsBlocklisted:   isBlocklisted,
	}
}

func containsStringFold(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(strings.TrimSpace(s), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

// ClearSearchCache invalidates cached Newznab interactive search results (e.g. after blocklist updates).
func (c *NewznabClient) ClearSearchCache() {
	if c == nil {
		return
	}
	c.cacheMu.Lock()
	c.searchCache = make(map[string]cachedSearchEntry)
	c.cacheMu.Unlock()
}

// SearchInteractive queries all enabled Newznab indexers in parallel using ID-first + clean title/year fallback,
// caches briefly in memory (90s) when extraBlacklist is empty, and scores every result against QualityProfile & blocklist.
func (c *NewznabClient) SearchInteractive(ctx context.Context, p InteractiveSearchParams, prof *QualityProfile, blEntries []ReleaseBlocklistEntry, extraBlacklist []string) ([]InteractiveRelease, error) {
	indexers := c.ResolveIndexers(ctx)
	enabled := make([]NewznabIndexer, 0, len(indexers))
	for _, ix := range indexers {
		if ix.Enabled && ix.BaseURL != "" && ix.APIKey != "" {
			enabled = append(enabled, ix)
		}
	}
	if len(enabled) == 0 {
		return nil, fmt.Errorf("no Newznab indexers configured")
	}

	var nzbBL []NZBBlocklistEntry
	if c.store != nil {
		nzbBL, _ = c.store.ListNZBBlocklist(ctx, 500)
	}
	blSet := BuildCombinedBlocklistSet(blEntries, nzbBL, extraBlacklist)

	profID := ""
	if prof != nil {
		profID = prof.ID
	}
	cacheKey := ""
	if len(extraBlacklist) == 0 {
		cacheKey = fmt.Sprintf("%s|%d|%s|%d|%d|%d|%s|%s|%d|%s",
			strings.ToLower(strings.TrimSpace(p.MediaType)),
			p.TMDBID,
			strings.ToLower(strings.TrimSpace(p.IMDBID)),
			p.TVDBID,
			p.Season,
			p.Episode,
			strings.ToLower(strings.TrimSpace(p.Query)),
			strings.ToLower(strings.TrimSpace(p.Category)),
			p.Year,
			profID,
		)
		c.cacheMu.RLock()
		if ent, ok := c.searchCache[cacheKey]; ok && time.Now().Before(ent.expiresAt) {
			cp := make([]InteractiveRelease, len(ent.releases))
			copy(cp, ent.releases)
			c.cacheMu.RUnlock()
			if len(blSet) > 0 {
				for i := range cp {
					if !cp[i].IsBlocklisted && ReleaseMatchesBlocklist(NewznabRelease{Title: cp[i].Title, GUID: cp[i].GUID}, blSet) {
						cp[i].IsBlocklisted = true
						cp[i].Rejected = true
						cp[i].Score = -999
						cp[i].RejectedReasons = append(cp[i].RejectedReasons, "Previously blocklisted")
					}
				}
			}
			return cp, nil
		}
		c.cacheMu.RUnlock()
	}

	type ixOutcome struct {
		rels []NewznabRelease
		err  error
	}
	outcomes := make([]ixOutcome, len(enabled))
	var wg sync.WaitGroup
	for i, ix := range enabled {
		wg.Add(1)
		go func(idx int, indexer NewznabIndexer) {
			defer wg.Done()
			ixCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			rels, err := c.searchIndexerWithFallback(ixCtx, indexer, p)
			outcomes[idx] = ixOutcome{rels: rels, err: err}
		}(i, ix)
	}
	wg.Wait()

	seen := make(map[string]bool)
	all := make([]InteractiveRelease, 0)
	var lastErr error
	anySuccess := false

	for _, out := range outcomes {
		if out.err != nil {
			lastErr = out.err
			continue
		}
		anySuccess = true
		for _, r := range out.rels {
			key := strings.ToLower(strings.TrimSpace(r.Title)) + "|" + strings.ToLower(r.IndexerName)
			if strings.TrimSpace(r.Title) == "" || seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, ScoreReleaseWithProfile(r, prof, blSet))
		}
	}

	if len(all) == 0 && !anySuccess && lastErr != nil {
		return nil, lastErr
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].SizeBytes > all[j].SizeBytes
	})

	if cacheKey != "" && anySuccess {
		cp := make([]InteractiveRelease, len(all))
		copy(cp, all)
		c.cacheMu.Lock()
		if len(c.searchCache) > 256 {
			now := time.Now()
			for k, v := range c.searchCache {
				if now.After(v.expiresAt) {
					delete(c.searchCache, k)
				}
			}
		}
		c.searchCache[cacheKey] = cachedSearchEntry{
			expiresAt: time.Now().Add(90 * time.Second),
			releases:  cp,
		}
		c.cacheMu.Unlock()
	}
	return all, nil
}

// -----------------------------------------------------------------------------
// TMDB TV Season/Episode Cache Helper (for Episode Manager & 60-day Calendar)
// -----------------------------------------------------------------------------

type tmdbEpisodePayload struct {
	EpisodeNumber int    `json:"episode_number"`
	SeasonNumber  int    `json:"season_number"`
	Name          string `json:"name"`
	AirDate       string `json:"air_date"`
	Overview      string `json:"overview"`
	StillPath     string `json:"still_path"`
}

type tmdbSeasonPayload struct {
	SeasonNumber int                  `json:"season_number"`
	Name         string               `json:"name"`
	Overview     string               `json:"overview"`
	AirDate      string               `json:"air_date"`
	PosterPath   string               `json:"poster_path"`
	Episodes     []tmdbEpisodePayload `json:"episodes"`
}

type tmdbTVSeasonsCache struct {
	mu      sync.RWMutex
	entries map[string]struct {
		expiresAt time.Time
		seasons   []tmdbSeasonPayload
	}
}

func newTMDBTVSeasonsCache() *tmdbTVSeasonsCache {
	return &tmdbTVSeasonsCache{
		entries: make(map[string]struct {
			expiresAt time.Time
			seasons   []tmdbSeasonPayload
		}),
	}
}

func (s *Service) fetchTMDBTVSeasons(ctx context.Context, tmdbID int) ([]tmdbSeasonPayload, error) {
	if tmdbID <= 0 {
		return nil, nil
	}
	key := strconv.Itoa(tmdbID)
	if s.tvSeasonsCache != nil {
		s.tvSeasonsCache.mu.RLock()
		if ent, ok := s.tvSeasonsCache.entries[key]; ok && time.Now().Before(ent.expiresAt) {
			s.tvSeasonsCache.mu.RUnlock()
			return ent.seasons, nil
		}
		s.tvSeasonsCache.mu.RUnlock()
	}

	// Persistent PostgreSQL SWR cache so TV seasons & episodes survive restarts and load in <10ms!
	dbCacheKey := "tv_seasons:" + key
	if cached, err := s.store.GetDiscoverCache(ctx, dbCacheKey); err == nil && cached != nil && len(cached.PayloadJSON) > 2 {
		var dbSeasons []tmdbSeasonPayload
		if json.Unmarshal(cached.PayloadJSON, &dbSeasons) == nil && len(dbSeasons) > 0 {
			if s.tvSeasonsCache != nil {
				s.tvSeasonsCache.mu.Lock()
				s.tvSeasonsCache.entries[key] = struct {
					expiresAt time.Time
					seasons   []tmdbSeasonPayload
				}{expiresAt: time.Now().Add(2 * time.Hour), seasons: dbSeasons}
				s.tvSeasonsCache.mu.Unlock()
			}
			if time.Now().Before(cached.ExpiresAt) {
				return dbSeasons, nil
			}
			go func(id int) {
				bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, _ = s.fetchTMDBTVSeasonsNetwork(bgCtx, id)
			}(tmdbID)
			return dbSeasons, nil
		}
	}

	return s.fetchTMDBTVSeasonsNetwork(ctx, tmdbID)
}

func (s *Service) fetchTMDBTVSeasonsNetwork(ctx context.Context, tmdbID int) ([]tmdbSeasonPayload, error) {
	key := strconv.Itoa(tmdbID)

	cfg := s.resolver.Resolve(ctx)
	token := strings.TrimSpace(cfg.TMDBAPIKey)
	if token == "" {
		return nil, nil
	}
	httpClient := &http.Client{Timeout: 10 * time.Second}
	tmdbGet := func(path string) ([]byte, error) {
		u := tmdbDefaultBaseURL + path
		if !isTMDBBearerToken(token) {
			u += "?api_key=" + url.QueryEscape(token)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if isTMDBBearerToken(token) {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("tmdb HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	}

	rawShow, err := tmdbGet(fmt.Sprintf("/tv/%d?append_to_response=external_ids", tmdbID))
	if err != nil {
		rawShow, err = tmdbGet(fmt.Sprintf("/tv/%d", tmdbID))
		if err != nil {
			return nil, err
		}
	}
	var showMeta struct {
		Name            string `json:"name"`
		NextEpisodeToAir *struct {
			SeasonNumber  int    `json:"season_number"`
			EpisodeNumber int    `json:"episode_number"`
			Name          string `json:"name"`
			AirDate       string `json:"air_date"`
			Overview      string `json:"overview"`
			StillPath     string `json:"still_path"`
		} `json:"next_episode_to_air"`
		ExternalIDs *struct {
			IMDBID string `json:"imdb_id"`
			TVDBID int    `json:"tvdb_id"`
		} `json:"external_ids"`
		Seasons []struct {
			SeasonNumber int    `json:"season_number"`
			Name         string `json:"name"`
			Overview     string `json:"overview"`
			AirDate      string `json:"air_date"`
			PosterPath   string `json:"poster_path"`
			EpisodeCount int    `json:"episode_count"`
		} `json:"seasons"`
	}
	if err := json.Unmarshal(rawShow, &showMeta); err != nil {
		return nil, err
	}

	// Optional free TVMaze enrichment for future/TBA episodes when TMDB lacks dates or episode entries
	var tvMazeEpsBySeason map[int][]tmdbEpisodePayload
	loadTVMazeOnce := func() map[int][]tmdbEpisodePayload {
		if tvMazeEpsBySeason != nil {
			return tvMazeEpsBySeason
		}
		tvMazeEpsBySeason = make(map[int][]tmdbEpisodePayload)
		var lookupURL string
		if showMeta.ExternalIDs != nil && strings.TrimSpace(showMeta.ExternalIDs.IMDBID) != "" {
			lookupURL = "https://api.tvmaze.com/lookup/shows?imdb=" + url.QueryEscape(strings.TrimSpace(showMeta.ExternalIDs.IMDBID))
		} else if showMeta.ExternalIDs != nil && showMeta.ExternalIDs.TVDBID > 0 {
			lookupURL = fmt.Sprintf("https://api.tvmaze.com/lookup/shows?thetvdb=%d", showMeta.ExternalIDs.TVDBID)
		} else if strings.TrimSpace(showMeta.Name) != "" {
			lookupURL = "https://api.tvmaze.com/singlesearch/shows?q=" + url.QueryEscape(strings.TrimSpace(showMeta.Name))
		}
		if lookupURL == "" {
			return tvMazeEpsBySeason
		}
		mzClient := &http.Client{Timeout: 4 * time.Second}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, lookupURL, nil)
		if err != nil {
			return tvMazeEpsBySeason
		}
		resp, err := mzClient.Do(req)
		if err != nil || resp == nil {
			return tvMazeEpsBySeason
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return tvMazeEpsBySeason
		}
		var mzShow struct {
			ID int `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&mzShow); err != nil || mzShow.ID <= 0 {
			return tvMazeEpsBySeason
		}
		epReq, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.tvmaze.com/shows/%d/episodes?specials=0", mzShow.ID), nil)
		if err != nil {
			return tvMazeEpsBySeason
		}
		epResp, err := mzClient.Do(epReq)
		if err != nil || epResp == nil {
			return tvMazeEpsBySeason
		}
		defer epResp.Body.Close()
		if epResp.StatusCode < 200 || epResp.StatusCode >= 300 {
			return tvMazeEpsBySeason
		}
		var mzEps []struct {
			Season  int    `json:"season"`
			Number  int    `json:"number"`
			Name    string `json:"name"`
			Airdate string `json:"airdate"`
			Summary string `json:"summary"`
		}
		if err := json.NewDecoder(io.LimitReader(epResp.Body, 2<<20)).Decode(&mzEps); err != nil {
			return tvMazeEpsBySeason
		}
		stripHTML := regexp.MustCompile(`<[^>]+>`)
		for _, me := range mzEps {
			if me.Season <= 0 || me.Number <= 0 {
				continue
			}
			cleanSummary := strings.TrimSpace(stripHTML.ReplaceAllString(me.Summary, ""))
			tvMazeEpsBySeason[me.Season] = append(tvMazeEpsBySeason[me.Season], tmdbEpisodePayload{
				EpisodeNumber: me.Number,
				Name:          strings.TrimSpace(me.Name),
				AirDate:       strings.TrimSpace(me.Airdate),
				Overview:      cleanSummary,
			})
		}
		return tvMazeEpsBySeason
	}

	// Fetch all seasons IN PARALLEL (6 seasons in ~200ms instead of 6x sequential!)
	validSeasons := make([]int, 0, len(showMeta.Seasons))
	for i, sm := range showMeta.Seasons {
		if sm.SeasonNumber > 0 {
			validSeasons = append(validSeasons, i)
		}
	}
	rawByIdx := make([]tmdbSeasonPayload, len(validSeasons))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for outIdx, smIdx := range validSeasons {
		sm := showMeta.Seasons[smIdx]
		rawByIdx[outIdx] = tmdbSeasonPayload{
			SeasonNumber: sm.SeasonNumber,
			Name:         sm.Name,
			Overview:     sm.Overview,
			AirDate:      sm.AirDate,
			PosterPath:   sm.PosterPath,
		}
		wg.Add(1)
		go func(idx int, sNum int, fallbackName, fallbackOverview, fallbackAir, fallbackPoster string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if rawSeason, err := tmdbGet(fmt.Sprintf("/tv/%d/season/%d", tmdbID, sNum)); err == nil {
				var decoded tmdbSeasonPayload
				if err := json.Unmarshal(rawSeason, &decoded); err == nil {
					if decoded.SeasonNumber == 0 {
						decoded.SeasonNumber = sNum
					}
					if decoded.Name == "" {
						decoded.Name = fallbackName
					}
					if decoded.Overview == "" {
						decoded.Overview = fallbackOverview
					}
					if decoded.AirDate == "" {
						decoded.AirDate = fallbackAir
					}
					if decoded.PosterPath == "" {
						decoded.PosterPath = fallbackPoster
					}
					rawByIdx[idx] = decoded
				}
			}
		}(outIdx, sm.SeasonNumber, sm.Name, sm.Overview, sm.AirDate, sm.PosterPath)
	}
	wg.Wait()

	seasons := make([]tmdbSeasonPayload, 0, len(validSeasons))
	for outIdx, smIdx := range validSeasons {
		sm := showMeta.Seasons[smIdx]
		sp := rawByIdx[outIdx]

		// Merge next_episode_to_air if TMDB reports it for this season and it isn't yet in sp.Episodes
		if ne := showMeta.NextEpisodeToAir; ne != nil && ne.SeasonNumber == sm.SeasonNumber && ne.EpisodeNumber > 0 {
			found := false
			for i := range sp.Episodes {
				if sp.Episodes[i].EpisodeNumber == ne.EpisodeNumber {
					found = true
					if sp.Episodes[i].AirDate == "" {
						sp.Episodes[i].AirDate = ne.AirDate
					}
					if sp.Episodes[i].Name == "" {
						sp.Episodes[i].Name = ne.Name
					}
					if sp.Episodes[i].Overview == "" {
						sp.Episodes[i].Overview = ne.Overview
					}
					if sp.Episodes[i].StillPath == "" {
						sp.Episodes[i].StillPath = ne.StillPath
					}
					break
				}
			}
			if !found {
				sp.Episodes = append(sp.Episodes, tmdbEpisodePayload{
					EpisodeNumber: ne.EpisodeNumber,
					Name:          ne.Name,
					AirDate:       ne.AirDate,
					Overview:      ne.Overview,
					StillPath:     ne.StillPath,
				})
			}
		}

		// Check if any episodes are missing or lacking air dates -> enrich from TVMaze
		needsEnrich := len(sp.Episodes) == 0 || len(sp.Episodes) < sm.EpisodeCount
		if !needsEnrich {
			for _, ep := range sp.Episodes {
				if ep.AirDate == "" {
					needsEnrich = true
					break
				}
			}
		}
		if needsEnrich {
			if mzEps := loadTVMazeOnce()[sm.SeasonNumber]; len(mzEps) > 0 {
				byNum := make(map[int]int, len(sp.Episodes))
				for i, ep := range sp.Episodes {
					byNum[ep.EpisodeNumber] = i
				}
				for _, me := range mzEps {
					if idx, ok := byNum[me.EpisodeNumber]; ok {
						if sp.Episodes[idx].AirDate == "" && me.AirDate != "" {
							sp.Episodes[idx].AirDate = me.AirDate
						}
						if (sp.Episodes[idx].Name == "" || strings.HasPrefix(sp.Episodes[idx].Name, "Episode ")) && me.Name != "" {
							sp.Episodes[idx].Name = me.Name
						}
						if sp.Episodes[idx].Overview == "" && me.Overview != "" {
							sp.Episodes[idx].Overview = me.Overview
						}
					} else {
						byNum[me.EpisodeNumber] = len(sp.Episodes)
						sp.Episodes = append(sp.Episodes, me)
					}
				}
			}
		}

		// If TMDB announces an episode_count larger than the detailed episodes array (common for upcoming seasons),
		// synthesize the known future episode slots so every announced episode is visible!
		if sm.EpisodeCount > len(sp.Episodes) {
			seenNum := make(map[int]bool, len(sp.Episodes))
			for _, ep := range sp.Episodes {
				seenNum[ep.EpisodeNumber] = true
			}
			for n := 1; n <= sm.EpisodeCount; n++ {
				if !seenNum[n] {
					air := ""
					if n == 1 && sp.AirDate != "" {
						air = sp.AirDate
					}
					sp.Episodes = append(sp.Episodes, tmdbEpisodePayload{
						EpisodeNumber: n,
						Name:          fmt.Sprintf("Episode %d", n),
						AirDate:       air,
					})
				}
			}
		}

		sort.Slice(sp.Episodes, func(i, j int) bool {
			return sp.Episodes[i].EpisodeNumber < sp.Episodes[j].EpisodeNumber
		})
		seasons = append(seasons, sp)
	}

	if s.tvSeasonsCache != nil {
		s.tvSeasonsCache.mu.Lock()
		s.tvSeasonsCache.entries[key] = struct {
			expiresAt time.Time
			seasons   []tmdbSeasonPayload
		}{
			expiresAt: time.Now().Add(2 * time.Hour),
			seasons:   seasons,
		}
		s.tvSeasonsCache.mu.Unlock()
	}
	if len(seasons) > 0 {
		if raw, err := json.Marshal(seasons); err == nil {
			now := time.Now().UTC()
			_ = s.store.UpsertDiscoverCache(ctx, &DiscoverCacheEntry{
				CacheKey:    "tv_seasons:" + key,
				Kind:        "tv_seasons",
				PayloadJSON: raw,
				FetchedAt:   now,
				ExpiresAt:   now.Add(6 * time.Hour),
				StaleUntil:  now.Add(7 * 24 * time.Hour),
			})
		}
	}
	return seasons, nil
}

// prewarmLibraryTVSeasons warms all local library TV shows' TMDB seasons + episodes into Postgres
// cache in the background so opening any library TV show (like Only Murders or Wednesday) is instant.
func (s *Service) prewarmLibraryTVSeasons(ctx context.Context) {
	_, tvEps, err := s.loadCachedLibrarySnapshot(ctx)
	if err != nil || len(tvEps) == 0 {
		return
	}
	seen := make(map[int]bool)
	ids := make([]int, 0, 24)
	for _, ep := range tvEps {
		if ep.TMDBID > 0 && !seen[ep.TMDBID] {
			seen[ep.TMDBID] = true
			ids = append(ids, ep.TMDBID)
		}
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_, _ = s.fetchTMDBTVSeasons(ctx, id)
		if s.discoverCache != nil {
			_, _ = s.discoverCache.Details(ctx, "tv", id)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// -----------------------------------------------------------------------------
// Native Usenet + *arr HTTP Routes & Handlers
// -----------------------------------------------------------------------------

func (s *Service) registerUsenetRoutes(
	mux *http.ServeMux,
	reqAuth func(http.HandlerFunc) http.Handler,
	reqAdmin func(http.HandlerFunc) http.Handler,
) {
	// Usenet Queue & Engine Control
	mux.Handle("GET /api/usenet/status", reqAuth(s.handleUsenetStatus))
	mux.Handle("PUT /api/usenet/engine", reqAdmin(s.handleUsenetSetEngine))
	mux.Handle("POST /api/usenet/upload", reqAuth(s.handleUsenetUpload))
	mux.Handle("POST /api/usenet/pause", reqAuth(s.handleUsenetPauseAll))
	mux.Handle("POST /api/usenet/resume", reqAuth(s.handleUsenetResumeAll))
	mux.Handle("PUT /api/usenet/speed-limit", reqAuth(s.handleUsenetSpeedLimit))
	mux.Handle("POST /api/usenet/jobs/{id}/pause", reqAuth(s.handleUsenetJobPause))
	mux.Handle("POST /api/usenet/jobs/{id}/resume", reqAuth(s.handleUsenetJobResume))
	mux.Handle("POST /api/usenet/jobs/{id}/retry", reqAuth(s.handleUsenetJobRetry))
	mux.Handle("POST /api/usenet/jobs/{id}/cancel", reqAuth(s.handleUsenetJobCancel))
	mux.Handle("POST /api/usenet/jobs/{id}/priority", reqAuth(s.handleUsenetJobPriority))
	mux.Handle("POST /api/usenet/jobs/{id}/blacklist-retry", reqAuth(s.handleUsenetJobBlacklistRetry))
	mux.Handle("DELETE /api/usenet/jobs/{id}", reqAuth(s.handleUsenetJobDelete))

	// Interactive Grab
	mux.Handle("POST /api/newznab/grab", reqAuth(s.handleNewznabGrab))

	// Usenet NNTP Servers (Admin CRUD + Live Test)
	mux.Handle("GET /api/usenet/servers", reqAuth(s.handleListUsenetServers))
	mux.Handle("POST /api/usenet/servers", reqAdmin(s.handleUpsertUsenetServer))
	mux.Handle("PUT /api/usenet/servers/{id}", reqAdmin(s.handleUpsertUsenetServer))
	mux.Handle("DELETE /api/usenet/servers/{id}", reqAdmin(s.handleDeleteUsenetServer))
	mux.Handle("POST /api/usenet/servers/test", reqAdmin(s.handleTestUsenetServer))

	// Quality Profiles, Blocklist, Calendar & TV Episode Monitoring
	mux.Handle("GET /api/downloads/profiles", reqAuth(s.handleListQualityProfiles))
	mux.Handle("POST /api/downloads/profiles", reqAuth(s.handleUpsertQualityProfile))
	mux.Handle("PUT /api/downloads/profiles/{id}", reqAuth(s.handleUpsertQualityProfile))
	mux.Handle("DELETE /api/downloads/profiles/{id}", reqAuth(s.handleDeleteQualityProfile))
	mux.Handle("GET /api/downloads/blocklist", reqAuth(s.handleListBlocklist))
	mux.Handle("DELETE /api/downloads/blocklist/{id}", reqAuth(s.handleDeleteBlocklist))
	mux.Handle("GET /api/downloads/calendar", reqAuth(s.handleDownloadsCalendar))
	mux.Handle("GET /api/library/tv/{tmdbId}/monitor", reqAuth(s.handleGetTVMonitor))
	mux.Handle("PUT /api/library/tv/{tmdbId}/monitor", reqAuth(s.handlePutTVMonitor))
}

func (s *Service) handleUsenetStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	stats, queue, history := s.usenetMgr.StatusSnapshot(ctx)
	srvs := s.ResolveUsenetServers(ctx)
	serverNames := make([]string, 0, len(srvs))
	for _, srv := range srvs {
		if srv.Enabled {
			serverNames = append(serverNames, srv.Name)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"engine_mode":           "native_usenet",
		"paused":                stats.Paused,
		"speed_bps":             stats.SpeedBPS,
		"speed_limit_kbps":      stats.SpeedLimitKBPS,
		"active_connections":    stats.ActiveConnections,
		"max_connections":       stats.MaxConnections,
		"queue_remaining_bytes": stats.QueueRemainingBytes,
		"eta_sec":               stats.ETASec,
		"active_jobs":           stats.ActiveJobs,
		"queued_jobs":           stats.QueuedJobs,
		"servers_count":         stats.ServersCount,
		"server_names":          serverNames,
		"queue":                 queue,
		"history":               history,
	})
}

func (s *Service) handleUsenetSetEngine(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"engine_mode": "native_usenet",
	})
}

func (s *Service) handleUsenetUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSONError(w, http.StatusBadRequest, "multipart form required: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		file, header, err = r.FormFile("nzb")
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "missing nzb file upload (field 'file' or 'nzb')")
			return
		}
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, 32<<20))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "read upload failed")
		return
	}
	category := strings.TrimSpace(r.FormValue("category"))
	switch strings.ToLower(category) {
	case "tv":
		category = "TV"
	case "other":
		category = "Other"
	default:
		category = "Movies"
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" && header != nil {
		title = strings.TrimSuffix(filepath.Base(header.Filename), filepath.Ext(header.Filename))
	}
	mediaType := "movie"
	if category == "TV" {
		mediaType = "tv"
	} else if category == "Other" {
		mediaType = "other"
	}

	job, err := s.usenetMgr.EnqueueNZBBytes(r.Context(), &usenet.Job{
		Title:        title,
		ReleaseTitle: title,
		Category:     category,
		MediaType:    mediaType,
		NZBPassword:  strings.TrimSpace(r.FormValue("password")),
		IndexerName:  "Manual Upload",
	}, data)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

func (s *Service) handleUsenetPauseAll(w http.ResponseWriter, r *http.Request) {
	s.usenetMgr.PauseAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": true})
}

func (s *Service) handleUsenetResumeAll(w http.ResponseWriter, r *http.Request) {
	s.usenetMgr.ResumeAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": false})
}

func (s *Service) handleUsenetSpeedLimit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SpeedLimitKBPS int64   `json:"speed_limit_kbps"`
		SpeedLimitMBPS float64 `json:"speed_limit_mbps"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid speed limit payload")
		return
	}
	kbps := in.SpeedLimitKBPS
	if kbps == 0 && in.SpeedLimitMBPS > 0 {
		kbps = int64(in.SpeedLimitMBPS * 1024)
	}
	if kbps < 0 {
		kbps = 0
	}
	s.usenetMgr.SetSpeedLimitKBPS(r.Context(), kbps)
	_ = s.resolver.SaveOverrides(r.Context(), map[string]string{
		"usenet_speed_limit_kbps": strconv.FormatInt(kbps, 10),
	}, nil, userIDFromReq(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "speed_limit_kbps": kbps})
}

func (s *Service) handleUsenetJobPause(w http.ResponseWriter, r *http.Request) {
	job, err := s.usenetMgr.PauseJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleUsenetJobResume(w http.ResponseWriter, r *http.Request) {
	job, err := s.usenetMgr.ResumeJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleUsenetJobRetry(w http.ResponseWriter, r *http.Request) {
	job, err := s.usenetMgr.RetryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleUsenetJobCancel(w http.ResponseWriter, r *http.Request) {
	job, err := s.usenetMgr.CancelJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleUsenetJobPriority(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action   string `json:"action"` // top | up | down
		Priority *int   `json:"priority"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	job, err := s.usenetMgr.ReorderJob(r.Context(), r.PathValue("id"), in.Action, in.Priority)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) handleUsenetJobBlacklistRetry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	job, err := s.store.GetUsenetJob(ctx, r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "job not found")
		return
	}
	relTitle := job.ReleaseTitle
	if relTitle == "" {
		relTitle = job.Title
	}
	_ = s.store.AddReleaseBlocklist(ctx, &ReleaseBlocklistEntry{
		MediaType:    job.MediaType,
		TMDBID:       job.TMDBID,
		Season:       job.SeasonNumber,
		Episode:      job.EpisodeNumber,
		ReleaseTitle: relTitle,
		IndexerName:  job.IndexerName,
		Reason:       "Manual blacklist & retry from Downloads queue",
	})

	act, err := s.pipeline.StartDownload(ctx, RequestTitleInput{
		TMDBID:        job.TMDBID,
		MediaType:     job.MediaType,
		Title:         job.Title,
		SeasonNumber:  job.SeasonNumber,
		EpisodeNumber: job.EpisodeNumber,
	}, userIDFromReq(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "activity": act})
}

func (s *Service) handleUsenetJobDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.usenetMgr.DeleteJob(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleInteractiveNewznabSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	tmdbID, _ := strconv.Atoi(q.Get("tmdb_id"))
	tvdbID, _ := strconv.Atoi(q.Get("tvdb_id"))
	year, _ := strconv.Atoi(q.Get("year"))
	season, _ := strconv.Atoi(q.Get("season"))
	episode, _ := strconv.Atoi(q.Get("episode"))

	params := InteractiveSearchParams{
		Query:     strings.TrimSpace(q.Get("q")),
		Year:      year,
		MediaType: strings.ToLower(strings.TrimSpace(q.Get("media_type"))),
		TMDBID:    tmdbID,
		IMDBID:    strings.TrimSpace(q.Get("imdb_id")),
		TVDBID:    tvdbID,
		Season:    season,
		Episode:   episode,
		Category:  strings.TrimSpace(q.Get("category")),
		ProfileID: strings.TrimSpace(q.Get("profile_id")),
	}
	if params.MediaType == "" {
		params.MediaType = "all"
	}

	var prof *QualityProfile
	if params.ProfileID != "" {
		prof, _ = s.store.GetQualityProfile(ctx, params.ProfileID)
	}
	if prof == nil {
		prof, _ = s.store.GetDefaultQualityProfile(ctx)
	}
	bl, _ := s.store.ListReleaseBlocklist(ctx, 500)

	rels, err := s.newznab.SearchInteractive(ctx, params, prof, bl, nil)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"releases": rels,
		"profile":  prof,
		"total":    len(rels),
	})
}

func (s *Service) handleNewznabGrab(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title         string `json:"title"`
		ReleaseTitle  string `json:"release_title"`
		NZBURL        string `json:"nzb_url"`
		Link          string `json:"link"`
		IndexerName   string `json:"indexer_name"`
		Indexer       string `json:"indexer"`
		MediaType     string `json:"media_type"` // movie | tv | other
		Category      string `json:"category"`
		TMDBID        int    `json:"tmdb_id"`
		Year          int    `json:"year"`
		PosterURL     string `json:"poster_url"`
		SeasonNumber  int    `json:"season_number"`
		EpisodeNumber int    `json:"episode_number"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid grab payload")
		return
	}
	nzbURL := strings.TrimSpace(in.NZBURL)
	if nzbURL == "" {
		nzbURL = strings.TrimSpace(in.Link)
	}
	if nzbURL == "" {
		writeJSONError(w, http.StatusBadRequest, "nzb_url is required")
		return
	}
	relTitle := strings.TrimSpace(in.ReleaseTitle)
	if relTitle == "" {
		relTitle = strings.TrimSpace(in.Title)
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = relTitle
	}
	idxName := strings.TrimSpace(in.IndexerName)
	if idxName == "" {
		idxName = strings.TrimSpace(in.Indexer)
	}
	mt := strings.ToLower(strings.TrimSpace(in.MediaType))
	if mt != "tv" && mt != "movie" {
		if strings.EqualFold(in.Category, "TV") || rxSeasonEp.MatchString(relTitle) {
			mt = "tv"
		} else {
			mt = "movie"
		}
	}

	act, job, err := s.pipeline.GrabSpecificRelease(r.Context(), GrabReleaseInput{
		Title:         title,
		ReleaseTitle:  relTitle,
		NZBURL:        nzbURL,
		IndexerName:   idxName,
		MediaType:     mt,
		Category:      in.Category,
		TMDBID:        in.TMDBID,
		Year:          in.Year,
		PosterURL:     in.PosterURL,
		SeasonNumber:  in.SeasonNumber,
		EpisodeNumber: in.EpisodeNumber,
		UserID:        userIDFromReq(r),
	})
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"engine":   s.pipeline.ActiveDownloadEngine(r.Context()),
		"activity": act,
		"job":      job,
	})
}

func (s *Service) handleListUsenetServers(w http.ResponseWriter, r *http.Request) {
	servers := s.ResolveUsenetServers(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers})
}

func (s *Service) handleUpsertUsenetServer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Host          string `json:"host"`
		Port          int    `json:"port"`
		TLS           *bool  `json:"tls"`
		StartTLS      bool   `json:"starttls"`
		Username      string `json:"username"`
		Password      string `json:"password"`
		Connections   int    `json:"connections"`
		Priority      int    `json:"priority"`
		RetentionDays int    `json:"retention_days"`
		Enabled       *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid server payload")
		return
	}
	if id := r.PathValue("id"); id != "" && !strings.HasPrefix(id, "env-") {
		in.ID = id
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	if in.Name == "" || in.Host == "" {
		writeJSONError(w, http.StatusBadRequest, "name and host are required")
		return
	}
	useTLS := true
	if in.TLS != nil {
		useTLS = *in.TLS
	}
	port := in.Port
	if port <= 0 {
		if useTLS {
			port = 563
		} else {
			port = 119
		}
	}
	conns := in.Connections
	if conns <= 0 {
		conns = 20
	}
	if conns > 50 {
		conns = 50
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	encUser := strings.TrimSpace(in.Username)
	if encUser != "" && s.box != nil {
		var err error
		encUser, err = s.box.Encrypt(encUser)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	encPass := in.Password
	if encPass != "" && s.box != nil {
		var err error
		encPass, err = s.box.Encrypt(encPass)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	rec := &UsenetServerRecord{
		ID:            in.ID,
		Name:          in.Name,
		Host:          in.Host,
		Port:          port,
		TLS:           useTLS,
		StartTLS:      in.StartTLS,
		Username:      encUser,
		Password:      encPass,
		Connections:   conns,
		Priority:      in.Priority,
		RetentionDays: in.RetentionDays,
		Enabled:       enabled,
	}
	if err := s.store.UpsertUsenetServer(r.Context(), rec); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RefreshUsenetPool(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"servers": s.ResolveUsenetServers(r.Context()),
	})
}

func (s *Service) handleDeleteUsenetServer(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteUsenetServer(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RefreshUsenetPool(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"servers": s.ResolveUsenetServers(r.Context()),
	})
}

func (s *Service) handleTestUsenetServer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
		TLS      *bool  `json:"tls"`
		StartTLS bool   `json:"starttls"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid test payload")
		return
	}

	var cfg usenet.ServerConfig
	// If testing an existing saved server by ID/name and password omitted, fill saved credentials
	if in.ID != "" || (in.Host == "" && in.Name != "") {
		for _, srv := range s.ResolveUsenetServers(r.Context()) {
			if (in.ID != "" && srv.ID == in.ID) || (in.Name != "" && strings.EqualFold(srv.Name, in.Name)) {
				cfg = usenet.ServerConfig{
					ID:       srv.ID,
					Name:     srv.Name,
					Host:     srv.Host,
					Port:     srv.Port,
					TLS:      srv.TLS,
					StartTLS: srv.StartTLS,
					Username: srv.Username,
					Password: srv.Password,
				}
				break
			}
		}
	}
	if strings.TrimSpace(in.Host) != "" {
		cfg.Host = strings.TrimSpace(in.Host)
	}
	if in.Port > 0 {
		cfg.Port = in.Port
	}
	if in.TLS != nil {
		cfg.TLS = *in.TLS
	}
	if in.StartTLS {
		cfg.StartTLS = true
	}
	if strings.TrimSpace(in.Username) != "" {
		cfg.Username = strings.TrimSpace(in.Username)
	}
	if in.Password != "" {
		cfg.Password = in.Password
	}
	if cfg.Host == "" {
		writeJSONError(w, http.StatusBadRequest, "host is required to test NNTP connection")
		return
	}
	res := usenet.TestServer(r.Context(), cfg)
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleListQualityProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListQualityProfiles(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": list})
}

func (s *Service) handleUpsertQualityProfile(w http.ResponseWriter, r *http.Request) {
	var p QualityProfile
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid quality profile payload")
		return
	}
	if id := r.PathValue("id"); id != "" {
		p.ID = id
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		writeJSONError(w, http.StatusBadRequest, "profile name required")
		return
	}
	if len(p.AllowedResolutions) == 0 {
		p.AllowedResolutions = []string{"2160p", "1080p", "720p"}
	}
	if err := s.store.UpsertQualityProfile(r.Context(), &p); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": p})
}

func (s *Service) handleDeleteQualityProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteQualityProfile(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleListBlocklist(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListReleaseBlocklist(r.Context(), 300)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (s *Service) handleDeleteBlocklist(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteReleaseBlocklist(r.Context(), r.PathValue("id")); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleDownloadsCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now().UTC()
	windowStart := now.AddDate(0, 0, -7).Format("2006-01-02")
	windowEnd := now.AddDate(0, 0, 60).Format("2006-01-02")
	today := now.Format("2006-01-02")

	events := make([]CalendarEvent, 0)

	// 1. Future & active Watchlist movies/shows
	if wl, err := s.store.ListWatchlistItems(ctx, "all"); err == nil {
		for _, item := range wl {
			if item.ReleaseDate == "" {
				continue
			}
			if item.ReleaseDate < windowStart || item.ReleaseDate > windowEnd {
				continue
			}
			daysUntil := daysBetween(today, item.ReleaseDate)
			st := item.Status
			if st == "watching" && item.ReleaseDate >= today {
				st = "upcoming"
			}
			events = append(events, CalendarEvent{
				ID:          "wl:" + item.ID,
				MediaType:   item.MediaType,
				TMDBID:      item.TMDBID,
				Title:       item.Title,
				ReleaseDate: item.ReleaseDate,
				DaysUntil:   daysUntil,
				PosterURL:   item.PosterURL,
				Status:      st,
				InLibrary:   item.Status == "ready",
			})
		}
	}

	// 2. Monitored TV Series upcoming/recent episodes (via TMDB)
	_, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
	ownedEp := make(map[string]bool)
	posterByShow := make(map[int]string)
	for _, ep := range tvEps {
		if ep.TMDBID > 0 {
			ownedEp[fmt.Sprintf("%d:%d:%d", ep.TMDBID, ep.SeasonNumber, ep.EpisodeNumber)] = true
			if posterByShow[ep.TMDBID] == "" && ep.PosterURL != "" {
				posterByShow[ep.TMDBID] = ep.PosterURL
			}
		}
	}

	if seriesList, err := s.store.ListMonitoredSeries(ctx); err == nil {
		for _, ms := range seriesList {
			if ms.MonitorMode == "none" {
				continue
			}
			seasons, err := s.fetchTMDBTVSeasons(ctx, ms.TMDBID)
			if err != nil {
				continue
			}
			monSeason := make(map[int]bool)
			for _, sm := range ms.Seasons {
				monSeason[sm.SeasonNumber] = sm.Monitored
			}
			for _, sp := range seasons {
				if len(monSeason) > 0 && !monSeason[sp.SeasonNumber] {
					continue
				}
				for _, ep := range sp.Episodes {
					if ep.AirDate == "" || ep.AirDate < windowStart || ep.AirDate > windowEnd {
						continue
					}
					inLib := ownedEp[fmt.Sprintf("%d:%d:%d", ms.TMDBID, sp.SeasonNumber, ep.EpisodeNumber)]
					st := "upcoming"
					if inLib {
						st = "owned"
					} else if ep.AirDate <= today {
						st = "aired"
					}
					events = append(events, CalendarEvent{
						ID:            fmt.Sprintf("tv:%d:s%de%d", ms.TMDBID, sp.SeasonNumber, ep.EpisodeNumber),
						MediaType:     "tv",
						TMDBID:        ms.TMDBID,
						Title:         ms.Title,
						Subtitle:      fmt.Sprintf("S%02dE%02d — %s", sp.SeasonNumber, ep.EpisodeNumber, ep.Name),
						SeasonNumber:  sp.SeasonNumber,
						EpisodeNumber: ep.EpisodeNumber,
						ReleaseDate:   ep.AirDate,
						DaysUntil:     daysBetween(today, ep.AirDate),
						PosterURL:     posterByShow[ms.TMDBID],
						Status:        st,
						InLibrary:     inLib,
					})
				}
			}
		}
	}

	sort.Slice(events, func(i, j int) bool {
		if events[i].ReleaseDate != events[j].ReleaseDate {
			return events[i].ReleaseDate < events[j].ReleaseDate
		}
		return events[i].Title < events[j].Title
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"events":       events,
		"window_start": windowStart,
		"window_end":   windowEnd,
	})
}

func daysBetween(fromYYYYMMDD, toYYYYMMDD string) int {
	a, err1 := time.Parse("2006-01-02", fromYYYYMMDD)
	b, err2 := time.Parse("2006-01-02", toYYYYMMDD)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}

func (s *Service) handleGetTVMonitor(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tmdbID, err := strconv.Atoi(r.PathValue("tmdbId"))
	if err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid tmdbId")
		return
	}

	ms, err := s.store.GetMonitoredSeries(ctx, tmdbID)
	if err != nil {
		ms = &MonitoredSeries{
			TMDBID:      tmdbID,
			MonitorMode: "none",
			Seasons:     []MonitoredSeasonState{},
		}
	}

	// Map owned local episodes + user watch progress + per-viewer statuses
	wpMap := s.loadWatchProgressMap(r)
	vsMap := s.buildViewerStatusMap(ctx)
	_, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
	attachWatchProgressToItems(tvEps, wpMap)
	attachViewerStatusesToItems(tvEps, vsMap)
	ownedBySE := make(map[string]CinemaLibraryItem)
	localSeasons := make(map[int][]CinemaLibraryItem)
	showTitle := ms.Title
	for _, ep := range tvEps {
		if ep.TMDBID == tmdbID {
			if showTitle == "" {
				showTitle = ep.Title
			}
			key := fmt.Sprintf("%d:%d", ep.SeasonNumber, ep.EpisodeNumber)
			ownedBySE[key] = ep
			sNum := ep.SeasonNumber
			if sNum <= 0 {
				sNum = 1
			}
			localSeasons[sNum] = append(localSeasons[sNum], ep)
		}
	}
	ms.Title = showTitle

	monMap := make(map[int]bool)
	for _, sm := range ms.Seasons {
		monMap[sm.SeasonNumber] = sm.Monitored
	}

	today := time.Now().UTC().Format("2006-01-02")
	tmdbSeasons, _ := s.fetchTMDBTVSeasons(ctx, tmdbID)

	seasonViews := make([]TVSeasonMonitorView, 0)
	if len(tmdbSeasons) > 0 {
		for _, sp := range tmdbSeasons {
			monitored := ms.MonitorMode != "none"
			if v, ok := monMap[sp.SeasonNumber]; ok {
				monitored = v
			}
			posterURL := ""
			if strings.TrimSpace(sp.PosterPath) != "" {
				posterURL = "https://image.tmdb.org/t/p/w342" + sp.PosterPath
			}
			sv := TVSeasonMonitorView{
				SeasonNumber: sp.SeasonNumber,
				Name:         sp.Name,
				Overview:     sp.Overview,
				AirDate:      sp.AirDate,
				PosterURL:    posterURL,
				Monitored:    monitored,
				Episodes:     make([]TVEpisodeMonitorView, 0, len(sp.Episodes)),
			}
			if sv.Name == "" {
				sv.Name = fmt.Sprintf("Season %d", sp.SeasonNumber)
			}
			for _, ep := range sp.Episodes {
				aired := ep.AirDate != "" && ep.AirDate <= today
				stillURL := ""
				if strings.TrimSpace(ep.StillPath) != "" {
					stillURL = "https://image.tmdb.org/t/p/w300" + ep.StillPath
				}
				ev := TVEpisodeMonitorView{
					SeasonNumber:  sp.SeasonNumber,
					EpisodeNumber: ep.EpisodeNumber,
					Name:          ep.Name,
					AirDate:       ep.AirDate,
					Overview:      ep.Overview,
					StillURL:      stillURL,
					Aired:         aired,
				}
				if owned, ok := ownedBySE[fmt.Sprintf("%d:%d", sp.SeasonNumber, ep.EpisodeNumber)]; ok {
					ev.Owned = true
					ev.LibraryItemID = owned.ID
					ev.VideoCodec = owned.VideoCodec
					ev.Height = owned.Height
					ev.HDR = owned.HDR
					ev.AudioCodec = owned.AudioCodec
					ev.AudioChannels = owned.AudioChannels
					ev.DurationSec = owned.DurationSec
					ev.SizeBytes = owned.SizeBytes
					ev.WatchProgress = owned.WatchProgress
					ev.ViewerStatuses = owned.ViewerStatuses
					sv.OwnedCount++
				} else if aired {
					sv.MissingCount++
				} else {
					sv.UpcomingCount++
					if ep.AirDate != "" && ep.AirDate > today && (sv.NextAirDate == "" || ep.AirDate < sv.NextAirDate) {
						sv.NextAirDate = ep.AirDate
					}
				}
				sv.TotalCount++
				sv.Episodes = append(sv.Episodes, ev)
			}
			seasonViews = append(seasonViews, sv)
		}
	} else {
		// Fallback when TMDB is unavailable: build view from local owned episodes
		sNums := make([]int, 0, len(localSeasons))
		for sn := range localSeasons {
			sNums = append(sNums, sn)
		}
		sort.Ints(sNums)
		for _, sn := range sNums {
			eps := localSeasons[sn]
			sort.Slice(eps, func(i, j int) bool {
				return eps[i].EpisodeNumber < eps[j].EpisodeNumber
			})
			sv := TVSeasonMonitorView{
				SeasonNumber: sn,
				Name:         fmt.Sprintf("Season %d", sn),
				Monitored:    ms.MonitorMode != "none",
				OwnedCount:   len(eps),
				TotalCount:   len(eps),
				Episodes:     make([]TVEpisodeMonitorView, 0, len(eps)),
			}
			for _, ep := range eps {
				sv.Episodes = append(sv.Episodes, TVEpisodeMonitorView{
					SeasonNumber:  sn,
					EpisodeNumber: ep.EpisodeNumber,
					Name:          ep.EpisodeTitle,
					Owned:         true,
					Aired:         true,
					LibraryItemID: ep.ID,
					VideoCodec:    ep.VideoCodec,
					Height:        ep.Height,
					HDR:           ep.HDR,
					AudioCodec:    ep.AudioCodec,
					AudioChannels: ep.AudioChannels,
					DurationSec:    ep.DurationSec,
					SizeBytes:      ep.SizeBytes,
					WatchProgress:  ep.WatchProgress,
					ViewerStatuses: ep.ViewerStatuses,
				})
			}
			seasonViews = append(seasonViews, sv)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"monitor": ms,
		"seasons": seasonViews,
	})
}

// runMonitoredSeriesAutoGrab checks all monitored TV series (future / all / missing)
// and automatically queues downloads for newly aired unowned episodes.
func (s *Service) runMonitoredSeriesAutoGrab(ctx context.Context) (int, error) {
	if s.newznab == nil || len(s.newznab.ResolveIndexers(ctx)) == 0 {
		return 0, nil
	}
	seriesList, err := s.store.ListMonitoredSeries(ctx)
	if err != nil || len(seriesList) == 0 {
		return 0, err
	}
	_, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
	owned := make(map[string]bool, len(tvEps))
	for _, ep := range tvEps {
		owned[fmt.Sprintf("%d:%d:%d", ep.TMDBID, ep.SeasonNumber, ep.EpisodeNumber)] = true
	}
	acts, _ := s.store.ListDownloadActivities(ctx, 100)
	activeKeys := make(map[string]bool)
	for _, a := range acts {
		if a.Stage != "failed" && a.Stage != "ready" {
			activeKeys[fmt.Sprintf("%s:%d", a.MediaType, a.TMDBID)] = true
		}
	}

	today := time.Now().UTC().Format("2006-01-02")
	recentCutoff := time.Now().UTC().AddDate(0, 0, -21).Format("2006-01-02")
	grabbed := 0
	for _, ms := range seriesList {
		if ms.MonitorMode == "" || ms.MonitorMode == "none" || ms.TMDBID <= 0 {
			continue
		}
		if activeKeys[fmt.Sprintf("tv:%d", ms.TMDBID)] {
			continue
		}
		seasons, err := s.fetchTMDBTVSeasons(ctx, ms.TMDBID)
		if err != nil {
			continue
		}
		monSeason := make(map[int]bool)
		for _, sm := range ms.Seasons {
			monSeason[sm.SeasonNumber] = sm.Monitored
		}
		for _, sp := range seasons {
			if m, ok := monSeason[sp.SeasonNumber]; ok && !m {
				continue
			}
			for _, ep := range sp.Episodes {
				if ep.AirDate == "" || ep.AirDate > today {
					continue
				}
				// For "future" mode, auto-grab newly aired episodes from the last 21 days
				if ms.MonitorMode == "future" && ep.AirDate < recentCutoff {
					continue
				}
				if owned[fmt.Sprintf("%d:%d:%d", ms.TMDBID, sp.SeasonNumber, ep.EpisodeNumber)] {
					continue
				}
				_, dlErr := s.pipeline.StartDownload(ctx, RequestTitleInput{
					TMDBID:        ms.TMDBID,
					MediaType:     "tv",
					Title:         ms.Title,
					SeasonNumber:  sp.SeasonNumber,
					EpisodeNumber: ep.EpisodeNumber,
					SearchNow:     true,
				}, "system")
				if dlErr == nil {
					grabbed++
					owned[fmt.Sprintf("%d:%d:%d", ms.TMDBID, sp.SeasonNumber, ep.EpisodeNumber)] = true
				}
				if grabbed >= 6 {
					return grabbed, nil
				}
			}
		}
	}
	return grabbed, nil
}

func (s *Service) handlePutTVMonitor(w http.ResponseWriter, r *http.Request) {
	tmdbID, err := strconv.Atoi(r.PathValue("tmdbId"))
	if err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid tmdbId")
		return
	}
	var in struct {
		Title            string                 `json:"title"`
		MonitorMode      string                 `json:"monitor_mode"`
		QualityProfileID string                 `json:"quality_profile_id"`
		Seasons          []MonitoredSeasonState `json:"seasons"`
		GrabNow          bool                   `json:"grab_now"`
		SeasonNumber     int                    `json:"season_number"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid monitor payload")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.MonitorMode))
	switch mode {
	case "all", "future", "missing", "none":
	default:
		mode = "all"
	}
	ms := &MonitoredSeries{
		TMDBID:           tmdbID,
		Title:            strings.TrimSpace(in.Title),
		MonitorMode:      mode,
		QualityProfileID: strings.TrimSpace(in.QualityProfileID),
		Seasons:          in.Seasons,
	}
	if ms.Seasons == nil {
		ms.Seasons = []MonitoredSeasonState{}
	}
	if err := s.store.UpsertMonitoredSeries(r.Context(), ms); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	monLabel := ms.Title
	if monLabel == "" {
		monLabel = fmt.Sprintf("TV #%d", tmdbID)
	}
	monSummary := fmt.Sprintf("Updated monitoring for %s (%s)", monLabel, mode)
	if mode == "none" {
		monSummary = fmt.Sprintf("Stopped monitoring %s", monLabel)
	}
	s.logActivityFromReq(
		r,
		ActivityMonitorChange,
		"tv",
		monLabel,
		tmdbID,
		monSummary,
		map[string]any{"monitor_mode": mode, "seasons_count": len(ms.Seasons)},
	)
	if in.GrabNow && mode != "none" {
		uid := userIDFromReq(r)
		seasonTarget := in.SeasonNumber
		showTitle := ms.Title
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if seasonTarget > 0 {
				_, _ = s.pipeline.StartDownload(bgCtx, RequestTitleInput{
					TMDBID:       tmdbID,
					MediaType:    "tv",
					Title:        showTitle,
					SeasonNumber: seasonTarget,
					SearchNow:    true,
				}, uid)
			} else {
				_, _ = s.runMonitoredSeriesAutoGrab(bgCtx)
			}
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "monitor": ms})
}
