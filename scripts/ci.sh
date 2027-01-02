#!/usr/bin/env bash
# CI for servicekit, run by `make ci` and `make ci-<group>`. GitHub's ci.yml runs one group per
# job, and a local run (scripts/local-ci) runs them all, so both execute the same commands.
#
#   scripts/ci.sh all|versions|go|hybrid|trpc|ts
#
# Each group adds a count to the `local-ci-summary:` line printed at the end, which also goes to
# $GITHUB_STEP_SUMMARY when it's set.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(pwd)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# Each group's output also goes to <group>.log here. local-ci-serve links those logs.
log_dir=${LOCAL_CI_ARTIFACTS:-$tmp/logs}
mkdir -p "$log_dir"
# Groups run in a subshell, so they add to the summary through this file.
summary_file=$tmp/summary
: >"$summary_file"
note() { echo "$1" >>"$summary_file"; }

# step <group> <function>: runs the function under set -e, keeps its output in <group>.log,
# prints it, then prints `ci: <group> pass|FAIL, <seconds>s`. A failure ends the run, as before.
step() {
  local name=$1 start=$SECONDS rc=0
  echo "ci: $name start"
  shift
  set +e
  (
    set -e
    "$@"
  ) >"$log_dir/$name.log" 2>&1
  rc=$?
  set -e
  cat "$log_dir/$name.log"
  if [ "$rc" != 0 ]; then
    echo "ci: $name FAIL, $((SECONDS - start))s"
    exit "$rc"
  fi
  echo "ci: $name pass, $((SECONDS - start))s"
}

# gotest <label> <go test args...>: runs go test with JSON output, prints a line per package,
# and on failure the test output. Adds the passed test count to the summary.
gotest() {
  local label=$1 log="$tmp/$1.json" rc=0
  shift
  GOFLAGS=-json go test "$@" >"$log" || rc=$?
  jq -r 'select(.Test == null and (.Action == "pass" or .Action == "fail" or .Action == "skip")) | "\(.Action)\t\(.Package)\t\(.Elapsed // "")"' "$log"
  if [ "$rc" != 0 ]; then
    jq -rj 'select(.Action == "output" or .Action == "build-output") | .Output' "$log" | grep -vE '^ *(=== (RUN|PAUSE|CONT|NAME)|--- PASS)' || true
    echo "go test failed in $label" >&2
    return "$rc"
  fi
  note "$(grep '"Action":"pass"' "$log" | grep -c '"Test":') $label Go tests"
}

versions() {
  scripts/local-ci check-workflows
  scripts/local-ci check-binaries
  scripts/check-versions.sh
}

go_root() {
  unformatted=$(gofmt -l .)
  if [ -n "$unformatted" ]; then echo "gofmt needed:"; echo "$unformatted"; exit 1; fi
  go vet ./...
  scripts/check-deps.sh
  scripts/check-api.sh
  gotest root -race ./...
  make exercise
  note "root exercise"
}

# hybrid/ is its own module (grpc-gateway, Connect), so the root's ./... skips it.
hybrid() {
  cd "$root/hybrid"
  go vet ./...
  gotest hybrid -race ./...
  make exercise
  note "hybrid exercise"
  cd "$root"
}

# trpc/ is its own module too. Its TestInterop runs the pinned @trpc/client from trpc/interop
# against the Go server, and TRPC_INTEROP=1 makes a missing install fail instead of skip.
trpc() {
  cd "$root/trpc"
  go vet ./...
  (cd interop && pnpm install --frozen-lockfile)
  TRPC_INTEROP=1 gotest trpc -race ./...
  note "trpc interop"
  cd "$root"
}

# test/exports.test.mjs resolves the package's entry points, which name files in dist. dist is
# tracked, so the build's output is restored afterwards when dist was clean before.
ts() {
  cd "$root/clients/typescript"
  local clean=0
  if [ -z "$(git status --porcelain -- dist)" ]; then clean=1; fi
  pnpm install --frozen-lockfile
  pnpm exec tsc --noEmit
  pnpm run build
  local rc=0
  pnpm test 2>&1 | tee "$tmp/vitest.log" || rc=$?
  if [ "$clean" = 1 ]; then
    git checkout -- dist
    git clean -fdq -- dist
  fi
  cd "$root"
  [ "$rc" = 0 ] || return "$rc"
  local n
  n=$(sed -E 's/\x1b\[[0-9;]*m//g' "$tmp/vitest.log" | sed -nE 's/^ *Tests +([0-9]+) passed.*/\1/p' | tail -1)
  note "${n:-?} TS tests"
}

group=${1:-all}
case "$group" in
  all) step versions versions; step go go_root; step hybrid hybrid; step trpc trpc; step ts ts ;;
  versions) step versions versions ;;
  go) step go go_root ;;
  hybrid) step hybrid hybrid ;;
  trpc) step trpc trpc ;;
  ts) step ts ts ;;
  *) echo "usage: $0 all|versions|go|hybrid|trpc|ts" >&2; exit 2 ;;
esac

line="local-ci-summary: $group passed"
if [ -s "$summary_file" ]; then
  line="local-ci-summary: $(paste -sd, "$summary_file" | sed 's/,/, /g')"
fi
echo "$line"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "$line" >>"$GITHUB_STEP_SUMMARY"; fi
