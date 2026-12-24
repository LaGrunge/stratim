#!/bin/sh
# Copyright 2026 LaGrunge
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# scripts/e2e-part.sh <part> <parts> [files…]: runs one part of the page tests.
# They are dealt one by one, as cards: tests that take long stand together (of
# one file, of one browser), and so each part gets as many of them. --shard
# would cut the list in pieces, one of them with all of WebKit.
set -eu
part=$1 parts=$2
shift 2
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

fail() {
  echo "e2e-part.sh: $*" >&2
  exit 1
}

# list <file> <arguments of playwright…>: writes the tests of these, one a line.
# Not in a pipe, which would hide that the listing failed
list() {
  to=$1
  shift
  pnpm exec playwright test --list "$@" > "$dir/out" || {
    cat "$dir/out" >&2
    fail 'the tests could not be listed'
  }
  grep '^  \[' "$dir/out" > "$to" || fail 'there are no tests'
  told=$(sed -n 's/^Total: \([0-9]*\) tests\{0,1\} .*/\1/p' "$dir/out")
  [ "$(wc -l < "$to")" -eq "${told:-0}" ] || fail "$(wc -l < "$to") tests are listed, of ${told:-an unknown number}"
}

list "$dir/all" "$@"
awk -v part="$part" -v parts="$parts" 'NR % parts == part % parts' "$dir/all" > "$dir/part"
count=$(wc -l < "$dir/part")
[ "$count" -gt 0 ] || fail "part $part of $parts has no tests"
# a test whose name does not lead back to it (a space at its end) would run in no part
list "$dir/found" --test-list "$dir/part"
diff "$dir/part" "$dir/found" || fail 'these tests are not found by their names'
echo "part $part of $parts: $count of $(wc -l < "$dir/all") tests"
pnpm exec playwright test --test-list "$dir/part"
