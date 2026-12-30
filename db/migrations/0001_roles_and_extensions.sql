-- migrate:up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'media_owner') THEN
        CREATE ROLE media_owner NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'media_app') THEN
        CREATE ROLE media_app NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'media_worker') THEN
        CREATE ROLE media_worker NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'media_explorer') THEN
        CREATE ROLE media_explorer NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'media_readonly') THEN
        CREATE ROLE media_readonly NOLOGIN;
    END IF;
END
$$;

CREATE SCHEMA IF NOT EXISTS auth AUTHORIZATION media_owner;
CREATE SCHEMA IF NOT EXISTS platform AUTHORIZATION media_owner;
CREATE SCHEMA IF NOT EXISTS core AUTHORIZATION media_owner;

REVOKE ALL ON SCHEMA auth FROM PUBLIC, media_explorer, media_readonly;
GRANT USAGE ON SCHEMA auth TO media_app;

REVOKE ALL ON SCHEMA platform FROM PUBLIC;
GRANT USAGE ON SCHEMA platform TO media_app, media_worker;

REVOKE ALL ON SCHEMA core FROM PUBLIC;
GRANT USAGE ON SCHEMA core TO media_app, media_worker, media_explorer, media_readonly;

-- migrate:down
DROP SCHEMA IF EXISTS core;
DROP SCHEMA IF EXISTS platform;
DROP SCHEMA IF EXISTS auth;
