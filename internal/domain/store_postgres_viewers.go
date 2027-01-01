package domain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) ListHouseholdViewers(ctx context.Context) ([]HouseholdViewer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT v.id::text, v.name, v.avatar_color, v.max_rating, v.sort_order,
		       COALESCE(cnt.c, 0) AS watch_count, v.created_at, v.updated_at
		FROM core.household_viewers v
		LEFT JOIN (
			SELECT viewer_id, COUNT(*)::int AS c
			FROM core.viewer_watch_events
			GROUP BY viewer_id
		) cnt ON cnt.viewer_id = v.id
		ORDER BY v.sort_order ASC, v.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]HouseholdViewer, 0)
	for rows.Next() {
		var v HouseholdViewer
		if err := rows.Scan(&v.ID, &v.Name, &v.AvatarColor, &v.MaxRating, &v.SortOrder, &v.WatchCount, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetHouseholdViewer(ctx context.Context, id string) (*HouseholdViewer, error) {
	var v HouseholdViewer
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, avatar_color, max_rating, sort_order, created_at, updated_at
		FROM core.household_viewers
		WHERE id = $1::uuid`, id).Scan(
		&v.ID, &v.Name, &v.AvatarColor, &v.MaxRating, &v.SortOrder, &v.CreatedAt, &v.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &v, nil
}

func (s *PostgresStore) CreateHouseholdViewer(ctx context.Context, v *HouseholdViewer) error {
	if strings.TrimSpace(v.ID) == "" {
		v.ID = uuid.NewString()
	}
	if strings.TrimSpace(v.AvatarColor) == "" {
		v.AvatarColor = "#7c3aed"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.household_viewers (id, name, avatar_color, max_rating, sort_order)
		VALUES ($1::uuid, $2, $3, $4, $5)
		RETURNING created_at, updated_at`,
		v.ID, strings.TrimSpace(v.Name), strings.TrimSpace(v.AvatarColor), strings.TrimSpace(v.MaxRating), v.SortOrder,
	).Scan(&v.CreatedAt, &v.UpdatedAt)
}

func (s *PostgresStore) UpdateHouseholdViewer(ctx context.Context, v *HouseholdViewer) error {
	if strings.TrimSpace(v.AvatarColor) == "" {
		v.AvatarColor = "#7c3aed"
	}
	err := s.pool.QueryRow(ctx, `
		UPDATE core.household_viewers
		SET name = $2, avatar_color = $3, max_rating = $4, sort_order = $5, updated_at = now()
		WHERE id = $1::uuid
		RETURNING created_at, updated_at`,
		v.ID, strings.TrimSpace(v.Name), strings.TrimSpace(v.AvatarColor), strings.TrimSpace(v.MaxRating), v.SortOrder,
	).Scan(&v.CreatedAt, &v.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func (s *PostgresStore) DeleteHouseholdViewer(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.household_viewers WHERE id = $1::uuid`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) RecordViewerWatchEvent(ctx context.Context, ev *ViewerWatchEvent) error {
	if strings.TrimSpace(ev.ID) == "" {
		ev.ID = uuid.NewString()
	}
	if ev.MediaType != "tv" {
		ev.MediaType = "movie"
	}
	if strings.TrimSpace(ev.Source) == "" {
		ev.Source = "local"
	}
	genresRaw, _ := json.Marshal(ev.Genres)
	if len(genresRaw) == 0 || string(genresRaw) == "null" {
		genresRaw = []byte("[]")
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.viewer_watch_events (
			id, viewer_id, tmdb_id, media_type, library_item_id, title,
			genres_json, season_number, episode_number, source, day_of_week, hour_of_day, completed
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11, $12, $13)
		RETURNING watched_at`,
		ev.ID, ev.ViewerID, ev.TMDBID, ev.MediaType, ev.LibraryItemID, strings.TrimSpace(ev.Title),
		string(genresRaw), ev.SeasonNumber, ev.EpisodeNumber, ev.Source, ev.DayOfWeek, ev.HourOfDay, ev.Completed,
	).Scan(&ev.WatchedAt)
}

func (s *PostgresStore) ListViewerWatchEvents(ctx context.Context, viewerID string, limit int) ([]ViewerWatchEvent, error) {
	if limit <= 0 || limit > 250 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, viewer_id::text, tmdb_id, media_type, library_item_id, title,
		       genres_json, season_number, episode_number, source, day_of_week, hour_of_day, completed, watched_at
		FROM core.viewer_watch_events
		WHERE viewer_id = $1::uuid
		ORDER BY watched_at DESC
		LIMIT $2`, viewerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ViewerWatchEvent, 0)
	for rows.Next() {
		var ev ViewerWatchEvent
		var genresRaw []byte
		if err := rows.Scan(
			&ev.ID, &ev.ViewerID, &ev.TMDBID, &ev.MediaType, &ev.LibraryItemID, &ev.Title,
			&genresRaw, &ev.SeasonNumber, &ev.EpisodeNumber, &ev.Source, &ev.DayOfWeek, &ev.HourOfDay, &ev.Completed, &ev.WatchedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(genresRaw, &ev.Genres)
		out = append(out, ev)
	}
	return out, rows.Err()
}
