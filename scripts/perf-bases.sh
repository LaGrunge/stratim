#!/usr/bin/env bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# The bases the speed gates compare this tree with, checked out into DIR:
# DIR/<name> each, and DIR/bases listing them, a line "name commit" each
# (perfreport bench|ui -runs read it).
#
# On a pull request the base is main (BASE). At night (PERF_NIGHT=1) there
# are two: weekly, the commit of the last green night of the cron PERF_CRON
# on main a week old or older, from the Stratim API (STRATIM_API_URL,
# STRATIM_API_TOKEN, CI_REPO_ID), and anchor, the commit of
# scripts/perf-anchor. Without a green night that old the night has the
# anchor only, and the list says so.
#
# Needs git with the bases fetchable from origin, and Go at night.
#
#   scripts/perf-bases.sh DIR

set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIR="${1:?usage: perf-bases.sh DIR}"
mkdir -p "$DIR" && DIR="$(cd "$DIR" && pwd)"

if [ "${PERF_NIGHT:-}" = 1 ]; then
  bases="$(cd "$SRC" && go run ./tools/perfreport bases -cron "${PERF_CRON:?the cron of the night}" -anchor scripts/perf-anchor)"
else
  bases="main ${BASE:-main}"
fi

: >"$DIR/bases"
while read -r name rev <&3; do
  if [ "${name:0:1}" = "#" ]; then
    note="$name $rev"
    echo "${note#\# }"
    echo "$note" >>"$DIR/bases"
    continue
  fi
  git -C "$SRC" fetch --quiet --depth=1 origin "$rev"
  git -C "$SRC" worktree add --quiet --detach "$DIR/$name" FETCH_HEAD
  commit="$(git -C "$DIR/$name" rev-parse HEAD)"
  echo "base $name: $commit"
  echo "$name $commit" >>"$DIR/bases"
done 3<<<"$bases"
