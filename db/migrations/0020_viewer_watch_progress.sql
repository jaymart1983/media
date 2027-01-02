-- migrate:up

-- 1. Add group membership list to core.household_viewers (e.g. Family / Adults expand to member profiles)
ALTER TABLE core.household_viewers
    ADD COLUMN IF NOT EXISTS member_viewer_ids UUID[] NOT NULL DEFAULT '{}'::uuid[];

-- Dynamic, name-agnostic backfill for existing group profiles if unconfigured:
--   * 'family' -> all non-group household profiles
--   * 'adults' -> all non-group unrestricted profiles (max_rating = '')
UPDATE core.household_viewers g
SET member_viewer_ids = COALESCE((
    SELECT array_agg(m.id ORDER BY m.sort_order ASC, m.created_at ASC)
    FROM core.household_viewers m
    WHERE m.id <> g.id
      AND lower(trim(m.name)) NOT IN ('family', 'adults')
), '{}'::uuid[])
WHERE lower(trim(g.name)) = 'family'
  AND cardinality(g.member_viewer_ids) = 0;

UPDATE core.household_viewers g
SET member_viewer_ids = COALESCE((
    SELECT array_agg(m.id ORDER BY m.sort_order ASC, m.created_at ASC)
    FROM core.household_viewers m
    WHERE m.id <> g.id
      AND lower(trim(m.name)) NOT IN ('family', 'adults')
      AND COALESCE(trim(m.max_rating), '') = ''
), '{}'::uuid[])
WHERE lower(trim(g.name)) = 'adults'
  AND cardinality(g.member_viewer_ids) = 0;

-- 2. Independent per-viewer watch progress & watched state
CREATE TABLE IF NOT EXISTS core.viewer_watch_progress (
    viewer_id       UUID NOT NULL REFERENCES core.household_viewers(id) ON DELETE CASCADE,
    library_item_id TEXT NOT NULL,
    position_sec    DOUBLE PRECISION NOT NULL DEFAULT 0,
    duration_sec    DOUBLE PRECISION NOT NULL DEFAULT 0,
    watched         BOOLEAN NOT NULL DEFAULT FALSE,
    watched_at      TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (viewer_id, library_item_id)
);
ALTER TABLE core.viewer_watch_progress OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_viewer_watch_progress_item
    ON core.viewer_watch_progress (library_item_id);
CREATE INDEX IF NOT EXISTS idx_viewer_watch_progress_viewer_updated
    ON core.viewer_watch_progress (viewer_id, updated_at DESC);

COMMENT ON TABLE core.viewer_watch_progress IS 'Per-viewer independent resume positions and watched flags with group roll-down and branching support.';

REVOKE ALL ON core.viewer_watch_progress FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.viewer_watch_progress TO media_app, media_worker;
GRANT SELECT ON core.viewer_watch_progress TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.viewer_watch_progress;
ALTER TABLE core.household_viewers DROP COLUMN IF EXISTS member_viewer_ids;
