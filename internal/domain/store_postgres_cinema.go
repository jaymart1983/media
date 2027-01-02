package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) ListNewznabIndexers(ctx context.Context) ([]NewznabIndexer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, base_url, api_key_enc, categories, priority, enabled, created_at, updated_at
		FROM core.newznab_indexers
		ORDER BY priority ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]NewznabIndexer, 0)
	for rows.Next() {
		var ix NewznabIndexer
		if err := rows.Scan(&ix.ID, &ix.Name, &ix.BaseURL, &ix.APIKey, &ix.Categories, &ix.Priority, &ix.Enabled, &ix.CreatedAt, &ix.UpdatedAt); err != nil {
			return nil, err
		}
		ix.Source = "db"
		out = append(out, ix)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertNewznabIndexer(ctx context.Context, idx *NewznabIndexer) error {
	if idx.ID == "" {
		idx.ID = uuid.NewString()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.newznab_indexers (id, name, base_url, api_key_enc, categories, priority, enabled)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (name) DO UPDATE SET
			base_url = EXCLUDED.base_url,
			api_key_enc = CASE WHEN EXCLUDED.api_key_enc <> '' THEN EXCLUDED.api_key_enc ELSE core.newznab_indexers.api_key_enc END,
			categories = EXCLUDED.categories,
			priority = EXCLUDED.priority,
			enabled = EXCLUDED.enabled,
			updated_at = now()
		RETURNING id::text, created_at, updated_at`,
		idx.ID, idx.Name, idx.BaseURL, idx.APIKey, idx.Categories, idx.Priority, idx.Enabled,
	).Scan(&idx.ID, &idx.CreatedAt, &idx.UpdatedAt)
}

func (s *PostgresStore) DeleteNewznabIndexer(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.newznab_indexers WHERE id = $1::uuid`, id)
	return err
}

const libraryItemColumns = `
	id::text, media_type, tmdb_id, title, sort_title, year, overview,
	poster_url, backdrop_url, vote_average, genres_json,
	COALESCE(certification, ''), COALESCE(collection_id, 0), COALESCE(collection_name, ''),
	trailer_key, director, cast_json, similar_json,
	season_number, episode_number, episode_title,
	COALESCE(file_id::text, ''), file_path, size_bytes, duration_sec,
	video_codec, width, height, hdr, audio_codec, audio_channels,
	added_at, updated_at`

func scanLibraryItem(row pgx.Row) (*CinemaLibraryItem, error) {
	var it CinemaLibraryItem
	var genresRaw, castRaw, similarRaw []byte
	err := row.Scan(
		&it.ID, &it.MediaType, &it.TMDBID, &it.Title, &it.SortTitle, &it.Year, &it.Overview,
		&it.PosterURL, &it.BackdropURL, &it.VoteAverage, &genresRaw,
		&it.Certification, &it.CollectionID, &it.CollectionName,
		&it.TrailerKey, &it.Director, &castRaw, &similarRaw,
		&it.SeasonNumber, &it.EpisodeNumber, &it.EpisodeTitle,
		&it.FileID, &it.FilePath, &it.SizeBytes, &it.DurationSec,
		&it.VideoCodec, &it.Width, &it.Height, &it.HDR, &it.AudioCodec, &it.AudioChannels,
		&it.AddedAt, &it.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(genresRaw, &it.Genres)
	if it.Genres == nil {
		it.Genres = []string{}
	}
	_ = json.Unmarshal(castRaw, &it.Cast)
	_ = json.Unmarshal(similarRaw, &it.Similar)
	return &it, nil
}

func (s *PostgresStore) UpsertLibraryItem(ctx context.Context, item *CinemaLibraryItem) error {
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	genresJSON, _ := json.Marshal(item.Genres)
	if item.Genres == nil {
		genresJSON = []byte("[]")
	}
	castJSON, _ := json.Marshal(item.Cast)
	if item.Cast == nil {
		castJSON = []byte("[]")
	}
	similarJSON, _ := json.Marshal(item.Similar)
	if item.Similar == nil {
		similarJSON = []byte("[]")
	}
	if item.FilePath != "" {
		return s.pool.QueryRow(ctx, `
			INSERT INTO core.library_items (
				id, media_type, tmdb_id, title, sort_title, year, overview,
				poster_url, backdrop_url, vote_average, genres_json,
				certification, collection_id, collection_name,
				trailer_key, director, cast_json, similar_json,
				season_number, episode_number, episode_title,
				file_id, file_path, size_bytes, duration_sec,
				video_codec, width, height, hdr, audio_codec, audio_channels
			) VALUES (
				$1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,$13,$14,$15,$16,$17::jsonb,$18::jsonb,$19,$20,$21,$22::uuid,$23,$24,$25,$26,$27,$28,$29,$30,$31
			)
			ON CONFLICT (file_path) WHERE file_path <> '' DO UPDATE SET
				media_type = EXCLUDED.media_type,
				tmdb_id = CASE WHEN EXCLUDED.tmdb_id > 0 THEN EXCLUDED.tmdb_id ELSE core.library_items.tmdb_id END,
				title = EXCLUDED.title,
				sort_title = EXCLUDED.sort_title,
				year = CASE WHEN EXCLUDED.year > 0 THEN EXCLUDED.year ELSE core.library_items.year END,
				overview = CASE WHEN EXCLUDED.overview <> '' THEN EXCLUDED.overview ELSE core.library_items.overview END,
				poster_url = CASE WHEN EXCLUDED.poster_url <> '' THEN EXCLUDED.poster_url ELSE core.library_items.poster_url END,
				backdrop_url = CASE WHEN EXCLUDED.backdrop_url <> '' THEN EXCLUDED.backdrop_url ELSE core.library_items.backdrop_url END,
				vote_average = CASE WHEN EXCLUDED.vote_average > 0 THEN EXCLUDED.vote_average ELSE core.library_items.vote_average END,
				genres_json = CASE WHEN jsonb_array_length(EXCLUDED.genres_json) > 0 THEN EXCLUDED.genres_json ELSE core.library_items.genres_json END,
				certification = CASE WHEN EXCLUDED.certification <> '' THEN EXCLUDED.certification ELSE core.library_items.certification END,
				collection_id = CASE WHEN EXCLUDED.collection_id > 0 THEN EXCLUDED.collection_id ELSE core.library_items.collection_id END,
				collection_name = CASE WHEN EXCLUDED.collection_name <> '' THEN EXCLUDED.collection_name ELSE core.library_items.collection_name END,
				trailer_key = CASE WHEN EXCLUDED.trailer_key <> '' THEN EXCLUDED.trailer_key ELSE core.library_items.trailer_key END,
				director = CASE WHEN EXCLUDED.director <> '' THEN EXCLUDED.director ELSE core.library_items.director END,
				cast_json = CASE WHEN jsonb_array_length(EXCLUDED.cast_json) > 0 THEN EXCLUDED.cast_json ELSE core.library_items.cast_json END,
				similar_json = CASE WHEN jsonb_array_length(EXCLUDED.similar_json) > 0 THEN EXCLUDED.similar_json ELSE core.library_items.similar_json END,
				season_number = EXCLUDED.season_number,
				episode_number = EXCLUDED.episode_number,
				episode_title = CASE WHEN EXCLUDED.episode_title <> '' THEN EXCLUDED.episode_title ELSE core.library_items.episode_title END,
				file_id = COALESCE(EXCLUDED.file_id, core.library_items.file_id),
				size_bytes = EXCLUDED.size_bytes,
				duration_sec = EXCLUDED.duration_sec,
				video_codec = EXCLUDED.video_codec,
				width = EXCLUDED.width,
				height = EXCLUDED.height,
				hdr = EXCLUDED.hdr,
				audio_codec = EXCLUDED.audio_codec,
				audio_channels = EXCLUDED.audio_channels,
				updated_at = now()
			RETURNING id::text, added_at, updated_at`,
			item.ID, item.MediaType, item.TMDBID, item.Title, item.SortTitle, item.Year, item.Overview,
			item.PosterURL, item.BackdropURL, item.VoteAverage, string(genresJSON),
			item.Certification, item.CollectionID, item.CollectionName,
			item.TrailerKey, item.Director, string(castJSON), string(similarJSON),
			item.SeasonNumber, item.EpisodeNumber, item.EpisodeTitle,
			nullableUUID(item.FileID), item.FilePath, item.SizeBytes, item.DurationSec,
			item.VideoCodec, item.Width, item.Height, item.HDR, item.AudioCodec, item.AudioChannels,
		).Scan(&item.ID, &item.AddedAt, &item.UpdatedAt)
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.library_items (
			id, media_type, tmdb_id, title, sort_title, year, overview,
			poster_url, backdrop_url, vote_average, genres_json,
			certification, collection_id, collection_name,
			trailer_key, director, cast_json, similar_json,
			season_number, episode_number, episode_title,
			file_id, file_path, size_bytes, duration_sec,
			video_codec, width, height, hdr, audio_codec, audio_channels
		) VALUES (
			$1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,$13,$14,$15,$16,$17::jsonb,$18::jsonb,$19,$20,$21,$22::uuid,$23,$24,$25,$26,$27,$28,$29,$30,$31
		)
		RETURNING id::text, added_at, updated_at`,
		item.ID, item.MediaType, item.TMDBID, item.Title, item.SortTitle, item.Year, item.Overview,
		item.PosterURL, item.BackdropURL, item.VoteAverage, string(genresJSON),
		item.Certification, item.CollectionID, item.CollectionName,
		item.TrailerKey, item.Director, string(castJSON), string(similarJSON),
		item.SeasonNumber, item.EpisodeNumber, item.EpisodeTitle,
		nullableUUID(item.FileID), item.FilePath, item.SizeBytes, item.DurationSec,
		item.VideoCodec, item.Width, item.Height, item.HDR, item.AudioCodec, item.AudioChannels,
	).Scan(&item.ID, &item.AddedAt, &item.UpdatedAt)
}

func (s *PostgresStore) GetLibraryItem(ctx context.Context, id string) (*CinemaLibraryItem, error) {
	return scanLibraryItem(s.pool.QueryRow(ctx, `SELECT `+libraryItemColumns+` FROM core.library_items WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) DeleteLibraryItem(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.library_items WHERE id = $1::uuid`, id)
	return err
}

func (s *PostgresStore) ListLibraryItems(ctx context.Context, mediaType string, query string, limit int) ([]CinemaLibraryItem, error) {
	if limit <= 0 {
		limit = 500
	}
	clauses := []string{"1=1"}
	args := []any{}
	idx := 1
	if mediaType != "" && mediaType != "all" {
		clauses = append(clauses, fmt.Sprintf("media_type = $%d", idx))
		args = append(args, mediaType)
		idx++
	}
	if q := strings.TrimSpace(query); q != "" {
		clauses = append(clauses, fmt.Sprintf("(title ILIKE $%d OR episode_title ILIKE $%d)", idx, idx))
		args = append(args, "%"+q+"%")
		idx++
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT %s FROM core.library_items
		WHERE %s
		ORDER BY added_at DESC
		LIMIT $%d`, libraryItemColumns, strings.Join(clauses, " AND "), idx), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CinemaLibraryItem, 0)
	for rows.Next() {
		it, err := scanLibraryItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DeleteMissingLibraryItems(ctx context.Context, seenPaths map[string]struct{}) (int, error) {
	paths := make([]string, 0, len(seenPaths))
	for p := range seenPaths {
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		tag, err := s.pool.Exec(ctx, `DELETE FROM core.library_items WHERE file_path <> ''`)
		return int(tag.RowsAffected()), err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.library_items WHERE file_path <> '' AND NOT (file_path = ANY($1::text[]))`, paths)
	return int(tag.RowsAffected()), err
}

func (s *PostgresStore) UpsertWatchlistItem(ctx context.Context, item *WatchlistItem) error {
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.Status == "" {
		item.Status = "watching"
	}
	if item.PreferredQuality == "" {
		item.PreferredQuality = "2160p_1080p_hevc"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.watchlist_items (
			id, user_id, tmdb_id, media_type, title, year, release_date,
			poster_url, backdrop_url, status, auto_download, preferred_quality,
			library_item_id, last_checked_at, last_note
		) VALUES (
			$1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::uuid,$14,$15
		)
		ON CONFLICT (media_type, tmdb_id) DO UPDATE SET
			title = EXCLUDED.title,
			year = EXCLUDED.year,
			release_date = EXCLUDED.release_date,
			poster_url = CASE WHEN EXCLUDED.poster_url <> '' THEN EXCLUDED.poster_url ELSE core.watchlist_items.poster_url END,
			backdrop_url = CASE WHEN EXCLUDED.backdrop_url <> '' THEN EXCLUDED.backdrop_url ELSE core.watchlist_items.backdrop_url END,
			status = EXCLUDED.status,
			auto_download = EXCLUDED.auto_download,
			preferred_quality = EXCLUDED.preferred_quality,
			library_item_id = COALESCE(EXCLUDED.library_item_id, core.watchlist_items.library_item_id),
			last_checked_at = COALESCE(EXCLUDED.last_checked_at, core.watchlist_items.last_checked_at),
			last_note = EXCLUDED.last_note,
			updated_at = now()
		RETURNING id::text, created_at, updated_at`,
		item.ID, item.UserID, item.TMDBID, item.MediaType, item.Title, item.Year, item.ReleaseDate,
		item.PosterURL, item.BackdropURL, item.Status, item.AutoDownload, item.PreferredQuality,
		nullableUUID(item.LibraryItemID), item.LastCheckedAt, item.LastNote,
	).Scan(&item.ID, &item.CreatedAt, &item.UpdatedAt)
}

func (s *PostgresStore) ListWatchlistItems(ctx context.Context, status string) ([]WatchlistItem, error) {
	var (
		rows pgx.Rows
		err  error
	)
	const cols = `
		id::text, user_id, tmdb_id, media_type, title, year, release_date,
		poster_url, backdrop_url, status, auto_download, preferred_quality,
		COALESCE(library_item_id::text, ''), last_checked_at, last_note, created_at, updated_at`
	if status != "" && status != "all" {
		rows, err = s.pool.Query(ctx, `SELECT `+cols+` FROM core.watchlist_items WHERE status = $1 ORDER BY created_at DESC`, status)
	} else {
		rows, err = s.pool.Query(ctx, `SELECT `+cols+` FROM core.watchlist_items ORDER BY created_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WatchlistItem, 0)
	for rows.Next() {
		var w WatchlistItem
		if err := rows.Scan(
			&w.ID, &w.UserID, &w.TMDBID, &w.MediaType, &w.Title, &w.Year, &w.ReleaseDate,
			&w.PosterURL, &w.BackdropURL, &w.Status, &w.AutoDownload, &w.PreferredQuality,
			&w.LibraryItemID, &w.LastCheckedAt, &w.LastNote, &w.CreatedAt, &w.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DeleteWatchlistItem(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM core.watchlist_items WHERE id = $1::uuid`, id)
	return err
}

const activityColumns = `
	id::text, user_id, tmdb_id, media_type, title, year, poster_url,
	stage, progress_pct, speed_bps, eta_seconds, nzb_id, nzb_name, indexer_name,
	blacklisted_releases, retry_count, COALESCE(library_item_id::text, ''),
	error_message, created_at, updated_at`

func scanActivity(row pgx.Row) (*DownloadActivity, error) {
	var a DownloadActivity
	var blRaw []byte
	err := row.Scan(
		&a.ID, &a.UserID, &a.TMDBID, &a.MediaType, &a.Title, &a.Year, &a.PosterURL,
		&a.Stage, &a.ProgressPct, &a.SpeedBPS, &a.ETASeconds, &a.NZBID, &a.NZBName, &a.IndexerName,
		&blRaw, &a.RetryCount, &a.LibraryItemID,
		&a.ErrorMessage, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(blRaw, &a.BlacklistedReleases)
	if a.BlacklistedReleases == nil {
		a.BlacklistedReleases = []string{}
	}
	return &a, nil
}

func (s *PostgresStore) CreateDownloadActivity(ctx context.Context, act *DownloadActivity) error {
	if act.ID == "" {
		act.ID = uuid.NewString()
	}
	blJSON, _ := json.Marshal(act.BlacklistedReleases)
	if act.BlacklistedReleases == nil {
		blJSON = []byte("[]")
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.download_activities (
			id, user_id, tmdb_id, media_type, title, year, poster_url,
			stage, progress_pct, speed_bps, eta_seconds, nzb_id, nzb_name, indexer_name,
			blacklisted_releases, retry_count, library_item_id, error_message
		) VALUES (
			$1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::jsonb,$16,$17::uuid,$18
		)
		RETURNING created_at, updated_at`,
		act.ID, act.UserID, act.TMDBID, act.MediaType, act.Title, act.Year, act.PosterURL,
		act.Stage, act.ProgressPct, act.SpeedBPS, act.ETASeconds, act.NZBID, act.NZBName, act.IndexerName,
		string(blJSON), act.RetryCount, nullableUUID(act.LibraryItemID), act.ErrorMessage,
	).Scan(&act.CreatedAt, &act.UpdatedAt)
}

func (s *PostgresStore) UpdateDownloadActivity(ctx context.Context, act *DownloadActivity) error {
	blJSON, _ := json.Marshal(act.BlacklistedReleases)
	if act.BlacklistedReleases == nil {
		blJSON = []byte("[]")
	}
	return s.pool.QueryRow(ctx, `
		UPDATE core.download_activities SET
			stage = $2,
			progress_pct = $3,
			speed_bps = $4,
			eta_seconds = $5,
			nzb_id = $6,
			nzb_name = $7,
			indexer_name = $8,
			blacklisted_releases = $9::jsonb,
			retry_count = $10,
			library_item_id = COALESCE($11::uuid, library_item_id),
			error_message = $12,
			updated_at = now()
		WHERE id = $1::uuid
		RETURNING updated_at`,
		act.ID, act.Stage, act.ProgressPct, act.SpeedBPS, act.ETASeconds, act.NZBID,
		act.NZBName, act.IndexerName, string(blJSON), act.RetryCount,
		nullableUUID(act.LibraryItemID), act.ErrorMessage,
	).Scan(&act.UpdatedAt)
}

func (s *PostgresStore) GetDownloadActivity(ctx context.Context, id string) (*DownloadActivity, error) {
	return scanActivity(s.pool.QueryRow(ctx, `SELECT `+activityColumns+` FROM core.download_activities WHERE id = $1::uuid`, id))
}

func (s *PostgresStore) ListDownloadActivities(ctx context.Context, limit int) ([]DownloadActivity, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT `+activityColumns+` FROM core.download_activities ORDER BY updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DownloadActivity, 0)
	for rows.Next() {
		a, err := scanActivity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DeleteDownloadActivity(ctx context.Context, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM core.download_activities WHERE id = $1::uuid`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
