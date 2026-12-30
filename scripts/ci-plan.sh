#!/usr/bin/env bash
# Decides which jobs of .github/workflows/ci.yaml a change needs, so that it starts only the jobs
# it can break. When unsure, everything runs.
#
#   scripts/ci-plan.sh             in CI: reads the GITHUB_* variables, writes to GITHUB_OUTPUT
#   scripts/ci-plan.sh --classify  reads changed paths from stdin, prints what they need
#
# Result: go, web, browser, containers and audit, each true or false.
# - Manual run: everything. container.yaml releases only a commit with a run that skipped nothing.
# - Pull request, push to main: what changed since the newest commit of main whose run passed, so
#   a run that failed or was cancelled is made up for by the next one.
# Tested by scripts/ci-plan-test.sh.
set -euo pipefail

go=false web=false browser=false containers=false audit=false
everything() { go=true web=true browser=true containers=true audit=true; }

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
      # The weekly CodeQL scan is a workflow of its own: no job here uses it.
      .github/workflows/codeql.yaml) ;;
      # Only tests: they run, and nothing else.
      cmd/*_test.go | internal/*_test.go | tests/screenshots/mkgeo/*) go=true ;;
      tests/web/*) browser=true containers=true ;; # containers: shellcheck of run.sh
      tests/smoke.sh | tests/update.sh | tests/restore.sh | tests/compose-1.5.yaml) containers=true ;;
      # A new package or version: also the audit.
      go.mod | go.sum) go=true browser=true containers=true audit=true ;;
      web/package.json | web/pnpm-lock.yaml) web=true browser=true containers=true audit=true ;;
      web/*) web=true browser=true containers=true ;;
      cmd/*.go | internal/*.go) go=true browser=true containers=true audit=true ;;
      # Dockerfile, compose file, workflows, this script and every path nobody thought of.
      *) everything ;;
    esac
  done
}

print() { printf 'go=%s\nweb=%s\nbrowser=%s\ncontainers=%s\naudit=%s\n' "$go" "$web" "$browser" "$containers" "$audit"; }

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

plan() {
  local base files
  if [ "$GITHUB_EVENT_NAME" != push ] && [ "$GITHUB_EVENT_NAME" != pull_request ]; then
    echo "Started by hand: everything."
    everything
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
print | tee -a "$GITHUB_OUTPUT"
