#!/usr/bin/env bash
# Tests scripts/ci-plan.sh, which decides what CI runs: a mistake there would skip tests and
# nobody would see it. Needs bash and git; GitHub's answers are faked. Usage: scripts/ci-plan-test.sh
set -euo pipefail

PLAN="$(cd "$(dirname "$0")" && pwd)/ci-plan.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
failed=0
# In the order go browser containers audit candidate.
ALL="true true true true false"
CANDIDATE="true true true true true"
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
# What starts no run at all must also be nothing to the plan.
mapfile -t ignored < <(sed -n '/paths-ignore: &others/,/^  [a-z]/s/^      - //p' "$(dirname "$PLAN")/../.github/workflows/ci.yaml" | sed 's#\*\*#x/y#')
[ "${#ignored[@]}" -gt 5 ] || { echo "FAIL  paths-ignore of ci.yaml not found" >&2; failed=1; }
for f in "${ignored[@]}"; do paths "$NOTHING" "$f"; done
paths "true false false false false" internal/engine/engine_test.go README.md
paths "true false false false false" tests/screenshots/mkgeo/main.go
paths "false true true false false" tests/web/run.mjs
paths "false false true false false" tests/smoke.sh
paths "false false true false false" tests/update.sh
paths "false false true false false" tests/restore.sh tests/compose-1.5.yaml
paths "true true true true false" internal/engine/waf.go internal/engine/engine_test.go
paths "true true true true false" go.sum
paths "false true true false false" web/src/App.tsx docs/features.md
paths "false true true true false" web/pnpm-lock.yaml
paths "$ALL" web/src/App.tsx internal/engine/waf.go
for f in CHANGELOG.md LICENSE NOTICE legal.go Makefile docker/Dockerfile docker/entrypoint.sh .dockerignore docker-compose.yaml \
  .env.example scripts/run-local.sh scripts/ci-plan.sh .github/workflows/ci.yaml .github/workflows/new.yaml \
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
run() { # NAME WANT EVENT, with FAKE_RUNS and REF
  : >"$WORK/out"
  if PATH="$WORK/bin:$PATH" GITHUB_REPOSITORY=o/r GITHUB_REF="${REF:-refs/heads/main}" GITHUB_EVENT_NAME="$3" GITHUB_OUTPUT="$WORK/out" \
    bash "$PLAN" >"$WORK/log" 2>&1; then
    expect "$1" "$2" "$(values <"$WORK/out")"
  else
    cat "$WORK/log" >&2
    expect "$1" "$2" "the script failed"
  fi
}
GO="true true true true false"
export FAKE_RUNS=""
echo "VERSION ?= 1.0.0" >Makefile # released, until the last tests
A="$(commit internal/a.go)"
g tag v1.0.0
B="$(commit internal/a.go)"
commit README.md >/dev/null
OTHER=0123456789012345678901234567890123456789

FAKE_RUNS="$B" && run "a text after a passed commit" "$NOTHING" push
run "started by hand" "$CANDIDATE" workflow_dispatch
REF=refs/heads/other run "started by hand on another branch" "$ALL" workflow_dispatch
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

# --- a version without a release tag
FAKE_RUNS="$(g rev-parse HEAD)"
echo "VERSION ?= 1.0.1" >Makefile
g commit -qam "1.0.1"
run "a new version is a candidate" "$CANDIDATE" push
run "not in a pull request" "$ALL" pull_request
FAKE_RUNS="$(g rev-parse HEAD)"
commit README.md >/dev/null
run "a text after it is none" "$NOTHING" push
commit internal/b.go >/dev/null
run "a fix after it is one, with every job" "$CANDIDATE" push
commit internal/b_test.go >/dev/null
g tag v1.0.1
run "after the release it is over" "$GO" push

[ "$failed" = 0 ] || { echo "ci-plan test failed" >&2; exit 1; }
echo "ci-plan test passed"
