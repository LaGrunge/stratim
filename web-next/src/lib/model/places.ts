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

// The places of things that somebody points at or has open: those there stay
// where they are, also when they are gone, and what is new comes last.

/** kept itself, when nothing is new. */
export function keepPlaces(kept: readonly string[], ideal: readonly string[]): readonly string[] {
  const there = new Set(kept);
  const more = ideal.filter((k) => !there.has(k));
  return more.length ? [...kept, ...more] : kept;
}

/** The same of rows with gaps between them. */
export function keepRows(kept: ReadonlyMap<string, number>, ideal: ReadonlyMap<string, number>) {
  const more = [...ideal.keys()].filter((k) => !kept.has(k));
  if (!more.length) return kept;
  const end = Math.max(-1, ...kept.values()) + 1;
  return new Map([...kept, ...more.map((k, i) => [k, end + i] as const)]);
}

/** What stands at the places: as it is now, what is gone as it was last. */
export const keepLast = <T>(places: readonly string[], now: ReadonlyMap<string, T>, last: ReadonlyMap<string, T>) =>
  new Map(places.flatMap((k) => (now.has(k) || last.has(k) ? [[k, (now.get(k) ?? last.get(k))!] as const] : [])));
