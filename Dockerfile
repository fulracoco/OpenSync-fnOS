# syntax=docker/dockerfile:1

# Stage 1: Build React + Semi Design SPA into internal/webui/dist
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder

WORKDIR /src

COPY web/package.json web/package-lock.json* ./web/
RUN cd web && if [ -f package-lock.json ]; then npm ci; else npm install; fi

COPY CHANGELOG.md ./
COPY docs/ ./docs/
COPY web/ ./web/
RUN cd web && npm run build

# Stage 2: Build static Go binary
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=
ARG COMMIT=docker
ARG BUILD_TIME=

WORKDIR /src

COPY go.mod go.sum ./
COPY third_party/ ./third_party/
RUN go mod download

COPY VERSION ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-builder /src/internal/webui/dist ./internal/webui/dist

RUN set -eu; \
    APP_VERSION="${VERSION}"; \
    if [ -z "${APP_VERSION}" ] && [ -f VERSION ]; then \
        APP_VERSION="$(tr -d '[:space:]' < VERSION)"; \
    fi; \
    if [ -z "${APP_VERSION}" ]; then \
        APP_VERSION="0.1.0-docker"; \
    fi; \
    APP_BUILD_TIME="${BUILD_TIME}"; \
    if [ -z "${APP_BUILD_TIME}" ]; then \
        APP_BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; \
    fi; \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build \
        -trimpath \
        -ldflags "-s -w -X github.com/chenbin3625/OpenSync-fnOS/internal/config.Version=${APP_VERSION} -X github.com/chenbin3625/OpenSync-fnOS/internal/config.Commit=${COMMIT} -X github.com/chenbin3625/OpenSync-fnOS/internal/config.BuildTime=${APP_BUILD_TIME}" \
        -o /out/opensync \
        ./cmd/opensync

# Stage 3: Minimal Linux runtime image
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && mkdir -p /data/var /data/etc /sync

COPY --from=go-builder /out/opensync /usr/local/bin/opensync

ENV OPENSYNC_STANDALONE=true \
    OPENSYNC_PORT=8080 \
    OPENSYNC_DATA_DIR=/data/var \
    OPENSYNC_ETC_DIR=/data/etc \
    OPENSYNC_FOLDERS=/sync \
    RCLONE_CONFIG=/dev/null \
    TZ=Asia/Shanghai

EXPOSE 8080

VOLUME ["/data/var", "/data/etc", "/sync"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD sh -c 'port="${OPENSYNC_PORT:-8080}"; if [ -n "${OPENSYNC_LISTEN:-}" ]; then port="${OPENSYNC_LISTEN##*:}"; fi; wget -qO- "http://127.0.0.1:${port}/healthz" >/dev/null 2>&1 || exit 1'

ENTRYPOINT ["/usr/local/bin/opensync"]
