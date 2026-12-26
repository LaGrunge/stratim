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
// way; and the filter by it, in the same words.
import type { PullReviewer, PullView } from '../api/types';
import { kindOf } from './kind';
import type { MoveTone } from './moves';
import { alsoOf, moveOf, nobodyWhy, notToMerge, personKey, whyOf, type Stand } from './team';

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
/** Not to be merged, and whether a review is owed of it is not read yet: it is not nobody's till then. */
const isParkedUnread = (p: PullView) => isParked(p) && p.reviews === 'unread' && !p.orphan;
const isUnread = (p: PullView) => (isIdle(p) && (!p.group || p.group === 'reviews_unread')) || isParkedUnread(p);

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
  if (isParked(p)) {
    // one that is nobody's is so in Team, and counted on Actions
    const text = isParkedUnread(p) ? 'its reviews are being read' : p.orphan ? 'nobody’s move' : 'its title says so';
    return { ...it, since: undefined, text, why: nobodyWhy(p) || nobodyWhy({ ...p, orphan: 'parked' }) };
  }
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
 * all: nothing is cut short, as the opened row tells it.
 */
export function elseOf(w: PullWait, me: string | undefined, all = false): string[] {
  const { p } = w;
  const words = alsoOf(p).filter((x) => all || x !== 'open threads');
  if (isConflict(p) && w.verb !== 'Rebase' && !words.includes('conflict')) words.push('conflict');
  if (isBehind(p) && w.verb !== 'Update' && !words.includes('behind')) words.push('behind');
  if (w.of === 'review') return p.group === 'dnm' ? [...words, 'do not merge'] : words;
  const owes = reviewsOf(p, me);
  const [first, ...rest] = owes;
  if (all) words.push(...owes.map((r) => (same(r.login, me) ? 'your review' : `review of ${r.login}`)));
  else if (first)
    words.push(
      (same(first.login, me) ? 'your review' : `review of ${first.login}`) + (rest.length ? ` +${rest.length}` : ''),
    );
  return words;
}

/** Why it waits for that, in words: as Team tells it, and more where a row cannot. */
export function whyWait(w: PullWait): string {
  const { p } = w;
  if (w.of === 'review')
    return isRemind(p) ? whyOf(p) : 'asked for a review' + (w.verb === 'Review' ? '' : ' again') + ', not given yet';
  if (p.mover_role === 'admin') return 'its run does not start before that';
  const teams = p.group === 'no_reviewer' && p.reviewers?.filter((r) => r.team && r.requested).map((r) => r.login);
  const why = whyOf(p) + (teams && teams.length ? ` (${teams.join(', ')}), and no person` : '');
  return [why, w.why].filter(Boolean).join(' · ');
}

/** Whose it is to remind the reviewers: that is their move in Actions. */
export function reminderOf(p: PullView, me: string | undefined): string {
  if (!isRemind(p) || !owed(p).length) return '';
  if (!p.movers?.length) return 'reminder is nobody’s';
  return same(p.movers[0]!, me) ? 'reminder is yours' : 'reminder is its author’s';
}

/** A value of the filter: code is what the address has. */
export interface WaitKind {
  code: string;
  label: string;
  tone?: MoveTone;
  is: (p: PullView, verb: string) => boolean;
}

const by = (code: string, label: string, tone: MoveTone, also?: (p: PullView) => boolean): WaitKind => ({
  code,
  label,
  tone,
  is: (p, verb) => verb === label || !!also?.(p),
});
const has = (tag: string) => (p: PullView) => !!p.also?.includes(tag);

/** One pull request may be of several: what else stands in its way counts too. */
export const WAIT_KINDS: readonly WaitKind[] = [
  by('fix_ci', 'Fix CI', 'bad'),
  by('fix_base', 'Fix the base', 'bad'),
  by('approve', 'Approve the run', 'acc'),
  by('review', 'Review', 'acc', (p) => owed(p).length > 0),
  by('remind', 'Remind', 'warn'),
  by('answer', 'Answer', 'warn', has('open_threads')),
  by('rebase', 'Rebase', 'warn', isConflict),
  by('update', 'Update', 'warn', isBehind),
  by('retarget', 'Retarget', 'warn', has('base_gone')),
  by('unblock', 'Unblock', 'warn'),
  by('ask', 'Ask a reviewer', 'warn', has('no_reviewer')),
  by('ready', 'Mark ready', 'warn'),
  by('pick_up', 'Pick up', 'warn', has('dormant')),
  by('run', 'Run CI', 'warn', has('ci_outdated')),
  by('rerun', 'Rerun CI', 'warn'),
  by('move', 'Move it', 'warn'),
  by('merge', 'Merge', 'good'),
  { code: 'ci', label: 'CI to finish', tone: 'run', is: (_, verb) => verb === 'CI' },
  by('unread', 'Not known yet', 'idle', isUnread),
];
/** What it is, beside what it waits for. */
export const MARK_KINDS: readonly WaitKind[] = [
  { code: 'draft', label: 'Draft', is: (p) => p.draft },
  { code: 'dnm', label: 'Do not merge', is: notToMerge },
];
const KINDS = [...WAIT_KINDS, ...MARK_KINDS];

export const waitKind = (code: string | undefined) => KINDS.find((k) => k.code === code);

const known = new WeakMap<PullView, ReadonlySet<string>>();

/** The values of the filter it is of. */
export function kindsOf(p: PullView): ReadonlySet<string> {
  let of = known.get(p);
  if (!of) {
    const { verb } = moveOf(p);
    known.set(p, (of = new Set(KINDS.filter((k) => k.is(p, verb)).map((k) => k.code))));
  }
  return of;
}

export const hasReviewer = (p: PullView, login: string) => !!p.reviewers?.some((r) => !r.team && same(r.login, login));

export interface Found {
  login: string;
  avatar: string | undefined;
  /** how many they review, and how many are theirs */
  reviews: number;
  wrote: number;
}

/** So many letters of a login are enough to look for it. */
const LEAST = 3;

/** The people whose login, or a part of it, begins with what is typed. */
export function findPeople(pulls: readonly PullView[], typed: string, most = 2): Found[] {
  const t = typed.trim().toLowerCase();
  if (!t || /\s/.test(t)) return [];
  const people = new Map<string, Found>();
  const person = (login: string, avatar: string | undefined) => {
    const key = personKey(login);
    if (key !== t && (t.length < LEAST || !(key.startsWith(t) || key.split(/[-_.]/).some((x) => x.startsWith(t)))))
      return undefined;
    let f = people.get(key);
    if (!f) people.set(key, (f = { login, avatar, reviews: 0, wrote: 0 }));
    f.avatar ??= avatar;
    return f;
  };
  for (const p of pulls) {
    const author = p.author && person(p.author, p.author_avatar);
    if (author) author.wrote++;
    for (const r of p.reviewers ?? []) {
      const f = r.team ? undefined : person(r.login, r.avatar);
      if (f) f.reviews++;
    }
  }
  const at = (f: Found) => (personKey(f.login).startsWith(t) ? '0' : '1') + personKey(f.login);
  return [...people.values()].sort((a, b) => (at(a) < at(b) ? -1 : 1)).slice(0, most);
}
