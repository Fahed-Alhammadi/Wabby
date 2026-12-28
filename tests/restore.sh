#!/usr/bin/env bash
# Restore test: a server is set up again from nothing. Backups are made in 1.5.3, with the compose
# file of that time, and everything there is deleted. The new image then starts with nothing but
# ports 80 and 443, and a backup is put back at the server's IP address: one without a website for
# the console, and one with it.
#
#   tests/restore.sh [new image] [old image]     default: wabby:local, and 1.5.3
#
# Everything it creates has a compose project name that starts with "wabby-restore" and is removed at the end.
set -euo pipefail

NEW="${1:-wabby:local}"
OLD="${2:-ghcr.io/fahed-alhammadi/wabby:1.5.3}"
OLDNAME=wabby-restore-old NAME=wabby-restore
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d)"
OLDHTTP=18380 OLDHTTPS=18743 OLDCONSOLE=18390 HTTP=18480 HTTPS=18843
secret() { printf '%s-%s' "$1" "$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"; }
OLDPASS="$(secret old)" NEWPASS="$(secret new)" USERPASS="$(secret user)" PASSPHRASE="$(secret backup)"

old() { docker compose -p "$OLDNAME" -f "$WORK/old/docker-compose.yaml" "$@"; }
new() { docker compose -p "$NAME" -f "$WORK/new/docker-compose.yaml" "$@"; }
cleanup() {
    status=$?
    for c in old new; do
        [ -f "$WORK/$c/docker-compose.yaml" ] || continue
        if [ "$status" -ne 0 ]; then "$c" logs --tail 40 || true; fi
        "$c" down -v >/dev/null 2>&1 || true
    done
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
healthy() { [ "$(docker inspect --format '{{.State.Health.Status}}' "$1")" = healthy ]; }
prepare() { # prepare <folder> <compose file> <image> <container> <http> <https> <password>
    mkdir -p "$WORK/$1"
    sed -E -e "s#image: ghcr.io/fahed-alhammadi/wabby:.*#image: $3#" \
        -e "s#container_name: wabby\$#container_name: $4#" \
        -e "s#\"80:80\"#\"127.0.0.1:$5:80\"#" \
        -e "s#\"443:443\"#\"127.0.0.1:$6:443\"#" \
        -e "s#\"443:443/udp\"#\"127.0.0.1:$6:443/udp\"#" \
        "$2" > "$WORK/$1/docker-compose.yaml"
    grep -q "image: $3\$" "$WORK/$1/docker-compose.yaml" || fail "the image line in $2 was not found"
    if grep -Eq '"(80|443):' "$WORK/$1/docker-compose.yaml"; then fail "a port line in $2 was not replaced"; fi
    sed "s|^WABBY_ADMIN_PASSWORD=.*|WABBY_ADMIN_PASSWORD=$7|" "$ROOT/.env.example" > "$WORK/$1/.env"
}

# The console is opened at $BASE. HOSTS lets curl find the names that the test uses.
BASE="" CSRF=""
HOSTS=(--resolve "console.localhost:$HTTPS:127.0.0.1" --resolve "restore.localhost:$HTTPS:127.0.0.1" --resolve "restore.localhost:$OLDHTTPS:127.0.0.1")
login() { # login <name> <password>: prints the status, keeps the session on success
    curl -sk -m 10 "${HOSTS[@]}" -o "$WORK/login" -w '%{http_code}' -c "$WORK/jar" -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -d "{\"username\":\"$1\",\"password\":\"$2\"}" "$BASE/api/v1/auth/login" || true
}
sign_in() { # sign_in <name> <password>
    [ "$(login "$1" "$2")" = 200 ] || return 1
    CSRF="$(sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p' "$WORK/login")"
    [ -n "$CSRF" ]
}
api() { # api <method> <path> [curl arguments for the body]
    local method="$1" path="$2"; shift 2
    curl -fsSk "${HOSTS[@]}" -b "$WORK/jar" -X "$method" -H "Origin: $BASE" -H "X-CSRF-Token: $CSRF" "$@" "$BASE/api/v1$path"
}
json=(-H 'Content-Type: application/json' -d)
id_in() { sed -n 's/^{"kind":"[^"]*","id":"\([^"]*\)".*/\1/p'; }
publish() { grep -q '"status":"applied"' <<<"$(api POST /config/publish "${json[@]}" "{\"comment\":\"$1\"}")" || fail "publish was not applied: $1"; }
revision() { api GET /engine/status | sed -n 's/.*"revision":"\([^"]*\)".*/\1/p'; }
website() { # website <name> <domain> <type> <action>
    printf '{"data":{"name":"%s","enabled":true,"type":"%s","domains":["%s"],"tls":{"enabled":true,"redirectHttp":true,"hsts":null},"certMode":"internal","accessLog":true,"routes":[{"match":{"path":"/","pathType":"prefix"},"action":%s}]}}' "$1" "$3" "$2" "$4"
}
STATIC='{"type":"static","static":{"root":"@managed","index":["index.html"],"compress":true}}'
page() { curl -fsSk -m 5 "${HOSTS[@]}" "https://restore.localhost:$1/"; }
certificate() { openssl s_client -connect "127.0.0.1:$1" -servername restore.localhost </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256; }
at_address() { [ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$HTTP/api/healthz")" = "$1" ]; }

backup() { # backup <file>
    api POST /backups "${json[@]}" "{\"passphrase\":\"$PASSPHRASE\",\"note\":\"$1\",\"includeSites\":true}" >/dev/null
    written() { grep -q "\"note\":\"$1\"" <<<"$(api GET /backups)"; }
    wait_for 60 written "$1"
    # The newest is first in the list.
    api GET "/backups/$(api GET /backups | sed -n 's/^\[{"id":"\([^"]*\)".*/\1/p')/download" -o "$WORK/$1"
    [ "$(head -c 8 "$WORK/$1")" = WABBYBK1 ] || fail "the backup $1 was not downloaded"
}

step "The old server: $OLD"
prepare old "$ROOT/tests/compose-1.5.yaml" "$OLD" "$OLDNAME" "$OLDHTTP" "$OLDHTTPS" "$OLDPASS"
sed -i.bak "s#\"8090:8090\"#\"127.0.0.1:$OLDCONSOLE:8090\"#" "$WORK/old/docker-compose.yaml"
old up -d
wait_for 90 healthy "$OLDNAME"
docker exec "$OLDNAME" wabby version
BASE="http://127.0.0.1:$OLDCONSOLE"
sign_in admin "$OLDPASS" || fail "sign-in to the old version failed"
api POST /users "${json[@]}" "{\"username\":\"olivia\",\"role\":\"operator\",\"email\":\"olivia@example.com\",\"password\":\"$USERPASS\"}" >/dev/null
site="$(api POST /sites "${json[@]}" "$(website Restored restore.localhost static "$STATIC")" | id_in)"
[ -n "$site" ] || fail "the website was not created"
api PUT "/sites/$site/files/content?path=index.html" --data-binary "the page from the old server" >/dev/null
publish "the website"
old_page() { [ "$(page "$OLDHTTPS")" = "the page from the old server" ]; }
wait_for 40 old_page
wait_for 40 certificate "$OLDHTTPS"
certificate "$OLDHTTPS" > "$WORK/cert.before"
backup plain.wbk
plain_revision="$(revision)"
api POST /sites "${json[@]}" "$(website Console console.localhost console '{"type":"console","console":{}}')" >/dev/null
publish "the console"
backup console.wbk
console_revision="$(revision)"
[ "$plain_revision" != "$console_revision" ] || fail "both backups have the revision $plain_revision"
old down -v >/dev/null

# reinstall <backup> <its revision>: a new installation, and the backup put back in it.
reinstall() {
    step "A new installation with only ports 80 and 443: $NEW"
    new down -v >/dev/null 2>&1 || true
    new up -d
    wait_for 90 healthy "$NAME"
    if grep -q '^8090' <<<"$(docker port "$NAME")"; then fail "port 8090 is published"; fi
    BASE="http://127.0.0.1:$HTTP"
    wait_for 20 sign_in admin "$NEWPASS"
    sign_in admin "$NEWPASS" || fail "sign-in at the IP address failed"
    # As many revisions as in the backup: the same number must not pass for the same configuration.
    api POST /sites "${json[@]}" "$(website Fresh fresh.localhost static "$STATIC")" >/dev/null
    for _ in 1 2 3 4 5 6; do
        [ "$(revision)" != "$2" ] || break
        publish "before the restore"
    done
    [ "$(revision)" = "$2" ] || fail "the new installation is at $(revision), the backup at $2"
    restore "$1"
}

# restore <backup>: at $BASE, then everything must be as on the old server.
restore() {
    step "Restore $1"
    local id
    id="$(api POST /backups/upload -H 'Content-Type: application/octet-stream' --data-binary "@$WORK/$1" | sed -n 's/^{"id":"\([^"]*\)".*/\1/p')"
    [ -n "$id" ] || fail "the backup was not uploaded"
    grep -q '"sites":true' <<<"$(api POST "/backups/$id/verify" "${json[@]}" "{\"passphrase\":\"$PASSPHRASE\"}")" || fail "the backup cannot be verified"
    cp "$WORK/jar" "$WORK/jar.before"
    api POST "/backups/$id/restore" "${json[@]}" "{\"passphrase\":\"$PASSPHRASE\",\"confirm\":\"RESTORE\"}" >/dev/null
    BASE="http://127.0.0.1:$HTTP"
    wait_for 60 sign_in admin "$OLDPASS"

    step "The website, its file and its certificate are those of the old server"
    new_page() { [ "$(page "$HTTPS")" = "the page from the old server" ]; }
    wait_for 40 new_page
    certificate "$HTTPS" | cmp - "$WORK/cert.before" || fail "the certificate changed"
    fresh="$(curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Host: fresh.localhost' "http://127.0.0.1:$HTTP/")"
    [ "$fresh" = 404 ] || fail "the website of the new installation is still there: $fresh"

    step "The people are those of the old server, at the IP address"
    [ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' -b "$WORK/jar.before" "$BASE/api/v1/auth/me")" = 401 ] || fail "the sign-in from before the restore still counts"
    [ "$(login admin "$NEWPASS")" = 401 ] || fail "the password in the new .env still works"
    sign_in olivia "$USERPASS" || fail "the user cannot sign in"
    sign_in admin "$OLDPASS" || fail "the administrator cannot sign in"
    at_address 200 || fail "the console cannot be opened at the IP address"
}

prepare new "$ROOT/docker-compose.yaml" "$NEW" "$NAME" "$HTTP" "$HTTPS" "$NEWPASS"
sed -i.bak '/^ *- "8090:8090"/d' "$WORK/new/docker-compose.yaml"

reinstall plain.wbk "$plain_revision"
publish "after the restore"
new_page || fail "the website is gone after publishing"

reinstall console.wbk "$console_revision"
step "The first sign-in at the restored name of the console closes the IP address"
name="https://console.localhost:$HTTPS"
BASE="$name"
wait_for 30 sign_in admin "$OLDPASS"
wait_for 10 at_address 404
api GET /auth/me >/dev/null || fail "the session at the name does not work"
docker restart "$NAME" >/dev/null
wait_for 90 healthy "$NAME"
wait_for 40 new_page
at_address 404 || fail "the IP address is open again after a restart"
sign_in admin "$OLDPASS" || fail "the console cannot be opened at its name after a restart"

step "A backup without a name for the console opens the IP address again"
restore plain.wbk

printf '\nRestore test passed.\n'
