# Multi-stage Dockerfile for Plost single-user edition.
# Build from the self-hosted-go root directory:
#   docker build -f deploy/Dockerfile -t plost:local .

FROM oven/bun:1-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/bun.lock ./
RUN bun install --frozen-lockfile
COPY frontend/ ./
RUN bun run build

FROM golang:1.27-alpine AS backend
ARG PLOST_VERSION=0.1.0-dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=frontend /src/internal/plost/web ./internal/plost/web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${PLOST_VERSION}" -o /out/plost ./cmd/plost

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
  && addgroup -S plost && adduser -S plost -G plost \
  && mkdir -p /data /etc/plost && chown -R plost:plost /data /etc/plost
COPY --from=backend /out/plost /usr/local/bin/plost
USER plost
WORKDIR /data
EXPOSE 3101
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:3101/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/plost"]
CMD ["-listen", "0.0.0.0:3101", "-database", "sqlite", "-data", "/data", "-env-file", "/etc/plost/plost.env"]
