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
		SELECT v.id::text, v.name, v.avatar_color, v.max_rating,
		       COALESCE(v.max_movie_rating, ''), COALESCE(v.max_tv_rating, ''),
		       COALESCE(v.allowed_genres_json, '[]'::jsonb), COALESCE(v.blocked_genres_json, '[]'::jsonb),
		       v.sort_order,
		       COALESCE(v.member_viewer_ids, '{}')::text[],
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
		var allowedRaw, blockedRaw []byte
		if err := rows.Scan(
			&v.ID, &v.Name, &v.AvatarColor, &v.MaxRating,
			&v.MaxMovieRating, &v.MaxTVRating,
			&allowedRaw, &blockedRaw,
			&v.SortOrder, &v.MemberViewerIDs, &v.WatchCount, &v.CreatedAt, &v.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(allowedRaw, &v.AllowedGenres)
		_ = json.Unmarshal(blockedRaw, &v.BlockedGenres)
		if v.AllowedGenres == nil {
			v.AllowedGenres = []string{}
		}
		if v.BlockedGenres == nil {
			v.BlockedGenres = []string{}
		}
		if v.MemberViewerIDs == nil {
			v.MemberViewerIDs = []string{}
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetHouseholdViewer(ctx context.Context, id string) (*HouseholdViewer, error) {
	var v HouseholdViewer
	var allowedRaw, blockedRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, avatar_color, max_rating,
		       COALESCE(max_movie_rating, ''), COALESCE(max_tv_rating, ''),
		       COALESCE(allowed_genres_json, '[]'::jsonb), COALESCE(blocked_genres_json, '[]'::jsonb),
		       sort_order,
		       COALESCE(member_viewer_ids, '{}')::text[], created_at, updated_at
		FROM core.household_viewers
		WHERE id = $1::uuid`, id).Scan(
		&v.ID, &v.Name, &v.AvatarColor, &v.MaxRating,
		&v.MaxMovieRating, &v.MaxTVRating,
		&allowedRaw, &blockedRaw,
		&v.SortOrder, &v.MemberViewerIDs, &v.CreatedAt, &v.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(allowedRaw, &v.AllowedGenres)
	_ = json.Unmarshal(blockedRaw, &v.BlockedGenres)
	if v.AllowedGenres == nil {
		v.AllowedGenres = []string{}
	}
	if v.BlockedGenres == nil {
		v.BlockedGenres = []string{}
	}
	if v.MemberViewerIDs == nil {
		v.MemberViewerIDs = []string{}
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
	v.MaxMovieRating = strings.ToUpper(strings.TrimSpace(v.MaxMovieRating))
	v.MaxTVRating = strings.ToUpper(strings.TrimSpace(v.MaxTVRating))
	if v.MaxMovieRating == "" && v.MaxRating != "" {
		v.MaxMovieRating = strings.ToUpper(strings.TrimSpace(v.MaxRating))
	}
	members := sanitizeUUIDSlice(v.MemberViewerIDs, v.ID)
	v.MemberViewerIDs = members
	if v.AllowedGenres == nil {
		v.AllowedGenres = []string{}
	}
	if v.BlockedGenres == nil {
		v.BlockedGenres = []string{}
	}
	allowedJSON, _ := json.Marshal(v.AllowedGenres)
	blockedJSON, _ := json.Marshal(v.BlockedGenres)
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.household_viewers (
			id, name, avatar_color, max_rating, max_movie_rating, max_tv_rating,
			allowed_genres_json, blocked_genres_json, sort_order, member_viewer_ids
		) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9, $10::uuid[])
		RETURNING created_at, updated_at`,
		v.ID, strings.TrimSpace(v.Name), strings.TrimSpace(v.AvatarColor), strings.TrimSpace(v.MaxRating),
		v.MaxMovieRating, v.MaxTVRating, string(allowedJSON), string(blockedJSON), v.SortOrder, members,
	).Scan(&v.CreatedAt, &v.UpdatedAt)
}

func (s *PostgresStore) UpdateHouseholdViewer(ctx context.Context, v *HouseholdViewer) error {
	if strings.TrimSpace(v.AvatarColor) == "" {
		v.AvatarColor = "#7c3aed"
	}
	v.MaxMovieRating = strings.ToUpper(strings.TrimSpace(v.MaxMovieRating))
	v.MaxTVRating = strings.ToUpper(strings.TrimSpace(v.MaxTVRating))
	members := sanitizeUUIDSlice(v.MemberViewerIDs, v.ID)
	v.MemberViewerIDs = members
	if v.AllowedGenres == nil {
		v.AllowedGenres = []string{}
	}
	if v.BlockedGenres == nil {
		v.BlockedGenres = []string{}
	}
	allowedJSON, _ := json.Marshal(v.AllowedGenres)
	blockedJSON, _ := json.Marshal(v.BlockedGenres)
	err := s.pool.QueryRow(ctx, `
		UPDATE core.household_viewers
		SET name = $2, avatar_color = $3, max_rating = $4,
		    max_movie_rating = $5, max_tv_rating = $6,
		    allowed_genres_json = $7::jsonb, blocked_genres_json = $8::jsonb,
		    sort_order = $9, member_viewer_ids = $10::uuid[], updated_at = now()
		WHERE id = $1::uuid
		RETURNING created_at, updated_at`,
		v.ID, strings.TrimSpace(v.Name), strings.TrimSpace(v.AvatarColor), strings.TrimSpace(v.MaxRating),
		v.MaxMovieRating, v.MaxTVRating, string(allowedJSON), string(blockedJSON), v.SortOrder, members,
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

func sanitizeUUIDSlice(ids []string, excludeID string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		clean := strings.TrimSpace(raw)
		if clean == "" || clean == excludeID || seen[clean] {
			continue
		}
		if _, err := uuid.Parse(clean); err != nil {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func (s *PostgresStore) UpsertViewerWatchProgress(ctx context.Context, p *ViewerWatchProgress) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.viewer_watch_progress (
			viewer_id, library_item_id, position_sec, duration_sec, watched, watched_at, updated_at
		) VALUES ($1::uuid, $2, $3, $4, $5, $6, now())
		ON CONFLICT (viewer_id, library_item_id) DO UPDATE SET
			position_sec = EXCLUDED.position_sec,
			duration_sec = CASE WHEN EXCLUDED.duration_sec > 0 THEN EXCLUDED.duration_sec ELSE core.viewer_watch_progress.duration_sec END,
			watched      = EXCLUDED.watched,
			watched_at   = CASE WHEN EXCLUDED.watched THEN COALESCE(EXCLUDED.watched_at, core.viewer_watch_progress.watched_at, now()) ELSE NULL END,
			updated_at   = now()
		RETURNING watched_at, updated_at`,
		p.ViewerID, p.LibraryItemID, p.PositionSec, p.DurationSec, p.Watched, p.WatchedAt,
	).Scan(&p.WatchedAt, &p.UpdatedAt)
}

func (s *PostgresStore) GetViewerWatchProgress(ctx context.Context, viewerID, libraryItemID string) (*ViewerWatchProgress, error) {
	var p ViewerWatchProgress
	err := s.pool.QueryRow(ctx, `
		SELECT viewer_id::text, library_item_id, position_sec, duration_sec, watched, watched_at, updated_at
		FROM core.viewer_watch_progress
		WHERE viewer_id = $1::uuid AND library_item_id = $2`,
		viewerID, libraryItemID,
	).Scan(&p.ViewerID, &p.LibraryItemID, &p.PositionSec, &p.DurationSec, &p.Watched, &p.WatchedAt, &p.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (s *PostgresStore) ListViewerWatchProgressByItem(ctx context.Context, libraryItemID string) ([]ViewerWatchProgress, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT viewer_id::text, library_item_id, position_sec, duration_sec, watched, watched_at, updated_at
		FROM core.viewer_watch_progress
		WHERE library_item_id = $1
		ORDER BY updated_at DESC`, libraryItemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ViewerWatchProgress, 0)
	for rows.Next() {
		var p ViewerWatchProgress
		if err := rows.Scan(&p.ViewerID, &p.LibraryItemID, &p.PositionSec, &p.DurationSec, &p.Watched, &p.WatchedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListAllViewerWatchProgress(ctx context.Context) ([]ViewerWatchProgress, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT viewer_id::text, library_item_id, position_sec, duration_sec, watched, watched_at, updated_at
		FROM core.viewer_watch_progress
		ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ViewerWatchProgress, 0)
	for rows.Next() {
		var p ViewerWatchProgress
		if err := rows.Scan(&p.ViewerID, &p.LibraryItemID, &p.PositionSec, &p.DurationSec, &p.Watched, &p.WatchedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PostgresStore) CreateParentalAlert(ctx context.Context, a *ParentalAlert) error {
	if strings.TrimSpace(a.ID) == "" {
		a.ID = uuid.NewString()
	}
	if a.Genres == nil {
		a.Genres = []string{}
	}
	genresJSON, _ := json.Marshal(a.Genres)
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.parental_alerts (
			id, viewer_id, viewer_name, library_item_id, title, media_type,
			certification, genres_json, reason, dismissed
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8::jsonb, $9, $10)
		RETURNING created_at`,
		a.ID, a.ViewerID, strings.TrimSpace(a.ViewerName), strings.TrimSpace(a.LibraryItemID),
		strings.TrimSpace(a.Title), strings.TrimSpace(a.MediaType), strings.TrimSpace(a.Certification),
		string(genresJSON), strings.TrimSpace(a.Reason), a.Dismissed,
	).Scan(&a.CreatedAt)
}

func (s *PostgresStore) ListParentalAlerts(ctx context.Context, includeDismissed bool, limit int) ([]ParentalAlert, error) {
	if limit <= 0 || limit > 250 {
		limit = 100
	}
	query := `
		SELECT id::text, viewer_id::text, viewer_name, library_item_id, title, media_type,
		       certification, COALESCE(genres_json, '[]'::jsonb), reason, dismissed, created_at
		FROM core.parental_alerts`
	if !includeDismissed {
		query += ` WHERE dismissed = FALSE`
	}
	query += ` ORDER BY created_at DESC LIMIT $1`

	rows, err := s.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ParentalAlert, 0)
	for rows.Next() {
		var a ParentalAlert
		var genresRaw []byte
		if err := rows.Scan(
			&a.ID, &a.ViewerID, &a.ViewerName, &a.LibraryItemID, &a.Title, &a.MediaType,
			&a.Certification, &genresRaw, &a.Reason, &a.Dismissed, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(genresRaw, &a.Genres)
		if a.Genres == nil {
			a.Genres = []string{}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DismissParentalAlert(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE core.parental_alerts SET dismissed = TRUE WHERE id = $1::uuid`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) DismissAllParentalAlerts(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE core.parental_alerts SET dismissed = TRUE WHERE dismissed = FALSE`)
	return err
}

func (s *PostgresStore) UpsertMediaMarkers(ctx context.Context, mk *MediaMarkers) error {
	if mk.PostCreditScenes == nil {
		mk.PostCreditScenes = []PostCreditScene{}
	}
	scenesJSON, _ := json.Marshal(mk.PostCreditScenes)
	return s.pool.QueryRow(ctx, `
		INSERT INTO core.media_markers (
			library_item_id, intro_start_sec, intro_end_sec, credits_start_sec,
			has_post_credits, post_credit_scenes_json, detection_source, analyzed_at
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, now())
		ON CONFLICT (library_item_id) DO UPDATE SET
			intro_start_sec         = EXCLUDED.intro_start_sec,
			intro_end_sec           = EXCLUDED.intro_end_sec,
			credits_start_sec       = EXCLUDED.credits_start_sec,
			has_post_credits        = EXCLUDED.has_post_credits,
			post_credit_scenes_json = EXCLUDED.post_credit_scenes_json,
			detection_source        = EXCLUDED.detection_source,
			analyzed_at             = now()
		RETURNING analyzed_at`,
		mk.LibraryItemID, mk.IntroStartSec, mk.IntroEndSec, mk.CreditsStartSec,
		mk.HasPostCredits, string(scenesJSON), mk.DetectionSource,
	).Scan(&mk.AnalyzedAt)
}

func (s *PostgresStore) GetMediaMarkers(ctx context.Context, libraryItemID string) (*MediaMarkers, error) {
	var mk MediaMarkers
	var scenesRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT library_item_id, intro_start_sec, intro_end_sec, credits_start_sec,
		       has_post_credits, COALESCE(post_credit_scenes_json, '[]'::jsonb), detection_source, analyzed_at
		FROM core.media_markers
		WHERE library_item_id = $1`, libraryItemID).Scan(
		&mk.LibraryItemID, &mk.IntroStartSec, &mk.IntroEndSec, &mk.CreditsStartSec,
		&mk.HasPostCredits, &scenesRaw, &mk.DetectionSource, &mk.AnalyzedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal(scenesRaw, &mk.PostCreditScenes)
	if mk.PostCreditScenes == nil {
		mk.PostCreditScenes = []PostCreditScene{}
	}
	return &mk, nil
}

func (s *PostgresStore) ListMediaMarkers(ctx context.Context) ([]MediaMarkers, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT library_item_id, intro_start_sec, intro_end_sec, credits_start_sec,
		       has_post_credits, COALESCE(post_credit_scenes_json, '[]'::jsonb), detection_source, analyzed_at
		FROM core.media_markers
		ORDER BY analyzed_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MediaMarkers, 0)
	for rows.Next() {
		var mk MediaMarkers
		var scenesRaw []byte
		if err := rows.Scan(
			&mk.LibraryItemID, &mk.IntroStartSec, &mk.IntroEndSec, &mk.CreditsStartSec,
			&mk.HasPostCredits, &scenesRaw, &mk.DetectionSource, &mk.AnalyzedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(scenesRaw, &mk.PostCreditScenes)
		if mk.PostCreditScenes == nil {
			mk.PostCreditScenes = []PostCreditScene{}
		}
		out = append(out, mk)
	}
	return out, rows.Err()
}
