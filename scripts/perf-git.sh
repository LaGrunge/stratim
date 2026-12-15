# shellcheck shell=bash
#
# Copyright 2026 LaGrunge
# Licensed under the Apache License, Version 2.0.
#
# The git of the speed gates, sourced by perf-bases.sh and
# perf-anchor-check.sh; it sources nothing.
#
#   perf_fetch SRC DEPTH REV   makes the commit of REV (a whole commit, or
#                              a branch of origin) one of SRC's and prints
#                              it. A commit SRC has is not fetched; one it
#                              has not is fetched DEPTH commits deep into a
#                              shallow clone (as CI's), whole into a whole
#                              one, which stays whole. No history SRC has is
#                              cut: the commit fetched is none of it.

perf_fetch() {
  local src="$1" depth="$2" rev="$3" commit
  if [[ "$rev" =~ ^[0-9a-f]{40}$ ]]; then
    commit="$rev"
  else
    commit="$(git -C "$src" ls-remote origin "refs/heads/$rev" | cut -f1)"
    if [ -z "$commit" ]; then
      echo "error: origin has no branch $rev" >&2
      return 1
    fi
  fi
  if ! git -C "$src" cat-file -e "$commit^{commit}" 2>/dev/null; then
    if [ "$(git -C "$src" rev-parse --is-shallow-repository)" = true ]; then
      git -C "$src" fetch --quiet --depth="$depth" origin "$commit"
    else
      git -C "$src" fetch --quiet origin "$commit"
    fi
  fi
  echo "$commit"
}
