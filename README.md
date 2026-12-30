# Media

Unified self-hosted Media platform built on [`homelab-ops/platform`](https://github.com/jaymart1983/homelab-ops) (`v0.12.0` — Go 1.26, SvelteKit 5, PostgreSQL 16, MCP OAuth 2.1, Passkeys/TOTP/Email OTP).

## V1 Capabilities

1. **Streaming Explorer (`/discover`)** — Browse and search movies & TV across major streaming platforms via TMDB Watch Providers (Netflix, Prime Video, Disney+, Hulu, Max, Apple TV+, Peacock, Paramount+), cross-referenced live with Plex, Sonarr, and Radarr with 1-tap requests.
2. **Intel QSV Transcoder (`/transcode`)** — Native `ffprobe` library indexer, configurable Transcode Rule Profiles (Intel QSV `hevc_qsv` with CPU `libx265` fallback, EAC3 5.1 @ 384 kbps audio normalization, primary English default audio disposition, atomic `/temp` → `/media` swap), and live SSE queue/worker dashboard.
3. **Gemini AI Media Audit (`/audit`)** — Scheduled daily and on-demand health audits across local files, Plex, Sonarr, Radarr, and NZBGet with Gemini AI triage summaries (deterministic fallback when unset) and 1-click remediation actions.
4. **MCP Server (`/mcp`)** — Streamable HTTP MCP with OAuth 2.1 + Personal Access Tokens exposing `media_discover`, `media_library_status`, `media_request_title`, `media_transcode_queue`, `media_audit_summary`, and `media_run_audit`.
