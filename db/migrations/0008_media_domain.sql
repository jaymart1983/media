-- migrate:up

-- 1. Encrypted integration settings (admin-only DB overrides over env vars)
CREATE TABLE IF NOT EXISTS core.integration_settings (
    key         TEXT PRIMARY KEY,
    value_enc   TEXT NOT NULL,
    is_secret   BOOLEAN NOT NULL DEFAULT TRUE,
    updated_by  TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.integration_settings OWNER TO media_owner;
COMMENT ON TABLE core.integration_settings IS 'AES-256-GCM encrypted runtime overrides for TMDB, Plex, Sonarr, Radarr, NZBGet, Gemini, and media path settings.';
COMMENT ON COLUMN core.integration_settings.key IS 'Canonical lowercase setting identifier (e.g. tmdb_api_key, plex_url).';
COMMENT ON COLUMN core.integration_settings.value_enc IS 'Versioned AES-256-GCM ciphertext (or plaintext for non-secret settings).';
COMMENT ON COLUMN core.integration_settings.is_secret IS 'Whether value_enc holds a secret that must never be returned raw to clients.';
COMMENT ON COLUMN core.integration_settings.updated_by IS 'User ID of the admin who last updated this setting.';
COMMENT ON COLUMN core.integration_settings.updated_at IS 'Timestamp when this setting was last modified.';

REVOKE ALL ON core.integration_settings FROM PUBLIC, media_readonly, media_explorer;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.integration_settings TO media_app, media_worker;

-- 2. Media acquisition requests (1-tap requests sent to Radarr / Sonarr)
CREATE TABLE IF NOT EXISTS core.media_requests (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            TEXT NOT NULL,
    tmdb_id            INTEGER NOT NULL,
    media_type         TEXT NOT NULL CHECK (media_type IN ('movie', 'tv')),
    title              TEXT NOT NULL,
    year               INTEGER NOT NULL DEFAULT 0,
    poster_path        TEXT NOT NULL DEFAULT '',
    target_service     TEXT NOT NULL CHECK (target_service IN ('radarr', 'sonarr')),
    external_id        INTEGER NOT NULL DEFAULT 0,
    quality_profile_id INTEGER NOT NULL DEFAULT 0,
    root_folder_path   TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL DEFAULT 'requested' CHECK (status IN ('requested', 'downloading', 'available', 'failed')),
    error_message      TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.media_requests OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_media_requests_tmdb ON core.media_requests (media_type, tmdb_id);
CREATE INDEX IF NOT EXISTS idx_media_requests_created ON core.media_requests (created_at DESC);

COMMENT ON TABLE core.media_requests IS 'User-submitted movie and TV acquisition requests dispatched to Radarr or Sonarr.';
COMMENT ON COLUMN core.media_requests.tmdb_id IS 'TMDB numeric identifier for the requested movie or series.';
COMMENT ON COLUMN core.media_requests.media_type IS 'Media kind: movie or tv.';
COMMENT ON COLUMN core.media_requests.target_service IS 'Acquisition provider handling the request (radarr or sonarr).';
COMMENT ON COLUMN core.media_requests.external_id IS 'External movie or series ID assigned by Radarr or Sonarr.';
COMMENT ON COLUMN core.media_requests.status IS 'Current fulfillment state: requested, downloading, available, or failed.';

REVOKE ALL ON core.media_requests FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.media_requests TO media_app, media_worker;
GRANT SELECT ON core.media_requests TO media_readonly, media_explorer;

-- 3. Scanned local media files (ffprobe index)
CREATE TABLE IF NOT EXISTS core.media_files (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    file_path         TEXT NOT NULL UNIQUE,
    rel_path          TEXT NOT NULL,
    library_folder    TEXT NOT NULL DEFAULT '',
    file_name         TEXT NOT NULL,
    container         TEXT NOT NULL DEFAULT '',
    size_bytes        BIGINT NOT NULL DEFAULT 0,
    mtime_unix        BIGINT NOT NULL DEFAULT 0,
    duration_sec      DOUBLE PRECISION NOT NULL DEFAULT 0,
    video_codec       TEXT NOT NULL DEFAULT '',
    video_profile     TEXT NOT NULL DEFAULT '',
    width             INTEGER NOT NULL DEFAULT 0,
    height            INTEGER NOT NULL DEFAULT 0,
    hdr               BOOLEAN NOT NULL DEFAULT FALSE,
    audio_codec       TEXT NOT NULL DEFAULT '',
    audio_profile     TEXT NOT NULL DEFAULT '',
    audio_channels    INTEGER NOT NULL DEFAULT 0,
    audio_default_ok  BOOLEAN NOT NULL DEFAULT TRUE,
    audio_streams     JSONB NOT NULL DEFAULT '[]'::jsonb,
    probe_json        JSONB NOT NULL DEFAULT '{}'::jsonb,
    compliance_flags  JSONB NOT NULL DEFAULT '[]'::jsonb,
    needs_transcode   BOOLEAN NOT NULL DEFAULT FALSE,
    last_scanned_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.media_files OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_media_files_needs_transcode ON core.media_files (needs_transcode, size_bytes DESC);
CREATE INDEX IF NOT EXISTS idx_media_files_library_folder ON core.media_files (library_folder);

COMMENT ON TABLE core.media_files IS 'Local media library files indexed via ffprobe with codec, HDR, audio stream, and compliance metadata.';
COMMENT ON COLUMN core.media_files.file_path IS 'Absolute container path to the media file under MEDIA_ROOT.';
COMMENT ON COLUMN core.media_files.rel_path IS 'Path relative to MEDIA_ROOT for portable display.';
COMMENT ON COLUMN core.media_files.audio_default_ok IS 'True when the primary English audio track has disposition.default enabled.';
COMMENT ON COLUMN core.media_files.compliance_flags IS 'JSON array of detected codec/audio compliance flags (non_hevc, he_aac_51, missing_default_audio, incompatible_audio).';
COMMENT ON COLUMN core.media_files.needs_transcode IS 'True when one or more compliance flags match the default transcode profile.';

REVOKE ALL ON core.media_files FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.media_files TO media_app, media_worker;
GRANT SELECT ON core.media_files TO media_readonly, media_explorer;

-- 4. Configurable Transcode Rule Profiles
CREATE TABLE IF NOT EXISTS core.transcode_profiles (
    id                            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                          TEXT NOT NULL UNIQUE,
    description                   TEXT NOT NULL DEFAULT '',
    is_default                    BOOLEAN NOT NULL DEFAULT FALSE,
    enabled                       BOOLEAN NOT NULL DEFAULT TRUE,
    target_video_codec            TEXT NOT NULL DEFAULT 'hevc',
    prefer_qsv                    BOOLEAN NOT NULL DEFAULT TRUE,
    cpu_fallback                  BOOLEAN NOT NULL DEFAULT TRUE,
    video_crf                     INTEGER NOT NULL DEFAULT 22,
    qsv_global_quality            INTEGER NOT NULL DEFAULT 23,
    skip_if_hevc                  BOOLEAN NOT NULL DEFAULT TRUE,
    normalize_audio               BOOLEAN NOT NULL DEFAULT TRUE,
    target_audio_codec            TEXT NOT NULL DEFAULT 'eac3',
    target_audio_bitrate          TEXT NOT NULL DEFAULT '384k',
    target_audio_channels         INTEGER NOT NULL DEFAULT 6,
    incompatible_audio_codecs     JSONB NOT NULL DEFAULT '["he-aac","aac_he","aac_he_v2","opus","dts","truehd"]'::jsonb,
    enforce_english_default_audio BOOLEAN NOT NULL DEFAULT TRUE,
    keep_backup                   BOOLEAN NOT NULL DEFAULT FALSE,
    output_container              TEXT NOT NULL DEFAULT 'mkv',
    created_at                    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                    TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.transcode_profiles OWNER TO media_owner;

COMMENT ON TABLE core.transcode_profiles IS 'Configurable video/audio transcode rule profiles supporting Intel QSV HEVC with CPU fallback and EAC3 5.1 normalization.';
COMMENT ON COLUMN core.transcode_profiles.prefer_qsv IS 'Prefer Intel QSV hardware encoding (hevc_qsv) when /dev/dri is available.';
COMMENT ON COLUMN core.transcode_profiles.incompatible_audio_codecs IS 'JSON array of multi-channel audio codecs/profiles to normalize to target_audio_codec.';
COMMENT ON COLUMN core.transcode_profiles.enforce_english_default_audio IS 'Ensure disposition:a:0 default is set on the primary English audio stream.';

REVOKE ALL ON core.transcode_profiles FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.transcode_profiles TO media_app, media_worker;
GRANT SELECT ON core.transcode_profiles TO media_readonly, media_explorer;

INSERT INTO core.transcode_profiles (
    name, description, is_default, enabled,
    target_video_codec, prefer_qsv, cpu_fallback, video_crf, qsv_global_quality, skip_if_hevc,
    normalize_audio, target_audio_codec, target_audio_bitrate, target_audio_channels,
    incompatible_audio_codecs, enforce_english_default_audio, keep_backup, output_container
) VALUES (
    'Balanced QSV HEVC + EAC3 5.1',
    'Convert non-HEVC video to HEVC via Intel QSV (CPU libx265 fallback), normalize incompatible 5.1+ audio (HE-AAC 5.1, Opus 5.1, DTS, TrueHD) to EAC3 5.1 @ 384 kbps, and enforce disposition:a:0 default on the primary English track.',
    TRUE, TRUE,
    'hevc', TRUE, TRUE, 22, 23, TRUE,
    TRUE, 'eac3', '384k', 6,
    '["he-aac","aac_he","aac_he_v2","opus","dts","truehd"]'::jsonb,
    TRUE, FALSE, 'mkv'
) ON CONFLICT (name) DO NOTHING;

-- 5. Transcode Queue & Execution Jobs
CREATE TABLE IF NOT EXISTS core.transcode_jobs (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    file_id        UUID REFERENCES core.media_files(id) ON DELETE SET NULL,
    file_path      TEXT NOT NULL,
    profile_id     UUID REFERENCES core.transcode_profiles(id) ON DELETE SET NULL,
    status         TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'paused', 'completed', 'failed', 'cancelled', 'skipped')),
    mode           TEXT NOT NULL DEFAULT 'execute' CHECK (mode IN ('execute', 'dry_run')),
    planned_action TEXT NOT NULL DEFAULT '',
    ffmpeg_command TEXT NOT NULL DEFAULT '',
    encoder_used   TEXT NOT NULL DEFAULT '',
    progress_pct   DOUBLE PRECISION NOT NULL DEFAULT 0,
    fps            DOUBLE PRECISION NOT NULL DEFAULT 0,
    eta_seconds    INTEGER NOT NULL DEFAULT 0,
    original_bytes BIGINT NOT NULL DEFAULT 0,
    output_bytes   BIGINT NOT NULL DEFAULT 0,
    bytes_saved    BIGINT NOT NULL DEFAULT 0,
    error_message  TEXT NOT NULL DEFAULT '',
    started_at     TIMESTAMPTZ,
    completed_at   TIMESTAMPTZ,
    created_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.transcode_jobs OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_transcode_jobs_status ON core.transcode_jobs (status, created_at ASC);
CREATE INDEX IF NOT EXISTS idx_transcode_jobs_file ON core.transcode_jobs (file_id);

COMMENT ON TABLE core.transcode_jobs IS 'Queued, active, dry-run, and completed media transcode jobs with real-time progress and storage savings.';
COMMENT ON COLUMN core.transcode_jobs.mode IS 'Execution mode: execute (atomic swap) or dry_run (plan and preview only).';
COMMENT ON COLUMN core.transcode_jobs.bytes_saved IS 'Original file size minus transcoded output size in bytes.';

REVOKE ALL ON core.transcode_jobs FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.transcode_jobs TO media_app, media_worker;
GRANT SELECT ON core.transcode_jobs TO media_readonly, media_explorer;

-- 6. Media Audit Runs (Scheduled daily + on-demand + Gemini AI triage)
CREATE TABLE IF NOT EXISTS core.audit_runs (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    trigger              TEXT NOT NULL DEFAULT 'manual' CHECK (trigger IN ('manual', 'scheduled', 'mcp')),
    status               TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'completed', 'failed')),
    ai_provider          TEXT NOT NULL DEFAULT 'deterministic',
    executive_summary    TEXT NOT NULL DEFAULT '',
    recommendations_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    metrics_json         JSONB NOT NULL DEFAULT '{}'::jsonb,
    findings_count       INTEGER NOT NULL DEFAULT 0,
    critical_count       INTEGER NOT NULL DEFAULT 0,
    warning_count        INTEGER NOT NULL DEFAULT 0,
    triggered_by         TEXT NOT NULL DEFAULT '',
    started_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at         TIMESTAMPTZ
);
ALTER TABLE core.audit_runs OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_audit_runs_started ON core.audit_runs (started_at DESC);

COMMENT ON TABLE core.audit_runs IS 'Historical record of scheduled and on-demand media health audits with Gemini AI triage summaries.';
COMMENT ON COLUMN core.audit_runs.ai_provider IS 'Triage generator used for the run: gemini or deterministic.';
COMMENT ON COLUMN core.audit_runs.metrics_json IS 'JSON snapshot of Plex, Sonarr, Radarr, NZBGet, and local file compliance metrics.';

REVOKE ALL ON core.audit_runs FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.audit_runs TO media_app, media_worker;
GRANT SELECT ON core.audit_runs TO media_readonly, media_explorer;

-- 7. Audit Findings with 1-click Remediation Payloads
CREATE TABLE IF NOT EXISTS core.audit_findings (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id       UUID NOT NULL REFERENCES core.audit_runs(id) ON DELETE CASCADE,
    category     TEXT NOT NULL CHECK (category IN ('transcode', 'nzbget', 'sonarr', 'radarr', 'plex', 'system')),
    severity     TEXT NOT NULL CHECK (severity IN ('critical', 'warning', 'info')),
    title        TEXT NOT NULL,
    detail       TEXT NOT NULL DEFAULT '',
    target_ref   TEXT NOT NULL DEFAULT '',
    fix_action   TEXT NOT NULL DEFAULT 'none',
    fix_payload  JSONB NOT NULL DEFAULT '{}'::jsonb,
    resolved     BOOLEAN NOT NULL DEFAULT FALSE,
    resolved_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE core.audit_findings OWNER TO media_owner;
CREATE INDEX IF NOT EXISTS idx_audit_findings_run ON core.audit_findings (run_id, severity);

COMMENT ON TABLE core.audit_findings IS 'Actionable health findings produced by an audit run with optional 1-click remediation metadata.';
COMMENT ON COLUMN core.audit_findings.fix_action IS 'Remediation action identifier: queue_transcode, sonarr_search, radarr_search, nzbget_resume, nzbget_retry, plex_scan, or none.';
COMMENT ON COLUMN core.audit_findings.fix_payload IS 'Structured JSON parameters required to execute the 1-click remediation action.';

REVOKE ALL ON core.audit_findings FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE, DELETE ON core.audit_findings TO media_app, media_worker;
GRANT SELECT ON core.audit_findings TO media_readonly, media_explorer;

-- migrate:down
DROP TABLE IF EXISTS core.audit_findings;
DROP TABLE IF EXISTS core.audit_runs;
DROP TABLE IF EXISTS core.transcode_jobs;
DROP TABLE IF EXISTS core.transcode_profiles;
DROP TABLE IF EXISTS core.media_files;
DROP TABLE IF EXISTS core.media_requests;
DROP TABLE IF EXISTS core.integration_settings;
