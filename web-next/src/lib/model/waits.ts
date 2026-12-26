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

// The map of who waits for whom: a thread from each person who waits to each
// who can move it, and the places of both so that few threads cross. A place
// tells who waits next to it and nothing else: it is no order of merit.
import { groupWaits, isLate, markOf, oldest, type Mark, type Person, type Wait } from './team';

/** The place of the admins of the repositories, who have no name. */
export const ADMIN = '*admin';

/** From who waits to who can move it, by their keys. */
export interface Thread {
  from: Person;
  to: string;
  waits: Wait[];
  since: string | undefined;
  /** of the one it tells the age of */
  mark: Mark;
}

export function threadsOf(people: readonly Person[], now: number): Thread[] {
  return people.flatMap((from) =>
    groupWaits(from.waits).flatMap((g) => {
      if (g.kind !== 'person' && g.kind !== 'admin') return [];
      const o = oldest(g.waits, (w: Wait) => isLate(w, now));
      const to = g.on?.key ?? ADMIN;
      return [{ from, to, waits: g.waits, since: o.since, mark: markOf(o, now) }];
    }),
  );
}

/** Who waits, or may do so for all that is known: in the order of the people. */
export const waiting = (people: readonly Person[], threads: readonly Thread[]): string[] => {
  const from = new Set(threads.map((t) => t.from.key));
  return people.filter((p) => from.has(p.key) || p.waits.some((w) => w.kind === 'unread')).map((p) => p.key);
};

/**
 * Whose moves no other person waits for, and who has nothing to do nor to wait
 * for. A reminder is none: it says what the thread to the reviewer does.
 */
export function unasked(people: readonly Person[], threads: readonly Thread[]): Person[] {
  const [from, to] = [new Set(threads.map((t) => t.from.key)), new Set(threads.map((t) => t.to))];
  return people.filter(
    (p) =>
      !to.has(p.key) &&
      (p.moves.some((m) => m.p.group !== 'reviewers_silent') ||
        (!from.has(p.key) && !p.waits.some((w) => w.kind === 'unread'))),
  );
}

type Ends = readonly { from: number; to: string }[];

/** How many pairs of threads cross, by the places of their ends. */
export function crossings(ends: Ends, right: readonly string[]): number {
  let n = 0;
  ends.forEach((a, i) => {
    for (const b of ends.slice(i + 1)) if ((a.from - b.from) * (right.indexOf(a.to) - right.indexOf(b.to)) < 0) n++;
  });
  return n;
}

/**
 * Those who can move it, each near who waits for them: by the mean of their
 * places, then two neighbours change places while fewer threads cross for it.
 */
export function untangle(ends: Ends): string[] {
  const at = new Map<string, number[]>();
  for (const { from, to } of ends) at.set(to, [...(at.get(to) ?? []), from]);
  const mean = new Map([...at].map(([to, x]) => [to, x.reduce((a, b) => a + b, 0) / x.length]));
  const right = [...at.keys()].sort((a, b) => mean.get(a)! - mean.get(b)! || (a < b ? -1 : 1));
  /** the crossings of the threads of two when a is above b */
  const cross = (a: string, b: string) => {
    let n = 0;
    for (const x of at.get(a)!) for (const y of at.get(b)!) if (x > y) n++;
    return n;
  };
  for (let again = true; again; ) {
    again = false;
    for (let i = 0; i + 1 < right.length; i++) {
      const [a, b] = [right[i]!, right[i + 1]!];
      if (cross(b, a) >= cross(a, b)) continue;
      right[i] = b;
      right[i + 1] = a;
      again = true;
    }
  }
  return right;
}

/** The row of each on the right: level with who waits for them where there is room, in their order. */
export function rowsOf(ends: Ends, left: number): Map<string, number> {
  const right = untangle(ends);
  const last = Math.max(left, right.length) - 1;
  const at = right.map((to) => {
    const y = ends.filter((e) => e.to === to).map((e) => e.from);
    return Math.round(y.reduce((a, b) => a + b, 0) / y.length);
  });
  for (let i = 1; i < at.length; i++) at[i] = Math.max(at[i]!, at[i - 1]! + 1);
  for (let i = at.length - 1; i >= 0; i--) at[i] = Math.min(at[i]!, last - (at.length - 1 - i));
  return new Map(right.map((to, i) => [to, at[i]!]));
}
