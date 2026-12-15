#!/usr/bin/env bash
#
# The Go microbenchmarks of the speed gates, of the bases and of this tree,
# on this machine, in turns: each package's test binary of each side is
# built once, then they run one after the other COUNT times, the order
# reversed each time, so that the machine's drift falls on all alike.
# perfreport compares the medians: more than 20 % slower than a base, and
# not noise (a Mann-Whitney U test, p < 0.05), fails.
#
# The bases are scripts/perf-bases.sh's: main on a pull request; at night
# (PERF_NIGHT=1) the last green night a week old (20 %) and the anchor
# (40 %), so that a drift of small steps, each within the gate, is caught.
#
# A benchmark a base does not have yet is told without that base; a package
# a base does not have is skipped there.
#
# Needs Go and git, the bases fetchable from origin. Writes $PERF_OUT/bench.json
# and the raw outputs in $PERF_OUT/bench-runs. COUNT, BENCHTIME and BASE
# tune it.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${PERF_OUT:-$SRC/perf-out}"
# Absolute: the runs below change directory.
mkdir -p "$OUT" && OUT="$(cd "$OUT" && pwd)"
COUNT="${COUNT:-8}"
BENCHTIME="${BENCHTIME:-1s}"
BASE="${BASE:-main}"
BENCH="${BENCH:-^Benchmark(BoardKept|PullSourceOpen|HubFanOut|Encode|DifferObserve|Analyze|FilterWaiting|AssignToWorker|JsonnetMatrix)$}"
PKGS=(server/view server/events server/explain server/queue pipeline/frontend/builder)
WORK="$(mktemp -d)"
# fewer runs a side tell nothing from noise: the gate would pass anything
[ "$COUNT" -ge 4 ] || { echo "COUNT must be 4 or more, not $COUNT" >&2; exit 2; }

RUNS_DIR="$OUT/bench-runs"

cleanup() {
  local base_tree
  for base_tree in "$WORK"/bases/*/; do
    git -C "$SRC" worktree remove --force "$base_tree" >/dev/null 2>&1 || true
  done
  rm -rf "$WORK"
  git -C "$SRC" worktree prune >/dev/null 2>&1 || true
}
trap cleanup EXIT

BASE="$BASE" "$SRC/scripts/perf-bases.sh" "$WORK/bases"
mapfile -t BASES < <(grep -v '^#' "$WORK/bases/bases" | cut -d' ' -f1)

# build SIDE DIR: the test binaries of the packages of DIR
build() {
  local side="$1" dir="$2" pkg
  mkdir -p "$WORK/$side"
  for pkg in "${PKGS[@]}"; do
    if [ ! -d "$dir/$pkg" ]; then
      echo "no $pkg in $side"
      continue
    fi
    (cd "$dir" && go test -tags test -c -o "$WORK/$side/${pkg//\//_}.test" "./$pkg")
  done
}

# run SIDE DIR: one run of each benchmark of SIDE, from its package's
# directory (fixtures are read relative to it)
run() {
  local side="$1" dir="$2" pkg bin
  for pkg in "${PKGS[@]}"; do
    bin="$WORK/$side/${pkg//\//_}.test"
    [ -x "$bin" ] || continue
    (cd "$dir/$pkg" && "$bin" -test.run '^$' -test.bench "$BENCH" -test.benchmem \
      -test.count 1 -test.benchtime "$BENCHTIME") >>"$RUNS_DIR/$side.txt"
  done
}

# tree SIDE: the directory of the tree of SIDE
tree() { if [ "$1" = pr ]; then echo "$SRC"; else echo "$WORK/bases/$1"; fi; }

SIDES=("${BASES[@]}" pr)
for side in "${SIDES[@]}"; do
  build "$side" "$(tree "$side")"
done
rm -rf "$RUNS_DIR"
mkdir -p "$RUNS_DIR"
cp "$WORK/bases/bases" "$RUNS_DIR/bases"
for i in $(seq "$COUNT"); do
  echo "run $i of $COUNT"
  order=("${SIDES[@]}")
  if [ $((i % 2)) -eq 0 ]; then
    mapfile -t order < <(printf '%s\n' "${SIDES[@]}" | tac)
  fi
  for side in "${order[@]}"; do
    run "$side" "$(tree "$side")"
  done
done

cd "$SRC"
go run ./tools/perfreport bench -runs "$RUNS_DIR" -out "$OUT"
