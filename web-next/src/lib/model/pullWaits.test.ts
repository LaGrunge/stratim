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
import type { PullReviewer, PullView } from '../api/types';
import { pipe, pull } from '../testing';
import { elseOf, findPeople, hasReviewer, kindsOf, reminderOf, waitOf, whyWait } from './pullWaits';
import { markOf } from './team';

const NOW = Date.parse('2026-12-20T12:00:00Z');
const ago = (days: number) => new Date(NOW - days * 86_400_000).toISOString();
const asked = (login: string, days: number, task: PullReviewer['task'] = 'review'): PullReviewer => ({
  login,
  team: false,
  requested: true,
  task,
  task_since: ago(days),
});
const of = (group: string, mover_role: string, extra: Partial<PullView> = {}) =>
  pull(1, 'green', { author: 'ann', group, mover_role, waiting_since: ago(1), reviews: 'read', ...extra });
const said = (p: PullView, me?: string, mayApprove = false) => {
  const w = waitOf(p, me, mayApprove);
  return [w.verb, w.who.map((x) => x.login).join() || w.text, markOf(w, NOW)].join(' · ').replace(/ · $/, '');
};

describe('what a pull request waits for', () => {
  it('its author, who is you for themselves', () => {
    const p = of('conflicts', 'author', { movers: ['ann'], waiting_since: ago(4) });
    expect(said(p, 'bob')).toBe('Rebase · its author · long');
    expect(said(p, 'Ann')).toBe('Rebase · ann · long');
  });

  it('of several reviewers the user, else who has had it longest, and how long that one has', () => {
    const p = of('awaiting_review', 'reviewer', {
      movers: ['carl', 'dora'],
      reviewers: [asked('carl', 1, 're_review'), asked('dora', 8)],
    });
    expect(said(p, 'ann')).toBe('Review · dora,carl · over');
    expect(said(p, 'CARL')).toBe('Review again · carl,dora');
  });

  it('a review while the reviewers are silent, and whose the reminder is', () => {
    const p = of('reviewers_silent', 'author', { movers: ['ann'], reviewers: [asked('carl', 8)] });
    expect(said(p, 'ann')).toBe('Review · carl · over');
    expect(reminderOf(p, 'ann')).toBe('reminder is yours');
    expect(reminderOf(p, 'carl')).toBe('reminder is its author’s');
    expect(reminderOf({ ...p, movers: undefined, orphan: 'bot_author' }, 'carl')).toBe('reminder is nobody’s');
    expect([...kindsOf(p)]).toEqual(['review', 'remind']);
  });

  it('a review that is owed beside the move of another', () => {
    const p = of('awaiting_author', 'author', { movers: ['ann'], reviewers: [asked('carl', 1), asked('dora', 2)] });
    expect(said(p, 'ann')).toBe('Answer · ann');
    expect(elseOf(waitOf(p, 'ann'), 'ann')).toEqual(['review of dora +1']);
    expect(elseOf(waitOf(p, 'carl'), 'carl')).toEqual(['your review +1']);
    expect([...kindsOf(p)]).toEqual(['review', 'answer']);
  });

  it('nobody, where it is not to be merged or nobody has the move', () => {
    const parked = of('dnm', 'none', { orphan: 'parked', waiting_since: ago(30) });
    expect(said(parked)).toBe('Do not merge · nobody’s move');
    expect(said({ ...parked, reviewers: [asked('carl', 9)] })).toBe('Review · carl');
    // it is somebody's again when its title changes: Team does not count it either
    expect(said({ ...parked, orphan: undefined })).toBe('Do not merge · its title says so');
    const unread = { ...parked, orphan: undefined, reviews: 'unread' as const };
    expect(said(unread)).toBe('Do not merge · its reviews are being read');
    expect([...kindsOf(unread)]).toEqual(['unread', 'dnm']);
    expect(said(of('main_red', 'main_owner', { orphan: 'no_main_owner' }))).toBe('Fix the base · nobody’s move');
    expect(said(of('no_reviewer', 'author', { orphan: 'bot_author' }))).toBe('Ask a reviewer · opened by a bot');
  });

  it('the user where the run is theirs to approve', () => {
    const p = of('ci_blocked', 'admin', { head: pipe(4, 'blocked') });
    expect(said(p, 'bob')).toBe('Approve the run · an admin');
    expect(said(p, 'bob', true)).toBe('Approve the run · bob');
  });

  it('CI, an agent, the forge, or what is not known yet', () => {
    const ci = (status: string) => said(of('in_progress', 'none', { head: pipe(4, status) }));
    expect(ci('running')).toBe('CI · running');
    expect(ci('pending')).toBe('CI · waits for an agent');
    expect(ci('success')).toBe('CI · checking if it merges');
    expect(said(of('reviews_unread', 'none'))).toBe('Not known yet · its reviews are being read');
    expect(said(of('ci_only', 'none'))).toBe('Nothing · its forge tells no reviews');
  });

  it('why, and all that stands in its way, for the opened row', () => {
    const why = (p: PullView) => whyWait(waitOf(p, 'ann'));
    const team = { login: 'crew', team: true, requested: true };
    const p = of('no_reviewer', 'author', { movers: ['ann'], reviewers: [team] });
    expect(why(p)).toBe('only a team was asked to review it (crew), and no person');
    expect(why({ ...p, reviewers: [] })).toBe('nobody was asked to review it');
    expect(why(of('conflicts', 'author', { orphan: 'bot_author' }))).toBe('conflicts with its base · opened by a bot');
    const red = of('ready_red', 'author', {
      movers: ['ann'],
      also: ['open_threads', 'behind'],
      reviewers: [asked('carl', 1), asked('dora', 2)],
    });
    expect(elseOf(waitOf(red, 'carl'), 'carl', true)).toEqual([
      'open threads',
      'behind',
      'your review',
      'review of dora',
    ]);
  });

  it('a build of its commit as the second thing', () => {
    const p = of('awaiting_review', 'reviewer', { movers: ['carl'], also: ['ci_outdated'] });
    expect(elseOf(waitOf(p, 'ann'), 'ann')).toEqual(['Run CI']);
    expect(kindsOf(p).has('run')).toBe(true);
  });

  it('a conflict also while the forge works it out anew, and before being behind', () => {
    const p = of('awaiting_review', 'reviewer', { conflict_since: ago(1), behind_since: ago(1) });
    expect(elseOf(waitOf(p, 'ann'), 'ann')).toEqual(['conflict']);
    expect(elseOf(waitOf({ ...p, conflict_since: undefined }, 'ann'), 'ann')).toEqual(['behind']);
  });
});

describe('the people a search finds', () => {
  const pulls = [
    pull(1, 'green', { author: 'oskar-lind', reviewers: [asked('Yuki', 1), { ...asked('oskars', 1), team: true }] }),
    pull(2, 'green', {
      author: 'q',
      reviewers: [asked('oskar-lind', 1), { login: 'yuki', team: false, requested: false }],
    }),
  ];
  const found = (typed: string) => findPeople(pulls, typed).map((f) => `${f.login} ${f.reviews} ${f.wrote}`);

  it('by the beginning of a login or of a part of it, whoever was asked or has answered', () => {
    expect(found('OSK')).toEqual(['oskar-lind 1 1']);
    expect(found('lind')).toEqual(['oskar-lind 1 1']);
    expect(found('yuki')).toEqual(['Yuki 2 0']);
  });

  it('not by too little, nor by several words; a short login by all of it', () => {
    expect([found(''), found('os'), found('osk ar'), found('kar')]).toEqual([[], [], [], []]);
    expect(found('q')).toEqual(['q 0 1']);
  });

  it('are reviewers in any case of the login, teams are not', () => {
    expect(hasReviewer(pulls[0]!, 'yuki')).toBe(true);
    expect(hasReviewer(pulls[0]!, 'oskars')).toBe(false);
  });
});
