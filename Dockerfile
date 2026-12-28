# syntax=docker/dockerfile:1

FROM node:22-bookworm-slim AS web-build
WORKDIR /src/web
RUN npm install -g pnpm@10.34.10
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.25.5-bookworm AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-build /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/foundation ./cmd/foundation

FROM debian:bookworm-slim
ENV TZ=Asia/Shanghai \
    APP_PORT=16893 \
    LOG_DIR=/app/data/logs \
    UPLOAD_DIR=/app/data/uploads
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata curl gosu \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 10001 --create-home --shell /usr/sbin/nologin app
WORKDIR /app
COPY --from=go-build /out/foundation /app/foundation
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN sed -i 's/\r$//' /usr/local/bin/docker-entrypoint.sh \
    && chmod +x /usr/local/bin/docker-entrypoint.sh \
    && mkdir -p /app/data/logs /app/data/uploads \
    && chown -R app:app /app
EXPOSE 16893
VOLUME ["/app/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD curl -fsS http://127.0.0.1:16893/api/ready || exit 1
# Entrypoint starts as root only to fix bind-mounted /app/data ownership, then drops to uid 10001 via gosu.
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
