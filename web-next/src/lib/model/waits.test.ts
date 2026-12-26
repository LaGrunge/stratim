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

import { expect, it } from 'vitest';
import type { PullView } from '../api/types';
import { teamOf } from './team';
import { ADMIN, crossings, rowsOf, threadsOf, unasked, untangle, waiting } from './waits';

const NOW = Date.parse('2026-12-01T12:00:00Z');
const ago = (h: number) => new Date(NOW - h * 3600_000).toISOString();
const pull = (number: number, author: string, h: number, ...to: string[]): PullView => ({
  repo: 'o/r',
  repo_id: 1,
  number,
  title: '',
  author,
  draft: false,
  head_sha: '',
  attempt: 1,
  bucket: 'green',
  workflows: [],
  group: 'awaiting_review',
  mover_role: 'reviewer',
  waiting_since: ago(h),
  reviewers: to.map((login) => ({ login, team: false, requested: true, task: 'review', task_since: ago(h) })),
});

it('a thread is of two people, with all that waits between them', () => {
  const pulls = [pull(1, 'a', 3, 'c'), pull(2, 'a', 90, 'c', 'b'), { ...pull(3, 'b', 1), mover_role: 'admin' }];
  const t = teamOf(pulls, undefined, undefined);
  const threads = threadsOf(t.people, NOW);
  expect(threads.map((x) => [x.from.key, x.to, x.waits.length, x.since, x.mark])).toEqual([
    ['a', 'c', 2, ago(90), 'long'],
    ['a', 'b', 1, ago(90), 'long'],
    ['b', ADMIN, 1, ago(1), ''],
  ]);
  expect(waiting(t.people, threads)).toEqual(['a', 'b']);
});

it('who waits for what is not read yet is on the map without a thread', () => {
  const t = teamOf([{ ...pull(1, 'a', 1), group: 'reviews_unread', mover_role: 'none' }], undefined, undefined);
  expect(waiting(t.people, threadsOf(t.people, NOW))).toEqual(['a']);
});

it('who asked the author has a thread to them, and what an admin is to do is late as in a row', () => {
  const asks = {
    ...pull(1, 'a', 200),
    group: 'awaiting_author',
    mover_role: 'author',
    movers: ['a'],
    unanswered: [{ login: 'b', since: ago(200) }],
  };
  const run = { ...pull(2, 'c', 90), group: 'ci_blocked', mover_role: 'admin' };
  const t = teamOf([asks, run], undefined, undefined);
  const threads = threadsOf(t.people, NOW);
  expect(threads.map((x) => [x.from.key, x.to, x.waits[0]!.what, x.mark])).toEqual([
    ['b', 'a', 'answer', 'over'],
    ['c', ADMIN, 'to approve', 'long'],
  ]);
  expect(unasked(t.people, threads)).toEqual([]);
});

it('a move no other person waits for is one’s own, a reminder is not', () => {
  const merge = { ...pull(1, 'a', 1), group: 'approved_merge', mover_role: 'author', movers: ['a'] };
  const remind = { ...pull(2, 'b', 60, 'c'), group: 'reviewers_silent', mover_role: 'author', movers: ['b'] };
  const t = teamOf([merge, remind], undefined, 'me');
  // the user, with nothing at all, is there too
  expect(unasked(t.people, threadsOf(t.people, NOW)).map((p) => p.key)).toEqual(['me', 'a']);
});

it('fewer threads cross than by name', () => {
  // made up, the same each time
  let seed = 7;
  const random = (n: number) => (seed = (seed * 16807) % 2147483647) % n;
  for (let round = 0; round < 20; round++) {
    const ends = Array.from({ length: 40 }, () => ({ from: random(20), to: 'p' + random(25) }));
    const byName = [...new Set(ends.map((e) => e.to))].sort();
    const right = untangle(ends);
    expect([...right].sort()).toEqual(byName);
    expect(crossings(ends, right)).toBeLessThan(crossings(ends, byName));
  }
});

it('each on the right has a row of their own, level with who waits', () => {
  const rows = rowsOf(
    [
      { from: 3, to: 'x' },
      { from: 0, to: 'y' },
      { from: 3, to: 'z' },
    ],
    5,
  );
  expect(Object.fromEntries(rows)).toEqual({ y: 0, x: 3, z: 4 });
  // more of them than wait
  const many = rowsOf(
    ['a', 'b', 'c', 'd'].map((to) => ({ from: 0, to })),
    1,
  );
  expect([...many.values()]).toEqual([0, 1, 2, 3]);
});

it('600 threads are untangled at once', () => {
  const ends = Array.from({ length: 600 }, (_, i) => ({ from: (i * 7) % 25, to: 'p' + ((i * 11 + (i % 13)) % 60) }));
  const start = performance.now();
  rowsOf(ends, 25);
  expect(performance.now() - start).toBeLessThan(200);
});
