package domain

import (
	"context"
	"time"
)

func (s *PostgresStore) UpsertExternalWatchProgress(ctx context.Context, p *ExternalWatchProgress) error {
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.external_watch_progress
			(user_id, package_name, app_name, content_key, title, subtitle, media_type, tmdb_id,
			 artwork_url, deep_link_url, web_url, position_sec, duration_sec, progress_pct, completed, source, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		ON CONFLICT (user_id, package_name, content_key) DO UPDATE SET
			app_name      = EXCLUDED.app_name,
			title         = EXCLUDED.title,
			subtitle      = EXCLUDED.subtitle,
			media_type    = CASE WHEN EXCLUDED.media_type <> 'video' THEN EXCLUDED.media_type ELSE core.external_watch_progress.media_type END,
			tmdb_id       = CASE WHEN EXCLUDED.tmdb_id > 0 THEN EXCLUDED.tmdb_id ELSE core.external_watch_progress.tmdb_id END,
			artwork_url   = CASE WHEN EXCLUDED.artwork_url <> '' THEN EXCLUDED.artwork_url ELSE core.external_watch_progress.artwork_url END,
			deep_link_url = CASE WHEN EXCLUDED.deep_link_url <> '' THEN EXCLUDED.deep_link_url ELSE core.external_watch_progress.deep_link_url END,
			web_url       = CASE WHEN EXCLUDED.web_url <> '' THEN EXCLUDED.web_url ELSE core.external_watch_progress.web_url END,
			position_sec  = EXCLUDED.position_sec,
			duration_sec  = GREATEST(EXCLUDED.duration_sec, core.external_watch_progress.duration_sec),
			progress_pct  = EXCLUDED.progress_pct,
			completed     = EXCLUDED.completed,
			source        = EXCLUDED.source,
			updated_at    = EXCLUDED.updated_at
		RETURNING id::text, updated_at
	`, p.UserID, p.PackageName, p.AppName, p.ContentKey, p.Title, p.Subtitle, p.MediaType, p.TMDBID,
		p.ArtworkURL, p.DeepLinkURL, p.WebURL, p.PositionSec, p.DurationSec, p.ProgressPct, p.Completed, p.Source, p.UpdatedAt,
	).Scan(&p.ID, &p.UpdatedAt)
}

func (s *PostgresStore) ListExternalWatchProgress(ctx context.Context, userID string, limit int) ([]ExternalWatchProgress, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, user_id, package_name, app_name, content_key, title, subtitle, media_type, tmdb_id,
		       artwork_url, deep_link_url, web_url, position_sec, duration_sec, progress_pct, completed, source, updated_at
		FROM core.external_watch_progress
		WHERE user_id = $1 AND completed = FALSE
		ORDER BY updated_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ExternalWatchProgress, 0)
	for rows.Next() {
		var p ExternalWatchProgress
		if err := rows.Scan(
			&p.ID, &p.UserID, &p.PackageName, &p.AppName, &p.ContentKey, &p.Title, &p.Subtitle, &p.MediaType, &p.TMDBID,
			&p.ArtworkURL, &p.DeepLinkURL, &p.WebURL, &p.PositionSec, &p.DurationSec, &p.ProgressPct, &p.Completed, &p.Source, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DeleteExternalWatchProgress(ctx context.Context, userID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.external_watch_progress WHERE id = $1::uuid AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
