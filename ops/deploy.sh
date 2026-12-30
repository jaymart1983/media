#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
ENV_FILE="${MEDIA_ENV_FILE:-${ROOT_DIR}/ops/env/media.env}"
COMPOSE_ARGS=(-f "${ROOT_DIR}/ops/compose.yml")
if [ -e /dev/dri/renderD128 ] && [ "${MEDIA_DISABLE_QSV:-0}" != "1" ]; then
  COMPOSE_ARGS+=(-f "${ROOT_DIR}/ops/compose.qsv.yml")
fi
docker compose "${COMPOSE_ARGS[@]}" --env-file "${ENV_FILE}" pull
docker compose "${COMPOSE_ARGS[@]}" --env-file "${ENV_FILE}" up -d
