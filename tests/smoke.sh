#!/usr/bin/env bash
# Container smoke test. Starts both images with the project's own docker-compose.yaml (hardened
# flags, PUID/PGID, only the required .env) on spare local ports, then checks what a new user relies on.
#
#   tests/smoke.sh [engine-image] [console-image]      default: wabby-engine:local wabby-console:local
#
# Everything it creates has the compose project name "wabby-smoke" and is removed at the end.
set -euo pipefail

ENGINE_IMAGE="${1:-wabby-engine:local}"
CONSOLE_IMAGE="${2:-wabby-console:local}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d)"
PROJECT=wabby-smoke
HTTP=18180 HTTPS=18543 CONSOLE=18190
BASE="http://127.0.0.1:$CONSOLE"
PASSWORD="smoke-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"

compose() { docker compose -p "$PROJECT" -f "$WORK/docker-compose.yaml" "$@"; }
cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then compose logs --tail 40 || true; fi
    compose down -v >/dev/null 2>&1 || true
    rm -rf -- "$WORK"
    exit "$status"
}
trap cleanup EXIT
step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAILED: $*" >&2; exit 1; }
wait_for() { # wait_for <seconds> <command...>
    local n="$1"; shift
    for _ in $(seq "$n"); do if "$@" >/dev/null 2>&1; then return 0; fi; sleep 1; done
    fail "timed out waiting for: $*"
}

sed -e "s#ghcr.io/fahed-alhammadi/wabby-engine:latest#$ENGINE_IMAGE#" \
    -e "s#ghcr.io/fahed-alhammadi/wabby-console:latest#$CONSOLE_IMAGE#" \
    -e 's#container_name: wabby-#container_name: wabby-smoke-#' \
    -e "s#\"80:8080\"#\"127.0.0.1:$HTTP:8080\"#" \
    -e "s#\"443:8443\"#\"127.0.0.1:$HTTPS:8443\"#" \
    -e "s#\"443:8443/udp\"#\"127.0.0.1:$HTTPS:8443/udp\"#" \
    -e "s#\"8090:8080\"#\"127.0.0.1:$CONSOLE:8080\"#" \
    "$ROOT/docker-compose.yaml" > "$WORK/docker-compose.yaml"

step "The example password is refused"
cp "$ROOT/.env.example" "$WORK/.env"
compose up -d
wait_for 40 curl -fsS "$BASE/api/v1/system/state"
state="$(curl -fsS "$BASE/api/v1/system/state")"
grep -q '"setup"' <<<"$state" || fail "the console accepted the example password"

step "Start with a real password"
sed -i.bak "s|^WABBY_ADMIN_PASSWORD=.*|WABBY_ADMIN_PASSWORD=$PASSWORD|" "$WORK/.env" && rm -f "$WORK/.env.bak"
compose up -d
ready() { local s; s="$(curl -fsS "$BASE/api/v1/system/state")" && ! grep -q '"setup"' <<<"$s"; }
wait_for 40 ready
healthy() { [ "$(docker inspect --format '{{.State.Health.Status}}' "$1")" = healthy ]; }
wait_for 60 healthy wabby-smoke-engine
wait_for 60 healthy wabby-smoke-console

step "Both run as PUID:PGID with no capabilities"
for c in wabby-smoke-engine wabby-smoke-console; do
    st="$(docker exec "$c" cat /proc/1/status)"
    grep -Eq '^Uid:[[:space:]]+1000[[:space:]]' <<<"$st" || fail "$c does not run as user 1000"
    grep -Eq '^CapEff:[[:space:]]+0+$' <<<"$st" || fail "$c still has capabilities"
    grep -Eq '^NoNewPrivs:[[:space:]]+1' <<<"$st" || fail "$c runs without no-new-privileges"
done

step "Sign in over plain HTTP"
api() { # api <method> <path> [json]
    curl -fsS -b "$WORK/jar" -X "$1" -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -H "X-CSRF-Token: ${CSRF:-}" ${3:+-d "$3"} "$BASE/api/v1$2"
}
login="$(curl -fsS -c "$WORK/jar" -D "$WORK/headers" -H 'Content-Type: application/json' -H "Origin: $BASE" \
    -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" "$BASE/api/v1/auth/login")"
CSRF="$(printf '%s' "$login" | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')"
[ -n "$CSRF" ] || fail "sign-in returned no CSRF token"
if grep -Eqi '^set-cookie:.*; *secure' "$WORK/headers"; then fail "the cookie is marked Secure over HTTP"; fi
api GET /auth/me >/dev/null

step "Create a website, publish, serve it over HTTP and HTTPS"
api POST /sites '{"data":{"name":"Smoke","enabled":true,"type":"static","domains":["smoke.localhost"],"tls":{"enabled":true,"redirectHttp":false,"hsts":null},"certMode":"internal","acmeChallenge":"http-01","dnsProviderId":"","profileId":"balanced","accessPolicyId":"","accessLog":true,"allowEncodedSlashes":false,"notes":"","responseHeaders":{},"routes":[{"match":{"path":"/","pathType":"prefix"},"action":{"type":"static","static":{"root":"@managed","index":["index.html"],"compress":true}}}]}}' >/dev/null
published="$(api POST /config/publish '{"comment":"smoke test"}')"
grep -q '"status":"applied"' <<<"$published" || fail "publish was not applied"
served() { [ "$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: smoke.localhost' "http://127.0.0.1:$HTTP/")" = 200 ]; }
wait_for 20 served
https_ok() { [ "$(curl -sk -o /dev/null -w '%{http_code}' --resolve "smoke.localhost:$HTTPS:127.0.0.1" "https://smoke.localhost:$HTTPS/")" = 200 ]; }
wait_for 30 https_ok

step "The firewall blocks an attack"
code="$(curl -sk -o /dev/null -w '%{http_code}' --resolve "smoke.localhost:$HTTPS:127.0.0.1" "https://smoke.localhost:$HTTPS/?q=<script>alert(1)</script>")"
[ "$code" = 403 ] || fail "expected 403 for a script injection, got $code"

step "The engine keeps serving without the console, also after its own restart"
docker stop wabby-smoke-console >/dev/null
served || fail "the engine stopped serving when the console stopped"
docker restart wabby-smoke-engine >/dev/null
wait_for 30 served
docker start wabby-smoke-console >/dev/null
wait_for 60 healthy wabby-smoke-console

step "Password reset through docker exec"
NEW="reset-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
printf '%s\n' "$NEW" | docker exec -i wabby-smoke-console wabby-console reset-password admin >/dev/null
curl -fsS -o /dev/null -H 'Content-Type: application/json' -H "Origin: $BASE" \
    -d "{\"username\":\"admin\",\"password\":\"$NEW\"}" "$BASE/api/v1/auth/login" || fail "sign-in with the reset password failed"

printf '\nSmoke test passed.\n'
