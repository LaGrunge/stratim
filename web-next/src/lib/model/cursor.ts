// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// The arithmetic of a list's cursor (j/k), by the keys of its rows. Pure, so
// it is tested without a browser; useListCursor (lib/hooks.ts) holds it.

export interface Cursor {
  /** the row it is on */
  key: string;
  /** where that row was last seen */
  at: number;
}

/**
 * The index a move by delta leads to, undefined in an empty list. No cursor
 * starts at the end it comes from; one whose row is gone goes on from where
 * the row was: down to the row that took its place, up to the one before.
 */
export function moveCursor(keys: readonly string[], cursor: Cursor | undefined, delta: number): number | undefined {
  const last = keys.length - 1;
  if (last < 0) return undefined;
  if (!cursor) return delta > 0 ? 0 : last;
  const found = keys.indexOf(cursor.key);
  const to = found >= 0 ? found + delta : delta > 0 ? cursor.at + delta - 1 : cursor.at + delta;
  return Math.min(last, Math.max(0, to));
}
