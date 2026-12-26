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
import judged from '../../../fixtures/moves.json';
import type { PullView } from '../api/types';
import {
  ageWords,
  groupWaits,
  isLate,
  longWaits,
  markOf,
  markOfAge,
  moveOf,
  myPulls,
  nobodyWhy,
  oldest,
  personKey,
  phrase,
  teamOf,
  waitsByPull,
  whyOf,
} from './team';

const NOW = Date.parse('2026-12-01T12:00:00Z');
const ago = (h: number) => new Date(NOW - h * 3600_000).toISOString().replace('.000', '');

let n = 0;
const pull = (author: string, group: string, mover_role: string, extra: Partial<PullView> = {}): PullView => ({
  repo: 'o/r',
  repo_id: 1,
  number: ++n,
  title: 'A title',
  author,
  draft: false,
  head_sha: 'abc',
  attempt: 1,
  bucket: 'green',
  workflows: [],
  reviews: 'read',
  group,
  mover_role,
  movers: mover_role === 'author' ? [author] : [],
  waiting_since: ago(5),
  ...extra,
});
const owes = (login: string, h: number, task = 'review') => ({
  login,
  team: false,
  requested: true,
  task,
  task_since: ago(h),
});
const review = (author: string, ...of: [string, number, string?][]) =>
  pull(author, 'awaiting_review', 'reviewer', {
    movers: of.map(([l]) => l),
    waiting_since: ago(Math.max(...of.map(([, h]) => h))),
    reviewers: of.map(([l, h, t]) => owes(l, h, t)),
  });

const team = (pulls: PullView[], people: string[] = [], me?: string) =>
  teamOf(pulls, { items: people.map((login) => ({ login, forge_id: 1 })) }, me);
const of = (t: ReturnType<typeof team>, login: string) => t.people.find((p) => p.login === login)!;

describe('who has the move and who waits for whom', () => {
  it('a review owed is the move of the reviewer and the wait of the author', () => {
    const t = team([review('dagny', ['oskar', 60], ['tomasz', 3, 're_review'])]);
    expect(of(t, 'oskar').moves.map((m) => m.verb)).toEqual(['Review']);
    expect(of(t, 'tomasz').moves.map((m) => m.verb)).toEqual(['Review again']);
    expect(of(t, 'dagny').moves).toEqual([]);
    expect(of(t, 'dagny').waits.map((w) => [w.kind, w.on?.login, w.what])).toEqual([
      ['person', 'oskar', 'review'],
      ['person', 'tomasz', 're-review'],
    ]);
  });

  it('a review is owed also while the move is the author’s', () => {
    const t = team([pull('dagny', 'reviewers_silent', 'author', { reviewers: [owes('oskar', 60)] })]);
    expect(phrase(of(t, 'dagny').moves)).toBe('1 to remind');
    expect(of(t, 'dagny').waits.map((w) => w.on?.login)).toEqual(['oskar']);
    expect(phrase(of(t, 'oskar').moves)).toBe('1 to review');
  });

  it('a red base branch is one thing to do for who broke it, and the others wait for them', () => {
    const red = (author: string) =>
      pull(author, 'main_red', 'main_owner', { movers: ['oskar'], target_branch: 'main' });
    const t = team([red('dagny'), red('ines'), red('oskar')]);
    expect(phrase(of(t, 'oskar').moves)).toBe('1 to fix');
    expect(of(t, 'oskar').waits).toEqual([]);
    expect(of(t, 'dagny').waits.map((w) => [w.on?.login, w.what])).toEqual([['oskar', 'fix the base']]);
  });

  it('an admin has no name, a run nobody’s move, and what is not read is not nothing', () => {
    const t = team([
      pull('dagny', 'ci_blocked', 'admin'),
      pull('dagny', 'in_progress', 'none'),
      pull('dagny', 'reviews_unread', 'none', { reviews: 'unread' }),
      pull('dagny', 'ci_only', 'none', { reviews: 'unsupported' }),
      // moments after the server started nothing is told yet
      pull('dagny', '', '', { group: undefined, mover_role: undefined, movers: undefined, reviews: undefined }),
    ]);
    expect(groupWaits(of(t, 'dagny').waits).map((g) => [g.kind, g.waits.length])).toEqual([
      ['admin', 1],
      ['ci', 1],
      ['unread', 2],
      ['rest', 1],
    ]);
    expect([t.unread, t.unsupported, t.total]).toEqual([2, 1, 5]);
  });

  it('CI that fails and runs on is to be fixed already', () => {
    const red = (group: string, also?: string[]) => {
      const p = pull('dagny', group, 'author', { also });
      return [moveOf(p).verb, whyOf(p)];
    };
    for (const group of ['ready_red', 'draft_red']) {
      expect(red(group, ['behind', 'ci_running'])).toEqual(['Fix CI', 'CI is failing, the run goes on']);
      expect(red(group, ['behind'])).toEqual(['Fix CI', 'CI failed']);
    }
  });

  it('bots are no people: their pull requests are by themselves, a review of one is still owed', () => {
    const bot = { author_bot: true };
    const t = team([
      pull('renovate[bot]', 'no_reviewer', 'author', { ...bot, movers: [], orphan: 'bot_author' }),
      { ...review('renovate[bot]', ['oskar', 3]), ...bot },
    ]);
    expect(t.people.map((p) => p.login)).toEqual(['oskar']);
    expect(t.bots).toHaveLength(2);
    // what nobody will move of them is among all that nobody will
    expect(t.nobody).toEqual(t.bots.filter((p) => p.orphan));
    expect(nobodyWhy(t.bots.find((p) => p.orphan)!)).toBe('opened by a bot');
  });

  it('what nobody will move is told as such, and with its author when there is one', () => {
    const t = team([
      pull('', 'ready_red', 'author', { movers: [], orphan: 'no_author' }),
      pull('dagny', 'main_red', 'main_owner', { orphan: 'no_main_owner' }),
      pull('dagny', 'dnm', 'none', { orphan: 'parked' }),
      pull('dagny', 'later_group', 'none', { orphan: 'later_reason' }),
    ]);
    expect(t.nobody).toHaveLength(4);
    expect(of(t, 'dagny').waits.map((w) => w.kind)).toEqual(['nobody', 'nobody', 'nobody']);
    expect(t.nobody.map(nobodyWhy)).toContain('later reason');
    expect(t.people).toHaveLength(1);
  });

  it('one person whatever the case of the login; the user first, the others by name, who has nothing apart', () => {
    const t = team([review('Dagny', ['oskar', 1]), review('oskar', ['dagny', 1])], ['yuki', 'Anna', 'DAGNY'], 'Mira');
    expect(t.people.map((p) => p.login)).toEqual(['Mira', 'DAGNY', 'oskar']);
    expect(t.free.map((p) => p.login)).toEqual(['Anna', 'yuki']);
    expect(of(t, 'DAGNY').moves).toHaveLength(1);
  });

  it('nothing open: everybody is free; without the list of people those of the pull requests are there', () => {
    expect(team([], ['yuki'], 'mira').free.map((p) => p.login)).toEqual(['mira', 'yuki']);
    expect(team([], ['yuki'], 'mira').people).toEqual([]);
    const t = teamOf([review('dagny', ['oskar', 1])], undefined, undefined);
    expect(t.people.map((p) => p.login)).toEqual(['dagny', 'oskar']);
  });

  it('a team that is asked is nobody; a group of later is told by its name', () => {
    const t = team([
      pull('dagny', 'no_reviewer', 'author', { reviewers: [{ login: 'o/team', team: true, requested: true }] }),
      pull('ines', 'needs_label', 'author'),
      pull('kim', 'needs_legal', 'lawyer', { movers: ['lea'] }),
    ]);
    expect(t.people.map((p) => p.login)).toEqual(['dagny', 'ines', 'kim', 'lea']);
    expect(whyOf(of(t, 'dagny').moves[0]!.p)).toBe('only a team was asked to review it');
    expect([of(t, 'ines').moves[0]!.verb, whyOf(of(t, 'ines').moves[0]!.p)]).toEqual(['Move it', 'needs label']);
    expect(of(t, 'kim').waits[0]!.on?.login).toBe('lea');
  });

  it('one nobody approved, as none has to, is not told as approved', () => {
    for (const group of ['approved_merge', 'approved_behind', 'approved_blocked']) {
      const approved = pull('a', group, 'author');
      const free = { ...approved, unreviewed: true };
      expect(whyOf(approved)).toMatch(/^approved/);
      expect(whyOf(free)).toContain('no review is required');
      expect(whyOf(free)).not.toContain('approved');
      expect(moveOf(free).verb).toBe(moveOf(approved).verb);
    }
  });

  it('what no CI ran on is not told as green', () => {
    const free = { unreviewed: true };
    const no = (tag: 'no_ci' | 'ci_outdated', extra = {}) =>
      pull('a', 'approved_merge', 'author', { also: [tag], ...extra });
    expect([moveOf(no('no_ci')).verb, whyOf(no('no_ci'))]).toEqual(['Merge', 'approved, no CI ran']);
    expect(whyOf(no('no_ci', free))).toBe('no review is required, no CI ran');
    for (const p of [no('ci_outdated'), no('ci_outdated', free)])
      expect([moveOf(p).verb, whyOf(p)]).toEqual(['Run CI', 'no build of this commit']);
  });

  it('a head without a run is run, one whose run was stopped is run again', () => {
    expect(moveOf(pull('a', 'no_ci', 'author')).verb).toBe('Run CI');
    expect(moveOf(pull('a', 'draft_no_ci', 'author', { head: {} as never })).verb).toBe('Rerun CI');
  });
});

describe('who waits for an answer', () => {
  const asked = (group: string, extra: Partial<PullView> = {}) =>
    pull('dagny', group, 'author', {
      waiting_since: ago(90),
      unanswered: [
        { login: 'oskar', since: ago(90) },
        { login: 'ines', since: ago(3) },
      ],
      ...extra,
    });

  it('each who asked waits for the author, since they did', () => {
    const t = team([asked('awaiting_author')]);
    const [oskar, ines] = [of(t, 'oskar').waits, of(t, 'ines').waits];
    expect(oskar.map((w) => [w.kind, w.on?.login, w.what, w.since])).toEqual([['person', 'dagny', 'answer', ago(90)]]);
    expect(phrase(of(t, 'dagny').moves)).toBe('1 to answer');
    expect([isLate(oskar[0]!, NOW), isLate(ines[0]!, NOW)]).toEqual([true, false]);
    // who only asked is not free
    expect(t.free).toEqual([]);
  });

  it('also while the author has another thing to do first: then the wait is not marked', () => {
    const t = team([asked('ready_red', { waiting_since: ago(1) })]);
    expect(phrase(of(t, 'dagny').moves)).toBe('1 to fix');
    expect(of(t, 'oskar').waits.map((w) => isLate(w, NOW))).toEqual([false]);
    expect(longWaits([asked('ready_red', { waiting_since: ago(1) })], NOW)).toEqual([]);
  });

  it('a bot is waited for by nobody', () => {
    expect(of(team([asked('awaiting_author', { author_bot: true })]), 'oskar')).toBeUndefined();
  });
});

describe('what waits too long', () => {
  const long = (p: PullView) => longWaits([p], NOW).map((w) => [w.verb, w.who, w.since]);

  it('from three plain days, and more from seven', () => {
    expect(long(review('dagny', ['oskar', 71]))).toEqual([]);
    expect(long(review('dagny', ['oskar', 73], ['tomasz', 2]))).toEqual([['Review', ['oskar', 'tomasz'], ago(73)]]);
    const mark = (h: number) => {
      const [m] = of(team([review('dagny', ['oskar', h])]), 'oskar').moves;
      return [markOf(m!, NOW), markOfAge(m!.since, NOW)];
    };
    expect([1, 71.9, 72, 167.9, 168, 900].map((h) => mark(h))).toEqual(
      ['', '', 'long', 'long', 'over', 'over'].map((m) => [m, m]),
    );
    expect(markOfAge(undefined, NOW)).toBe('');
  });

  it('is told in words: one of a kind, whole ones only, and never less than a minute', () => {
    const told = [0, 1 / 60, 1.9 / 60, 2 / 60, 59 / 60, 1, 1.9, 2, 23.9, 24, 47.9, 48].map((h) =>
      ageWords(ago(h), NOW),
    );
    const words = '1 minute,1 minute,1 minute,2 minutes,59 minutes,1 hour,1 hour,2 hours,23 hours,1 day,1 day,2 days';
    expect(told).toEqual(words.split(','));
    expect(ageWords(ago(-1), NOW), 'the clock of the server is ahead').toBe('1 minute');
    expect(ageWords(undefined, NOW)).toBe('1 minute');
  });

  it('nobody waits for what is not to be merged, whatever its CI', () => {
    const old = { waiting_since: ago(900), reviewers: [owes('b', 900)] };
    for (const group of ['ready_red', 'ci_blocked', 'no_ci', 'dormant']) {
      expect(long(pull('a', group, 'author', old)), group).toHaveLength(1);
      expect(long(pull('a', group, 'author', { ...old, also: ['do_not_merge'] })), group).toEqual([]);
    }
  });

  it('is told by who can move it, the silent reviewers; the reminder is as old', () => {
    const p = pull('dagny', 'reviewers_silent', 'author', { waiting_since: ago(90), reviewers: [owes('oskar', 90)] });
    expect(long(p)).toEqual([['Review', ['oskar'], ago(90)]]);
    const t = team([p]);
    expect(isLate(of(t, 'dagny').moves[0]!, NOW)).toBe(true);
    expect(isLate(of(t, 'oskar').moves[0]!, NOW)).toBe(true);
  });

  it('an admin, a bot and nobody stand for who has no name', () => {
    const since = { waiting_since: ago(90), movers: [] };
    expect(long(pull('a', 'ci_blocked', 'admin', since))[0]![1]).toBe('admin');
    expect(long(pull('b[bot]', 'ready_red', 'author', { ...since, author_bot: true }))[0]![1]).toBe('bot');
    expect(long(pull('', 'ready_red', 'author', { ...since, orphan: 'no_author' }))[0]![1]).toBe('nobody');
  });

  it('not a draft, nor what is parked or asleep, but a review nobody gave in weeks', () => {
    const old = { waiting_since: ago(900) };
    expect(long(pull('a', 'draft_red', 'author', { ...old, draft: true }))).toEqual([]);
    expect(long(pull('a', 'dnm', 'none', { ...old, reviewers: [owes('b', 900)] }))).toEqual([]);
    expect(long(pull('a', 'dormant', 'author', old))).toEqual([]);
    expect(long(pull('a', 'dormant', 'author', { ...old, reviewers: [owes('b', 900)] }))).toHaveLength(1);
  });

  it('nor what its author left, where CI has the first word: that is told beside the group', () => {
    const left = { waiting_since: ago(800), also: ['dormant'] };
    for (const group of ['ready_red', 'no_ci', 'ci_blocked', 'main_red']) {
      const p = pull('a', group, group === 'ci_blocked' ? 'admin' : 'author', left);
      expect(long(p), group).toEqual([]);
      expect(isLate(moveOf(p), NOW), group).toBe(false);
    }
    expect(long(pull('a', 'ready_red', 'author', { ...left, also: ['open_threads'] }))).toHaveLength(1);
  });

  // the row, the thread and the list of the longest all ask the same
  it.each(['in_progress:none', 'approved_merge:author', 'awaiting_author:author', 'main_red:main_owner'])(
    'a review that is owed is late whoever has the move: %s',
    (of) => {
      const [group, role] = of.split(':') as [string, string];
      const p = pull('dagny', group, role, { reviewers: [owes('oskar', 144)], waiting_since: ago(1) });
      expect(long(p)).toEqual([['Review', ['oskar'], ago(144)]]);
      const t = team([p]);
      expect(t.people.find((x) => x.login === 'oskar')!.moves.some((m) => isLate(m, NOW))).toBe(true);
      expect(t.people.find((x) => x.login === 'dagny')!.waits.some((w) => isLate(w, NOW))).toBe(true);
    },
  );

  it('of a review and a move that are both late the one that waits longer', () => {
    const merge = (review: number) =>
      pull('dagny', 'approved_merge', 'author', { reviewers: [owes('oskar', review)], waiting_since: ago(120) });
    expect(long(merge(100))).toEqual([['Merge', ['dagny'], ago(120)]]);
    expect(long(merge(144))).toEqual([['Review', ['oskar'], ago(144)]]);
  });

  it('nothing is late while nobody has the move', () => {
    const p = pull('b[bot]', 'ci_only', 'none', { waiting_since: ago(120), author_bot: true });
    expect(long(p)).toEqual([]);
    expect(isLate(moveOf(p), NOW)).toBe(false);
  });

  it('the age told is of the oldest that is late, else of the oldest', () => {
    const [a, b, c] = [{ since: ago(90) }, { since: ago(50) }, { since: undefined }];
    expect(oldest([c, b, a], () => false)).toBe(a);
    expect(oldest([a, b, c], (x) => x === b)).toBe(b);
  });
});

it('phrases: by what there is to do, several things in one', () => {
  const t = team([
    pull('a', 'conflicts', 'author'),
    pull('a', 'approved_merge', 'author'),
    pull('b', 'no_reviewer', 'author'),
  ]);
  expect(phrase(of(t, 'b').moves)).toBe('1 no reviewer');
  expect(phrase(of(t, 'a').moves)).toBe('2 to sort out');
});

it('one pull request that waits for two is one line', () => {
  const t = team([review('a', ['b', 1], ['c', 2]), review('a', ['b', 3])]);
  expect(waitsByPull(of(t, 'a').waits).map((w) => w.length)).toEqual([1, 2]);
});

it('a login is one person in any case; on another forge it may be another', () => {
  expect(personKey('Dagny')).toBe(personKey('DAGNY'));
  expect(personKey('Dagny', 1)).toBe(personKey('dagny', 1));
  expect(personKey('dagny', 1)).not.toBe(personKey('dagny', 2));
  // the pull requests do not tell the forge: the two of the list are one
  const items = [1, 2].map((forge_id) => ({ login: 'dagny', forge_id }));
  expect(teamOf([], { items }, undefined).free).toHaveLength(1);
});

it('the moves the server counts are those that are told here', () => {
  const pulls = judged.pulls as unknown as PullView[];
  for (const [login, n] of Object.entries(judged.moves)) {
    const p = teamOf(pulls, undefined, 'nobody').people.find((x) => x.key === personKey(login));
    expect(myPulls(p?.moves ?? []), login).toHaveLength(n);
  }
});
