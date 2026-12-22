#!/usr/bin/env bash
# Browser tests of the console. Starts the engine and the console from ./bin (build them first
# with `make`) on spare local ports with throwaway data, runs run.mjs, and removes everything.
#
#   tests/web/run.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
HERE="$ROOT/tests/web"
# Unix socket paths are short, so the folder lives directly under /tmp.
WORK="$(mktemp -d /tmp/wabby-web-XXXXXX)"
HTTP=18280 HTTPS=18643 CONSOLE=18290
PASSWORD="web-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
pids=()

cleanup() {
    status=$?
    for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done
    wait 2>/dev/null || true
    if [ "$status" -ne 0 ] && [ -f "$WORK/console.log" ]; then tail -n 30 "$WORK/console.log" || true; fi
    rm -rf -- "$WORK"
    exit "$status"
}
trap cleanup EXIT

[ -x "$ROOT/bin/wabby-engine" ] && [ -x "$ROOT/bin/wabby-console" ] || { echo "Build Wabby first: make" >&2; exit 1; }
[ -d "$HERE/node_modules/playwright-core" ] || (cd "$HERE" && npm ci --no-audit --no-fund)

mkdir -p "$WORK"/{engine,logs,run,sites,mounts,console}
"$ROOT/bin/wabby-engine" -http "127.0.0.1:$HTTP" -https "127.0.0.1:$HTTPS" -public-https-port "$HTTPS" \
    -state "$WORK/engine" -logs "$WORK/logs" -control "$WORK/run/control.sock" \
    -site-roots "$WORK/sites,$WORK/mounts" >"$WORK/engine.log" 2>&1 &
pids+=($!)
WABBY_ADMIN_USERNAME=admin WABBY_ADMIN_PASSWORD="$PASSWORD" "$ROOT/bin/wabby-console" -addr "127.0.0.1:$CONSOLE" \
    -data "$WORK/console" -sites "$WORK/sites" -mounts "$WORK/mounts" -control "$WORK/run/control.sock" -logs "$WORK/logs" \
    -public-http-port "$HTTP" -public-https-port "$HTTPS" >"$WORK/console.log" 2>&1 &
pids+=($!)

for _ in $(seq 40); do
    if curl -fsS -o /dev/null "http://127.0.0.1:$CONSOLE/api/healthz" 2>/dev/null; then break; fi
    sleep 0.5
done

cd "$HERE"
WABBY_WEB_BASE="http://127.0.0.1:$CONSOLE" WABBY_WEB_SITES="http://127.0.0.1:$HTTP" WABBY_WEB_HTTP_PORT="$HTTP" WABBY_WEB_HTTPS_PORT="$HTTPS" WABBY_WEB_SITES_DIR="$WORK/sites" \
    WABBY_WEB_PASSWORD="$PASSWORD" WABBY_WEB_SHOTS="${WABBY_WEB_SHOTS:-}" node run.mjs
