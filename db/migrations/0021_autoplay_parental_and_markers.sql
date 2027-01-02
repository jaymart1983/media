-- migrate:up
-- Migration 0021: Auto-Play Next, Parental Controls & Alerts, and Media Markers (Intro/Credits/Post-Credits).
-- Zero hardcoded personal names; strict 5-role grants on core; zero auth grants.

-- 1. Expand core.household_viewers with granular movie/TV rating limits and genre policies
ALTER TABLE core.household_viewers
    ADD COLUMN IF NOT EXISTS max_movie_rating TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS max_tv_rating TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS allowed_genres_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS blocked_genres_json JSONB NOT NULL DEFAULT '[]'::jsonb;

-- Backfill max_movie_rating and max_tv_rating from legacy max_rating where unset
UPDATE core.household_viewers
SET max_movie_rating = UPPER(BTRIM(max_rating))
WHERE BTRIM(max_movie_rating) = ''
  AND UPPER(BTRIM(max_rating)) IN ('G', 'PG', 'PG-13', 'R', 'NC-17');

UPDATE core.household_viewers
SET max_tv_rating = CASE UPPER(BTRIM(max_rating))
    WHEN 'G' THEN 'TV-G'
    WHEN 'PG' THEN 'TV-PG'
    WHEN 'PG-13' THEN 'TV-14'
    WHEN 'R' THEN 'TV-MA'
    WHEN 'NC-17' THEN 'TV-MA'
    WHEN 'TV-Y' THEN 'TV-Y'
    WHEN 'TV-Y7' THEN 'TV-Y7'
    WHEN 'TV-G' THEN 'TV-G'
    WHEN 'TV-PG' THEN 'TV-PG'
    WHEN 'TV-14' THEN 'TV-14'
    WHEN 'TV-MA' THEN 'TV-MA'
    ELSE ''
END
WHERE BTRIM(max_tv_rating) = ''
  AND BTRIM(max_rating) <> '';

-- 2. Additive metadata columns on core.library_items for instant sequel & parental checks
ALTER TABLE core.library_items
    ADD COLUMN IF NOT EXISTS certification TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS collection_id INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS collection_name TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_library_items_collection_id
    ON core.library_items (collection_id)
    WHERE collection_id > 0;

-- 3. Out-of-policy parental watch alerts
CREATE TABLE IF NOT EXISTS core.parental_alerts (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    viewer_id       UUID NOT NULL REFERENCES core.household_viewers(id) ON DELETE CASCADE,
    viewer_name     TEXT NOT NULL DEFAULT '',
    library_item_id TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL DEFAULT '',
    media_type      TEXT NOT NULL DEFAULT 'movie',
    certification   TEXT NOT NULL DEFAULT '',
    genres_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    reason          TEXT NOT NULL DEFAULT '',
    dismissed       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE core.parental_alerts OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_parental_alerts_dismissed_created
    ON core.parental_alerts (dismissed, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_parental_alerts_viewer_created
    ON core.parental_alerts (viewer_id, created_at DESC);

REVOKE ALL ON TABLE core.parental_alerts FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE core.parental_alerts TO media_app, media_worker;
GRANT SELECT ON TABLE core.parental_alerts TO media_readonly, media_explorer;

-- 4. Native media markers (Intro, Credits, Post-Credit Scenes)
CREATE TABLE IF NOT EXISTS core.media_markers (
    library_item_id         TEXT PRIMARY KEY,
    intro_start_sec         DOUBLE PRECISION NOT NULL DEFAULT 0,
    intro_end_sec           DOUBLE PRECISION NOT NULL DEFAULT 0,
    credits_start_sec       DOUBLE PRECISION NOT NULL DEFAULT 0,
    has_post_credits        BOOLEAN NOT NULL DEFAULT FALSE,
    post_credit_scenes_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    detection_source        TEXT NOT NULL DEFAULT '',
    analyzed_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE core.media_markers OWNER TO media_owner;

REVOKE ALL ON TABLE core.media_markers FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE core.media_markers TO media_app, media_worker;
GRANT SELECT ON TABLE core.media_markers TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.media_markers;
DROP TABLE IF EXISTS core.parental_alerts;
DROP INDEX IF EXISTS core.idx_library_items_collection_id;
ALTER TABLE core.library_items
    DROP COLUMN IF EXISTS collection_name,
    DROP COLUMN IF EXISTS collection_id,
    DROP COLUMN IF EXISTS certification;
ALTER TABLE core.household_viewers
    DROP COLUMN IF EXISTS blocked_genres_json,
    DROP COLUMN IF EXISTS allowed_genres_json,
    DROP COLUMN IF EXISTS max_tv_rating,
    DROP COLUMN IF EXISTS max_movie_rating;
