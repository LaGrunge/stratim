# shellcheck shell=bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# The sides of the speed gates, sourced by perf-bench.sh and perf-ui.sh:
# the bases perf-bases.sh checked out, then this tree (pr), measured in
# turns. It is the one script that runs perf-bases.sh.
#
#   perf_sides_init SRC WORK   the bases of BASES_DIR, checked out already,
#                              else checked out into WORK/bases by
#                              perf-bases.sh; sets BASES_TREES and SIDES
#                              (the bases' names, then pr)
#   perf_sides_cleanup         removes the trees perf_sides_init checked out
#   perf_tree SIDE             the directory of the tree of SIDE
#   perf_turns N TURN          TURN SIDE I for each side, in N turns, the
#                              order reversed each other turn, so that the
#                              machine's drift falls on all alike

perf_sides_init() {
  local src="$1" work="$2"
  PERF_SRC="$src"
  if [ -n "${BASES_DIR:-}" ]; then
    BASES_TREES="$(cd "$BASES_DIR" && pwd)"
  else
    BASES_TREES="$work/bases"
    PERF_SIDES_OWN=1
    "$src/scripts/perf-bases.sh" "$BASES_TREES"
  fi
  # the names perfreport read of the list for perf-bases.sh: the list's
  # grammar is perfreport's alone
  mapfile -t SIDES <"$BASES_TREES/names"
  if [ "${#SIDES[@]}" -eq 0 ]; then
    echo "no base in $BASES_TREES/names" >&2
    return 1
  fi
  SIDES+=(pr)
}

perf_sides_cleanup() {
  local tree
  [ -n "${PERF_SIDES_OWN:-}" ] || return 0
  for tree in "${BASES_TREES:?}"/*/; do
    git -C "$PERF_SRC" worktree remove --force "$tree" >/dev/null 2>&1 || true
  done
  git -C "$PERF_SRC" worktree prune >/dev/null 2>&1 || true
}

perf_tree() { if [ "$1" = pr ]; then echo "$PERF_SRC"; else echo "$BASES_TREES/$1"; fi; }

perf_turns() {
  local n="$1" turn="$2" i side
  local order=()
  for i in $(seq "$n"); do
    echo "run $i of $n"
    order=("${SIDES[@]}")
    if [ $((i % 2)) -eq 0 ]; then
      mapfile -t order < <(printf '%s\n' "${SIDES[@]}" | tac)
    fi
    for side in "${order[@]}"; do
      "$turn" "$side" "$i"
    done
  done
}
