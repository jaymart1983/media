-- migrate:up

-- 1. Persist trailer key, director/creator, cast & similar titles on core.library_items
ALTER TABLE core.library_items
    ADD COLUMN IF NOT EXISTS trailer_key  TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS director     TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS cast_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS similar_json JSONB NOT NULL DEFAULT '[]'::jsonb;

COMMENT ON COLUMN core.library_items.trailer_key IS 'YouTube video key from TMDB /videos for zero-download embedded trailer playback.';
COMMENT ON COLUMN core.library_items.cast_json IS 'Top-billed cast members (name, character, profile_url) persisted from TMDB.';
COMMENT ON COLUMN core.library_items.similar_json IS 'Similar and recommended TMDB titles persisted for instant discovery.';

-- 2. Per-user Cinema UI preferences shared across /tv, Web UI & PWA
CREATE TABLE IF NOT EXISTS core.user_ui_prefs (
    user_id           TEXT PRIMARY KEY,
    autoplay_trailers BOOLEAN NOT NULL DEFAULT TRUE,
    trailer_delay_sec INTEGER NOT NULL DEFAULT 5 CHECK (trailer_delay_sec BETWEEN 1 AND 30),
    grid_columns      INTEGER NOT NULL DEFAULT 6 CHECK (grid_columns BETWEEN 4 AND 8),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.user_ui_prefs OWNER TO media_owner;

COMMENT ON TABLE core.user_ui_prefs IS 'Persisted Cinema UI preferences (5s trailer auto-play toggle, delay, and 4-8 tile grid zoom) shared across /tv and Web/PWA.';

REVOKE ALL ON core.user_ui_prefs FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.user_ui_prefs TO media_app, media_worker;
GRANT SELECT ON core.user_ui_prefs TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.user_ui_prefs;
ALTER TABLE core.library_items
    DROP COLUMN IF EXISTS similar_json,
    DROP COLUMN IF EXISTS cast_json,
    DROP COLUMN IF EXISTS director,
    DROP COLUMN IF EXISTS trailer_key;
