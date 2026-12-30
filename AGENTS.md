# Agent Guide — Media

Built on `jaymart1983/homelab-ops/platform` (`mwap`: Go + CSS @layer + SvelteKit 5 + PostgreSQL 16) — deployable identically to **Unraid**, **Cloudflare Containers**, **Cloud Run / AWS ECS**, or **local Docker / Podman (Windows, macOS, Linux)**.

## Invariants & Governance
- `jaymart1983/homelab-ops` (`docs/` + `platform/`) is the single source of truth for how to build, secure, authenticate, expose, and operate apps. Anything not specified there is free for this app to design and build however it wants.
- Never commit personal emails, domains, OAuth secrets, tunnel tokens, or `.env` files.
- Never use `{@html}` or `innerHTML` in `web/src/`.
- Keep shared platform plumbing inside `jaymart1983/homelab-ops/platform`; put custom domain logic in `internal/domain/` and `web/src/routes/`.
- Keep the container stateless-ready (external Postgres `DATABASE_URL`, `MEDIA_BACKEND=s3` for cloud targets, `PORT` env support).
- In your attached root Google Drive `Projects/` folder: sync `docs/DRIVE_ACCESS_GUIDE.md` to this app's subfolder, keep this app's 1-line row current in the root 1-page Apps & Projects Directory, and use root `HANDOFF.md` for cross-project coordination.

## Local Checks
```bash
go vet ./...
go test -race ./...
npm --prefix web run lint && npm --prefix web run check && npm --prefix web run build
```
