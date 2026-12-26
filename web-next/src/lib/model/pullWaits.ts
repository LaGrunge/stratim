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

// What a pull request waits for, as the list of all tells it: the same moves
// that Actions and Team have, with who has them and what else stands in the
// way.
import type { PullReviewer, PullView } from '../api/types';
import { kindOf } from './kind';
import type { MoveTone } from './moves';
import { alsoOf, moveOf, nobodyWhy, personKey, type Stand } from './team';

export interface PullWait extends Stand {
  tone: MoveTone;
  verb: string;
  /** who can move it: the user first, then those who have had it longest */
  who: Who[];
  /** in place of who; why: all of it, where the text is short */
  text?: string;
  why?: string;
}
export interface Who {
  login: string;
  since: string | undefined;
}

const same = (a: string, b: string | undefined) => !!b && personKey(a) === personKey(b);
const owed = (p: PullView): PullReviewer[] => (p.reviewers ?? []).filter((r) => r.task && !r.team);
const isRemind = (p: PullView) => p.group === 'reviewers_silent' && p.mover_role === 'author';
/** Nobody has the move in it. */
const isIdle = (p: PullView) => !p.mover_role || p.mover_role === 'none';
/** Not to be merged, and that is all there is to say of it. */
const isParked = (p: PullView) => p.group === 'dnm' && isIdle(p);
const isUnread = (p: PullView) => isIdle(p) && (!p.group || p.group === 'reviews_unread');

/** The reviews it waits for: those that are owed, and of who has the move with no task told. */
function reviewsOf(p: PullView, me: string | undefined): (Who & { again: boolean })[] {
  const all = owed(p).map((r) => ({ login: r.login, since: r.task_since, again: r.task === 're_review' }));
  if (p.mover_role === 'reviewer')
    for (const login of p.movers ?? [])
      if (!all.some((r) => same(r.login, login))) all.push({ login, since: p.waiting_since, again: false });
  const first = (r: Who) => (same(r.login, me) ? '' : (r.since ?? '~'));
  return all.sort((a, b) => (first(a) < first(b) ? -1 : first(a) > first(b) ? 1 : 0));
}

/**
 * What it waits for before all else. Where the reviewers are silent that is
 * their review, as the author can but remind them. mayApprove: the run that
 * waits for an approval is the user's to approve.
 */
export function waitOf(p: PullView, me: string | undefined, mayApprove = false): PullWait {
  const { tone, verb, since } = moveOf(p);
  const it = { p, of: 'move' as const, tone, verb, since, who: [] };
  if (p.mover_role === 'reviewer' || isRemind(p) || isParked(p)) {
    const who = reviewsOf(p, me);
    const [first] = who;
    // of several the one that is named: as their Actions have it
    if (first)
      return { p, of: 'review', tone: 'acc', verb: first.again ? 'Review again' : 'Review', since: first.since, who };
  }
  if (isParked(p)) return { ...it, since: undefined, text: 'nobody’s move', why: 'Its title says not to merge it' };
  if (isUnread(p)) return { ...it, verb: 'Not known yet', since: undefined, text: 'its reviews are being read' };
  if (p.orphan) return { ...it, text: p.orphan === 'bot_author' ? nobodyWhy(p) : 'nobody’s move', why: nobodyWhy(p) };
  if (p.movers?.length) {
    const who = p.movers.map((login) => ({ login, since }));
    return p.mover_role === 'author' && !same(p.movers[0]!, me) ? { ...it, text: 'its author' } : { ...it, who };
  }
  if (p.mover_role === 'admin')
    return mayApprove && me ? { ...it, who: [{ login: me, since }] } : { ...it, text: 'an admin' };
  if (p.group === 'in_progress') {
    const kind = p.head && kindOf(p.head.status);
    return {
      ...it,
      since: undefined,
      text: kind === 'run' ? 'running' : kind === 'pend' ? 'waits for an agent' : 'checking if it merges',
    };
  }
  return { ...it, since: undefined, text: p.group === 'ci_only' ? 'its forge tells no reviews' : 'nobody’s move' };
}

const isConflict = (p: PullView) => !!p.also?.includes('conflicts') || !!p.conflict_since;
const isBehind = (p: PullView) => !!p.also?.includes('behind') || (!!p.behind_since && !p.conflict_since);

/**
 * What else it waits for, in words: the open threads have a mark of their own.
 * That it conflicts or is behind stays told while the forge works it out anew.
 */
export function elseOf(w: PullWait, me: string | undefined): string[] {
  const { p } = w;
  const words = alsoOf(p).filter((x) => x !== 'open threads');
  if (isConflict(p) && w.verb !== 'Rebase' && !words.includes('conflict')) words.push('conflict');
  if (isBehind(p) && w.verb !== 'Update' && !words.includes('behind')) words.push('behind');
  if (w.of === 'review') return p.group === 'dnm' ? [...words, 'do not merge'] : words;
  const [first, ...rest] = reviewsOf(p, me);
  if (first)
    words.push(
      (same(first.login, me) ? 'your review' : `review of ${first.login}`) + (rest.length ? ` +${rest.length}` : ''),
    );
  return words;
}

/** Whose it is to remind the reviewers: that is their move in Actions. */
export function reminderOf(p: PullView, me: string | undefined): string {
  if (!isRemind(p) || !owed(p).length) return '';
  if (!p.movers?.length) return 'reminder is nobody’s';
  return same(p.movers[0]!, me) ? 'reminder is yours' : 'reminder is its author’s';
}
