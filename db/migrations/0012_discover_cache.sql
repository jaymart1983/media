-- migrate:up

-- Persistent SWR cache for TMDB Discover, Trending, Watch-Providers, Genres, Details & Trailers
CREATE TABLE IF NOT EXISTS core.discover_cache (
    cache_key    TEXT PRIMARY KEY,
    kind         TEXT NOT NULL DEFAULT 'discover',
    payload_json JSONB NOT NULL,
    fetched_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    stale_until  TIMESTAMPTZ NOT NULL
);
ALTER TABLE core.discover_cache OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_discover_cache_expires ON core.discover_cache (expires_at);
CREATE INDEX IF NOT EXISTS idx_discover_cache_stale ON core.discover_cache (stale_until);

COMMENT ON TABLE core.discover_cache IS 'Persistent PostgreSQL stale-while-revalidate cache for TMDB Discover, genre, and detail payloads.';

REVOKE ALL ON core.discover_cache FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.discover_cache TO media_app, media_worker;
GRANT SELECT ON core.discover_cache TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.discover_cache;
