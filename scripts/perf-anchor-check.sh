#!/usr/bin/env bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# Checks the anchor of the nightly speed gates (scripts/perf-anchor): a
# whole commit, and one of main, among its last DEPTH commits (1000).
#
# Needs git with main fetchable from origin.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEPTH="${DEPTH:-1000}"
anchor="$(grep -Ev '^[[:space:]]*(#|$)' "$SRC/scripts/perf-anchor" | head -n 1 | tr -d '[:space:]')"
if ! [[ "$anchor" =~ ^[0-9a-f]{40}$ ]]; then
  echo "error: scripts/perf-anchor: \"$anchor\" is not a whole commit"
  exit 1
fi
# shellcheck source=scripts/perf-sides.sh
source "$SRC/scripts/perf-sides.sh"
perf_fetch "$SRC" "$DEPTH" main
if ! git -C "$SRC" merge-base --is-ancestor "$anchor" FETCH_HEAD 2>/dev/null; then
  echo "error: the anchor $anchor is not a commit of main, among its last $DEPTH commits"
  exit 1
fi
echo "the anchor $anchor is a commit of main"
