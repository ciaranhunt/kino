FROM node:22-alpine AS frontend
WORKDIR /ui/frontend
COPY frontend/package*.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

FROM golang:1.27.5-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

FROM build AS sync-build
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/kino-sync ./cmd/kino-sync

FROM scratch AS sync-export
COPY --from=sync-build /out/kino-sync /kino-sync

FROM alpine:3.23 AS sync-runtime
RUN apk add --no-cache ca-certificates imagemagick \
    && command -v convert && command -v montage \
    && addgroup -S -g 10001 kino \
    && adduser -S -D -H -u 10001 -G kino kino \
    && mkdir -p /sync \
    && chown 10001:10001 /sync \
    && chmod 700 /sync
COPY --from=sync-build /out/kino-sync /usr/local/bin/kino-sync
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/kino-sync"]

FROM build AS server-build
COPY --from=frontend /ui/internal/web/static/ui ./internal/web/static/ui
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/kino ./cmd/kino

FROM alpine:3.23

RUN apk add --no-cache ffmpeg intel-media-driver \
    && addgroup -S -g 10001 kino \
    && adduser -S -D -H -u 10001 -G kino kino \
    && mkdir -p /data /sync \
    && chown 10001:10001 /data /sync \
    && chmod 700 /data /sync

COPY --from=server-build /out/kino /usr/local/bin/kino

ENV KINO_LISTEN_ADDR=0.0.0.0:8090 \
    KINO_POSTER_CACHE=/data/poster-cache \
    KINO_SUBTITLE_CACHE=/data/subtitle-cache \
    KINO_DATABASE=/data/kino.sqlite \
    KINO_TRANSCODE=auto \
    KINO_HWACCEL=auto

USER 10001:10001
EXPOSE 8090
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8090/api/v1/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/kino"]
