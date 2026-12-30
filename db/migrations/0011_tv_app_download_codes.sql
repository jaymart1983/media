-- migrate:up

-- Short-lived single-use 4-digit TV APK download codes (10-min TTL, brute-force protected, strict app-only access)
CREATE TABLE IF NOT EXISTS core.tv_app_download_codes (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         TEXT NOT NULL,
    code_hash       TEXT NOT NULL UNIQUE,
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    status          TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'used', 'revoked', 'invalidated', 'expired')),
    expires_at      TIMESTAMPTZ NOT NULL,
    used_at         TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.tv_app_download_codes OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_tv_app_download_codes_user ON core.tv_app_download_codes (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_tv_app_download_codes_status_exp ON core.tv_app_download_codes (status, expires_at);

COMMENT ON TABLE core.tv_app_download_codes IS 'Hashed short-lived 4-digit codes gating /app TV APK downloads; never exposes APK publicly.';

REVOKE ALL ON core.tv_app_download_codes FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.tv_app_download_codes TO media_app, media_worker;

-- migrate:down
DROP TABLE IF EXISTS core.tv_app_download_codes;
