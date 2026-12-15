#!/usr/bin/env bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# The bases the speed gates compare this tree with, checked out into DIR:
# DIR/<name> each, and DIR/bases, their list as perfreport bases writes it
# (perfreport bench|ui -runs read it).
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
# shellcheck source=scripts/perf-sides.sh
source "$SRC/scripts/perf-sides.sh"
DIR="${1:?usage: perf-bases.sh DIR}"
mkdir -p "$DIR" && DIR="$(cd "$DIR" && pwd)"
read -ra PERFREPORT <<<"${PERFREPORT:-go run ./tools/perfreport}"

cd "$SRC"
if [ "${PERF_NIGHT:-}" = 1 ]; then
  "${PERFREPORT[@]}" bases -night -cron "${PERF_CRON:?the cron of the night}" -anchor scripts/perf-anchor -out "$DIR/bases"
else
  perf_fetch "$SRC" 1 "${BASE:-main}"
  "${PERFREPORT[@]}" bases -main "$(git rev-parse FETCH_HEAD)" -out "$DIR/bases"
fi

for name in $(perf_base_names "$DIR/bases"); do
  commit="$(perf_base_commit "$DIR/bases" "$name")"
  perf_fetch "$SRC" 1 "$commit"
  git worktree add --quiet --detach "$DIR/$name" "$commit"
  echo "base $name: $commit"
done
