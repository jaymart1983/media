#!/usr/bin/env bash
# Live-Stream Guard for a LAN Android TV / Chromecast device.
# Usage: ./chromecast-guard.sh <chromecast-lan-ip>  (or set CHROMECAST_IP env var)
# Returns exit code 0 ONLY when the device is idle (safe to update/reload),
# or exit code 2 when any media app or playback session is active.
set -euo pipefail

CHROMECAST_IP="${1:-${CHROMECAST_IP:?Pass Chromecast LAN IP as arg 1 or CHROMECAST_IP env var}}"
UNRAID_HOST="${UNRAID_HOST:-unraid}"

OUT="$(ssh -o BatchMode=yes "${UNRAID_HOST}" "docker exec media-app-1 sh -c '
  DEV=\$(HOME=/data/adb ADB_VENDOR_KEYS=/data/adb adb devices | awk \"/${CHROMECAST_IP//./\\.}/ && /device\\\$/ {print \\\$1; exit}\")
  if [ -z \"\$DEV\" ]; then
    echo \"STATUS=OFFLINE\"
    exit 0
  fi
  TOP=\$(HOME=/data/adb ADB_VENDOR_KEYS=/data/adb adb -s \"\$DEV\" shell dumpsys activity activities 2>/dev/null | grep -m1 -E \"topResumedActivity|mResumedActivity\" || true)
  PLAYING=\$(HOME=/data/adb ADB_VENDOR_KEYS=/data/adb adb -s \"\$DEV\" shell dumpsys media_session 2>/dev/null | grep -E \"state=PlaybackState \\{state=3|state=6\" | head -n 1 || true)
  echo \"DEV=\$DEV\"
  echo \"TOP=\$TOP\"
  echo \"PLAYING=\$PLAYING\"
'")"

echo "${OUT}"

if echo "${OUT}" | grep -q "STATUS=OFFLINE"; then
  echo "GUARD=OFFLINE (not touching Chromecast)"
  exit 2
fi

if echo "${OUT}" | grep -qE "PLAYING=.+"; then
  echo "GUARD=BUSY_PLAYING (active playback session detected — DO NOT DISTURB)"
  exit 2
fi

if echo "${OUT}" | grep -qiE "PlayerActivity|plex|netflix|disney|hulu|amazonvideo|peacock|youtube|wbd\\.stream|cbs\\.ott|appletv|discovery|pluto|spotify"; then
  echo "GUARD=BUSY_APP (streaming/media app in foreground — DO NOT DISTURB)"
  exit 2
fi

echo "GUARD=SAFE_IDLE"
exit 0
