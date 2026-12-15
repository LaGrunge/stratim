#!/usr/bin/env bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# Checks the anchor of the nightly speed gates (scripts/perf-anchor): a
# whole commit, and one of main. A shallow clone (CI's) is made whole
# first, so that main's history is there to tell it.
#
# Needs git with main fetchable from origin.

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=scripts/perf-git.sh
source "$SRC/scripts/perf-git.sh"
anchor="$(grep -Ev '^[[:space:]]*(#|$)' "$SRC/scripts/perf-anchor" | head -n 1 | tr -d '[:space:]' || true)"
if ! [[ "$anchor" =~ ^[0-9a-f]{40}$ ]]; then
  echo "error: scripts/perf-anchor: \"$anchor\" is not a whole commit"
  exit 1
fi
if [ "$(git -C "$SRC" rev-parse --is-shallow-repository)" = true ]; then
  git -C "$SRC" fetch --quiet --unshallow origin main
fi
main="$(perf_fetch "$SRC" 1 main)"
if ! git -C "$SRC" merge-base --is-ancestor "$anchor" "$main" 2>/dev/null; then
  echo "error: the anchor $anchor is not a commit of main"
  exit 1
fi
echo "the anchor $anchor is a commit of main"
