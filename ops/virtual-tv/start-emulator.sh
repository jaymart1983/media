#!/usr/bin/env bash
set -euo pipefail

AVD_NAME="media_tv_1080p"
EMU_MEMORY_MB="${EMU_MEMORY_MB:-2048}"
EMU_CORES="${EMU_CORES:-2}"
EMU_WIDTH="${EMU_WIDTH:-1920}"
EMU_HEIGHT="${EMU_HEIGHT:-1080}"
EMU_DPI="${EMU_DPI:-320}"

mkdir -p /root/.android/avd /root/.android/avd/adb-keys

# Persist ADB keypair across container recreates & pre-generate BEFORE emulator boots so
# the Android TV emulator auto-authorizes our ADB key with zero prompts!
export ADB_VENDOR_KEYS=/root/.android/avd/adb-keys
if [ ! -f /root/.android/avd/adb-keys/adbkey ]; then
  adb keygen /root/.android/avd/adb-keys/adbkey
fi
cp -f /root/.android/avd/adb-keys/adbkey /root/.android/adbkey
cp -f /root/.android/avd/adb-keys/adbkey.pub /root/.android/adbkey.pub
chmod 600 /root/.android/adbkey /root/.android/avd/adb-keys/adbkey
adb start-server || true

# Create persistent Android TV 1080p AVD if it does not yet exist
if [ ! -d "/root/.android/avd/${AVD_NAME}.avd" ]; then
  echo "[virtual-tv] Creating AVD ${AVD_NAME} (Android TV API 36 x86_64, ${EMU_WIDTH}x${EMU_HEIGHT}@${EMU_DPI}dpi)..."
  echo "no" | avdmanager create avd \
    --force \
    --name "${AVD_NAME}" \
    --package "system-images;android-36;android-tv;x86_64" \
    --device "tv_1080p"

  CFG="/root/.android/avd/${AVD_NAME}.avd/config.ini"
  cat >> "${CFG}" <<EOF
hw.ramSize=${EMU_MEMORY_MB}
hw.cpu.ncore=${EMU_CORES}
hw.lcd.width=${EMU_WIDTH}
hw.lcd.height=${EMU_HEIGHT}
hw.lcd.density=${EMU_DPI}
hw.keyboard=yes
hw.dPad=yes
hw.gpu.enabled=yes
hw.gpu.mode=swiftshader_indirect
disk.dataPartition.size=4096M
EOF
fi

# Clean any stale emulator lock files from unclean shutdown
rm -f "/root/.android/avd/${AVD_NAME}.avd/"*.lock

# Start virtual X11 display + VNC + noVNC web viewer (http://<unraid-ip>:6080/vnc.html?autoconnect=true&resize=scale)
export DISPLAY=:0
Xvfb :0 -screen 0 "${EMU_WIDTH}x${EMU_HEIGHT}x24" -ac +extension GLX +render -noreset >/tmp/xvfb.log 2>&1 &
sleep 1

x11vnc -display :0 -nopw -forever -shared -rfbport 5900 -bg -o /tmp/x11vnc.log
websockify --web=/usr/share/novnc/ 6080 localhost:5900 >/tmp/novnc.log 2>&1 &

# Expose ADB TCP on port 5556 -> emulator's 127.0.0.1:5555 (NEVER bind 5555 itself!)
socat TCP-LISTEN:5556,bind=0.0.0.0,fork,reuseaddr TCP:127.0.0.1:5555 >/tmp/socat-adb.log 2>&1 &

echo "[virtual-tv] Booting KVM Android TV emulator (${AVD_NAME})..."
exec emulator \
  -avd "${AVD_NAME}" \
  -port 5554 \
  -accel on \
  -gpu swiftshader_indirect \
  -memory "${EMU_MEMORY_MB}" \
  -cores "${EMU_CORES}" \
  -no-audio \
  -no-boot-anim \
  -no-snapshot \
  -no-metrics \
  -skin "${EMU_WIDTH}x${EMU_HEIGHT}" \
  -dns-server 1.1.1.1,8.8.8.8
