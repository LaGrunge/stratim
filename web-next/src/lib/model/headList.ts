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

// What Main alone tells of its rows: how many stand how, and what broke one.
import type { HeadBreak, HeadView } from '../api/types';
import { shortAgo } from '../time';
import { clockTime, lately, standOf, type Stand } from './heads';

/** When something was, by the clock while that is of the last hours: 02:00, 3d ago. */
export const clockOrAgo = (iso: string, now: number) => (lately(iso, now) ? clockTime(iso) : shortAgo(iso, now));

/** The page's head line: how many rows stand how, the worst first; trouble is told in red. */
export function headCounts(items: readonly HeadView[], now: number): { text: string; trouble: boolean }[] {
  const n = new Map<Stand, number>();
  for (const h of items) n.set(standOf(h, now), (n.get(standOf(h, now)) ?? 0) + 1);
  const words: [Stand, string, boolean?][] = [
    ['red', 'red', true],
    ['missed', 'did not start', true],
    ['once', 'red once', true],
    ['green', 'green'],
    ['running', 'running'],
    ['queued', 'waiting'],
    ['waits', n.get('waits') === 1 ? 'waits for an agent' : 'wait for an agent'],
    ['off', 'off'],
  ];
  return words
    .filter(([stand]) => n.has(stand) || stand === 'green')
    .map(([stand, word, trouble]) => ({ text: `${n.get(stand) ?? 0} ${word}`, trouble: !!trouble }));
}

/** The pushes since the last green run, in a few words. */
export function sinceGreen(b: HeadBreak): string {
  if (!b.last_green) return 'no green run is known';
  if (b.last_green.commit === b.red_since.commit) return `the same commit was green in #${b.last_green.number}`;
  if (!b.suspects_total) return `no push is known since the last green #${b.last_green.number}`;
  return `${b.suspects_total} ${b.suspects_total === 1 ? 'push' : 'pushes'} since the last green #${b.last_green.number}`;
}

/** The rows in the order given; those that were there keep their places while held. */
export function inPlace<T>(items: readonly T[], was: readonly string[], key: (x: T) => string, held: boolean): T[] {
  if (!held) return [...items];
  const at = new Map(was.map((k, i) => [k, i]));
  return [...items].sort((a, b) => (at.get(key(a)) ?? was.length) - (at.get(key(b)) ?? was.length));
}
