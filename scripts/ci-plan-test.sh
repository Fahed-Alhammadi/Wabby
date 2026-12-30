#!/usr/bin/env bash
# Tests scripts/ci-plan.sh, which decides what CI runs: a mistake there would skip tests and
# nobody would see it. Needs bash and git; GitHub's answers are faked. Usage: scripts/ci-plan-test.sh
set -euo pipefail

PLAN="$(cd "$(dirname "$0")" && pwd)/ci-plan.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
failed=0
# In the order go web browser containers audit.
ALL="true true true true true"
NOTHING="false false false false false"

expect() { # NAME WANT GOT
  if [ "$2" = "$3" ]; then echo "ok    $1"; else
    echo "FAIL  $1: want $2, got $3" >&2
    failed=1
  fi
}
values() { sed 's/.*=//' | tr '\n' ' ' | sed 's/ $//'; }

# --- which jobs a path needs
paths() { # WANT PATH...
  local want="$1"
  shift
  expect "$*" "$want" "$(printf '%s\n' "$@" | bash "$PLAN" --classify | values)"
}
paths "$NOTHING" README.md docs/adr/README.md Website/index.html screenshots/web/01.png .github/dependabot.yml \
  .github/ISSUE_TEMPLATE/config.yml tests/screenshots/shoot.mjs tests/screenshots/run.sh
paths "$NOTHING" .github/workflows/codeql.yaml
paths "true false false false false" internal/engine/engine_test.go README.md
paths "true false false false false" tests/screenshots/mkgeo/main.go
paths "false false true true false" tests/web/run.mjs
paths "false false false true false" tests/smoke.sh
paths "false false false true false" tests/update.sh
paths "false false false true false" tests/restore.sh tests/compose-1.5.yaml
paths "true false true true true" internal/engine/waf.go internal/engine/engine_test.go
paths "true false true true true" go.sum
paths "false true true true false" web/src/App.tsx docs/features.md
paths "false true true true true" web/pnpm-lock.yaml
paths "$ALL" web/src/App.tsx internal/engine/waf.go
for f in CHANGELOG.md LICENSE NOTICE legal.go Makefile docker/Dockerfile docker/entrypoint.sh .dockerignore docker-compose.yaml \
  .env.example scripts/run-local.sh scripts/ci-plan.sh .github/workflows/ci.yaml .github/workflows/container.yaml \
  internal/manager/rules.txt something-new.md new-folder/README.md 'odd "name".go'; do
  paths "$ALL" README.md "$f"
done

# --- what a change is compared with
mkdir "$WORK/bin" "$WORK/repo"
# The fake gh: FAKE_RUNS is the filtered answer, "error" is a failed call.
cat >"$WORK/bin/gh" <<'FAKE'
#!/usr/bin/env bash
if [ "$FAKE_RUNS" = error ]; then echo '{"message":"Server Error"}'; exit 1; fi
printf '%s\n' "$FAKE_RUNS"
FAKE
chmod +x "$WORK/bin/gh"
cd "$WORK/repo"
g() { git -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false "$@"; }
g init -q -b main .
commit() { # FILE
  mkdir -p "$(dirname "$1")"
  echo "$RANDOM $RANDOM" >>"$1"
  g add -A
  g commit -qm "$1"
  g rev-parse HEAD
}
run() { # NAME WANT EVENT, with FAKE_RUNS
  : >"$WORK/out"
  if PATH="$WORK/bin:$PATH" GITHUB_REPOSITORY=o/r GITHUB_EVENT_NAME="$3" GITHUB_OUTPUT="$WORK/out" \
    bash "$PLAN" >"$WORK/log" 2>&1; then
    expect "$1" "$2" "$(values <"$WORK/out")"
  else
    cat "$WORK/log" >&2
    expect "$1" "$2" "the script failed"
  fi
}
GO="true false true true true"
export FAKE_RUNS=""
A="$(commit internal/a.go)"
B="$(commit internal/a.go)"
commit README.md >/dev/null
OTHER=0123456789012345678901234567890123456789

FAKE_RUNS="$B" && run "a text after a passed commit" "$NOTHING" push
run "started by hand" "$ALL" workflow_dispatch
FAKE_RUNS="$A" && run "a text after a failed change makes up for it" "$GO" push
run "a pull request makes up for it too" "$GO" pull_request
FAKE_RUNS="$OTHER"$'\n'"$A" && run "a commit that is not in this history is passed over" "$GO" push
FAKE_RUNS="$OTHER" && run "no passed run in this history" "$ALL" push
FAKE_RUNS="" && run "no passed run" "$ALL" push
FAKE_RUNS=error && run "GitHub gives no answer" "$ALL" push
g mv internal/a.go docs-a.md
g commit -qm move
FAKE_RUNS="$(g rev-parse HEAD)"
mkdir docs && g mv docs-a.md docs/a.md
g commit -qm move
run "a file that moved counts where it was" "$ALL" push

[ "$failed" = 0 ] || { echo "ci-plan test failed" >&2; exit 1; }
echo "ci-plan test passed"
