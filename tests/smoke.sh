#!/usr/bin/env bash
# Container smoke test. Starts the image with the project's own docker-compose.yaml (hardened
# flags, PUID/PGID, only the required .env) on spare local ports, then checks what a new user relies on.
#
#   tests/smoke.sh [image]      default: wabby:local
#
# Everything it creates has the compose project name "wabby-smoke" and is removed at the end.
set -euo pipefail

IMAGE="${1:-wabby:local}"
NAME=wabby-smoke
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d)"
PROJECT=wabby-smoke
HTTP=18180 HTTPS=18543 CONSOLE=18190 CONSOLE2=18191 OLDHTTP=18181 OLDHTTPS=18544
BASE="http://127.0.0.1:$CONSOLE"
PASSWORD="smoke-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"

compose() { docker compose -p "$PROJECT" -f "$WORK/docker-compose.yaml" "$@"; }
cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then compose logs --tail 40 || true; fi
    compose down -v >/dev/null 2>&1 || true
    docker rm -fv "$NAME-secret" >/dev/null 2>&1 || true
    docker volume rm "$NAME-secret" >/dev/null 2>&1 || true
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

sed -e "s#ghcr.io/fahed-alhammadi/wabby:latest#$IMAGE#" \
    -e "s#container_name: wabby\$#container_name: $NAME#" \
    -e "s#\"80:80\"#\"127.0.0.1:$HTTP:80\"#" \
    -e "s#\"443:443\"#\"127.0.0.1:$HTTPS:443\"#" \
    -e "s#\"443:443/udp\"#\"127.0.0.1:$HTTPS:443/udp\"#" \
    -e "s#\"8090:8090\"#\"127.0.0.1:$CONSOLE:8090\"#" \
    "$ROOT/docker-compose.yaml" > "$WORK/docker-compose.yaml"
grep -q "image: $IMAGE\$" "$WORK/docker-compose.yaml" || fail "the image line in docker-compose.yaml was not found"
grep -q "container_name: $NAME\$" "$WORK/docker-compose.yaml" || fail "the container_name line was not found"
if grep -Eq '"(80|443|8090):' "$WORK/docker-compose.yaml"; then fail "a port line in docker-compose.yaml was not replaced"; fi
# Runs a command in the container as PUID:PGID, the way Wabby's own commands run.
inside() { docker exec "$NAME" wabby-entrypoint "$@"; }
# The process id of one of Wabby's two programs: the child of process 1 with that name. A plain
# pidof would also find the short-lived copies the health check starts.
child() {
    # shellcheck disable=SC2016 # the script is for the shell inside the container
    inside sh -c 'for p in $(cat /proc/1/task/*/children); do if [ "$(cat "/proc/$p/comm")" = "$1" ]; then echo "$p"; fi; done' sh "$1"
}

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
wait_for 60 healthy "$NAME"

step "Engine and console are separate processes, as PUID:PGID with no capabilities"
engine_pid="$(child wabby-engine)"
console_pid="$(child wabby-console)"
[ -n "$engine_pid" ] && [ -n "$console_pid" ] || fail "the engine or the console is not running"
for pid in 1 "$engine_pid" "$console_pid"; do
    st="$(inside cat "/proc/$pid/status")"
    grep -Eq '^Uid:[[:space:]]+1000[[:space:]]' <<<"$st" || fail "process $pid does not run as user 1000"
    grep -Eq '^CapEff:[[:space:]]+0+$' <<<"$st" || fail "process $pid still has capabilities"
    grep -Eq '^NoNewPrivs:[[:space:]]+1' <<<"$st" || fail "process $pid runs without no-new-privileges"
done
# The administrator's credentials are in no process environment: not the engine's, and not where
# the engine could read them (process 1, the console, a command started with docker exec).
for pid in 1 "$engine_pid" "$console_pid" exec; do
    if [ "$pid" = exec ]; then penv="$(inside env)"; else penv="$(inside sh -c "tr '\\0' '\\n' < /proc/$pid/environ")"; fi
    grep -q '^PUID=' <<<"$penv" || fail "could not read the environment of process $pid"
    if grep -q '^WABBY_ADMIN_' <<<"$penv"; then fail "the environment of process $pid holds the administrator's credentials"; fi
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

step "The country database comes with the image"
geo="$(api GET /settings/geoip)"
grep -q '"source":"builtin"' <<<"$geo" || fail "no built-in country database: $geo"
grep -q '"type":"DBIP-Country-Lite"' <<<"$geo" || fail "the built-in country database is not DB-IP Country Lite: $geo"

step "The firewall blocks an attack"
code="$(curl -sk -o /dev/null -w '%{http_code}' --resolve "smoke.localhost:$HTTPS:127.0.0.1" "https://smoke.localhost:$HTTPS/?q=<script>alert(1)</script>")"
[ "$code" = 403 ] || fail "expected 403 for a script injection, got $code"

step "The engine keeps serving while the console is down, and the console comes back"
inside kill -STOP "$console_pid"   # frozen: the console answers nothing
if curl -fsS -m 2 -o /dev/null "$BASE/api/healthz" 2>/dev/null; then fail "the console still answers while frozen"; fi
served || fail "the engine stopped serving while the console was frozen"
inside kill -KILL "$console_pid"
served || fail "the engine stopped serving when the console was ended"
console_back() { local p; p="$(child wabby-console)" && [ -n "$p" ] && [ "$p" != "$console_pid" ] && curl -fsS -o /dev/null "$BASE/api/healthz"; }
wait_for 30 console_back
[ "$(child wabby-engine)" = "$engine_pid" ] || fail "the engine was restarted along with the console"

step "Websites are served again after the container restarts"
docker restart "$NAME" >/dev/null
wait_for 30 served
wait_for 60 healthy "$NAME"

step "Password reset through docker exec"
NEW="reset-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
printf '%s\n' "$NEW" | docker exec -i "$NAME" wabby-console reset-password admin >/dev/null
curl -fsS -o /dev/null -H 'Content-Type: application/json' -H "Origin: $BASE" \
    -d "{\"username\":\"admin\",\"password\":\"$NEW\"}" "$BASE/api/v1/auth/login" || fail "sign-in with the reset password failed"

step "The administrator's password from a secret file (WABBY_ADMIN_PASSWORD_FILE)"
compose down -v >/dev/null
hardened=(--security-opt no-new-privileges:true --cap-drop ALL --cap-add CHOWN --cap-add SETUID --cap-add SETGID)
SECRET="secret-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
# The file is written into a volume as root, readable by root only, like a Docker secret.
docker volume create "$NAME-secret" >/dev/null
printf '%s\n' "$SECRET" | docker run --rm -i -v "$NAME-secret:/run/secrets" --entrypoint sh "$IMAGE" \
    -c 'umask 077 && cat > /run/secrets/admin_password'
set +e
docker run --rm "${hardened[@]}" -v "$NAME-secret:/run/secrets:ro" -e WABBY_ADMIN_PASSWORD=x \
    -e WABBY_ADMIN_PASSWORD_FILE=/run/secrets/admin_password "$IMAGE" >/dev/null 2>&1
both=$?
docker run --rm "${hardened[@]}" -e WABBY_ADMIN_PASSWORD_FILE=/run/secrets/missing "$IMAGE" >/dev/null 2>&1
missing=$?
set -e
[ "$both" = 64 ] || fail "a password and a password file together were not refused (exit $both)"
[ "$missing" = 1 ] || fail "a password file that does not exist was not refused (exit $missing)"
# This container also maps the ports of releases before 0.2.7 (8080, 8443): they must be closed, checked further down.
docker run -d --name "$NAME-secret" "${hardened[@]}" -p "127.0.0.1:$CONSOLE2:8090" \
    -p "127.0.0.1:$OLDHTTP:8080" -p "127.0.0.1:$OLDHTTPS:8443" -v "$NAME-secret:/run/secrets:ro" \
    -e PUID=1000 -e PGID=1000 -e WABBY_ADMIN_USERNAME=admin \
    -e WABBY_ADMIN_PASSWORD_FILE=/run/secrets/admin_password "$IMAGE" >/dev/null
BASE2="http://127.0.0.1:$CONSOLE2"
ready2() { local s; s="$(curl -fsS "$BASE2/api/v1/system/state")" && ! grep -q '"setup"' <<<"$s"; }
wait_for 40 ready2
curl -fsS -o /dev/null -H 'Content-Type: application/json' -H "Origin: $BASE2" \
    -d "{\"username\":\"admin\",\"password\":\"$SECRET\"}" "$BASE2/api/v1/auth/login" || fail "sign-in with the password from the file failed"
penv="$(docker exec "$NAME-secret" wabby-entrypoint sh -c "tr '\\0' '\\n' < /proc/1/environ")"
grep -q '^PUID=' <<<"$penv" || fail "could not read the environment of process 1"
if grep -q '^WABBY_ADMIN_' <<<"$penv"; then
    fail "process 1 still has the administrator's credentials or the file path in its environment"
fi

step "The ports of releases before 0.2.7 (8080 and 8443) are closed"
if curl -sS -m 5 -o /dev/null "http://127.0.0.1:$OLDHTTP/" 2>/dev/null; then fail "the engine still answers on the old HTTP port 8080"; fi
listening="$(docker exec "$NAME-secret" wabby-entrypoint sh -c "cat /proc/net/tcp /proc/net/tcp6 2>/dev/null" | awk '$4 == "0A" {print $2}')"
if grep -qiE ':(1F90|20FB)$' <<<"$listening"; then fail "something in the container still listens on 8080 or 8443"; fi
grep -qiE ':0050$' <<<"$listening" || fail "could not read the listening ports of the container: $listening"

printf '\nSmoke test passed.\n'
