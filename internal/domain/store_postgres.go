package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore persists Media domain state in PostgreSQL 16 (schema core).
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore wraps an open pgxpool.Pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) ListSettings(ctx context.Context) ([]SettingRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT key, value_enc, is_secret, updated_by, updated_at
		FROM core.integration_settings
		ORDER BY key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SettingRecord, 0)
	for rows.Next() {
		var r SettingRecord
		if err := rows.Scan(&r.Key, &r.ValueEnc, &r.IsSecret, &r.UpdatedBy, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertSetting(ctx context.Context, rec SettingRecord) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO core.integration_settings (key, value_enc, is_secret, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (key) DO UPDATE SET
			value_enc = EXCLUDED.value_enc,
			is_secret = EXCLUDED.is_secret,
			updated_by = EXCLUDED.updated_by,
			updated_at = now()`,
		rec.Key, rec.ValueEnc, rec.IsSecret, rec.UpdatedBy)
	return err
}

func (s *PostgresStore) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.integration_settings WHERE key = $1`, key)
	return err
}

func (s *PostgresStore) CreateRequest(ctx context.Context, req *MediaRequest) error {
	if req.ID == "" {
		req.ID = uuid.NewString()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.media_requests (
			id, user_id, tmdb_id, media_type, title, year, poster_path,
			target_service, external_id, quality_profile_id, root_folder_path,
			status, error_message
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		RETURNING created_at, updated_at`,
		req.ID, req.UserID, req.TMDBID, req.MediaType, req.Title, req.Year, req.PosterPath,
		req.TargetService, req.ExternalID, req.QualityProfileID, req.RootFolderPath,
		req.Status, req.ErrorMessage,
	).Scan(&req.CreatedAt, &req.UpdatedAt)
}

func (s *PostgresStore) ListRequests(ctx context.Context, limit int) ([]MediaRequest, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, user_id, tmdb_id, media_type, title, year, poster_path,
		       target_service, external_id, quality_profile_id, root_folder_path,
		       status, error_message, created_at, updated_at
		FROM core.media_requests
		ORDER BY created_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MediaRequest, 0)
	for rows.Next() {
		var r MediaRequest
		if err := rows.Scan(
			&r.ID, &r.UserID, &r.TMDBID, &r.MediaType, &r.Title, &r.Year, &r.PosterPath,
			&r.TargetService, &r.ExternalID, &r.QualityProfileID, &r.RootFolderPath,
			&r.Status, &r.ErrorMessage, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertMediaFile(ctx context.Context, f *MediaFile) error {
	if f.ID == "" {
		f.ID = uuid.NewString()
	}
	audioJSON, _ := json.Marshal(f.AudioStreams)
	if f.AudioStreams == nil {
		audioJSON = []byte("[]")
	}
	probeJSON, _ := json.Marshal(f.ProbeJSON)
	if f.ProbeJSON == nil {
		probeJSON = []byte("{}")
	}
	flagsJSON, _ := json.Marshal(f.ComplianceFlags)
	if f.ComplianceFlags == nil {
		flagsJSON = []byte("[]")
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.media_files (
			id, file_path, rel_path, library_folder, file_name, container,
			size_bytes, mtime_unix, duration_sec, video_codec, video_profile,
			width, height, hdr, audio_codec, audio_profile, audio_channels,
			audio_default_ok, audio_streams, probe_json, compliance_flags,
			needs_transcode, last_scanned_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19::jsonb,$20::jsonb,$21::jsonb,$22,now()
		)
		ON CONFLICT (file_path) DO UPDATE SET
			rel_path = EXCLUDED.rel_path,
			library_folder = EXCLUDED.library_folder,
			file_name = EXCLUDED.file_name,
			container = EXCLUDED.container,
			size_bytes = EXCLUDED.size_bytes,
			mtime_unix = EXCLUDED.mtime_unix,
			duration_sec = EXCLUDED.duration_sec,
			video_codec = EXCLUDED.video_codec,
			video_profile = EXCLUDED.video_profile,
			width = EXCLUDED.width,
			height = EXCLUDED.height,
			hdr = EXCLUDED.hdr,
			audio_codec = EXCLUDED.audio_codec,
			audio_profile = EXCLUDED.audio_profile,
			audio_channels = EXCLUDED.audio_channels,
			audio_default_ok = EXCLUDED.audio_default_ok,
			audio_streams = EXCLUDED.audio_streams,
			probe_json = EXCLUDED.probe_json,
			compliance_flags = EXCLUDED.compliance_flags,
			needs_transcode = EXCLUDED.needs_transcode,
			last_scanned_at = now(),
			updated_at = now()
		RETURNING id::text, last_scanned_at, created_at, updated_at`,
		f.ID, f.FilePath, f.RelPath, f.LibraryFolder, f.FileName, f.Container,
		f.SizeBytes, f.MtimeUnix, f.DurationSec, f.VideoCodec, f.VideoProfile,
		f.Width, f.Height, f.HDR, f.AudioCodec, f.AudioProfile, f.AudioChannels,
		f.AudioDefaultOK, string(audioJSON), string(probeJSON), string(flagsJSON),
		f.NeedsTranscode,
	).Scan(&f.ID, &f.LastScannedAt, &f.CreatedAt, &f.UpdatedAt)
}

func scanMediaFile(row pgx.Row) (*MediaFile, error) {
	var f MediaFile
	var audioRaw, probeRaw, flagsRaw []byte
	err := row.Scan(
		&f.ID, &f.FilePath, &f.RelPath, &f.LibraryFolder, &f.FileName, &f.Container,
		&f.SizeBytes, &f.MtimeUnix, &f.DurationSec, &f.VideoCodec, &f.VideoProfile,
		&f.Width, &f.Height, &f.HDR, &f.AudioCodec, &f.AudioProfile, &f.AudioChannels,
		&f.AudioDefaultOK, &audioRaw, &probeRaw, &flagsRaw,
		&f.NeedsTranscode, &f.LastScannedAt, &f.CreatedAt, &f.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(audioRaw, &f.AudioStreams)
	_ = json.Unmarshal(probeRaw, &f.ProbeJSON)
	_ = json.Unmarshal(flagsRaw, &f.ComplianceFlags)
	if f.AudioStreams == nil {
		f.AudioStreams = []AudioStreamInfo{}
	}
	if f.ComplianceFlags == nil {
		f.ComplianceFlags = []string{}
	}
	return &f, nil
}

const mediaFileColumns = `
	id::text, file_path, rel_path, library_folder, file_name, container,
	size_bytes, mtime_unix, duration_sec, video_codec, video_profile,
	width, height, hdr, audio_codec, audio_profile, audio_channels,
	audio_default_ok, audio_streams, probe_json, compliance_flags,
	needs_transcode, last_scanned_at, created_at, updated_at`

func (s *PostgresStore) GetMediaFile(ctx context.Context, id string) (*MediaFile, error) {
	return scanMediaFile(s.pool.QueryRow(ctx, `SELECT `+mediaFileColumns+` FROM core.media_files WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) GetMediaFileByPath(ctx context.Context, filePath string) (*MediaFile, error) {
	return scanMediaFile(s.pool.QueryRow(ctx, `SELECT `+mediaFileColumns+` FROM core.media_files WHERE file_path = $1`, filePath))
}

func (s *PostgresStore) ListMediaFiles(ctx context.Context, filter string, query string, limit int, offset int) ([]MediaFile, int, error) {
	if limit <= 0 {
		limit = 100
	}
	clauses := []string{"1=1"}
	args := []any{}
	idx := 1

	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "needs_transcode":
		clauses = append(clauses, "needs_transcode = TRUE")
	case FlagNonHEVC, FlagHEAAC51, FlagIncompatibleAudio, FlagMissingDefaultAudio:
		clauses = append(clauses, fmt.Sprintf("compliance_flags ? $%d", idx))
		args = append(args, filter)
		idx++
	}
	if q := strings.TrimSpace(query); q != "" {
		clauses = append(clauses, fmt.Sprintf("(rel_path ILIKE $%d OR file_name ILIKE $%d)", idx, idx))
		args = append(args, "%"+q+"%")
		idx++
	}

	where := strings.Join(clauses, " AND ")
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT COUNT(*) FROM core.media_files WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT %s
		FROM core.media_files
		WHERE %s
		ORDER BY needs_transcode DESC, size_bytes DESC
		LIMIT $%d OFFSET $%d`, mediaFileColumns, where, idx, idx+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]MediaFile, 0)
	for rows.Next() {
		f, err := scanMediaFile(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *f)
	}
	return out, total, rows.Err()
}

func (s *PostgresStore) DeleteMissingMediaFiles(ctx context.Context, seenPaths map[string]struct{}) (int, error) {
	paths := make([]string, 0, len(seenPaths))
	for p := range seenPaths {
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		tag, err := s.pool.Exec(ctx, `DELETE FROM core.media_files`)
		return int(tag.RowsAffected()), err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.media_files WHERE NOT (file_path = ANY($1::text[]))`, paths)
	return int(tag.RowsAffected()), err
}

const profileColumns = `
	id::text, name, description, is_default, enabled,
	target_video_codec, prefer_qsv, cpu_fallback, video_crf, qsv_global_quality, skip_if_hevc,
	normalize_audio, target_audio_codec, target_audio_bitrate, target_audio_channels,
	incompatible_audio_codecs, enforce_english_default_audio, keep_backup, output_container,
	created_at, updated_at`

func scanProfile(row pgx.Row) (*TranscodeProfile, error) {
	var p TranscodeProfile
	var incompatRaw []byte
	err := row.Scan(
		&p.ID, &p.Name, &p.Description, &p.IsDefault, &p.Enabled,
		&p.TargetVideoCodec, &p.PreferQSV, &p.CPUFallback, &p.VideoCRF, &p.QSVGlobalQuality, &p.SkipIfHEVC,
		&p.NormalizeAudio, &p.TargetAudioCodec, &p.TargetAudioBitrate, &p.TargetAudioChannels,
		&incompatRaw, &p.EnforceEnglishDefaultAudio, &p.KeepBackup, &p.OutputContainer,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(incompatRaw, &p.IncompatibleAudioCodecs)
	if p.IncompatibleAudioCodecs == nil {
		p.IncompatibleAudioCodecs = []string{}
	}
	return &p, nil
}

func (s *PostgresStore) ListTranscodeProfiles(ctx context.Context) ([]TranscodeProfile, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+profileColumns+` FROM core.transcode_profiles ORDER BY is_default DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TranscodeProfile, 0)
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetTranscodeProfile(ctx context.Context, id string) (*TranscodeProfile, error) {
	return scanProfile(s.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM core.transcode_profiles WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) GetDefaultTranscodeProfile(ctx context.Context) (*TranscodeProfile, error) {
	return scanProfile(s.pool.QueryRow(ctx, `SELECT `+profileColumns+` FROM core.transcode_profiles ORDER BY is_default DESC, created_at ASC LIMIT 1`))
}

func (s *PostgresStore) UpsertTranscodeProfile(ctx context.Context, p *TranscodeProfile) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	incompatJSON, _ := json.Marshal(p.IncompatibleAudioCodecs)
	if p.IncompatibleAudioCodecs == nil {
		incompatJSON = []byte("[]")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if p.IsDefault {
		if _, err := tx.Exec(ctx, `UPDATE core.transcode_profiles SET is_default = FALSE WHERE id <> $1::uuid`, p.ID); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO core.transcode_profiles (
			id, name, description, is_default, enabled,
			target_video_codec, prefer_qsv, cpu_fallback, video_crf, qsv_global_quality, skip_if_hevc,
			normalize_audio, target_audio_codec, target_audio_bitrate, target_audio_channels,
			incompatible_audio_codecs, enforce_english_default_audio, keep_backup, output_container
		) VALUES (
			$1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,$17,$18,$19
		)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			description = EXCLUDED.description,
			is_default = EXCLUDED.is_default,
			enabled = EXCLUDED.enabled,
			target_video_codec = EXCLUDED.target_video_codec,
			prefer_qsv = EXCLUDED.prefer_qsv,
			cpu_fallback = EXCLUDED.cpu_fallback,
			video_crf = EXCLUDED.video_crf,
			qsv_global_quality = EXCLUDED.qsv_global_quality,
			skip_if_hevc = EXCLUDED.skip_if_hevc,
			normalize_audio = EXCLUDED.normalize_audio,
			target_audio_codec = EXCLUDED.target_audio_codec,
			target_audio_bitrate = EXCLUDED.target_audio_bitrate,
			target_audio_channels = EXCLUDED.target_audio_channels,
			incompatible_audio_codecs = EXCLUDED.incompatible_audio_codecs,
			enforce_english_default_audio = EXCLUDED.enforce_english_default_audio,
			keep_backup = EXCLUDED.keep_backup,
			output_container = EXCLUDED.output_container,
			updated_at = now()
		RETURNING created_at, updated_at`,
		p.ID, p.Name, p.Description, p.IsDefault, p.Enabled,
		p.TargetVideoCodec, p.PreferQSV, p.CPUFallback, p.VideoCRF, p.QSVGlobalQuality, p.SkipIfHEVC,
		p.NormalizeAudio, p.TargetAudioCodec, p.TargetAudioBitrate, p.TargetAudioChannels,
		string(incompatJSON), p.EnforceEnglishDefaultAudio, p.KeepBackup, p.OutputContainer,
	).Scan(&p.CreatedAt, &p.UpdatedAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) DeleteTranscodeProfile(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.transcode_profiles WHERE id = $1::uuid`, id)
	return err
}

const jobColumns = `
	id::text, COALESCE(file_id::text, ''), file_path, COALESCE(profile_id::text, ''),
	status, mode, planned_action, ffmpeg_command, encoder_used,
	progress_pct, fps, eta_seconds, original_bytes, output_bytes, bytes_saved,
	error_message, started_at, completed_at, created_by, created_at, updated_at`

func scanJob(row pgx.Row) (*TranscodeJob, error) {
	var j TranscodeJob
	err := row.Scan(
		&j.ID, &j.FileID, &j.FilePath, &j.ProfileID,
		&j.Status, &j.Mode, &j.PlannedAction, &j.FFmpegCommand, &j.EncoderUsed,
		&j.ProgressPct, &j.FPS, &j.ETASeconds, &j.OriginalBytes, &j.OutputBytes, &j.BytesSaved,
		&j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedBy, &j.CreatedAt, &j.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &j, nil
}

func nullableUUID(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func (s *PostgresStore) CreateTranscodeJob(ctx context.Context, j *TranscodeJob) error {
	if j.ID == "" {
		j.ID = uuid.NewString()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.transcode_jobs (
			id, file_id, file_path, profile_id, status, mode, planned_action,
			ffmpeg_command, encoder_used, progress_pct, fps, eta_seconds,
			original_bytes, output_bytes, bytes_saved, error_message,
			started_at, completed_at, created_by
		) VALUES (
			$1::uuid,$2::uuid,$3,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19
		)
		RETURNING created_at, updated_at`,
		j.ID, nullableUUID(j.FileID), j.FilePath, nullableUUID(j.ProfileID),
		j.Status, j.Mode, j.PlannedAction, j.FFmpegCommand, j.EncoderUsed,
		j.ProgressPct, j.FPS, j.ETASeconds, j.OriginalBytes, j.OutputBytes, j.BytesSaved,
		j.ErrorMessage, j.StartedAt, j.CompletedAt, j.CreatedBy,
	).Scan(&j.CreatedAt, &j.UpdatedAt)
}

func (s *PostgresStore) GetTranscodeJob(ctx context.Context, id string) (*TranscodeJob, error) {
	return scanJob(s.pool.QueryRow(ctx, `SELECT `+jobColumns+` FROM core.transcode_jobs WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) UpdateTranscodeJob(ctx context.Context, j *TranscodeJob) error {
	return s.pool.QueryRow(ctx, `
		UPDATE core.transcode_jobs SET
			status = $2,
			planned_action = $3,
			ffmpeg_command = $4,
			encoder_used = $5,
			progress_pct = $6,
			fps = $7,
			eta_seconds = $8,
			original_bytes = $9,
			output_bytes = $10,
			bytes_saved = $11,
			error_message = $12,
			started_at = $13,
			completed_at = $14,
			updated_at = now()
		WHERE id = $1::uuid
		RETURNING updated_at`,
		j.ID, j.Status, j.PlannedAction, j.FFmpegCommand, j.EncoderUsed,
		j.ProgressPct, j.FPS, j.ETASeconds, j.OriginalBytes, j.OutputBytes, j.BytesSaved,
		j.ErrorMessage, j.StartedAt, j.CompletedAt,
	).Scan(&j.UpdatedAt)
}

func (s *PostgresStore) ListTranscodeJobs(ctx context.Context, status string, limit int) ([]TranscodeJob, error) {
	if limit <= 0 {
		limit = 100
	}
	var (
		rows pgx.Rows
		err  error
	)
	if status != "" && status != "all" {
		rows, err = s.pool.Query(ctx, `SELECT `+jobColumns+` FROM core.transcode_jobs WHERE status = $1 ORDER BY created_at DESC LIMIT $2`, status, limit)
	} else {
		rows, err = s.pool.Query(ctx, `SELECT `+jobColumns+` FROM core.transcode_jobs ORDER BY created_at DESC LIMIT $1`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TranscodeJob, 0)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *PostgresStore) NextQueuedTranscodeJob(ctx context.Context) (*TranscodeJob, error) {
	return scanJob(s.pool.QueryRow(ctx, `
		SELECT `+jobColumns+`
		FROM core.transcode_jobs
		WHERE status = 'queued'
		ORDER BY created_at ASC
		LIMIT 1`))
}

func (s *PostgresStore) GetTranscodeStats(ctx context.Context) (TranscodeStats, error) {
	var st TranscodeStats
	err := s.pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE needs_transcode),
			COUNT(*) FILTER (WHERE compliance_flags ? 'non_hevc'),
			COUNT(*) FILTER (WHERE compliance_flags ? 'he_aac_51'),
			COUNT(*) FILTER (WHERE compliance_flags ? 'missing_default_audio'),
			COALESCE(SUM(size_bytes), 0)
		FROM core.media_files`).Scan(
		&st.TotalFiles, &st.NeedsTranscodeCount, &st.NonHEVCCount,
		&st.HEAAC51Count, &st.MissingDefaultCount, &st.TotalLibraryBytes,
	)
	if err != nil {
		return st, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE status = 'queued'),
			COUNT(*) FILTER (WHERE status = 'running'),
			COUNT(*) FILTER (WHERE status = 'completed'),
			COUNT(*) FILTER (WHERE status = 'failed'),
			COALESCE(SUM(bytes_saved) FILTER (WHERE status = 'completed' AND mode = 'execute'), 0),
			COALESCE(SUM(original_bytes) FILTER (WHERE status = 'completed' AND mode = 'execute'), 0)
		FROM core.transcode_jobs`).Scan(
		&st.QueuedJobs, &st.RunningJobs, &st.CompletedJobs, &st.FailedJobs,
		&st.TotalBytesSaved, &st.TotalOriginalEncoded,
	)
	return st, err
}

func (s *PostgresStore) CreateAuditRun(ctx context.Context, run *AuditRun) error {
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	recsJSON, _ := json.Marshal(run.Recommendations)
	if run.Recommendations == nil {
		recsJSON = []byte("[]")
	}
	metricsJSON, _ := json.Marshal(run.Metrics)
	if run.Metrics == nil {
		metricsJSON = []byte("{}")
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.audit_runs (
			id, trigger, status, ai_provider, executive_summary,
			recommendations_json, metrics_json, findings_count,
			critical_count, warning_count, triggered_by
		) VALUES ($1::uuid,$2,$3,$4,$5,$6::jsonb,$7::jsonb,$8,$9,$10,$11)
		RETURNING started_at`,
		run.ID, run.Trigger, run.Status, run.AIProvider, run.ExecutiveSummary,
		string(recsJSON), string(metricsJSON), run.FindingsCount,
		run.CriticalCount, run.WarningCount, run.TriggeredBy,
	).Scan(&run.StartedAt)
}

func (s *PostgresStore) UpdateAuditRun(ctx context.Context, run *AuditRun) error {
	recsJSON, _ := json.Marshal(run.Recommendations)
	if run.Recommendations == nil {
		recsJSON = []byte("[]")
	}
	metricsJSON, _ := json.Marshal(run.Metrics)
	if run.Metrics == nil {
		metricsJSON = []byte("{}")
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE core.audit_runs SET
			status = $2,
			ai_provider = $3,
			executive_summary = $4,
			recommendations_json = $5::jsonb,
			metrics_json = $6::jsonb,
			findings_count = $7,
			critical_count = $8,
			warning_count = $9,
			completed_at = $10
		WHERE id = $1::uuid`,
		run.ID, run.Status, run.AIProvider, run.ExecutiveSummary,
		string(recsJSON), string(metricsJSON), run.FindingsCount,
		run.CriticalCount, run.WarningCount, run.CompletedAt,
	)
	return err
}

func (s *PostgresStore) InsertAuditFindings(ctx context.Context, findings []AuditFinding) error {
	if len(findings) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for i := range findings {
		if findings[i].ID == "" {
			findings[i].ID = uuid.NewString()
		}
		if findings[i].CreatedAt.IsZero() {
			findings[i].CreatedAt = time.Now().UTC()
		}
		payloadJSON, _ := json.Marshal(findings[i].FixPayload)
		if findings[i].FixPayload == nil {
			payloadJSON = []byte("{}")
		}
		batch.Queue(`
			INSERT INTO core.audit_findings (
				id, run_id, category, severity, title, detail, target_ref,
				fix_action, fix_payload, resolved, resolved_at
			) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11)`,
			findings[i].ID, findings[i].RunID, findings[i].Category, findings[i].Severity,
			findings[i].Title, findings[i].Detail, findings[i].TargetRef,
			findings[i].FixAction, string(payloadJSON), findings[i].Resolved, findings[i].ResolvedAt,
		)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range findings {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

const auditRunColumns = `
	id::text, trigger, status, ai_provider, executive_summary,
	recommendations_json, metrics_json, findings_count,
	critical_count, warning_count, triggered_by, started_at, completed_at`

func scanAuditRun(row pgx.Row) (*AuditRun, error) {
	var r AuditRun
	var recsRaw, metricsRaw []byte
	err := row.Scan(
		&r.ID, &r.Trigger, &r.Status, &r.AIProvider, &r.ExecutiveSummary,
		&recsRaw, &metricsRaw, &r.FindingsCount,
		&r.CriticalCount, &r.WarningCount, &r.TriggeredBy, &r.StartedAt, &r.CompletedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(recsRaw, &r.Recommendations)
	_ = json.Unmarshal(metricsRaw, &r.Metrics)
	if r.Recommendations == nil {
		r.Recommendations = []string{}
	}
	if r.Metrics == nil {
		r.Metrics = map[string]any{}
	}
	return &r, nil
}

func (s *PostgresStore) loadRunFindings(ctx context.Context, runID string) ([]AuditFinding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, run_id::text, category, severity, title, detail,
		       target_ref, fix_action, fix_payload, resolved, resolved_at, created_at
		FROM core.audit_findings
		WHERE run_id = $1::uuid
		ORDER BY
			CASE severity WHEN 'critical' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END,
			created_at ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditFinding, 0)
	for rows.Next() {
		var f AuditFinding
		var payloadRaw []byte
		if err := rows.Scan(
			&f.ID, &f.RunID, &f.Category, &f.Severity, &f.Title, &f.Detail,
			&f.TargetRef, &f.FixAction, &payloadRaw, &f.Resolved, &f.ResolvedAt, &f.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(payloadRaw, &f.FixPayload)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetAuditRun(ctx context.Context, id string) (*AuditRunDetail, error) {
	run, err := scanAuditRun(s.pool.QueryRow(ctx, `SELECT `+auditRunColumns+` FROM core.audit_runs WHERE id = $1::uuid`, id))
	if err != nil {
		return nil, err
	}
	findings, err := s.loadRunFindings(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	return &AuditRunDetail{Run: *run, Findings: findings}, nil
}

func (s *PostgresStore) GetLatestAuditRun(ctx context.Context) (*AuditRunDetail, error) {
	run, err := scanAuditRun(s.pool.QueryRow(ctx, `SELECT `+auditRunColumns+` FROM core.audit_runs ORDER BY started_at DESC LIMIT 1`))
	if err != nil {
		return nil, err
	}
	findings, err := s.loadRunFindings(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	return &AuditRunDetail{Run: *run, Findings: findings}, nil
}

func (s *PostgresStore) ListAuditRuns(ctx context.Context, limit int) ([]AuditRun, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.pool.Query(ctx, `SELECT `+auditRunColumns+` FROM core.audit_runs ORDER BY started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditRun, 0)
	for rows.Next() {
		r, err := scanAuditRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetAuditFinding(ctx context.Context, id string) (*AuditFinding, error) {
	var f AuditFinding
	var payloadRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, run_id::text, category, severity, title, detail,
		       target_ref, fix_action, fix_payload, resolved, resolved_at, created_at
		FROM core.audit_findings
		WHERE id = $1::uuid`, id).Scan(
		&f.ID, &f.RunID, &f.Category, &f.Severity, &f.Title, &f.Detail,
		&f.TargetRef, &f.FixAction, &payloadRaw, &f.Resolved, &f.ResolvedAt, &f.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(payloadRaw, &f.FixPayload)
	return &f, nil
}

func (s *PostgresStore) ResolveAuditFinding(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE core.audit_findings SET resolved = TRUE, resolved_at = now() WHERE id = $1::uuid`, id)
	return err
}
