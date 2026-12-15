#!/usr/bin/env bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# The bases the speed gates compare this tree with, checked out into DIR,
# which must be empty or new: DIR/<name> each, DIR/bases their list as
# perfreport bases writes it (perfreport bench|ui -runs read it), and
# DIR/names the names of the bases, a line each, for the scripts.
#
# On a pull request the base is main (BASE). At night (PERF_NIGHT=1) there
# are two: weekly, the commit of the last green night of the cron PERF_CRON
# on main a week old or older, from API v2 of the Stratim API
# (STRATIM_API_URL, STRATIM_API_TOKEN, CI_REPO_ID: a night without them
# fails), and anchor, the commit of scripts/perf-anchor. Without a green
# night that old the night has the anchor only, and says so.
#
# Needs git with the bases fetchable from origin, and Go (PERFREPORT tells
# how perfreport runs).
#
#   scripts/perf-bases.sh DIR

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=scripts/perf-git.sh
source "$SRC/scripts/perf-git.sh"
DIR="${1:?usage: perf-bases.sh DIR}"
if [ -d "$DIR" ] && [ -n "$(ls -A "$DIR")" ]; then
  echo "error: $DIR is not empty: the bases are checked out into an empty or new directory" >&2
  exit 1
fi
mkdir -p "$DIR" && DIR="$(cd "$DIR" && pwd)"
read -ra PERFREPORT <<<"${PERFREPORT:-go run ./tools/perfreport}"

cd "$SRC"
if [ "${PERF_NIGHT:-}" = 1 ]; then
  "${PERFREPORT[@]}" bases -night -cron "${PERF_CRON:?the cron of the night}" -anchor scripts/perf-anchor -out "$DIR/bases"
else
  main="$(perf_fetch "$SRC" 1 "${BASE:-main}")"
  "${PERFREPORT[@]}" bases -main "$main" -out "$DIR/bases"
fi
"${PERFREPORT[@]}" bases -names "$DIR/bases" >"$DIR/names"

while read -r name <&3; do
  commit="$("${PERFREPORT[@]}" bases -commit "$name" "$DIR/bases")"
  perf_fetch "$SRC" 1 "$commit" >/dev/null
  git worktree add --quiet --detach "$DIR/$name" "$commit"
  echo "base $name: $commit"
done 3<"$DIR/names"
