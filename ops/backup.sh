#!/usr/bin/env bash
set -euo pipefail
APP="media"
BACKUP_DIR="${MEDIA_BACKUP_DIR:-./backups/${APP}}"
mkdir -p "${BACKUP_DIR}"
TS="$(date -u +%Y%m%dT%H%M%SZ)"
PG_CONTAINER="${MEDIA_PG_CONTAINER:-homelab-postgres}"
docker exec "${PG_CONTAINER}" pg_dump -U "${APP}_owner" "${APP}" | gzip > "${BACKUP_DIR}/${APP}-${TS}.sql.gz"
find "${BACKUP_DIR}" -name "${APP}-*.sql.gz" -mtime +30 -delete
