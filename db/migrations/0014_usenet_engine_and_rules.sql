-- migrate:up

-- 1. Encrypted Usenet NNTP Servers (Primary + Backup/Fill servers; admin-only secrets)
CREATE TABLE IF NOT EXISTS core.usenet_servers (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name           TEXT NOT NULL UNIQUE,
    host           TEXT NOT NULL,
    port           INTEGER NOT NULL DEFAULT 563 CHECK (port BETWEEN 1 AND 65535),
    tls            BOOLEAN NOT NULL DEFAULT TRUE,
    starttls       BOOLEAN NOT NULL DEFAULT FALSE,
    username_enc   TEXT NOT NULL DEFAULT '',
    password_enc   TEXT NOT NULL DEFAULT '',
    connections    INTEGER NOT NULL DEFAULT 20 CHECK (connections BETWEEN 1 AND 50),
    priority       INTEGER NOT NULL DEFAULT 0,
    retention_days INTEGER NOT NULL DEFAULT 0,
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.usenet_servers OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_usenet_servers_priority ON core.usenet_servers (priority ASC, name ASC);
COMMENT ON TABLE core.usenet_servers IS 'Configured Usenet NNTP servers with AES-256-GCM encrypted credentials for the built-in Go downloader.';
COMMENT ON COLUMN core.usenet_servers.username_enc IS 'AES-256-GCM encrypted NNTP username (never readable by readonly/explorer).';
COMMENT ON COLUMN core.usenet_servers.password_enc IS 'AES-256-GCM encrypted NNTP password (never readable by readonly/explorer).';

REVOKE ALL ON core.usenet_servers FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.usenet_servers TO media_app, media_worker;

-- 2. Quality & Audio Release Scoring Profiles (*arr-grade scoring rules)
CREATE TABLE IF NOT EXISTS core.quality_profiles (
    id                       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                     TEXT NOT NULL UNIQUE,
    is_default               BOOLEAN NOT NULL DEFAULT FALSE,
    allowed_resolutions_json JSONB NOT NULL DEFAULT '["2160p","1080p","720p"]'::jsonb,
    preferred_resolutions_json JSONB NOT NULL DEFAULT '["2160p","1080p"]'::jsonb,
    prefer_hevc              BOOLEAN NOT NULL DEFAULT TRUE,
    prefer_eac3_51           BOOLEAN NOT NULL DEFAULT TRUE,
    penalize_he_aac          BOOLEAN NOT NULL DEFAULT TRUE,
    reject_cam_ts            BOOLEAN NOT NULL DEFAULT TRUE,
    min_size_mb              INTEGER NOT NULL DEFAULT 0,
    max_size_mb              INTEGER NOT NULL DEFAULT 0,
    must_contain_json        JSONB NOT NULL DEFAULT '[]'::jsonb,
    must_not_contain_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    cutoff_score             INTEGER NOT NULL DEFAULT 160,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.quality_profiles OWNER TO media_owner;
COMMENT ON TABLE core.quality_profiles IS 'User-editable release quality, resolution, HEVC, 5.1 audio, size, and term scoring rules for Newznab/Usenet grabs.';

REVOKE ALL ON core.quality_profiles FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.quality_profiles TO media_app, media_worker;
GRANT SELECT ON core.quality_profiles TO media_readonly, media_explorer;

INSERT INTO core.quality_profiles (
    name, is_default, allowed_resolutions_json, preferred_resolutions_json,
    prefer_hevc, prefer_eac3_51, penalize_he_aac, reject_cam_ts,
    min_size_mb, max_size_mb, must_contain_json, must_not_contain_json, cutoff_score
) VALUES (
    '4K/1080p HEVC + 5.1 Surround',
    TRUE,
    '["2160p","1080p","720p"]'::jsonb,
    '["2160p","1080p"]'::jsonb,
    TRUE,
    TRUE,
    TRUE,
    TRUE,
    250,
    45000,
    '[]'::jsonb,
    '["cam","hdcam","telesync","ts","hdts","korsub","sample","3d","sbs"]'::jsonb,
    175
) ON CONFLICT (name) DO NOTHING;

-- 3. Persistent Release Blocklist (Auto-populated on failed downloads & manual blocks)
CREATE TABLE IF NOT EXISTS core.release_blocklist (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    media_type    TEXT NOT NULL DEFAULT 'movie' CHECK (media_type IN ('movie', 'tv', 'other')),
    tmdb_id       INTEGER NOT NULL DEFAULT 0,
    season        INTEGER NOT NULL DEFAULT 0,
    episode       INTEGER NOT NULL DEFAULT 0,
    release_title TEXT NOT NULL,
    indexer_name  TEXT NOT NULL DEFAULT '',
    nzb_guid      TEXT NOT NULL DEFAULT '',
    reason        TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.release_blocklist OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_release_blocklist_lookup ON core.release_blocklist (media_type, tmdb_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_release_blocklist_title ON core.release_blocklist (lower(release_title));
COMMENT ON TABLE core.release_blocklist IS 'Blocklisted Usenet releases excluded from automatic retries and flagged in Interactive NZB Search.';

REVOKE ALL ON core.release_blocklist FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.release_blocklist TO media_app, media_worker;
GRANT SELECT ON core.release_blocklist TO media_readonly, media_explorer;

-- 4. Native Usenet Download Queue & History Jobs
CREATE TABLE IF NOT EXISTS core.usenet_jobs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title            TEXT NOT NULL,
    category         TEXT NOT NULL DEFAULT 'Movies' CHECK (category IN ('Movies', 'TV', 'Other')),
    media_type       TEXT NOT NULL DEFAULT 'movie' CHECK (media_type IN ('movie', 'tv', 'other')),
    tmdb_id          INTEGER NOT NULL DEFAULT 0,
    season_number    INTEGER NOT NULL DEFAULT 0,
    episode_number   INTEGER NOT NULL DEFAULT 0,
    activity_id      UUID,
    nzb_url_enc      TEXT NOT NULL DEFAULT '',
    nzb_xml_path     TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'downloading', 'paused', 'verifying', 'unpacking', 'postprocessing', 'completed', 'failed', 'cancelled')),
    priority         INTEGER NOT NULL DEFAULT 50,
    total_bytes      BIGINT NOT NULL DEFAULT 0,
    downloaded_bytes BIGINT NOT NULL DEFAULT 0,
    failed_articles  INTEGER NOT NULL DEFAULT 0,
    total_articles   INTEGER NOT NULL DEFAULT 0,
    speed_bps        BIGINT NOT NULL DEFAULT 0,
    eta_sec          INTEGER NOT NULL DEFAULT 0,
    indexer_name     TEXT NOT NULL DEFAULT '',
    release_title    TEXT NOT NULL DEFAULT '',
    output_path      TEXT NOT NULL DEFAULT '',
    error_message    TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at     TIMESTAMPTZ
);
ALTER TABLE core.usenet_jobs OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_usenet_jobs_status_prio ON core.usenet_jobs (status, priority ASC, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_usenet_jobs_created ON core.usenet_jobs (created_at DESC);
COMMENT ON TABLE core.usenet_jobs IS 'Persistent queue and history for the built-in Go Usenet NNTP downloader (nzb_url_enc encrypted at rest).';

REVOKE ALL ON core.usenet_jobs FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.usenet_jobs TO media_app, media_worker;

-- 5. Monitored TV Series & Season Episode Tracking
CREATE TABLE IF NOT EXISTS core.monitored_series (
    tmdb_id            INTEGER PRIMARY KEY,
    title              TEXT NOT NULL,
    monitor_mode       TEXT NOT NULL DEFAULT 'all' CHECK (monitor_mode IN ('all', 'future', 'missing', 'none')),
    quality_profile_id UUID REFERENCES core.quality_profiles(id) ON DELETE SET NULL,
    seasons_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.monitored_series OWNER TO media_owner;
COMMENT ON TABLE core.monitored_series IS 'TV series monitoring configuration, selected quality profile, and per-season monitor toggles.';

REVOKE ALL ON core.monitored_series FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.monitored_series TO media_app, media_worker;
GRANT SELECT ON core.monitored_series TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.monitored_series;
DROP TABLE IF EXISTS core.usenet_jobs;
DROP TABLE IF EXISTS core.release_blocklist;
DROP TABLE IF EXISTS core.quality_profiles;
DROP TABLE IF EXISTS core.usenet_servers;
