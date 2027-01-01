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
PROVEN="false false false false proven"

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
mapfile -t ignored < <(sed -n '/paths-ignore:/,/^  [a-z]/s/^      - //p' "$(dirname "$PLAN")/../.github/workflows/ci.yaml" | sed 's#\*\*#x/y#')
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

# --- "CI passed" looks at every other job: one it does not know could fail and still be merged
CI="$(dirname "$PLAN")/../.github/workflows/ci.yaml"
jobs="$(sed -n '/^jobs:/,$s/^  \([a-z][a-z_-]*\):$/\1/p' "$CI" | grep -vx passed | sort | xargs)"
needs="$(sed -n '/^  passed:/,$s/^    needs: \[\(.*\)\]$/\1/p' "$CI" | tr -d ' ' | tr , '\n' | sort | xargs)"
[ -n "$needs" ] || { echo "FAIL  the needs of \"CI passed\" not found" >&2; failed=1; }
expect '"CI passed" needs every other job' "$jobs" "$needs"

# --- what a change is compared with
mkdir "$WORK/bin" "$WORK/repo"
# The fake gh: FAKE_RUNS (runs of main), FAKE_PULLS (runs of pull requests, "ID COMMIT") and FAKE_JOBS
# (the jobs that passed in such a run) are the filtered answers, "error" is a failed call.
cat >"$WORK/bin/gh" <<'FAKE'
#!/usr/bin/env bash
case "$2" in
  */jobs\?*) answer="$FAKE_JOBS" ;;
  *event=pull_request*) answer="$FAKE_PULLS" ;;
  *) answer="$FAKE_RUNS" ;;
esac
if [ "$answer" = error ]; then echo '{"message":"Server Error"}'; exit 1; fi
printf '%s\n' "$answer"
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
run() { # NAME WANT EVENT, with the FAKE_ answers, REF and BEFORE
  : >"$WORK/out"
  if PATH="$WORK/bin:$PATH" GITHUB_REPOSITORY=o/r GITHUB_RUN_ID=9 GITHUB_REF="${REF:-refs/heads/main}" GITHUB_EVENT_NAME="$3" GITHUB_OUTPUT="$WORK/out" \
    bash "$PLAN" >"$WORK/log" 2>&1; then
    expect "$1" "$2" "$(values <"$WORK/out")"
  else
    cat "$WORK/log" >&2
    expect "$1" "$2" "the script failed"
  fi
}
GO="true true true true false"
export FAKE_RUNS="" FAKE_PULLS="" FAKE_JOBS="" BEFORE=""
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

# --- a merged pull request: main does not test the same files again
JOBS="What to test
Go tests
Browser tests
Compose files and container smoke test
Dependency audit"
while IFS= read -r job; do
  grep -qxF "    name: $job" "$(dirname "$PLAN")/../.github/workflows/ci.yaml" || { echo "FAIL  no job \"$job\" in ci.yaml" >&2; failed=1; }
done <<<"$JOBS"
# The pull request's commit is only on "GitHub", as after a squash with the branch deleted.
g init -q --bare "$WORK/github"
g -C "$WORK/github" config uploadpack.allowAnySHA1InWant true
g remote add origin "$WORK/github"
START="$(g rev-parse HEAD)"
pull_request() { # FILE...: PULL is its commit, main is back at the start, whose run passed
  local f
  g checkout -q --detach "$START"
  for f in "$@"; do PULL="$(commit "$f")"; done
  g push -qf origin "HEAD:refs/pull/1/head"
  g checkout -q main
  g reset -q --hard "$START"
  FAKE_RUNS="$START" FAKE_PULLS="7 $PULL" FAKE_JOBS="$JOBS"
}
squash() { # the merge, as one new commit
  BEFORE="$(g rev-parse HEAD)"
  g fetch -q origin "$PULL"
  g diff --binary "$START" "$PULL" | g apply --index
  g commit -qm squash
}
forget() { # the clone of a new run does not have the pull request's commit
  g update-ref -d FETCH_HEAD 2>/dev/null || true
  rm -f .git/FETCH_HEAD
  g reflog expire --expire=now --all
  g gc -q --prune=now
  if g cat-file -e "$PULL^{commit}" 2>/dev/null; then echo "FAIL  the test still has the commit" >&2; failed=1; fi
}

pull_request internal/a.go
squash
forget
run "merged as it was tested" "$NOTHING" push
run "a pull request itself is always tested" "$GO" pull_request
run "a run by hand too" "$CANDIDATE" workflow_dispatch
FAKE_PULLS="6 $OTHER"$'\n'"7 $PULL" && run "a commit that is not found does not hide the right one" "$NOTHING" push
FAKE_PULLS="6 $OTHER" && run "commit not found" "$GO" push
FAKE_PULLS="" && run "no pull request passed" "$GO" push
FAKE_PULLS="10 $PULL" && run "the pull request passed after this push" "$GO" push
FAKE_PULLS=error && run "no answer about pull requests" "$GO" push
FAKE_PULLS="7 $PULL"
FAKE_JOBS=error && run "no answer about the jobs" "$GO" push
FAKE_JOBS="What to test" && run "the tests were skipped there" "$GO" push
FAKE_JOBS="$(grep -v 'Browser' <<<"$JOBS")" && run "one needed job was skipped there" "$GO" push
FAKE_JOBS="$JOBS"
KEEP="$BEFORE"
BEFORE="" && run "what main was before is not known" "$GO" push
BEFORE=0000000000000000000000000000000000000000 && run "what main was before does not exist" "$GO" push
BEFORE="$PULL" && run "what main was before is not in its history" "$GO" push
BEFORE="$KEEP"

pull_request web/a.tsx
FAKE_JOBS="$(grep -v 'Go tests\|audit' <<<"$JOBS")"
squash
run "only the jobs the change needs must have passed" "$NOTHING" push

pull_request internal/a.go
commit README.md >/dev/null
commit Website/index.html >/dev/null
squash
forget
run "texts and the website changed in between" "$NOTHING" push

pull_request internal/a.go
commit internal/c.go >/dev/null
squash
run "tested files changed in between" "$GO" push

pull_request internal/a.go
commit internal/c.go >/dev/null
g revert --no-edit HEAD >/dev/null
squash
run "changed in between and taken back" "$GO" push

pull_request internal/a.go
g checkout -q -b side
commit internal/c.go >/dev/null
g checkout -q main
g merge -q --no-ff -m "another pull request" side
g branch -qD side
g revert --no-edit -m 1 HEAD >/dev/null
squash
run "the same with another merge" "$GO" push

pull_request internal/a.go
squash
commit internal/c.go >/dev/null
run "more than the pull request was pushed" "$GO" push

pull_request internal/a.go
commit README.md >/dev/null
BEFORE="$(g rev-parse HEAD)"
g fetch -q origin "$PULL"
g merge -q --no-ff -m merge "$PULL"
run "merged with a merge commit" "$NOTHING" push

# --- a pull request, checked out merged into main, whose last run did not pass
pull_request README.md
commit internal/c.go >/dev/null
g fetch -q origin "$PULL"
g merge -q --no-ff -m merge "$PULL"
run "a pull request of texts, main not passed yet" "$NOTHING" pull_request
pull_request internal/a.go README.md
commit README.md >/dev/null
g fetch -q origin "$PULL"
g merge -q --no-ff -X ours -m merge "$PULL"
run "a pull request of code and texts" "$GO" pull_request

pull_request internal/a.go
g tag -d v1.0.1 >/dev/null
squash
run "a new version that passed in its pull request: only the image" "$PROVEN" push
FAKE_JOBS="$(grep -v 'audit' <<<"$JOBS")" && run "a job was skipped there: a release needs them all" "$CANDIDATE" push
FAKE_JOBS="$JOBS" FAKE_PULLS="" && run "a new version without a passed pull request" "$CANDIDATE" push
pull_request internal/a.go
commit internal/c.go >/dev/null
squash
run "a new version, and tested files changed in between" "$CANDIDATE" push

# --- the release jobs: a skipped test counts only when the plan says that it is proven
condition() { sed -n "/^  $1:/,/^    runs-on:/s/^    if: //p" "$CI"; } # JOB
want='needs.plan.outputs.candidate == '"'true'"
for job in go browser containers audit; do want="$want && needs.$job.result == 'success'"; done
expect "the image is built only with proof" "\${{ !cancelled() && needs.plan.result == 'success' && (needs.plan.outputs.candidate == 'proven' || ($want)) }}" "$(condition build)"
expect "it is checked only when it was built" "\${{ !cancelled() && needs.build.result == 'success' }}" "$(condition check)"
expect "its digest is kept only when the check passed" "\${{ !cancelled() && needs.build.result == 'success' && needs.check.result == 'success' }}" "$(condition candidate)"

[ "$failed" = 0 ] || { echo "ci-plan test failed" >&2; exit 1; }
echo "ci-plan test passed"
