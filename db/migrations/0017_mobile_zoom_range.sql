-- migrate:up

-- Widen grid_columns CHECK constraint to 2..8 so mobile profiles can zoom from 2x to 6x
-- while desktop/TV profiles keep 4x to 8x.
ALTER TABLE core.user_ui_prefs
    DROP CONSTRAINT IF EXISTS user_ui_prefs_grid_columns_check;

ALTER TABLE core.user_ui_prefs
    ADD CONSTRAINT user_ui_prefs_grid_columns_check CHECK (grid_columns BETWEEN 2 AND 8);

-- migrate:down
UPDATE core.user_ui_prefs SET grid_columns = 4 WHERE grid_columns < 4;
ALTER TABLE core.user_ui_prefs
    DROP CONSTRAINT IF EXISTS user_ui_prefs_grid_columns_check;
ALTER TABLE core.user_ui_prefs
    ADD CONSTRAINT user_ui_prefs_grid_columns_check CHECK (grid_columns BETWEEN 4 AND 8);
