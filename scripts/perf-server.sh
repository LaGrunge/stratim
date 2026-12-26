#!/usr/bin/env bash
#
# The server's speed gates on MariaDB (STRATIM_E2E_DATASOURCE): the store
# filled by the code of a base (main), then this tree's server opening and
# migrating it (TestPerfMigrate), then the budgets of API v2 over a store this
# tree fills (TestPerfGates). A base without TestPerfSeed yet fills nothing:
# this tree fills the store it migrates.
#
# Needs Go, git with the base fetchable from origin, and the dist directory
# the server embeds. Writes the measures to $PERF_OUT. BASE tunes it,
# PERF_SCALE=full makes the nightly scale.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PERF_OUT="${PERF_OUT:-$SRC/perf-out}"
# Absolute: go test runs in the package directory.
mkdir -p "$PERF_OUT" && PERF_OUT="$(cd "$PERF_OUT" && pwd)"
export PERF_OUT
BASE="${BASE:-main}"
WORK="$(mktemp -d)"
: "${STRATIM_E2E_DATASOURCE:?the gates run on MariaDB}"

cleanup() {
  git -C "$SRC" worktree remove --force "$WORK/base" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  git -C "$SRC" worktree prune >/dev/null 2>&1 || true
}
trap cleanup EXIT

perf() { go test -tags 'test perf' ./e2e/perf/ -count=1 -timeout 30m -v -run "$1"; }

git -C "$SRC" fetch --quiet --depth=1 origin "$BASE"
git -C "$SRC" worktree add --quiet --detach "$WORK/base" FETCH_HEAD
if grep -qs 'func TestPerfSeed' "$WORK"/base/e2e/perf/*_test.go; then
  echo "the store filled by $BASE"
  # the UI of the base, or both of a base that still has two
  for d in "$WORK"/base/web*/; do
    mkdir -p "$d/dist" && echo test >"$d/dist/index.html"
  done
  # it may need other modules than this tree: the download is tried again, the seed is not
  (cd "$WORK/base" && "$SRC/.woodpecker/retry.sh" go list -deps -test -tags 'test perf' ./e2e/perf/ >/dev/null)
  # the base's measures are not this tree's: none written
  (cd "$WORK/base" && PERF_OUT='' perf '^TestPerfSeed$')
  export PERF_SEEDED=1
else
  echo "$BASE fills no store yet: this tree fills the one it migrates"
fi

cd "$SRC"
failed=0
perf '^TestPerfMigrate$' || failed=1
perf '^TestPerfGates$' || failed=1
test "$failed" -eq 0
