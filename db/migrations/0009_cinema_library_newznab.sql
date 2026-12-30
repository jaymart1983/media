-- migrate:up

-- 1. Encrypted Newznab Usenet Indexers (ZERO torrents — admin-only secrets)
CREATE TABLE IF NOT EXISTS core.newznab_indexers (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        TEXT NOT NULL UNIQUE,
    base_url    TEXT NOT NULL,
    api_key_enc TEXT NOT NULL,
    categories  TEXT NOT NULL DEFAULT '2000,5000',
    priority    INTEGER NOT NULL DEFAULT 50,
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.newznab_indexers OWNER TO media_owner;
COMMENT ON TABLE core.newznab_indexers IS 'Configured Newznab Usenet indexers with AES-256-GCM encrypted API keys.';
COMMENT ON COLUMN core.newznab_indexers.api_key_enc IS 'AES-256-GCM encrypted Newznab API key (never readable by readonly/explorer).';
COMMENT ON COLUMN core.newznab_indexers.categories IS 'Comma-separated Newznab category IDs (default 2000=Movies, 5000=TV).';

REVOKE ALL ON core.newznab_indexers FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.newznab_indexers TO media_app, media_worker;

-- 2. Unified Local Cinema Library (Movies + TV Shows & Episodes)
CREATE TABLE IF NOT EXISTS core.library_items (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    media_type      TEXT NOT NULL CHECK (media_type IN ('movie', 'tv')),
    tmdb_id         INTEGER NOT NULL DEFAULT 0,
    title           TEXT NOT NULL,
    sort_title      TEXT NOT NULL DEFAULT '',
    year            INTEGER NOT NULL DEFAULT 0,
    overview        TEXT NOT NULL DEFAULT '',
    poster_url      TEXT NOT NULL DEFAULT '',
    backdrop_url    TEXT NOT NULL DEFAULT '',
    vote_average    DOUBLE PRECISION NOT NULL DEFAULT 0,
    genres_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    season_number   INTEGER NOT NULL DEFAULT 0,
    episode_number  INTEGER NOT NULL DEFAULT 0,
    episode_title   TEXT NOT NULL DEFAULT '',
    file_id         UUID REFERENCES core.media_files(id) ON DELETE SET NULL,
    file_path       TEXT NOT NULL DEFAULT '',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    duration_sec    DOUBLE PRECISION NOT NULL DEFAULT 0,
    video_codec     TEXT NOT NULL DEFAULT '',
    width           INTEGER NOT NULL DEFAULT 0,
    height          INTEGER NOT NULL DEFAULT 0,
    hdr             BOOLEAN NOT NULL DEFAULT FALSE,
    audio_codec     TEXT NOT NULL DEFAULT '',
    audio_channels  INTEGER NOT NULL DEFAULT 0,
    added_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.library_items OWNER TO media_owner;
CREATE UNIQUE INDEX IF NOT EXISTS idx_library_items_file_path ON core.library_items (file_path) WHERE file_path <> '';
CREATE INDEX IF NOT EXISTS idx_library_items_type_added ON core.library_items (media_type, added_at DESC);
CREATE INDEX IF NOT EXISTS idx_library_items_tmdb ON core.library_items (media_type, tmdb_id);

COMMENT ON TABLE core.library_items IS 'Local movie and TV episode library indexed from MEDIA_ROOT with TMDB artwork and codec/5.1 metadata.';
COMMENT ON COLUMN core.library_items.season_number IS 'TV season number (0 for movies).';
COMMENT ON COLUMN core.library_items.episode_number IS 'TV episode number (0 for movies).';
COMMENT ON COLUMN core.library_items.file_path IS 'Absolute container path inside MEDIA_ROOT.';

REVOKE ALL ON core.library_items FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.library_items TO media_app, media_worker;
GRANT SELECT ON core.library_items TO media_readonly, media_explorer;

-- 3. Future & Ongoing Watchlist (Auto-Download when released)
CREATE TABLE IF NOT EXISTS core.watchlist_items (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           TEXT NOT NULL DEFAULT '',
    tmdb_id           INTEGER NOT NULL,
    media_type        TEXT NOT NULL CHECK (media_type IN ('movie', 'tv')),
    title             TEXT NOT NULL,
    year              INTEGER NOT NULL DEFAULT 0,
    release_date      TEXT NOT NULL DEFAULT '',
    poster_url        TEXT NOT NULL DEFAULT '',
    backdrop_url      TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'watching' CHECK (status IN ('watching', 'searching', 'downloading', 'post_processing', 'ready', 'failed')),
    auto_download     BOOLEAN NOT NULL DEFAULT TRUE,
    preferred_quality TEXT NOT NULL DEFAULT '2160p_1080p_hevc',
    library_item_id   UUID REFERENCES core.library_items(id) ON DELETE SET NULL,
    last_checked_at   TIMESTAMPTZ,
    last_note         TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (media_type, tmdb_id)
);
ALTER TABLE core.watchlist_items OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_watchlist_status ON core.watchlist_items (status, release_date);

COMMENT ON TABLE core.watchlist_items IS 'Upcoming and ongoing watchlisted movies/TV shows polled by the automatic Newznab/NZBGet grabber.';

REVOKE ALL ON core.watchlist_items FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.watchlist_items TO media_app, media_worker;
GRANT SELECT ON core.watchlist_items TO media_readonly, media_explorer;

-- 4. Live Download & Post-Processing Pipeline Activities
CREATE TABLE IF NOT EXISTS core.download_activities (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id              TEXT NOT NULL DEFAULT '',
    tmdb_id              INTEGER NOT NULL DEFAULT 0,
    media_type           TEXT NOT NULL CHECK (media_type IN ('movie', 'tv')),
    title                TEXT NOT NULL,
    year                 INTEGER NOT NULL DEFAULT 0,
    poster_url           TEXT NOT NULL DEFAULT '',
    stage                TEXT NOT NULL DEFAULT 'searching' CHECK (stage IN ('searching', 'downloading', 'unpacking', 'transcoding', 'moving', 'ready', 'failed')),
    progress_pct         DOUBLE PRECISION NOT NULL DEFAULT 0,
    speed_bps            BIGINT NOT NULL DEFAULT 0,
    eta_seconds          INTEGER NOT NULL DEFAULT 0,
    nzb_id               INTEGER NOT NULL DEFAULT 0,
    nzb_name             TEXT NOT NULL DEFAULT '',
    indexer_name         TEXT NOT NULL DEFAULT '',
    blacklisted_releases JSONB NOT NULL DEFAULT '[]'::jsonb,
    retry_count          INTEGER NOT NULL DEFAULT 0,
    library_item_id      UUID REFERENCES core.library_items(id) ON DELETE SET NULL,
    error_message        TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.download_activities OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_download_activities_stage ON core.download_activities (stage, updated_at DESC);

COMMENT ON TABLE core.download_activities IS 'Real-time acquisition pipeline tracking Newznab search, NZBGet download, unpack, QSV transcode/5.1 audio fix, atomic move, and Ready-to-Watch notifications.';

REVOKE ALL ON core.download_activities FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.download_activities TO media_app, media_worker;
GRANT SELECT ON core.download_activities TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.download_activities;
DROP TABLE IF EXISTS core.watchlist_items;
DROP TABLE IF EXISTS core.library_items;
DROP TABLE IF EXISTS core.newznab_indexers;
