-- migrate:up

-- Scope Cinema UI preferences independently per surface (web, mobile, tv) so changing
-- zoom/theme/settings on one surface never mutates or disturbs the other surfaces.
ALTER TABLE core.user_ui_prefs
    ADD COLUMN IF NOT EXISTS surface  TEXT NOT NULL DEFAULT 'web',
    ADD COLUMN IF NOT EXISTS theme_id TEXT NOT NULL DEFAULT 'midnight';

ALTER TABLE core.user_ui_prefs
    DROP CONSTRAINT IF EXISTS user_ui_prefs_pkey;

ALTER TABLE core.user_ui_prefs
    ADD PRIMARY KEY (user_id, surface);

COMMENT ON TABLE core.user_ui_prefs IS 'Per-user, per-surface (web, mobile, tv) Cinema UI preferences (autoplay, delay, grid zoom, theme).';

-- migrate:down
ALTER TABLE core.user_ui_prefs
    DROP CONSTRAINT IF EXISTS user_ui_prefs_pkey;
DELETE FROM core.user_ui_prefs WHERE surface <> 'web';
ALTER TABLE core.user_ui_prefs
    DROP COLUMN IF EXISTS theme_id,
    DROP COLUMN IF EXISTS surface;
ALTER TABLE core.user_ui_prefs
    ADD PRIMARY KEY (user_id);
