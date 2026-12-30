-- migrate:up

-- 1. Per-user Watch Progress (Continue Watching + Resume + Next Episode)
CREATE TABLE IF NOT EXISTS core.watch_progress (
    user_id         TEXT NOT NULL,
    library_item_id UUID NOT NULL REFERENCES core.library_items(id) ON DELETE CASCADE,
    position_sec    DOUBLE PRECISION NOT NULL DEFAULT 0,
    duration_sec    DOUBLE PRECISION NOT NULL DEFAULT 0,
    completed       BOOLEAN NOT NULL DEFAULT FALSE,
    audio_track     INTEGER NOT NULL DEFAULT 0,
    subtitle_track  INTEGER NOT NULL DEFAULT -1,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, library_item_id)
);
ALTER TABLE core.watch_progress OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_watch_progress_user_updated ON core.watch_progress (user_id, updated_at DESC);

COMMENT ON TABLE core.watch_progress IS 'Per-user playback resume positions and track preferences for Movies and TV episodes.';
COMMENT ON COLUMN core.watch_progress.position_sec IS 'Last saved playback position in seconds.';
COMMENT ON COLUMN core.watch_progress.completed IS 'True when watched past 90 percent completion threshold.';

REVOKE ALL ON core.watch_progress FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.watch_progress TO media_app, media_worker;
GRANT SELECT ON core.watch_progress TO media_readonly, media_explorer;

-- 2. Short-Lived 6-Character TV Pairing Codes (strict app-only access)
CREATE TABLE IF NOT EXISTS core.tv_pairing_codes (
    code               TEXT PRIMARY KEY,
    poll_secret_hash   TEXT NOT NULL,
    device_name        TEXT NOT NULL DEFAULT 'Living Room TV',
    status             TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'redeemed', 'expired')),
    approved_user_id   TEXT NOT NULL DEFAULT '',
    approved_token_enc TEXT NOT NULL DEFAULT '',
    expires_at         TIMESTAMPTZ NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.tv_pairing_codes OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_tv_pairing_expires ON core.tv_pairing_codes (expires_at);

COMMENT ON TABLE core.tv_pairing_codes IS 'Short-lived 6-character pairing codes linking 10-foot TV sessions to authenticated household users.';

REVOKE ALL ON core.tv_pairing_codes FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.tv_pairing_codes TO media_app, media_worker;

-- 3. Long-Lived Revocable TV Device Sessions (strict app-only access)
CREATE TABLE IF NOT EXISTS core.tv_devices (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      TEXT NOT NULL,
    device_name  TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    last_seen_at TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.tv_devices OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_tv_devices_user ON core.tv_devices (user_id, created_at DESC);

COMMENT ON TABLE core.tv_devices IS 'Paired 10-foot TV devices authenticated via hashed Bearer tokens (media_tv_*).';

REVOKE ALL ON core.tv_devices FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.tv_devices TO media_app, media_worker;

-- migrate:down
DROP TABLE IF EXISTS core.tv_devices;
DROP TABLE IF EXISTS core.tv_pairing_codes;
DROP TABLE IF EXISTS core.watch_progress;
