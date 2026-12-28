#!/usr/bin/env bash
# Update test. Starts a released image, makes settings, a website and a user in it, then starts the
# new image on the same volumes and checks that everything is still there and still works.
#
#   tests/update.sh [new image] [old image]      default: wabby:local, and the latest release
#
# Everything it creates has the compose project name "wabby-update" and is removed at the end.
set -euo pipefail

NEW="${1:-wabby:local}"
OLD="${2:-ghcr.io/fahed-alhammadi/wabby:latest}"
NAME=wabby-update
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d)"
HTTP=18280 HTTPS=18643 CONSOLE=18290
BASE="http://127.0.0.1:$CONSOLE"
PASSWORD="update-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
USERPASS="user-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"

compose() { docker compose -p "$NAME" -f "$WORK/docker-compose.yaml" "$@"; }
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
start() { # start <image>
    sed -e "s#ghcr.io/fahed-alhammadi/wabby:latest#$1#" \
        -e "s#container_name: wabby\$#container_name: $NAME#" \
        -e "s#\"80:80\"#\"127.0.0.1:$HTTP:80\"#" \
        -e "s#\"443:443\"#\"127.0.0.1:$HTTPS:443\"#" \
        -e "s#\"443:443/udp\"#\"127.0.0.1:$HTTPS:443/udp\"#" \
        -e "s#\"8090:8090\"#\"127.0.0.1:$CONSOLE:8090\"#" \
        "$ROOT/docker-compose.yaml" > "$WORK/docker-compose.yaml"
    grep -q "image: $1\$" "$WORK/docker-compose.yaml" || fail "the image line in docker-compose.yaml was not found"
    if grep -Eq '"(80|443|8090):' "$WORK/docker-compose.yaml"; then fail "a port line in docker-compose.yaml was not replaced"; fi
    compose up -d
    wait_for 90 healthy
}
healthy() { [ "$(docker inspect --format '{{.State.Health.Status}}' "$NAME")" = healthy ]; }
version() { docker exec "$NAME" wabby-entrypoint wabby version; }
sign_in() { # sign_in <name> <password>
    curl -fsS -c "$WORK/jar" -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -d "{\"username\":\"$1\",\"password\":\"$2\"}" "$BASE/api/v1/auth/login" | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p'
}
api() { # api <method> <path> [json]
    curl -fsS -b "$WORK/jar" -X "$1" -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -H "X-CSRF-Token: ${CSRF:-}" ${3:+-d "$3"} "$BASE/api/v1$2"
}
page() { curl -fsSk --resolve "update.localhost:$HTTPS:127.0.0.1" "https://update.localhost:$HTTPS/"; }
certificate() {
    openssl s_client -connect "127.0.0.1:$HTTPS" -servername update.localhost </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
}

# What a visitor gets without the name of a website: on port 80, on 443, and the console on its own
# port. The request id is different every time.
ways_in() {
    local h
    for h in "127.0.0.1:$HTTP" 127.0.0.1 192.168.1.20 '[::1]' localhost unknown.example; do
        for p in / /api/healthz /.well-known/acme-challenge/unknown-token; do
            echo "== http $h $p"
            curl -s -m 5 -w '%{http_code}\n' -H "Host: $h" "http://127.0.0.1:$HTTP$p" | grep -v '^Request ID: ' || true
        done
        echo "== https $h"
        curl -sk -m 5 -w '%{http_code}\n' -H "Host: $h" --resolve "update.localhost:$HTTPS:127.0.0.1" "https://update.localhost:$HTTPS/" | grep -v '^Request ID: ' || true
    done
    echo "== https without a name"
    curl -sk -m 5 -w '%{http_code} %{exitcode}\n' "https://127.0.0.1:$HTTPS/" | grep -v '^Request ID: ' || true
    echo "== console"
    curl -s -m 5 -w '%{http_code}\n' "$BASE/api/healthz"
}
access_mode() { docker exec "$NAME" wabby-entrypoint cat /data/console/access.json 2>/dev/null || echo none; }

cp "$ROOT/.env.example" "$WORK/.env"
sed -i.bak "s|^WABBY_ADMIN_PASSWORD=.*|WABBY_ADMIN_PASSWORD=$PASSWORD|" "$WORK/.env"

step "The old version: $OLD"
start "$OLD"
version
CSRF="$(sign_in admin "$PASSWORD")"
[ -n "$CSRF" ] || fail "sign-in to the old version failed"
api POST /users "{\"username\":\"olivia\",\"role\":\"operator\",\"email\":\"olivia@example.com\",\"password\":\"$USERPASS\"}" >/dev/null
api POST /sites '{"data":{"name":"Update","enabled":true,"type":"static","domains":["update.localhost"],"tls":{"enabled":true,"redirectHttp":false,"hsts":null},"certMode":"internal","acmeChallenge":"http-01","dnsProviderId":"","profileId":"balanced","accessPolicyId":"","accessLog":true,"allowEncodedSlashes":false,"notes":"","responseHeaders":{},"routes":[{"match":{"path":"/","pathType":"prefix"},"action":{"type":"static","static":{"root":"@managed","index":["index.html"],"compress":true}}}]}}' >/dev/null
grep -q '"status":"applied"' <<<"$(api POST /config/publish '{"comment":"before the update"}')" || fail "publish in the old version was not applied"
wait_for 40 page
wait_for 40 certificate
page > "$WORK/page.before"
certificate > "$WORK/cert.before"
[ -s "$WORK/page.before" ] && [ -s "$WORK/cert.before" ] || fail "the old version did not serve the website"
ways_in > "$WORK/ways.before"
mode="$(access_mode)"

step "The new version on the same data: $NEW"
start "$NEW"
version
wait_for 40 page

step "The website, its files and its certificate are the same"
page | cmp - "$WORK/page.before" || fail "the page changed"
certificate | cmp - "$WORK/cert.before" || fail "the certificate changed"

step "The ways in on ports 80, 443 and 8090 are the same, also after a restart"
if [ "$mode" = none ]; then
    # Made before 1.6: port 80 never led to the console, and the update must not change that.
    [ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$HTTP/api/healthz")" = 404 ] || fail "port 80 at the IP address does not answer 404"
    mode='{"mode":"off"}'
fi
same_ways_in() {
    [ "$(access_mode)" = "$mode" ] || fail "how the console is reached changed from $mode to $(access_mode)"
    # The console tells the engine within seconds after its start. Nothing may open then.
    sleep 5
    ways_in | diff "$WORK/ways.before" - || fail "a way in changed with the update"
}
same_ways_in
docker restart "$NAME" >/dev/null
wait_for 90 healthy
wait_for 40 page
same_ways_in

step "Users and settings are still there, and both people can sign in"
api GET /auth/me >/dev/null || fail "the sign-in from before the update does not count any more"
CSRF="$(sign_in olivia "$USERPASS")"
[ -n "$CSRF" ] || fail "the user cannot sign in after the update"
CSRF="$(sign_in admin "$PASSWORD")"
[ -n "$CSRF" ] || fail "the administrator cannot sign in after the update"
grep -q 'olivia@example.com' <<<"$(api GET /users)" || fail "the user is gone"
grep -q 'before the update' <<<"$(api GET /config/revisions)" || fail "the configuration history is gone"

step "Changing and publishing still works"
api POST /sites '{"data":{"name":"After","enabled":true,"type":"fixed","domains":["after.localhost"],"tls":{"enabled":false,"redirectHttp":false,"hsts":null},"certMode":"none","accessLog":true,"routes":[{"match":{"path":"/","pathType":"prefix"},"action":{"type":"fixed","fixed":{"status":200,"body":"after the update","contentType":"text/plain"}}}]}}' >/dev/null
grep -q '"status":"applied"' <<<"$(api POST /config/publish '{"comment":"after the update"}')" || fail "publish in the new version was not applied"
after() { grep -q 'after the update' <<<"$(curl -fsS -H 'Host: after.localhost' "http://127.0.0.1:$HTTP/")"; }
wait_for 20 after

printf '\nUpdate test passed.\n'
