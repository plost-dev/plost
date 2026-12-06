#!/bin/sh
# Full local verification for the Go single-user edition. Run before reporting a change as done.
set -eu
cd "$(dirname "$0")/.."
go vet ./...
go test ./...
go test -race ./...
CGO_ENABLED=0 go build -o /dev/null ./cmd/plost
# The Umami importer is its own module (PostgreSQL driver lives only there); its go.mod must stay tidy
# after the main module's dependencies change.
(cd cmd/plost-import-umami && go mod tidy -diff && go vet ./... && CGO_ENABLED=0 go build -o /dev/null .)
if command -v bun >/dev/null 2>&1; then
  [ -d frontend/node_modules ] || (cd frontend && bun install --frozen-lockfile)
  (cd frontend && bun run typecheck && bun run check:unused && bun run check:locales && bun run check:zh-tw && bun run check:icons)
else
  echo "verify: bun not found, frontend checks skipped" >&2
fi
echo "verify: all checks passed"
