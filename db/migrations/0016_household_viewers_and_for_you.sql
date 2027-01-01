-- migrate:up

-- 1. Household viewer profiles (Admin-managed, pre-seeded with household members)
CREATE TABLE IF NOT EXISTS core.household_viewers (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name         TEXT NOT NULL,
    avatar_color TEXT NOT NULL DEFAULT '#7c3aed',
    max_rating   TEXT NOT NULL DEFAULT '',
    sort_order   INTEGER NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.household_viewers OWNER TO media_owner;

REVOKE ALL ON core.household_viewers FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.household_viewers TO media_app, media_worker;
GRANT SELECT ON core.household_viewers TO media_readonly, media_explorer;

-- Seed default household profiles only if table is currently empty
INSERT INTO core.household_viewers (name, avatar_color, max_rating, sort_order)
SELECT v.name, v.avatar_color, v.max_rating, v.sort_order
FROM (VALUES
    ('Family', '#10b981', 'PG', 1),
    ('Adults', '#7c3aed', '',   2),
    ('Emily',  '#ec4899', '',   3),
    ('Jason',  '#3b82f6', '',   4),
    ('Hayden', '#f59e0b', 'PG', 5)
) AS v(name, avatar_color, max_rating, sort_order)
WHERE NOT EXISTS (SELECT 1 FROM core.household_viewers LIMIT 1);

-- 2. Contextual watch events per household viewer (drives "For You" recommendations)
CREATE TABLE IF NOT EXISTS core.viewer_watch_events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    viewer_id       UUID NOT NULL REFERENCES core.household_viewers(id) ON DELETE CASCADE,
    tmdb_id         INTEGER NOT NULL DEFAULT 0,
    media_type      TEXT NOT NULL DEFAULT 'movie',
    library_item_id TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL,
    genres_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    season_number   INTEGER NOT NULL DEFAULT 0,
    episode_number  INTEGER NOT NULL DEFAULT 0,
    source          TEXT NOT NULL DEFAULT 'local',
    day_of_week     INTEGER NOT NULL DEFAULT 0,
    hour_of_day     INTEGER NOT NULL DEFAULT 19,
    completed       BOOLEAN NOT NULL DEFAULT FALSE,
    watched_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.viewer_watch_events OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_viewer_watch_events_viewer_time
    ON core.viewer_watch_events (viewer_id, watched_at DESC);

REVOKE ALL ON core.viewer_watch_events FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.viewer_watch_events TO media_app, media_worker;
GRANT SELECT ON core.viewer_watch_events TO media_readonly, media_explorer;

-- 3. Per-surface toggle for optional "Who's Watching?" prompt on Web/Mobile vs always-on TV
ALTER TABLE core.user_ui_prefs
    ADD COLUMN IF NOT EXISTS prompt_viewer_on_play BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE core.user_ui_prefs SET prompt_viewer_on_play = TRUE WHERE surface = 'tv';

-- migrate:down
ALTER TABLE core.user_ui_prefs DROP COLUMN IF EXISTS prompt_viewer_on_play;
DROP TABLE IF EXISTS core.viewer_watch_events;
DROP TABLE IF EXISTS core.household_viewers;
