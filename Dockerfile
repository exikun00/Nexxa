# ============================================================================
# Stage 1: Build React + Vite + Tailwind SPA
# ============================================================================
FROM node:22-alpine AS web-builder
WORKDIR /src/web

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
RUN npm run build

# ============================================================================
# Stage 2: Build Single Pure-Go Binary with Embedded SPA (CGO_ENABLED=0)
# ============================================================================
FROM golang:1.26-alpine AS go-builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY docs/ ./docs/
COPY --from=web-builder /src/web/dist ./internal/embedfs/dist

ARG VERSION=v1.0.0
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/nexxa ./cmd/nexxa

# ============================================================================
# Stage 3: Minimal Non-Root Runtime Image
# ============================================================================
FROM alpine:3.21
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
    && addgroup -S nexxa && adduser -S -G nexxa nexxa \
    && mkdir -p /data && chown -R nexxa:nexxa /data

COPY --from=go-builder /out/nexxa /usr/local/bin/nexxa

USER nexxa
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${NEXXA_PORT:-8080}/api/v1/health" >/dev/null 2>&1 || wget -qO- "http://[::1]:${NEXXA_PORT:-8080}/api/v1/health" >/dev/null 2>&1 || exit 1

ENV NEXXA_DATA_DIR=/data
ENTRYPOINT ["/usr/local/bin/nexxa"]
