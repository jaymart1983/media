# Media — Access & Operations Guide

*(Upload/update this document in your project folder for easy review — NEVER paste actual secret values here.)*

## 1. Live URLs & Deployment Target
- **Production UI:** `https://media.<domain>`
- **Preview UI:** `https://media-preview.<domain>`
- **MCP Endpoint:** `https://media.<domain>/mcp`
- **MCP Logo / App Logo:** `https://media.<domain>/mcp-icon.png` · `https://media.<domain>/logo.svg`
- **Health Check:** `https://media.<domain>/healthz`
- **Local Dev (Docker/Podman):** `http://127.0.0.1:8080`

## 2. UI Routes & Capabilities
| Route | Purpose |
|---|---|
| `/` and `/discover` | Streaming Explorer (TMDB Watch Providers + live Plex/Sonarr/Radarr status + 1-tap Request) |
| `/transcode` | Intel QSV HEVC & EAC3 5.1 Transcoder (ffprobe library scan, rule profiles, live SSE queue, dry-run) |
| `/audit` | Gemini AI Media Audit (daily & on-demand Plex/Sonarr/Radarr/NZBGet/local checks + 1-click fixes) |
| `/assistant` | AI Assistant threads |
| `/settings` | Profile, Security & Sessions (Passkeys/TOTP/OTP), Encrypted Integrations, Appearance, Connected AI & MCP |

## 3. MCP Tools Exposed (`/mcp`)
- `media_discover` (read) — Browse/search streaming titles with local library status
- `media_library_status` (read) — Plex, Sonarr, Radarr, NZBGet, and local ffprobe summary
- `media_request_title` (write) — 1-tap movie (Radarr) or TV (Sonarr) request
- `media_transcode_queue` (read/write) — Inspect or control transcode queue, scan, dry-run, pause/resume
- `media_audit_summary` (read) — Latest audit executive summary and findings
- `media_run_audit` (write) — Trigger immediate media health audit

## 4. Google Cloud OAuth & Edge Checklist
- Authorized Redirect URI (Prod): `https://media.<domain>/auth/google/callback`
- Authorized Redirect URI (Preview): `https://media-preview.<domain>/auth/google/callback`
- Tunnel Ingress: `media.<domain>` → `http://media-app:8080`; cache bypass on `/mcp`, `/auth/*`, `/authorize`, `/token`, `/register`, `/.well-known/*`, `/api/*`; Cloudflare Access **OFF** on `/mcp` & `/.well-known/*`.

## 5. Environment Variables (Names Only — Never Paste Values)
- Core: `MEDIA_APP_URL`, `MEDIA_SESSION_SECRET`, `MEDIA_TOKEN_ENCRYPTION_KEY`, `HOMELAB_GOOGLE_CLIENT_ID`, `HOMELAB_GOOGLE_CLIENT_SECRET`, `MEDIA_AUTH_ALLOWED_EMAILS`, `MEDIA_AUTH_ADMIN_EMAILS`, `MEDIA_DB_APP_PASSWORD`
- Integrations (env or encrypted DB overrides in `/settings#integrations`): `TMDB_API_KEY`, `TMDB_REGION`, `PLEX_URL`, `PLEX_TOKEN`, `SONARR_URL`, `SONARR_API_KEY`, `RADARR_URL`, `RADARR_API_KEY`, `NZBGET_URL`, `NZBGET_USERNAME`, `NZBGET_PASSWORD`, `MEDIA_GEMINI_API_KEY`, `MEDIA_GEMINI_MODEL`
- Paths: `MEDIA_HOST_PATH`, `TRANSCODE_TEMP_HOST_PATH`, `MEDIA_SUBFOLDERS`, `TRANSCODE_CONCURRENCY`, `TRANSCODE_KEEP_BACKUP`
