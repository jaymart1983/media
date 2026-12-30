# Setup & Multi-Target Deployment Guide — Media

## Public-Repo Vendored Packaging
Go dependencies (`vendor/`) and `@mwap/ui` (`web/vendor/mwap-ui/`) are vendored directly in this repository, so public CI and local Docker builds require zero private GitHub tokens.

```bash
docker build --build-arg APP_COMMIT="$(git rev-parse --short HEAD)" -t media:latest .
```

## Option 1: Local Docker or Podman (Windows, macOS, Linux)
Runs the full container + PostgreSQL 16 on `http://127.0.0.1:8080` with local dev login (`AUTH_DEV_LOGIN=1`):
- **macOS / Linux:** `./ops/local-up.sh`
- **Windows (PowerShell):** `./ops/local-up.ps1`

## Option 2: Unraid / Self-Hosted Docker (`homelab-core` or Standalone Profile)
1. Add the locked redirect URIs `https://media.<your-domain>/auth/google/callback` (and `https://media-preview.<your-domain>/auth/google/callback`) to your shared Google OAuth 2.0 Web Client (`HOMELAB_GOOGLE_CLIENT_ID` / `HOMELAB_GOOGLE_CLIENT_SECRET`).
2. **Shared `homelab-core` mode (default):** Provision the isolated `media` database and 5 roles in `homelab-postgres`, route `media.<your-domain>` → `http://media-app:8080` on the shared tunnel (with cache bypass on `/mcp`, `/auth/*`, `/authorize`, `/token`, `/register`, `/.well-known/*`, `/api/*`), populate your host-local `media.env` (`chmod 600`) from `ops/env/app.env.example`, and start with `docker compose -f ops/compose.yml --env-file <path-to-media.env> up -d`.
3. **Intel QuickSync Video (QSV) hardware transcoding:** Include the optional QSV override file on Intel hosts with `/dev/dri`:
   ```bash
   docker compose -f ops/compose.yml -f ops/compose.qsv.yml --env-file <path-to-media.env> up -d
   ```
   On hosts without `/dev/dri`, the transcoder automatically falls back to CPU `libx265`.
4. **Standalone mode:** Set `MEDIA_DB_HOST=db` and `MEDIA_CLOUDFLARE_TUNNEL_TOKEN` in your env file and add `--profile standalone`.

## Option 3: Generic Cloud Container (Google Cloud Run / AWS ECS / Cloudflare Containers)
Deploy the root `Dockerfile` directly (`PORT` is auto-detected; health check on `GET /healthz`).
