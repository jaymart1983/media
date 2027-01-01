package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

func (s *PostgresStore) ListNZBBlocklist(ctx context.Context, limit int) ([]NZBBlocklistEntry, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, media_type, tmdb_id, season, episode,
		       nzb_guid, nzb_title, indexer, release_signature, reason, created_by, created_at
		FROM core.nzb_blocklist
		ORDER BY created_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NZBBlocklistEntry, 0)
	for rows.Next() {
		var e NZBBlocklistEntry
		if err := rows.Scan(
			&e.ID, &e.MediaType, &e.TMDBID, &e.Season, &e.Episode,
			&e.NZBGUID, &e.NZBTitle, &e.Indexer, &e.ReleaseSignature, &e.Reason, &e.CreatedBy, &e.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *PostgresStore) AddNZBBlocklist(ctx context.Context, entry *NZBBlocklistEntry) error {
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.MediaType == "" {
		entry.MediaType = "movie"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.nzb_blocklist (
			id, media_type, tmdb_id, season, episode,
			nzb_guid, nzb_title, indexer, release_signature, reason, created_by
		)
		VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		RETURNING created_at`,
		entry.ID, entry.MediaType, entry.TMDBID, entry.Season, entry.Episode,
		entry.NZBGUID, entry.NZBTitle, entry.Indexer, entry.ReleaseSignature, entry.Reason, entry.CreatedBy,
	).Scan(&entry.CreatedAt)
}

func (s *PostgresStore) DeleteNZBBlocklist(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.nzb_blocklist WHERE id = $1::uuid`, id)
	return err
}

func (s *PostgresStore) ListHiddenMedia(ctx context.Context) ([]HiddenMediaItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT media_type, tmdb_id, title, year, poster_path, hidden_by, created_at
		FROM core.hidden_media
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HiddenMediaItem, 0)
	for rows.Next() {
		var h HiddenMediaItem
		if err := rows.Scan(&h.MediaType, &h.TMDBID, &h.Title, &h.Year, &h.PosterPath, &h.HiddenBy, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertHiddenMedia(ctx context.Context, item *HiddenMediaItem) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.hidden_media (media_type, tmdb_id, title, year, poster_path, hidden_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (media_type, tmdb_id) DO UPDATE SET
			title       = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE core.hidden_media.title END,
			year        = CASE WHEN EXCLUDED.year > 0 THEN EXCLUDED.year ELSE core.hidden_media.year END,
			poster_path = CASE WHEN EXCLUDED.poster_path <> '' THEN EXCLUDED.poster_path ELSE core.hidden_media.poster_path END,
			hidden_by   = CASE WHEN EXCLUDED.hidden_by <> '' THEN EXCLUDED.hidden_by ELSE core.hidden_media.hidden_by END,
			created_at  = now()
		RETURNING created_at`,
		item.MediaType, item.TMDBID, item.Title, item.Year, item.PosterPath, item.HiddenBy,
	).Scan(&item.CreatedAt)
}

func (s *PostgresStore) DeleteHiddenMedia(ctx context.Context, mediaType string, tmdbID int) (*HiddenMediaItem, error) {
	var h HiddenMediaItem
	err := s.pool.QueryRow(ctx, `
		DELETE FROM core.hidden_media
		WHERE media_type = $1 AND tmdb_id = $2
		RETURNING media_type, tmdb_id, title, year, poster_path, hidden_by, created_at`,
		mediaType, tmdbID,
	).Scan(&h.MediaType, &h.TMDBID, &h.Title, &h.Year, &h.PosterPath, &h.HiddenBy, &h.CreatedAt)
	if err != nil {
		return nil, ErrNotFound
	}
	return &h, nil
}

func (s *PostgresStore) RecordActivity(ctx context.Context, entry *ActivityLogEntry) error {
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	detailsJSON := []byte("{}")
	if len(entry.Details) > 0 {
		if raw, err := json.Marshal(entry.Details); err == nil {
			detailsJSON = raw
		}
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.activity_log (id, user_id, user_email, action_type, media_type, title, tmdb_id, summary, details)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
		RETURNING created_at`,
		entry.ID, entry.UserID, entry.UserEmail, entry.ActionType, entry.MediaType,
		entry.Title, entry.TMDBID, entry.Summary, string(detailsJSON),
	).Scan(&entry.CreatedAt)
}

func (s *PostgresStore) ListActivityLog(ctx context.Context, category string, query string, limit int) ([]ActivityLogEntry, error) {
	if limit <= 0 {
		limit = 150
	}
	if limit > 500 {
		limit = 500
	}
	actions := activityActionsForCategory(category)
	args := make([]any, 0, 3)
	conds := make([]string, 0, 2)
	argN := 1

	if len(actions) > 0 {
		conds = append(conds, fmt.Sprintf("action_type = ANY($%d::text[])", argN))
		args = append(args, actions)
		argN++
	}
	q := strings.TrimSpace(query)
	if q != "" {
		conds = append(conds, fmt.Sprintf("(title ILIKE $%d OR summary ILIKE $%d OR user_email ILIKE $%d OR action_type ILIKE $%d)", argN, argN, argN, argN))
		args = append(args, "%"+q+"%")
		argN++
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit)
	sqlStr := fmt.Sprintf(`
		SELECT id::text, user_id, user_email, action_type, media_type, title, tmdb_id, summary, details, created_at
		FROM core.activity_log
		%s
		ORDER BY created_at DESC
		LIMIT $%d`, whereClause, argN)

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ActivityLogEntry, 0)
	for rows.Next() {
		var e ActivityLogEntry
		var rawDetails []byte
		if err := rows.Scan(
			&e.ID, &e.UserID, &e.UserEmail, &e.ActionType, &e.MediaType,
			&e.Title, &e.TMDBID, &e.Summary, &rawDetails, &e.CreatedAt,
		); err != nil {
			return nil, err
		}
		if len(rawDetails) > 2 {
			_ = json.Unmarshal(rawDetails, &e.Details)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
