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

import { describe, expect, it } from 'vitest';
import type { PullView } from '../api/types';
import { groupWaits, teamOf } from './team';
import { linesOf, mixed, moveLines, tasksOf, waitedFor, whatOf } from './teamRows';

const pull = (number: number, author: string, group: string, extra: Partial<PullView> = {}): PullView => ({
  repo: 'o/r',
  repo_id: 1,
  number,
  title: '',
  draft: false,
  head_sha: '',
  attempt: 1,
  bucket: 'green',
  workflows: [],
  author,
  group,
  target_branch: 'main',
  mover_role: 'author',
  movers: [author],
  reviews: 'read',
  waiting_since: '2026-12-01T00:00:00Z',
  ...extra,
});
const asked = (login: string, task = 'review') => ({
  login,
  team: false,
  requested: true,
  task,
  task_since: '2026-12-01T00:00:00Z',
});
const base = (number: number, author: string, owner: string, ...to: string[]) =>
  pull(number, author, 'main_red', { mover_role: 'main_owner', movers: [owner], reviewers: to.map((l) => asked(l)) });
const of = (pulls: PullView[], login: string) =>
  teamOf(pulls, undefined, undefined).people.find((p) => p.key === login)!;
const tasks = (pulls: PullView[], login: string) =>
  linesOf(of(pulls, login))[1]!.map((l) => tasksOf(l.ws!).map((t) => [t.to, t.who.map((p) => p.login)]));

describe('one pull request that waits for a review and for its base', () => {
  it('each is told to do what is theirs', () => {
    expect(tasks([base(1, 'a', 'owner', 'x', 'y')], 'a')).toEqual([
      [
        ['to review', ['x', 'y']],
        ['to fix the base', ['owner']],
      ],
    ]);
  });

  it('who is waited for in both roles is named in both, and it is one pull request', () => {
    const pulls = [base(1, 'a', 'owner', 'owner')];
    expect(tasks(pulls, 'a')).toEqual([
      [
        ['to review', ['owner']],
        ['to fix the base', ['owner']],
      ],
    ]);
    expect(waitedFor(of(pulls, 'a')).map((g) => whatOf(g.waits))).toEqual(['1 PR']);
    const keys = linesOf(of(pulls, 'owner')).flatMap((side) => side.map((l) => l.key));
    expect(new Set(keys).size).toBe(keys.length);
  });
});

it('what is waited for of one person, in two words', () => {
  const say = (...pulls: PullView[]) => groupWaits(of(pulls, 'a').waits).map((g) => whatOf(g.waits));
  const review = (n: number, task?: string) => pull(n, 'a', 'approved_merge', { reviewers: [asked('b', task)] });
  expect(say(review(1))).toEqual(['review']);
  expect(say(review(1, 're_review'))).toEqual(['re-review']);
  expect(say(review(1), review(2, 're_review'))).toEqual(['2 reviews']);
  expect(say(base(1, 'a', 'b'), base(2, 'a', 'b'))).toEqual(['fix the base']);
  expect(say(base(1, 'a', 'b'), review(2))).toEqual(['2 PRs']);
  const asks = (n: number) => pull(n, 'b', 'awaiting_author', { unanswered: [{ login: 'a' }] });
  expect(say(asks(1))).toEqual(['answer']);
  expect(say(asks(1), asks(2))).toEqual(['2 answers']);
});

describe('the moves of a person in two lines', () => {
  const red = pull(1, 'a', 'ready_red');
  const rebase = pull(2, 'a', 'conflicts');
  const review = pull(3, 'b', 'awaiting_review', { mover_role: 'reviewer', reviewers: [asked('a')] });
  const say = (...pulls: PullView[]) => moveLines(of(pulls, 'a').moves).map((l) => l.words);

  it('a failed CI by itself while there is room', () => {
    expect(say(red, rebase)).toEqual(['1 to fix', '1 to rebase']);
    expect(say(red, rebase, review)).toEqual(['1 to review', '2 in own PRs']);
    expect(moveLines([])).toEqual([]);
  });

  it('a red base is in nobody’s own pull request', () => {
    const others = base(4, 'b', 'a');
    expect(say(rebase, review, others)).toEqual(['1 to review', '2 to sort out']);
    expect(mixed(of([rebase, others], 'a').moves)).toBe('2 to sort out');
  });
});

it('a line for each pull request, and a key of its own', () => {
  const pulls = [pull(1, 'a', 'reviewers_silent', { reviewers: [asked('b'), asked('c')] })];
  const [moves, waits] = linesOf(of(pulls, 'a'));
  expect([moves!.length, waits!.length, waits![0]!.ws!.length]).toEqual([1, 1, 2]);
  expect(linesOf('*bots', pulls)[0]!.map((l) => l.key)).toEqual(['*bots/o/r#1']);
});
