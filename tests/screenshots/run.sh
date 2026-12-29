#!/usr/bin/env bash
# Retakes every picture in screenshots/web and the copies in Website/assets (macOS, with
# Google Chrome). Build first with `make`, so the pictures show the current version.
#
#   tests/screenshots/run.sh
#
# It starts the engine and the console from ./bin on spare local ports with throwaway data,
# fills them with sample websites and traffic, takes the pictures and removes everything.
# The visitor countries come from a made-up database (mkgeo), not from real lookups.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
HERE="$ROOT/tests/screenshots"
# Unix socket paths are short, so the folder lives directly under /tmp.
WORK="$(mktemp -d /tmp/wabby-shots-XXXXXX)"
HTTP=18380 HTTPS=18743 CONSOLE=18390
PASSWORD="shots-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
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
[ -d "$ROOT/tests/web/node_modules/playwright-core" ] || (cd "$ROOT/tests/web" && npm ci --no-audit --no-fund)

mkdir -p "$WORK"/{engine,logs,run,sites,mounts,console,out}
# Go may live elsewhere (a build machine): a prebuilt bin/mkgeo is used when it is there.
if [ -x "$ROOT/bin/mkgeo" ]; then "$ROOT/bin/mkgeo" "$WORK/demo.mmdb"
else (cd "$ROOT" && go run ./tests/screenshots/mkgeo "$WORK/demo.mmdb"); fi
node "$HERE/backend.mjs" >"$WORK/backend.log" 2>&1 &
pids+=($!)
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

export SHOT_CONSOLE="http://127.0.0.1:$CONSOLE" SHOT_HTTP_PORT="$HTTP" SHOT_HTTPS_PORT="$HTTPS" SHOT_PASSWORD="$PASSWORD" SHOT_GEO="$WORK/demo.mmdb"
node "$HERE/seed.mjs"
# Three batches with a pause, then a minute for the statistics to be counted.
for n in 500 450 400; do node "$HERE/traffic.mjs" "$n"; sleep 20; done
sleep 70
node "$HERE/shoot.mjs" "$WORK/out"

node "$HERE/webp.mjs" "$WORK/out"            # screenshots/web and the copies in Website/assets
node "$ROOT/tests/screenshots/readme.mjs"   # the header and the cut pictures of the README
echo "Pictures retaken: $(find "$WORK/out" -name '*.png' | wc -l | tr -d ' ')"
