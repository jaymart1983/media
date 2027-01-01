-- migrate:up

-- Multi-Flow Node-RED Visual Rule & Pipeline Engine for Media
-- Governs Non-Library Catalog filtering (Sources -> Region -> Language -> Quality Gate -> Discover/For You)
-- AND Download / Post-Processing Pipelines (Search -> CAM/TS Filter -> AV Fix -> Subtitles -> Rename -> Library).
CREATE TABLE IF NOT EXISTS core.media_flows (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    kind        TEXT NOT NULL DEFAULT 'custom'
        CHECK (kind IN ('non_library_catalog', 'download_pipeline', 'custom')),
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    locked      BOOLEAN NOT NULL DEFAULT FALSE,
    graph_json  JSONB NOT NULL DEFAULT '{"version":1,"nodes":[],"edges":[]}'::jsonb,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    last_run_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.media_flows OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_media_flows_sort
    ON core.media_flows (sort_order, created_at);

REVOKE ALL ON core.media_flows FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.media_flows TO media_app, media_worker;
GRANT SELECT ON core.media_flows TO media_readonly, media_explorer;

CREATE TABLE IF NOT EXISTS core.media_flow_runs (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    flow_id      TEXT NOT NULL REFERENCES core.media_flows(id) ON DELETE CASCADE,
    status       TEXT NOT NULL CHECK (status IN ('ok', 'dry_run', 'error')),
    summary      TEXT NOT NULL DEFAULT '',
    details_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.media_flow_runs OWNER TO media_owner;

CREATE INDEX IF NOT EXISTS idx_media_flow_runs_flow_created
    ON core.media_flow_runs (flow_id, created_at DESC);

REVOKE ALL ON core.media_flow_runs FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.media_flow_runs TO media_app, media_worker;
GRANT SELECT ON core.media_flow_runs TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.media_flow_runs;
DROP TABLE IF EXISTS core.media_flows;
