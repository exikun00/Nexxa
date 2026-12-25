# ============================================================================
# Stage 1: Build React + Vite + Tailwind SPA (runs natively on BUILDPLATFORM)
# Note: In CI/CD, pin base images by immutable digest (@sha256:<digest>) for
# fully reproducible builds (e.g. `docker buildx imagetools inspect <image>`).
# ============================================================================
FROM --platform=$BUILDPLATFORM node:22-alpine3.24 AS web-builder
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# ============================================================================
# Stage 2: Cross-compile Single Pure-Go Binary with Embedded SPA (CGO_ENABLED=0)
# Runs natively on BUILDPLATFORM to avoid slow/hanging QEMU emulation.
# ============================================================================
FROM --platform=$BUILDPLATFORM golang:1.26-alpine3.24 AS go-builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY docs/ ./docs/
COPY --from=web-builder /src/web/dist ./internal/embedfs/dist

ARG VERSION=v1.0.1
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/nexxa ./cmd/nexxa

# ============================================================================
# Stage 3: Minimal Non-Root Runtime Image
# ============================================================================
FROM alpine:3.24
LABEL org.opencontainers.image.title="Nexxa" \
      org.opencontainers.image.description="Servidor personal autoalojado para archivos y notas en Markdown" \
      org.opencontainers.image.authors="exikun00 <frankcedano64@gmail.com>" \
      org.opencontainers.image.url="https://github.com/exikun00/Nexxa" \
      org.opencontainers.image.source="https://github.com/exikun00/Nexxa" \
      org.opencontainers.image.licenses="MIT"

ARG INSTALL_MEDIA_TOOLS=false
RUN apk add --no-cache ca-certificates tzdata wget \
    && if [ "$INSTALL_MEDIA_TOOLS" = "true" ]; then \
         apk add --no-cache ffmpeg poppler-utils; \
       fi \
    && addgroup -g 1000 -S nexxa && adduser -u 1000 -S -G nexxa -h /data nexxa \
    && mkdir -p /data && chown -R nexxa:nexxa /data

COPY --from=go-builder /out/nexxa /usr/local/bin/nexxa

USER nexxa
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD sh -c 'HOST="${NEXXA_HOST:-127.0.0.1}"; [ "$HOST" = "0.0.0.0" ] || [ "$HOST" = "::" ] && HOST="127.0.0.1"; case "$HOST" in *:*) HOST="[$HOST]" ;; esac; wget -qO- "http://${HOST}:${NEXXA_PORT:-8080}/api/v1/health" >/dev/null 2>&1 || exit 1'

ENV NEXXA_DATA_DIR=/data
ENTRYPOINT ["/usr/local/bin/nexxa"]
