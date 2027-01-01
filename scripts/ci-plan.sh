#!/usr/bin/env bash
# Decides which jobs of .github/workflows/ci.yaml a change needs, so that it starts only the jobs
# it can break. When unsure, everything runs.
#
#   scripts/ci-plan.sh             in CI: reads the GITHUB_* variables, writes to GITHUB_OUTPUT
#   scripts/ci-plan.sh --classify  reads changed paths from stdin, prints what they need
#
# Result: go, browser, containers, audit and candidate, each true or false. The web interface has no
# job of its own: the browser tests build it, with its type check. candidate can also be "proven": the
# image is built, and every test it needs has passed already.
# - Manual run: everything. On main also candidate: the image is built as the one to release.
# - Pull request, push to main: what changed since the newest commit of main whose run passed, so
#   a run that failed or was cancelled is made up for by the next one.
# - Pull request of only texts, the website or pictures: nothing, whatever main is waiting for.
# - Push to main of files that a pull request already passed with: nothing (see passed_in_pull_request).
# - Push to main of code whose version (Makefile) has no release tag yet: everything, and candidate. When
#   a pull request already passed every job with the same files, only the candidate ("proven").
# Tested by scripts/ci-plan-test.sh.
set -euo pipefail

go=false browser=false containers=false audit=false candidate=false
everything() { go=true browser=true containers=true audit=true; }

# classify: adds up what the paths on stdin need. The order matters: first match wins.
classify() {
  local f
  while IFS= read -r f; do
    case "$f" in
      "") ;;
      # Texts, pictures, the website and the tools that take the pictures: no job reads them.
      # Not CHANGELOG.md, LICENSE and NOTICE: they are built into the program.
      README.md | CONTRIBUTING.md | CODE_OF_CONDUCT.md | SECURITY.md | SUPPORT.md | docs/* | Website/* | screenshots/* | \
        tests/screenshots/*.mjs | tests/screenshots/run.sh | .github/ISSUE_TEMPLATE/* | \
        .github/PULL_REQUEST_TEMPLATE.md | .github/dependabot.yml) ;;
      # The CodeQL scan and the website are workflows of their own: no job here uses them.
      .github/workflows/codeql.yaml | .github/workflows/pages.yaml) ;;
      # Only tests: they run, and nothing else.
      cmd/*_test.go | internal/*_test.go | tests/screenshots/mkgeo/*) go=true ;;
      tests/web/*) browser=true containers=true ;; # containers: shellcheck of run.sh
      tests/smoke.sh | tests/update.sh | tests/restore.sh | tests/compose-1.5.yaml) containers=true ;;
      # A new package or version: also the audit.
      go.mod | go.sum) go=true browser=true containers=true audit=true ;;
      web/package.json | web/pnpm-lock.yaml) browser=true containers=true audit=true ;;
      web/*) browser=true containers=true ;;
      cmd/*.go | internal/*.go) go=true browser=true containers=true audit=true ;;
      # Dockerfile, compose file, workflows, this script and every path nobody thought of.
      *) everything ;;
    esac
  done
}

print() { printf 'go=%s\nbrowser=%s\ncontainers=%s\naudit=%s\ncandidate=%s\n' "$go" "$browser" "$containers" "$audit" "$candidate"; }

# unreleased: the version in the Makefile has no release tag. Unreadable counts as unreleased; the
# job that builds the candidate then says what is wrong.
unreleased() { ! git rev-parse -q --verify "refs/tags/v$(sed -n 's/^VERSION ?= //p' Makefile)" >/dev/null; }

# passed_commit: the newest commit in this history whose run on main passed. The weekly run does
# not count: it only checks the dependencies.
passed_commit() {
  local sha runs
  runs="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/ci.yaml/runs?branch=main&status=success&per_page=100" \
    --jq '.workflow_runs[] | select(.event == "push" or .event == "workflow_dispatch") | .head_sha')" || return 1
  while read -r sha; do
    [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || continue
    git merge-base --is-ancestor "$sha" HEAD 2>/dev/null || continue
    echo "$sha"
    return 0
  done <<<"$runs"
  return 1
}

# harmless: no job needs the paths on stdin. So classify is the one list of the files that are tested.
harmless() {
  local go=false browser=false containers=false audit=false # classify sets these, not the plan
  classify
  [ "$go$browser$containers$audit" = falsefalsefalsefalse ]
}

# needed_jobs: the jobs this change needs, by their names in ci.yaml.
needed_jobs() {
  if [ "$go" = true ]; then echo "Go tests"; fi
  if [ "$browser" = true ]; then echo "Browser tests"; fi
  if [ "$containers" = true ]; then echo "Compose files and container smoke test"; fi
  if [ "$audit" = true ]; then echo "Dependency audit"; fi
}

# passed_in_pull_request: every job this push needs already passed in one pull request run with the
# same files. That is so only when all of this holds; an error or anything unclear is a no.
# 1. The tested files of the pull request's commit are those of this one. Texts may differ.
# 2. No commit that main gained beside the pull request touched them: the run tested the pull request
#    merged into main as it was then, so only runs from before this one count. Every commit is looked
#    at: a change that was taken back counts too.
# 3. Each of those jobs really ran there and passed.
passed_in_pull_request() {
  local runs id sha files passed job missing
  # What main was before this push. After a force push it is no part of the history.
  [[ "${BEFORE:-}" =~ ^[0-9a-f]{40}$ ]] && git merge-base --is-ancestor "$BEFORE" HEAD 2>/dev/null || return 1
  runs="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/ci.yaml/runs?event=pull_request&status=success&per_page=30" \
    --jq '.workflow_runs[] | "\(.id) \(.head_sha)"')" || return 1
  while read -r id sha <&3; do
    [[ "$id" =~ ^[0-9]+$ && "$sha" =~ ^[0-9a-f]{40}$ ]] || continue
    # A later one was tested with a newer main. That matters when this run is started again.
    [ "$id" -lt "$GITHUB_RUN_ID" ] || continue
    # After a squash or a deleted branch the commit is not in the clone.
    git cat-file -e "$sha^{commit}" 2>/dev/null || git fetch --quiet --no-tags origin "$sha" 2>/dev/null || continue
    files="$(git -c core.quotePath=false diff --name-only --no-renames "$sha" HEAD)" || continue
    harmless <<<"$files" || continue
    # The states main went through, a merge as what it brought to main.
    files="$(git -c core.quotePath=false log --first-parent -m --format= --name-only --no-renames "$sha..$BEFORE")" || continue
    harmless <<<"$files" || continue
    passed="$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$id/jobs?per_page=100" \
      --jq '.jobs[] | select(.conclusion == "success") | .name')" || continue
    missing=false
    while IFS= read -r job; do
      grep -qxF -- "$job" <<<"$passed" || missing=true
    done < <(needed_jobs)
    [ "$missing" = false ] || continue
    echo "Run $id passed with the same files, in the pull request of $sha."
    return 0
  done 3<<<"$runs"
  return 1
}

plan() {
  local base files
  if [ "$GITHUB_EVENT_NAME" != push ] && [ "$GITHUB_EVENT_NAME" != pull_request ]; then
    echo "Started by hand: everything."
    everything
    if [ "$GITHUB_REF" = refs/heads/main ]; then candidate=true; fi
    return
  fi
  # A pull request is checked out merged into main: the first parent is main. Not such a merge: go on.
  if [ "$GITHUB_EVENT_NAME" = pull_request ] && git rev-parse -q --verify 'HEAD^2' >/dev/null &&
    files="$(git -c core.quotePath=false diff --name-only --no-renames 'HEAD^1' HEAD)" && harmless <<<"$files"; then
    echo "The pull request changes nothing that is tested."
    return
  fi
  if ! base="$(passed_commit)" || ! files="$(git -c core.quotePath=false diff --name-only --no-renames "$base" HEAD)"; then
    echo "No passed commit to compare with: everything."
    everything
    return
  fi
  echo "Changed since $base, the last commit that passed:"
  printf '%s\n' "${files:-(nothing)}"
  classify <<<"$files"
}

if [ "${1:-}" = --classify ]; then
  classify
  print
  exit 0
fi
plan
if [ "$GITHUB_EVENT_NAME" = push ] && [ -n "$(needed_jobs)" ]; then
  if [ "$containers" = true ] && unreleased; then
    everything # a release needs the proof of every job, also of those this change cannot break
    candidate=true
    if passed_in_pull_request; then
      echo "This version is not released yet: the image is the candidate. Nothing else is tested again."
      go=false browser=false containers=false audit=false candidate=proven
    else
      echo "This version is not released yet: everything, and the image is the candidate."
    fi
  elif passed_in_pull_request; then
    echo "Nothing is tested again."
    go=false browser=false containers=false audit=false
  fi
fi
print | tee -a "$GITHUB_OUTPUT"
