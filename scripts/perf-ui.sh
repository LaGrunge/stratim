#!/usr/bin/env bash
#
# web-next's speed budgets, of the bases and of this tree: the fixture
# build of each, then their page tests run RUNS times in turns, the order
# reversed each time, the measures of each run written as JSON lines
# (BUDGETS_OUT, see web-next/tests/budget.ts). perfreport gates the medians
# of this tree on their budgets and compares them with each base's: more
# than 20 % slower and not noise fails (40 % for the anchor of the night),
# as does a run that lost a measure.
#
# The bases are scripts/perf-bases.sh's: main on a pull request; at night
# (PERF_NIGHT=1) the last green night a week old and the anchor.
#
# The runs' own verdicts are not the gate: a run may miss a budget, the
# median may not.
#
# Needs node with pnpm and the browsers of @playwright/test (its image), and
# git and Go for the bases, or BASES_DIR, the bases perf-bases.sh checked
# out already. Writes the runs to $PERF_OUT/ui-runs/{<base>,pr} with the list of
# the bases, and with Go at hand the measures to $PERF_OUT/ui.json (else:
# perfreport ui -runs $PERF_OUT/ui-runs ... after it). RUNS and BASE tune
# it.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${PERF_OUT:-$SRC/perf-out}"
# Absolute: the runs below change directory.
mkdir -p "$OUT" && OUT="$(cd "$OUT" && pwd)"
RUNS="${RUNS:-5}"
export BASE="${BASE:-main}"
RUNS_DIR="$OUT/ui-runs"
WORK="$(mktemp -d)"

# shellcheck source=scripts/perf-sides.sh
source "$SRC/scripts/perf-sides.sh"

cleanup() {
  perf_sides_cleanup
  rm -rf "$WORK"
}
trap cleanup EXIT

perf_sides_init "$SRC" "$WORK"
rm -rf "$RUNS_DIR"
for side in "${SIDES[@]}"; do
  mkdir -p "$RUNS_DIR/$side"
done
cp "$BASES_TREES/bases" "$RUNS_DIR/bases"
printf 'runs=%s\nscale=%s\n' "$RUNS" "${PERF_SCALE:-}" >"$RUNS_DIR/params"

# prepare SIDE: a copy of the web-next of SIDE, its dependencies and its
# fixture build (with the marks the tests read)
prepare() {
  local side="$1" dir
  dir="$(perf_tree "$side")"
  mkdir -p "$WORK/side-$side"
  (cd "$dir/web-next" && tar -c --exclude=./node_modules --exclude=./dist --exclude=./dist-fixtures \
    --exclude=./test-results .) | tar -x -C "$WORK/side-$side"
  (cd "$WORK/side-$side" && pnpm install --frozen-lockfile --silent && pnpm build:fixtures >/dev/null)
}

# run SIDE N: the budget tests of SIDE once, and the reload of Actions;
# what failed is told, not fatal
run() {
  local side="$1" n="$2"
  export CI=1 BUDGETS_OUT="$RUNS_DIR/$side/run-$n.jsonl"
  (cd "$WORK/side-$side" && pnpm exec playwright test tests/budgets.spec.ts --retries 0 --reporter line) ||
    echo "a budget test of $side failed in run $n"
  (cd "$WORK/side-$side" && pnpm exec playwright test tests/u3.spec.ts -g 'a reload paints' --retries 0 --reporter line) ||
    echo "the reload of Actions of $side failed in run $n"
}

for side in "${SIDES[@]}"; do
  prepare "$side"
done
perf_turns "$RUNS" run

if command -v go >/dev/null; then
  cd "$SRC"
  # the commit measured, as a night's series keeps it: this tree's
  CI_COMMIT_SHA="${CI_COMMIT_SHA:-$(git rev-parse HEAD)}" go run ./tools/perfreport ui -runs "$RUNS_DIR" -out "$OUT"
fi
