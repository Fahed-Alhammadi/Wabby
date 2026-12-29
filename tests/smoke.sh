#!/usr/bin/env bash
# Container smoke test. Starts the image with the project's own docker-compose.yaml (hardened
# flags, PUID/PGID, only the required .env) on spare local ports, then checks what a new user relies on.
# The console is used on port 80, and at its own name once that has closed the IP address. Only the
# last steps turn the optional line for port 8090 on.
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
BASE="http://127.0.0.1:$HTTP" # where the console is opened
NAMES=(--resolve "console.localhost:$HTTPS:127.0.0.1") # lets curl find the console's own name
PASSWORD="smoke-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"

compose() { docker compose -p "$PROJECT" -f "$WORK/docker-compose.yaml" "$@"; }
cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then compose logs --tail 40 || true; fi
    docker rm -fv "$NAME-proxy" >/dev/null 2>&1 || true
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
    "$ROOT/docker-compose.yaml" > "$WORK/docker-compose.yaml"
grep -q "image: $IMAGE\$" "$WORK/docker-compose.yaml" || fail "the image line in docker-compose.yaml was not found"
grep -q "container_name: $NAME\$" "$WORK/docker-compose.yaml" || fail "the container_name line was not found"
if grep -Eq '^ *- "(80|443|8090):' "$WORK/docker-compose.yaml"; then fail "a port line in docker-compose.yaml was not replaced"; fi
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

step "Sign in over plain HTTP at the IP address, on port 80 alone"
if grep -q '^8090' <<<"$(docker port "$NAME")"; then fail "port 8090 is published"; fi
api() { # api <method> <path> [json]
    curl -fsSk "${NAMES[@]}" -b "$WORK/jar" -X "$1" -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -H "X-CSRF-Token: ${CSRF:-}" ${3:+-d "$3"} "$BASE/api/v1$2"
}
login="$(curl -fsS -c "$WORK/jar" -D "$WORK/headers" -H 'Content-Type: application/json' -H "Origin: $BASE" \
    -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" "$BASE/api/v1/auth/login")"
CSRF="$(printf '%s' "$login" | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')"
[ -n "$CSRF" ] || fail "sign-in returned no CSRF token"
if grep -Eqi '^set-cookie:.*; *secure' "$WORK/headers"; then fail "the cookie is marked Secure over HTTP"; fi
api GET /auth/me >/dev/null

step "Port 80 leads to the console only at the IP address, and believes no forged header"
# The status of a path on port 80 for a Host header; the answer is kept in $WORK/port80.
port80() { curl -s -m 5 -o "$WORK/port80" -w '%{http_code}' -H "Host: $1" "http://127.0.0.1:$HTTP${2:-/api/healthz}" || true; }
answers() { [ "$(port80 "$1")" = "$2" ]; }
signed_in() { # on port 80; what the browser claims about itself must not count
    curl -fsS -m 5 -o /dev/null -c "$WORK/jar80" -H 'Content-Type: application/json' -H "Origin: http://127.0.0.1:$HTTP" \
        -H 'X-Real-IP: 203.0.113.66' -H 'X-Forwarded-For: 203.0.113.66' -H 'X-Forwarded-Proto: https' \
        -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" "http://127.0.0.1:$HTTP/api/v1/auth/login"
}
wait_for 20 answers 127.0.0.1 200
signed_in || fail "sign-in at the IP address on port 80 failed"
sessions="$(curl -fsS -b "$WORK/jar80" "http://127.0.0.1:$HTTP/api/v1/auth/sessions")"
if grep -q '203.0.113.66' <<<"$sessions"; then fail "the console believed a forged address: $sessions"; fi
[ "$(port80 unknown.example /)" = 404 ] || fail "an unknown name on port 80 does not get 404"
[ "$(port80 127.0.0.1 /.well-known/acme-challenge/unknown-token)" = 404 ] || fail "a certificate check reached the console"
[ "$(curl -sk -o /dev/null -w '%{http_code}' "https://127.0.0.1:$HTTPS/")" != 200 ] || fail "the console answers at the IP address over HTTPS"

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

step "An engine that keeps failing: port 80 leads to the console, and goes back to the websites"
# Another program takes port 443, so every new start of the engine fails until it is gone.
# shellcheck disable=SC2016 # the script is for the shell inside the container
docker exec -d "$NAME" wabby-entrypoint sh -c 'touch /tmp/blocked; while [ -e /tmp/blocked ]; do nc -lk -p 443 -e true; sleep 0.05; done'
wait_for 10 inside test -e /tmp/blocked
console_pid="$(child wabby-console)"
inside sh -c 'cd /data/console; mkdir kept; mv access.json access-new kept/'
inside kill -KILL "$engine_pid"
# shellcheck disable=SC2016
rescue() { local p; p="$(inside sh -c 'for p in $(cat /proc/1/task/*/children); do if tr "\0" " " < "/proc/$p/cmdline" | grep -q "wabby-console rescue"; then echo "$p"; fi; done')" && [ -n "$p" ]; }
wait_for 60 rescue
# Without the file that says so (every install made before 1.6) nothing leads to the console.
wait_for 20 answers 127.0.0.1 503
if inside wabby healthcheck >/dev/null 2>&1; then fail "the health check passes without the engine"; fi
# The command that opens the console for a while works also there.
docker exec "$NAME" wabby console open >/dev/null || fail "wabby console open failed while the engine is down"
wait_for 45 signed_in
wait_for 45 answers smoke.localhost 503 # a website's name never leads to the console
docker exec "$NAME" wabby console close >/dev/null
wait_for 45 answers 127.0.0.1 503
inside sh -c 'cd /data/console; mv kept/* .; rmdir kept' # back to a new installation
wait_for 60 answers 127.0.0.1 200
wait_for 45 answers smoke.localhost 503 # a website's name never leads to the console
wait_for 45 signed_in
# An address that an IP rule blocks for every website is blocked here too.
inside sh -c 'cd /data/engine; [ ! -e iprules.json ] || mv iprules.json iprules.kept; echo "[{\"cidr\":\"0.0.0.0/0\",\"action\":\"deny\"}]" > iprules.json'
wait_for 60 answers 127.0.0.1 503
inside sh -c 'cd /data/engine; rm iprules.json; [ ! -e iprules.kept ] || mv iprules.kept iprules.json'
wait_for 60 answers 127.0.0.1 200
# A frozen console with a request waiting for it must not keep the port from the engine.
inside kill -STOP "$console_pid"
wait_for 60 rescue
curl -s -m 60 -o /dev/null "http://127.0.0.1:$HTTP/" &
waiting=$!
# shellcheck disable=SC2016
inside sh -c 'rm /tmp/blocked; kill $(pidof nc)'
wait_for 60 served
if rescue; then fail "the rescue still runs next to the engine"; fi
inside kill -CONT "$console_pid"
wait_for 30 answers 127.0.0.1 200 # now through the engine again
[ "$(port80 unknown.example)" = 404 ] || fail "an unknown name does not get 404 with the engine running"
wait "$waiting" || true
wait_for 30 inside wabby healthcheck

step "A saved configuration that stops the engine: start without the websites, then an earlier revision"
good="$(api GET /config/status | sed -n 's/.*"active":{"id":\([0-9]*\),.*/\1/p')"
[ -n "$good" ] || fail "cannot read the active revision"
api POST /config/publish '{"comment":"the last one"}' >/dev/null
# Nothing can read a file of this size into memory, so the engine really crashes over its saved configuration.
inside sh -c 'truncate -s 4611686018427387904 /dev/shm/huge && ln -sf /dev/shm/huge /data/engine/snapshot.json'
inside kill -KILL "$(child wabby-engine)"
wait_for 60 rescue
api80() { # api80 <method> <path>: on port 80 alone, with a sign-in of its own
    curl -fsS -m 10 -b "$WORK/jar80" -X "$1" -H 'Content-Type: application/json' -H "Origin: http://127.0.0.1:$HTTP" \
        -H "X-CSRF-Token: $(sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p' <<<"$(curl -fsS -m 5 -b "$WORK/jar80" "http://127.0.0.1:$HTTP/api/v1/auth/me")")" \
        -d '{}' "http://127.0.0.1:$HTTP/api/v1$2"
}
wait_for 45 signed_in
ask_without() { api80 POST /engine/start-without-websites; } # again while the rescue makes room for a try of the engine
wait_for 45 ask_without
off() { grep -q '"withoutWebsites":true' <<<"$(curl -fsS -m 5 -b "$WORK/jar80" "http://127.0.0.1:$HTTP/api/v1/engine/status")"; }
wait_for 60 off
sleep 8 # the console looks at the engine every 3 seconds, and must not send what stopped it
off || fail "the console sent the configuration by itself"
[ "$(port80 smoke.localhost /)" = 404 ] || fail "a website answers although the engine runs without them"
api80 POST "/config/revisions/$good/rollback" >/dev/null || fail "going back to an earlier revision failed"
wait_for 10 served
wait_for 30 https_ok
inside sh -c 'rm /dev/shm/huge; test ! -L /data/engine/snapshot.json' || fail "the engine did not save the earlier revision"
inside kill -KILL "$(child wabby-engine)" # an ordinary crash: the websites come back by themselves
wait_for 60 served

step "Websites are served again after the container restarts"
docker restart "$NAME" >/dev/null
wait_for 30 served
wait_for 60 healthy "$NAME"
wait_for 20 answers 127.0.0.1 200 # nobody has signed in at a name of the console yet

step "The first sign-in at the console's own name closes the IP address"
api POST /sites '{"data":{"name":"Console","enabled":true,"type":"console","domains":["console.localhost"],"tls":{"enabled":true,"redirectHttp":true,"hsts":null},"certMode":"internal","accessLog":true,"routes":[{"match":{"path":"/","pathType":"prefix"},"action":{"type":"console","console":{}}}]}}' >"$WORK/site"
site="$(sed -n 's/^{"kind":"[^"]*","id":"\([^"]*\)".*/\1/p' "$WORK/site")"
[ -n "$site" ] || fail "the website for the console was not created"
api POST /config/publish '{}' >/dev/null
named_in() {
    curl -fsSk -m 5 -o "$WORK/named" -c "$WORK/jar" "${NAMES[@]}" -H 'Content-Type: application/json' -H "Origin: https://console.localhost:$HTTPS" \
        -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" "https://console.localhost:$HTTPS/api/v1/auth/login"
}
address_test() { api POST /console-access/test '{"name":"console.localhost"}' >"$WORK/address" && grep -q '"works":true' "$WORK/address"; }
wait_for 30 address_test
answers 127.0.0.1 200 || fail "the IP address closed before anybody signed in at the name"
wait_for 30 named_in
wait_for 10 answers 127.0.0.1 404
BASE="https://console.localhost:$HTTPS" # the only way in from here on
CSRF="$(sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p' "$WORK/named")"
api GET /auth/me >/dev/null || fail "the session at the console's own name does not work"
if curl -fsS -m 5 -o /dev/null -b "$WORK/jar80" "http://127.0.0.1:$HTTP/api/v1/auth/me" 2>/dev/null; then fail "the old session still works at the closed IP address"; fi
if grep -qi console "$WORK/port80"; then fail "the closed IP address tells of the console: $(cat "$WORK/port80")"; fi
to="$(curl -s -m 5 -o /dev/null -w '%{http_code} %{redirect_url}' -H 'Host: console.localhost' "http://127.0.0.1:$HTTP/login")"
[ "$to" = "308 https://console.localhost/login" ] || fail "http at the console's name does not lead to https: $to"
docker exec "$NAME" wabby console open >/dev/null
wait_for 10 signed_in
docker exec "$NAME" wabby console close >/dev/null
wait_for 10 answers 127.0.0.1 404 # the way back in changed nothing
api PUT /console-access '{"keepOpen":true}' >/dev/null
wait_for 10 answers 127.0.0.1 200
docker restart "$NAME" >/dev/null
wait_for 60 healthy "$NAME"
wait_for 20 answers 127.0.0.1 200
api PUT /console-access '{"keepOpen":false}' >/dev/null
wait_for 10 answers 127.0.0.1 404
docker restart "$NAME" >/dev/null
wait_for 60 healthy "$NAME"
answers 127.0.0.1 404 || fail "the IP address is open again after a restart"
api DELETE "/sites/$site" >/dev/null
grep -q 'console.localhost' <<<"$(api GET /config/warnings)" || fail "no warning that the console loses its name"
api POST /config/publish '{}' >/dev/null
wait_for 10 answers 127.0.0.1 200 # nobody is locked out

step "The optional line for port 8090 in docker-compose.yaml"
sed -i.bak "s|^\( *\)# - \"8090:8090\"|\1- \"127.0.0.1:$CONSOLE:8090\"|" "$WORK/docker-compose.yaml"
grep -q "^ *- \"127.0.0.1:$CONSOLE:8090\"" "$WORK/docker-compose.yaml" || fail "the line for port 8090 was not found"
compose up -d
wait_for 60 healthy "$NAME"
BASE="http://127.0.0.1:$CONSOLE"
sign_in() {
    CSRF="$(curl -fsS -m 5 -c "$WORK/jar" -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" "$BASE/api/v1/auth/login" | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')"
    [ -n "$CSRF" ]
}
sign_in || fail "sign-in on port 8090 failed"
api GET /auth/me >/dev/null || fail "the console does not work on port 8090"

step "Only trusted networks can open the console"
# Docker shows the gateway of its network instead of this script's address, so nothing can be saved from here.
said="$(curl -s -m 5 -b "$WORK/jar" -X PUT -H 'Content-Type: application/json' -H "Origin: $BASE" -H "X-CSRF-Token: $CSRF" \
    -d '{"networks":["0.0.0.0/1","128.0.0.0/1"]}' "$BASE/api/v1/console-access")"
grep -q 'gateway' <<<"$said" || fail "a list of networks was not refused although the address is hidden: $said"
subnet="$(docker network inspect -f '{{(index .IPAM.Config 0).Subnet}}' "${PROJECT}_default")"
# Another container is the proxy, entered by its own address.
docker run -d --name "$NAME-proxy" --network "${PROJECT}_default" --entrypoint sleep "$IMAGE" 3600 >/dev/null
proxy="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$NAME-proxy")"
inside sh -c "echo '{\"mode\":\"setup\",\"networks\":[\"$subnet\"],\"proxies\":[{\"ranges\":[\"$proxy/32\"]}]}' > /data/console/access.json"
docker restart "$NAME" >/dev/null
wait_for 60 healthy "$NAME" # the health check is not subject to the list
wait_for 20 answers 127.0.0.1 200
for path in / /api/v1/system/state; do
    [ "$(port80 127.0.0.1 "$path")" = 403 ] || fail "$path at the IP address is open to the gateway, which is in the list"
    grep -q 'wabby console open' "$WORK/port80" || fail "the refusal does not say how to get in: $(cat "$WORK/port80")"
    [ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' "$BASE$path")" = 403 ] || fail "$path on the console's own port is open to the gateway"
done
address="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$NAME")"
# The gateway is no trusted proxy, so it may not say that the visitor is somebody of the list.
said="$(curl -s -m 5 -o /dev/null -w '%{http_code}' -H "X-Forwarded-For: ${address%.*}.200" "http://127.0.0.1:$HTTP/api/v1/system/state")"
[ "$said" = 403 ] || fail "somebody behind the gateway wrote an address into a header and got $said"
# The other container may say who the visitor is, so on port 80 it must.
other() { docker exec "$NAME-proxy" wget -q -T 5 -O - "$@" 2>/dev/null || true; }
grep -q '"version"' <<<"$(other "http://$address:8090/api/v1/system/state")" || fail "a trusted network cannot open the console on its own port"
grep -q '"version"' <<<"$(other --header "X-Forwarded-For: ${address%.*}.200" "http://$address/api/v1/system/state")" || fail "a visitor in a trusted network cannot open the console through a proxy"
for hdr in "X-Forwarded-For: 203.0.113.9" "X-Forwarded-For: $(printf '<%.0s' {1..1500}), 203.0.113.9" "X-Other: x"; do
    ! grep -q '"version"' <<<"$(other --header "$hdr" "http://$address/api/v1/system/state")" || fail "somebody whom the proxy does not place in a trusted network got in: $hdr"
done
docker rm -fv "$NAME-proxy" >/dev/null
docker exec "$NAME" wabby console open >/dev/null
wait_for 10 signed_in
api PUT /console-access '{"networks":[]}' >/dev/null
docker exec "$NAME" wabby console close >/dev/null
sleep 2
signed_in || fail "the console is not open to everyone again"

step "Locked out in every way: wabby console open leads back to the sign-in page"
inside sh -c 'echo "{\"mode\":\"off\"}" > /data/console/access.json' # an install that keeps the console away from port 80
docker restart "$NAME" >/dev/null
wait_for 60 healthy "$NAME"
wait_for 20 answers 127.0.0.1 404
locked() {
    [ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H "Origin: $BASE" \
        -d '{"username":"admin","password":"a wrong password"}' "$BASE/api/v1/auth/login")" = 429 ]
}
wait_for 30 locked
rule="$(api POST /ip-rules '{"data":{"cidr":"0.0.0.0/0","action":"deny","drop":true,"reason":"smoke test"}}' | sed -n 's/^{"kind":"[^"]*","id":"\([^"]*\)".*/\1/p')"
[ -n "$rule" ] || fail "the IP rule was not created"
wait_for 20 answers smoke.localhost 000 # no answer at all
answers 127.0.0.1 000 || fail "the drop rule does not hold at the IP address"
said="$(docker exec "$NAME" wabby console open)"
grep -q 'http://SERVER-IP$' <<<"$said" || fail "wabby console open does not say what to open: $said"
grep -Eq 'for 30 minutes, until [0-9]{2}:[0-9]{2} ' <<<"$said" || fail "wabby console open does not say until when: $said"
wait_for 10 signed_in
answers smoke.localhost 000 || fail "a website answers a blocked address while the console is open for a while"
if https_ok; then fail "a website answers a blocked address over HTTPS while the console is open for a while"; fi
docker exec "$NAME" wabby console close >/dev/null
wait_for 5 answers 127.0.0.1 000
api DELETE "/ip-rules/$rule" >/dev/null
wait_for 20 served
answers 127.0.0.1 404 || fail "the IP address still leads to the console"

step "Password reset through docker exec"
NEW="reset-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
printf '%s\n' "$NEW" | docker exec -i "$NAME" wabby-console reset-password admin >/dev/null
curl -fsS -o /dev/null -H 'Content-Type: application/json' -H "Origin: $BASE" \
    -d "{\"username\":\"admin\",\"password\":\"$NEW\"}" "$BASE/api/v1/auth/login" || fail "sign-in with the reset password failed"
PASSWORD="$NEW"
docker exec "$NAME" wabby console open >/dev/null
wait_for 10 signed_in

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
