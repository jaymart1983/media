# syntax=docker/dockerfile:1
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/vendor ./vendor
COPY web/package*.json ./
RUN npm ci || npm install
COPY web/ ./
RUN npm run build

FROM golang:1.26-bookworm AS builder
WORKDIR /src
COPY . .
COPY --from=web /src/web/build ./web/build
RUN CGO_ENABLED=0 GOOS=linux go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/app ./cmd/media

FROM debian:bookworm-slim
ENV MEDIA_ROOT=/media \
    TRANSCODE_TEMP_DIR=/temp \
    MEDIA_ADB_KEY_DIR=/data/adb \
    LIBVA_DRIVER_NAME=iHD

RUN set -eux; \
    if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
      sed -i 's/^Components: main$/Components: main contrib non-free non-free-firmware/' /etc/apt/sources.list.d/debian.sources; \
    fi; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      ca-certificates \
      curl \
      tzdata \
      unzip \
      par2 \
      unar \
      p7zip-full \
      ffmpeg \
      mkvtoolnix \
      vainfo; \
    (apt-get install -y --no-install-recommends intel-media-va-driver-non-free || apt-get install -y --no-install-recommends intel-media-va-driver || true); \
    curl -fsSL "https://dl.google.com/android/repository/platform-tools-latest-linux.zip" -o /tmp/platform-tools.zip; \
    unzip -q /tmp/platform-tools.zip -d /opt; \
    rm -f /tmp/platform-tools.zip; \
    ln -sf /opt/platform-tools/adb /usr/local/bin/adb; \
    adb version; \
    curl -fsSL "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux" -o /usr/local/bin/yt-dlp; \
    chmod 0755 /usr/local/bin/yt-dlp; \
    /usr/local/bin/yt-dlp --version; \
    rm -rf /var/lib/apt/lists/*; \
    mkdir -p /media /temp /downloads /data/adb; \
    groupadd -g 10001 media || true; \
    useradd -u 10001 -g 10001 -m -s /usr/sbin/nologin media || true; \
    chown -R 10001:10001 /media /temp /downloads /data/adb

ARG APP_COMMIT=""
ENV APP_COMMIT=${APP_COMMIT}

COPY --from=builder /out/app /app
EXPOSE 8080
USER 10001:10001
ENTRYPOINT ["/app"]
