#!/usr/bin/env bash
#
# The Go microbenchmarks of the speed gates, of a base (main) and of this
# tree, on this machine, in turns: each package's test binary of each side is
# built once, then they run one after the other COUNT times, the order
# swapped each time, so that the machine's drift falls on both alike.
# perfreport compares the medians: more than 20 % slower than the base, and
# not noise (a Mann-Whitney U test, p < 0.05), fails.
#
# A benchmark the base does not have yet is told without a base; a package
# the base does not have is skipped there.
#
# Needs Go and git, the base fetchable from origin. Writes $PERF_OUT/bench.json
# and the raw outputs beside it. COUNT, BENCHTIME and BASE tune it.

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

cleanup() {
  git -C "$SRC" worktree remove --force "$WORK/base" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  git -C "$SRC" worktree prune >/dev/null 2>&1 || true
}
trap cleanup EXIT

mkdir -p "$OUT"
git -C "$SRC" fetch --quiet --depth=1 origin "$BASE"
git -C "$SRC" worktree add --quiet --detach "$WORK/base" FETCH_HEAD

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
      -test.count 1 -test.benchtime "$BENCHTIME") >>"$OUT/bench-$side.txt"
  done
}

build base "$WORK/base"
build pr "$SRC"
rm -f "$OUT/bench-base.txt" "$OUT/bench-pr.txt"
for i in $(seq "$COUNT"); do
  echo "run $i of $COUNT"
  if [ $((i % 2)) -eq 1 ]; then
    run base "$WORK/base"
    run pr "$SRC"
  else
    run pr "$SRC"
    run base "$WORK/base"
  fi
done

cd "$SRC"
go run ./tools/perfreport bench -main "$OUT/bench-base.txt" -pr "$OUT/bench-pr.txt" -out "$OUT"
