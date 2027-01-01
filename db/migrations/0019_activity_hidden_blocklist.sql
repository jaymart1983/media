-- migrate:up

-- 1. NZB Release Blocklist (Re-download & failed-release exclusion with release signature support)
CREATE TABLE IF NOT EXISTS core.nzb_blocklist (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    media_type        TEXT NOT NULL DEFAULT 'movie' CHECK (media_type IN ('movie', 'tv', 'other')),
    tmdb_id           INTEGER NOT NULL DEFAULT 0,
    season            INTEGER NOT NULL DEFAULT 0,
    episode           INTEGER NOT NULL DEFAULT 0,
    nzb_guid          TEXT NOT NULL DEFAULT '',
    nzb_title         TEXT NOT NULL DEFAULT '',
    indexer           TEXT NOT NULL DEFAULT '',
    release_signature TEXT NOT NULL DEFAULT '',
    reason            TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.nzb_blocklist OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_nzb_blocklist_lookup
    ON core.nzb_blocklist (media_type, tmdb_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_nzb_blocklist_title
    ON core.nzb_blocklist (lower(nzb_title))
    WHERE nzb_title <> '';
CREATE INDEX IF NOT EXISTS idx_nzb_blocklist_guid
    ON core.nzb_blocklist (lower(nzb_guid))
    WHERE nzb_guid <> '';
CREATE INDEX IF NOT EXISTS idx_nzb_blocklist_sig
    ON core.nzb_blocklist (lower(release_signature))
    WHERE release_signature <> '';

COMMENT ON TABLE core.nzb_blocklist IS 'Blocklisted NZB releases (by GUID, title, indexer, and filename release signature) skipped automatically by Newznab search and Re-download.';

REVOKE ALL ON core.nzb_blocklist FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.nzb_blocklist TO media_app, media_worker;
GRANT SELECT ON core.nzb_blocklist TO media_readonly, media_explorer;

-- 2. Hidden Non-Library Media (Filtered out of Discover, Home, For You, Watchlist, and Search)
CREATE TABLE IF NOT EXISTS core.hidden_media (
    media_type  TEXT NOT NULL CHECK (media_type IN ('movie', 'tv')),
    tmdb_id     INTEGER NOT NULL CHECK (tmdb_id > 0),
    title       TEXT NOT NULL DEFAULT '',
    year        INTEGER NOT NULL DEFAULT 0,
    poster_path TEXT NOT NULL DEFAULT '',
    hidden_by   TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (media_type, tmdb_id)
);
ALTER TABLE core.hidden_media OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_hidden_media_created
    ON core.hidden_media (created_at DESC);

COMMENT ON TABLE core.hidden_media IS 'User-hidden non-library movies and TV shows excluded from Discover, Home, For You, Watchlist, and Search until unhidden.';

REVOKE ALL ON core.hidden_media FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.hidden_media TO media_app, media_worker;
GRANT SELECT ON core.hidden_media TO media_readonly, media_explorer;

-- 3. Human-Readable Activity Log (Transparency timeline across downloads, deletes, hides, watchlist, watched, transcodes)
CREATE TABLE IF NOT EXISTS core.activity_log (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     TEXT NOT NULL DEFAULT '',
    user_email  TEXT NOT NULL DEFAULT '',
    action_type TEXT NOT NULL,
    media_type  TEXT NOT NULL DEFAULT '',
    title       TEXT NOT NULL DEFAULT '',
    tmdb_id     INTEGER NOT NULL DEFAULT 0,
    summary     TEXT NOT NULL,
    details     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.activity_log OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_activity_log_created
    ON core.activity_log (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_activity_log_action_created
    ON core.activity_log (action_type, created_at DESC);

COMMENT ON TABLE core.activity_log IS 'Human-readable audit/activity timeline for Media actions (re-downloads, un-monitors, hides, watchlist, watched decisions, downloads, transcodes).';

REVOKE ALL ON core.activity_log FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.activity_log TO media_app, media_worker;
GRANT SELECT ON core.activity_log TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.activity_log;
DROP TABLE IF EXISTS core.hidden_media;
DROP TABLE IF EXISTS core.nzb_blocklist;
