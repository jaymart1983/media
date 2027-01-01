package domain

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) UpsertWatchProgress(ctx context.Context, wp *WatchProgress) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.watch_progress (
			user_id, library_item_id, position_sec, duration_sec, completed, audio_track, subtitle_track
		) VALUES ($1, $2::uuid, $3, $4, $5, $6, $7)
		ON CONFLICT (user_id, library_item_id) DO UPDATE SET
			position_sec = EXCLUDED.position_sec,
			duration_sec = EXCLUDED.duration_sec,
			completed = EXCLUDED.completed,
			audio_track = EXCLUDED.audio_track,
			subtitle_track = EXCLUDED.subtitle_track,
			updated_at = now()
		RETURNING updated_at`,
		wp.UserID, wp.LibraryItemID, wp.PositionSec, wp.DurationSec, wp.Completed, wp.AudioTrack, wp.SubtitleTrack,
	).Scan(&wp.UpdatedAt)
}

func (s *PostgresStore) GetWatchProgress(ctx context.Context, userID string, libraryItemID string) (*WatchProgress, error) {
	var wp WatchProgress
	err := s.pool.QueryRow(ctx, `
		SELECT user_id, library_item_id::text, position_sec, duration_sec, completed, audio_track, subtitle_track, updated_at
		FROM core.watch_progress
		WHERE user_id = $1 AND library_item_id = $2::uuid`, userID, libraryItemID).Scan(
		&wp.UserID, &wp.LibraryItemID, &wp.PositionSec, &wp.DurationSec, &wp.Completed, &wp.AudioTrack, &wp.SubtitleTrack, &wp.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &wp, nil
}

func (s *PostgresStore) ListWatchProgress(ctx context.Context, userID string, limit int) ([]WatchProgress, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT user_id, library_item_id::text, position_sec, duration_sec, completed, audio_track, subtitle_track, updated_at
		FROM core.watch_progress
		WHERE user_id = $1
		ORDER BY updated_at DESC
		LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WatchProgress, 0)
	for rows.Next() {
		var wp WatchProgress
		if err := rows.Scan(&wp.UserID, &wp.LibraryItemID, &wp.PositionSec, &wp.DurationSec, &wp.Completed, &wp.AudioTrack, &wp.SubtitleTrack, &wp.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, wp)
	}
	return out, rows.Err()
}

func (s *PostgresStore) CreateTVPairingCode(ctx context.Context, pc *TVPairingCode) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.tv_pairing_codes (code, poll_secret_hash, device_name, status, approved_user_id, approved_token_enc, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at`,
		pc.Code, pc.PollSecretHash, pc.DeviceName, pc.Status, pc.ApprovedUserID, pc.ApprovedTokenEnc, pc.ExpiresAt,
	).Scan(&pc.CreatedAt)
}

func (s *PostgresStore) GetTVPairingCode(ctx context.Context, code string) (*TVPairingCode, error) {
	var pc TVPairingCode
	err := s.pool.QueryRow(ctx, `
		SELECT code, poll_secret_hash, device_name, status, approved_user_id, approved_token_enc, expires_at, created_at
		FROM core.tv_pairing_codes
		WHERE code = $1`, code).Scan(
		&pc.Code, &pc.PollSecretHash, &pc.DeviceName, &pc.Status, &pc.ApprovedUserID, &pc.ApprovedTokenEnc, &pc.ExpiresAt, &pc.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &pc, nil
}

func (s *PostgresStore) UpdateTVPairingCode(ctx context.Context, pc *TVPairingCode) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE core.tv_pairing_codes
		SET status = $2, approved_user_id = $3, approved_token_enc = $4
		WHERE code = $1`,
		pc.Code, pc.Status, pc.ApprovedUserID, pc.ApprovedTokenEnc,
	)
	return err
}

func (s *PostgresStore) CreateTVDevice(ctx context.Context, dev *TVDevice) error {
	if dev.ID == "" {
		dev.ID = uuid.NewString()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.tv_devices (id, user_id, device_name, token_hash)
		VALUES ($1::uuid, $2, $3, $4)
		RETURNING created_at`,
		dev.ID, dev.UserID, dev.DeviceName, dev.TokenHash,
	).Scan(&dev.CreatedAt)
}

func (s *PostgresStore) GetTVDeviceByTokenHash(ctx context.Context, tokenHash string) (*TVDevice, error) {
	var d TVDevice
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, user_id, device_name, token_hash, last_seen_at, revoked_at, created_at
		FROM core.tv_devices
		WHERE token_hash = $1 AND revoked_at IS NULL`, tokenHash).Scan(
		&d.ID, &d.UserID, &d.DeviceName, &d.TokenHash, &d.LastSeenAt, &d.RevokedAt, &d.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &d, nil
}

func (s *PostgresStore) ListTVDevices(ctx context.Context, userID string) ([]TVDevice, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, user_id, device_name, token_hash, last_seen_at, revoked_at, created_at
		FROM core.tv_devices
		WHERE user_id = $1 AND revoked_at IS NULL
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TVDevice, 0)
	for rows.Next() {
		var d TVDevice
		if err := rows.Scan(&d.ID, &d.UserID, &d.DeviceName, &d.TokenHash, &d.LastSeenAt, &d.RevokedAt, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PostgresStore) TouchTVDevice(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE core.tv_devices SET last_seen_at = now() WHERE id = $1::uuid`, id)
	return err
}

func (s *PostgresStore) RevokeTVDevice(ctx context.Context, id string, userID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE core.tv_devices SET revoked_at = now() WHERE id = $1::uuid AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) CreateTVAppDownloadCode(ctx context.Context, c *TVAppDownloadCode) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.Status == "" {
		c.Status = "active"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.tv_app_download_codes (id, user_id, code_hash, failed_attempts, status, expires_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6)
		RETURNING created_at`,
		c.ID, c.UserID, c.CodeHash, c.FailedAttempts, c.Status, c.ExpiresAt,
	).Scan(&c.CreatedAt)
}

func (s *PostgresStore) GetActiveTVAppDownloadCodeByHash(ctx context.Context, codeHash string) (*TVAppDownloadCode, error) {
	var c TVAppDownloadCode
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, user_id, code_hash, failed_attempts, status, expires_at, used_at, created_at
		FROM core.tv_app_download_codes
		WHERE code_hash = $1 AND status = 'active' AND expires_at > now()`, codeHash).Scan(
		&c.ID, &c.UserID, &c.CodeHash, &c.FailedAttempts, &c.Status, &c.ExpiresAt, &c.UsedAt, &c.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

func (s *PostgresStore) ListTVAppDownloadCodes(ctx context.Context, userID string, limit int) ([]TVAppDownloadCode, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, user_id, code_hash, failed_attempts,
		       CASE WHEN status = 'active' AND expires_at <= now() THEN 'expired' ELSE status END,
		       expires_at, used_at, created_at
		FROM core.tv_app_download_codes
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TVAppDownloadCode, 0)
	for rows.Next() {
		var c TVAppDownloadCode
		if err := rows.Scan(&c.ID, &c.UserID, &c.CodeHash, &c.FailedAttempts, &c.Status, &c.ExpiresAt, &c.UsedAt, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpdateTVAppDownloadCode(ctx context.Context, c *TVAppDownloadCode) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE core.tv_app_download_codes
		SET failed_attempts = $2, status = $3, used_at = $4
		WHERE id = $1::uuid`,
		c.ID, c.FailedAttempts, c.Status, c.UsedAt,
	)
	return err
}

func (s *PostgresStore) IncrementFailedTVAppDownloadCodes(ctx context.Context, maxFailures int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE core.tv_app_download_codes
		SET failed_attempts = failed_attempts + 1,
		    status = CASE WHEN failed_attempts + 1 >= $1 THEN 'invalidated' ELSE status END
		WHERE status = 'active' AND expires_at > now()`, maxFailures)
	return err
}

func (s *PostgresStore) RevokeTVAppDownloadCode(ctx context.Context, id string, userID string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE core.tv_app_download_codes
		SET status = 'revoked'
		WHERE id = $1::uuid AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) GetDiscoverCache(ctx context.Context, key string) (*DiscoverCacheEntry, error) {
	var ent DiscoverCacheEntry
	err := s.pool.QueryRow(ctx, `
		SELECT cache_key, kind, payload_json, fetched_at, expires_at, stale_until
		FROM core.discover_cache
		WHERE cache_key = $1`, key).Scan(
		&ent.CacheKey, &ent.Kind, &ent.PayloadJSON, &ent.FetchedAt, &ent.ExpiresAt, &ent.StaleUntil,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &ent, nil
}

func (s *PostgresStore) UpsertDiscoverCache(ctx context.Context, entry *DiscoverCacheEntry) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO core.discover_cache (cache_key, kind, payload_json, fetched_at, expires_at, stale_until)
		VALUES ($1, $2, $3::jsonb, $4, $5, $6)
		ON CONFLICT (cache_key) DO UPDATE SET
			kind = EXCLUDED.kind,
			payload_json = EXCLUDED.payload_json,
			fetched_at = EXCLUDED.fetched_at,
			expires_at = EXCLUDED.expires_at,
			stale_until = EXCLUDED.stale_until`,
		entry.CacheKey, entry.Kind, string(entry.PayloadJSON), entry.FetchedAt, entry.ExpiresAt, entry.StaleUntil,
	)
	return err
}

func (s *PostgresStore) PruneExpiredDiscoverCache(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.discover_cache WHERE stale_until < now()`)
	return int(tag.RowsAffected()), err
}

func (s *PostgresStore) GetUserUIPrefs(ctx context.Context, userID string) (*UserUIPrefs, error) {
	return s.GetUserSurfaceUIPrefs(ctx, userID, "web")
}

func (s *PostgresStore) GetUserSurfaceUIPrefs(ctx context.Context, userID, surface string) (*UserUIPrefs, error) {
	surf := NormalizeUISurface(surface)
	var p UserUIPrefs
	err := s.pool.QueryRow(ctx, `
		SELECT user_id, surface, autoplay_trailers, trailer_delay_sec, grid_columns, theme_id, prompt_viewer_on_play, updated_at
		FROM core.user_ui_prefs
		WHERE user_id = $1 AND surface = $2`, userID, surf).Scan(
		&p.UserID, &p.Surface, &p.AutoplayTrailers, &p.TrailerDelaySec, &p.GridColumns, &p.ThemeID, &p.PromptViewerOnPlay, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (s *PostgresStore) UpsertUserUIPrefs(ctx context.Context, prefs *UserUIPrefs) error {
	prefs.Surface = NormalizeUISurface(prefs.Surface)
	if strings.TrimSpace(prefs.ThemeID) == "" {
		prefs.ThemeID = "midnight"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.user_ui_prefs (user_id, surface, autoplay_trailers, trailer_delay_sec, grid_columns, theme_id, prompt_viewer_on_play)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (user_id, surface) DO UPDATE SET
			autoplay_trailers = EXCLUDED.autoplay_trailers,
			trailer_delay_sec = EXCLUDED.trailer_delay_sec,
			grid_columns = EXCLUDED.grid_columns,
			theme_id = EXCLUDED.theme_id,
			prompt_viewer_on_play = EXCLUDED.prompt_viewer_on_play,
			updated_at = now()
		RETURNING updated_at`,
		prefs.UserID, prefs.Surface, prefs.AutoplayTrailers, prefs.TrailerDelaySec, prefs.GridColumns, prefs.ThemeID, prefs.PromptViewerOnPlay,
	).Scan(&prefs.UpdatedAt)
}
