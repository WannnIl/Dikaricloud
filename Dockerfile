# ==============================================================================
# Stage 1: Build Frontend SPA (React + TypeScript + Vite + Tailwind CSS)
# ==============================================================================
FROM node:22-alpine AS frontend-builder

WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY frontend/ ./
ENV NODE_OPTIONS="--max-old-space-size=1024"
RUN npm run build

# ==============================================================================
# Stage 2: Build Static Go Backend Binary (CGO-Free Pure Go SQLite WAL)
# ==============================================================================
FROM golang:1.27-alpine AS backend-builder

WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/dikaricloud ./cmd/server

RUN CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/dikaricloud-sync.exe ./cmd/dikaricloud-sync

# ==============================================================================
# Stage 3: Minimal Production Runtime (Alpine + Optional FFmpeg + Non-Root PUID/PGID)
# ==============================================================================
FROM alpine:3.25

RUN apk add --no-cache \
        ca-certificates \
        tzdata \
        ffmpeg \
        su-exec \
        shadow \
    && addgroup -g 1000 dikaricloud \
    && adduser -D -u 1000 -G dikaricloud -h /app dikaricloud \
    && mkdir -p /app/dist /config /data

WORKDIR /app

COPY --from=backend-builder /out/dikaricloud /app/dikaricloud
COPY --from=frontend-builder /src/frontend/dist /app/dist
COPY --from=backend-builder /out/dikaricloud-sync.exe /app/clients/dikaricloud-sync.exe
COPY deploy/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

RUN sed -i 's/\r$//' /usr/local/bin/docker-entrypoint.sh \
    && chmod +x /usr/local/bin/docker-entrypoint.sh /app/dikaricloud

ENV APP_ENV=production \
    HOST=0.0.0.0 \
    PORT=8080 \
    CONFIG_DIR=/config \
    DATA_DIR=/data \
    FRONTEND_DIST_DIR=/app/dist \
    PUID=1000 \
    PGID=1000 \
    TZ=Asia/Jakarta

VOLUME ["/config", "/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=120s --retries=3 \
    CMD ["/app/dikaricloud", "-healthcheck"]

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
