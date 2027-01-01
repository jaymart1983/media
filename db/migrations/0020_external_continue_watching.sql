-- migrate:up

-- Cross-App Continue Watching progress captured from Android TV MediaSession & WatchNext
-- (YouTube, Netflix, Prime Video, Disney+, Hulu, Max, Peacock, Paramount+, etc.)
CREATE TABLE IF NOT EXISTS core.external_watch_progress (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       TEXT NOT NULL,
    package_name  TEXT NOT NULL,
    app_name      TEXT NOT NULL DEFAULT '',
    content_key   TEXT NOT NULL,
    title         TEXT NOT NULL,
    subtitle      TEXT NOT NULL DEFAULT '',
    media_type    TEXT NOT NULL DEFAULT 'video',
    tmdb_id       INTEGER NOT NULL DEFAULT 0,
    artwork_url   TEXT NOT NULL DEFAULT '',
    deep_link_url TEXT NOT NULL DEFAULT '',
    web_url       TEXT NOT NULL DEFAULT '',
    position_sec  DOUBLE PRECISION NOT NULL DEFAULT 0,
    duration_sec  DOUBLE PRECISION NOT NULL DEFAULT 0,
    progress_pct  DOUBLE PRECISION NOT NULL DEFAULT 0,
    completed     BOOLEAN NOT NULL DEFAULT FALSE,
    source        TEXT NOT NULL DEFAULT 'media_session',
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, package_name, content_key)
);
ALTER TABLE core.external_watch_progress OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_external_watch_progress_user_updated
    ON core.external_watch_progress (user_id, updated_at DESC)
    WHERE completed = FALSE;

REVOKE ALL ON core.external_watch_progress FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.external_watch_progress TO media_app, media_worker;
GRANT SELECT ON core.external_watch_progress TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.external_watch_progress;
