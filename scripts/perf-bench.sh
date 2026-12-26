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
# Needs Go and git, the bases fetchable from origin, or BASES_DIR, the bases
# perf-bases.sh checked out already. Writes $PERF_OUT/bench.json and the raw
# outputs in $PERF_OUT/bench-runs. COUNT, BENCHTIME and BASE tune it.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${PERF_OUT:-$SRC/perf-out}"
# Absolute: the runs below change directory.
mkdir -p "$OUT" && OUT="$(cd "$OUT" && pwd)"
COUNT="${COUNT:-8}"
BENCHTIME="${BENCHTIME:-1s}"
export BASE="${BASE:-main}"
BENCH="${BENCH:-^Benchmark(BoardKept|PullSourceOpen|HubDeliver|Encode|DifferObserve|Analyze|FilterWaiting|AssignToWorker|JsonnetMatrix)$}"
PKGS=(server/view server/events server/explain server/queue pipeline/frontend/builder)
WORK="$(mktemp -d)"
# fewer runs a side tell nothing from noise: the gate would pass anything
[ "$COUNT" -ge 4 ] || { echo "COUNT must be 4 or more, not $COUNT" >&2; exit 2; }

RUNS_DIR="$OUT/bench-runs"
# shellcheck source=scripts/perf-sides.sh
source "$SRC/scripts/perf-sides.sh"

cleanup() {
  perf_sides_cleanup
  rm -rf "$WORK"
}
trap cleanup EXIT

perf_sides_init "$SRC" "$WORK"

# build SIDE DIR: the test binaries of the packages of DIR
build() {
  local side="$1" dir="$2" pkg
  mkdir -p "$WORK/$side"
  for pkg in "${PKGS[@]}"; do
    if [ ! -d "$dir/$pkg" ]; then
      echo "no $pkg in $side"
      continue
    fi
    # another tree may need other modules: the download is tried again, the build is not
    (cd "$dir" && "$SRC/.woodpecker/retry.sh" go list -deps -test -tags test "./$pkg" >/dev/null)
    (cd "$dir" && go test -tags test -c -o "$WORK/$side/${pkg//\//_}.test" "./$pkg")
  done
}

# run SIDE: one run of each benchmark of SIDE, from its package's directory
# (fixtures are read relative to it)
run() {
  local side="$1" dir pkg bin
  dir="$(perf_tree "$side")"
  for pkg in "${PKGS[@]}"; do
    bin="$WORK/$side/${pkg//\//_}.test"
    [ -x "$bin" ] || continue
    (cd "$dir/$pkg" && "$bin" -test.run '^$' -test.bench "$BENCH" -test.benchmem \
      -test.count 1 -test.benchtime "$BENCHTIME") >>"$RUNS_DIR/$side.txt"
  done
}

for side in "${SIDES[@]}"; do
  build "$side" "$(perf_tree "$side")"
done
rm -rf "$RUNS_DIR"
mkdir -p "$RUNS_DIR"
cp "$BASES_TREES/bases" "$RUNS_DIR/bases"
printf 'count=%s\nbenchtime=%s\nscale=%s\n' "$COUNT" "$BENCHTIME" "${PERF_SCALE:-}" >"$RUNS_DIR/params"
perf_turns "$COUNT" run

cd "$SRC"
# the commit measured, as a night's series keeps it: this tree's
CI_COMMIT_SHA="${CI_COMMIT_SHA:-$(git rev-parse HEAD)}" go run ./tools/perfreport bench -runs "$RUNS_DIR" -out "$OUT"
