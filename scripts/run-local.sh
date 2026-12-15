#!/usr/bin/env bash
# Runs Wabby on this machine without Docker, for a look or for development.
# Data goes to ./.dev (git-ignored). Stop with Ctrl+C: both programs are stopped.
#
#   WABBY_ADMIN_PASSWORD='your own long password' scripts/run-local.sh
#
# The password is only needed the first time (it creates the administrator "admin").
#   Console   http://127.0.0.1:8090
#   Websites  http://127.0.0.1:8080 and https://127.0.0.1:8443
set -euo pipefail
cd "$(dirname "$0")/.."

DEV="$PWD/.dev"
mkdir -p "$DEV"/{engine,logs,run,console,sites,mounts} bin

if [ ! -f internal/manager/webui/dist/index.html ]; then
    (cd web && pnpm install --frozen-lockfile && pnpm build)
fi
go build -o bin/ ./cmd/...

if [ ! -f "$DEV/console/wabby.db" ] && [ -z "${WABBY_ADMIN_PASSWORD:-}" ]; then
    echo "First run: set WABBY_ADMIN_PASSWORD (12 characters or more) to create the administrator." >&2
    exit 64
fi
export WABBY_ADMIN_USERNAME="${WABBY_ADMIN_USERNAME:-admin}"

pids=()
stop() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; }
trap stop EXIT INT TERM

bin/wabby-engine -http 127.0.0.1:8080 -https 127.0.0.1:8443 -public-https-port 8443 \
    -state "$DEV/engine" -logs "$DEV/logs" -cache "$DEV/cache" -control "$DEV/run/control.sock" \
    -site-roots "$DEV/sites,$DEV/mounts" &
pids+=($!)
bin/wabby-console -addr 127.0.0.1:8090 -data "$DEV/console" -sites "$DEV/sites" -mounts "$DEV/mounts" \
    -control "$DEV/run/control.sock" -logs "$DEV/logs" -public-http-port 8080 -public-https-port 8443 &
pids+=($!)

echo "Console: http://127.0.0.1:8090   (Ctrl+C stops Wabby)"
wait
