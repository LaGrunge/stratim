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

// Who has the move and who waits for whom, from the open pull requests as the
// server judged them (group, movers, the tasks of the reviewers). A move of
// one person is the wait of another, and both are told from the same pull
// request. People are by name, never by how much they have to do.
import { personKey } from './person';
import { count } from '../format';
import type { PeopleList, PullView } from '../api/types';
import type { MoveTone } from './moves';

export { personKey };

/** The kinds of moves, in the order they are told in. */
export type Slot = 'review' | 'fix' | 'sort' | 'merge';
const SLOTS: Slot[] = ['review', 'fix', 'sort', 'merge'];

/**
 * Something that waits for somebody: a review that is owed, the move of the
 * pull request, whoever has it, or the answer its author owes who asked.
 */
export interface Stand {
  p: PullView;
  of: 'review' | 'move' | 'answer';
  since: string | undefined;
}

export interface Move extends Stand {
  slot: Slot;
  tone: MoveTone;
  /** Review again */
  verb: string;
  /** after a number: 2 to review */
  words: string;
}

export interface Wait extends Stand {
  /**
   * person: on is who; admin: whoever may approve a run; ci: it runs; unread:
   * what it waits for is not known yet; nobody: nobody will move it; rest: it
   * waits for nothing that is known here
   */
  kind: 'person' | 'admin' | 'ci' | 'unread' | 'nobody' | 'rest';
  on?: Person;
  /** what it waits for of them: re-review */
  what: string;
}

export interface Person {
  /** personKey */
  key: string;
  login: string;
  avatar: string | undefined;
  pulls: PullView[];
  moves: Move[];
  waits: Wait[];
}

export interface Team {
  /** who has an open pull request, a move or a wait, and the user: they first, the others by name */
  people: Person[];
  /** the others, by name */
  free: Person[];
  /** the pull requests of bots, whoever has the move */
  bots: PullView[];
  /** those that nobody will move, of bots as well */
  nobody: PullView[];
  total: number;
  /** of how many the reviews are not read yet */
  unread: number;
  /** of how many the forge does not tell the reviews */
  unsupported: number;
}

type Own = [tone: MoveTone, slot: Slot, verb: string, words: string, why: string];
const RED: Own = ['bad', 'fix', 'Fix CI', 'to fix', 'CI failed'];
const FAILING: Own = ['bad', 'fix', 'Fix CI', 'to fix', 'CI is failing, the run goes on'];

/** What the author has to do in a group, and why. */
const OWN: Record<string, Own> = {
  ready_red: RED,
  draft_red: RED,
  no_ci: ['warn', 'sort', 'Rerun CI', 'to rerun', 'its last run gave no verdict'],
  draft_green: ['warn', 'sort', 'Mark ready', 'to mark ready', 'a draft, CI passed'],
  dormant: ['warn', 'sort', 'Pick up', 'to pick up', 'its author has been silent for two weeks'],
  retarget: ['warn', 'sort', 'Retarget', 'to retarget', 'the branch it is based on is gone'],
  conflicts: ['warn', 'sort', 'Rebase', 'to rebase', 'conflicts with its base'],
  approved_behind: ['warn', 'sort', 'Update', 'to update', 'approved, behind its base'],
  approved_blocked: ['warn', 'sort', 'Unblock', 'to unblock', 'approved, but a rule of its base wants more'],
  approved_merge: ['good', 'merge', 'Merge', 'to merge', 'approved and green'],
  awaiting_author: ['warn', 'sort', 'Answer', 'to answer', 'a reviewer waits for an answer'],
  no_reviewer: ['warn', 'sort', 'Ask a reviewer', 'no reviewer', 'nobody was asked to review it'],
  reviewers_silent: ['warn', 'sort', 'Remind', 'to remind', 'no reviewer has answered'],
};
/** Why, of one nobody approved, as its repository asks for no review. */
const UNREVIEWED: Record<string, string> = {
  approved_behind: 'no review is required, behind its base',
  approved_blocked: 'no review is required here, but a rule of its base wants more',
  approved_merge: 'green, no review is required',
};
const NO_RUN: Own = ['warn', 'sort', 'Run CI', 'to run', 'no build of this commit'];
const MAIN: Own = ['bad', 'fix', 'Fix the base', 'to fix', 'its base branch is red'];

function ownOf(p: PullView): Own {
  const group = p.group ?? '';
  if (p.mover_role === 'main_owner') return MAIN;
  if ((group === 'ready_red' || group === 'draft_red') && p.also?.includes('ci_running')) return FAILING;
  if (group === 'no_ci' || group === 'draft_no_ci') return p.head ? OWN.no_ci! : NO_RUN;
  if (group === 'no_reviewer' && p.reviewers?.some((r) => r.team && r.requested))
    return ['warn', 'sort', 'Ask a reviewer', 'no reviewer', 'only a team was asked to review it'];
  if (group === 'approved_merge' && p.also?.includes('ci_outdated')) return NO_RUN;
  if (group === 'approved_merge' && p.also?.includes('no_ci'))
    return [
      ...OWN.approved_merge!.slice(0, 4),
      (p.unreviewed ? 'no review is required' : 'approved') + ', no CI ran',
    ] as Own;
  if (p.unreviewed && Object.hasOwn(UNREVIEWED, group)) {
    const [tone, slot, verb, words] = OWN[group]!;
    return [tone, slot, verb, words, UNREVIEWED[group]!];
  }
  // a group that came after this client: by its own name
  return Object.hasOwn(OWN, group) ? OWN[group]! : ['warn', 'sort', 'Move it', 'to sort out', humanOf(group)];
}

const humanOf = (word: string) => word.replaceAll('_', ' ');

const NOBODY: Record<string, string> = {
  no_author: 'its author has no account any more',
  bot_author: 'opened by a bot',
  no_main_owner: 'its base branch is red, and who broke it is not known',
  no_reviewer: 'nobody is left to review it',
  parked: 'its title says not to merge it',
};

/** Why nobody will move it, in words. */
export const nobodyWhy = (p: PullView) => (p.orphan ? (NOBODY[p.orphan] ?? humanOf(p.orphan)) : '');

/** What a pull request waits for, whoever is to do it: for a list that is of nobody. */
export function moveOf(p: PullView): Move {
  const move = (tone: MoveTone, verb: string, slot: Slot = 'sort'): Move => ({
    p,
    of: slot === 'review' ? 'review' : 'move',
    slot,
    tone,
    verb,
    words: '',
    since: p.waiting_since,
  });
  switch (p.mover_role) {
    case 'author':
    case 'main_owner': {
      const [tone, slot, verb] = ownOf(p);
      return move(tone, verb, slot);
    }
    case 'reviewer':
      return move('acc', 'Review', 'review');
    case 'admin':
      return move('acc', 'Approve the run');
    default:
      return p.group === 'in_progress'
        ? move('run', 'CI')
        : move('idle', p.group === 'dnm' ? 'Do not merge' : 'Nothing');
  }
}

/** Why it is their move, in words. */
export const whyOf = (p: PullView): string =>
  p.mover_role === 'author' || p.mover_role === 'main_owner' ? ownOf(p)[4] : '';

const ALSO: Record<string, string> = {
  open_threads: 'open threads',
  conflicts: 'conflict',
  behind: 'behind',
  no_reviewer: 'no reviewer',
  base_gone: 'its base is gone',
  dormant: 'author silent',
  do_not_merge: 'do not merge',
  ci_outdated: 'Run CI',
};

/** What stands in its way besides the move, in words. */
export const alsoOf = (p: PullView): string[] =>
  (p.also ?? []).flatMap((t) => (ALSO[t] && !(t === 'ci_outdated' && whyOf(p) === NO_RUN[4]) ? ALSO[t] : []));

/**
 * Whether its author has been silent for weeks: told as its group, or beside
 * it where CI has the first word.
 */
export const asleep = (p: PullView) => p.group === 'dormant' || !!p.also?.includes('dormant');

/** Its title says not to merge it: told as its group, or beside it where something else has the first word. */
export const notToMerge = (p: PullView) => p.group === 'dnm' || !!p.also?.includes('do_not_merge');

/** How a wait stands out, on every screen: long from 3 days, framed; over from 7, filled. Red is what failed. */
export type Mark = '' | 'long' | 'over';
const DAY = 86_400_000;

export function markOfAge(since: string | undefined, now: number): Mark {
  const days = since ? (now - Date.parse(since)) / DAY : 0;
  return days >= 7 ? 'over' : days >= 3 ? 'long' : '';
}

/** 6 days, 1 minute: how long it waits, in words. */
export function ageWords(since: string | undefined, now: number): string {
  const m = Math.max(1, Math.floor((now - Date.parse(since ?? '')) / 60_000)) || 1;
  if (m < 60) return count(m, 'minute');
  return m < 1440 ? count(Math.floor(m / 60), 'hour') : count(Math.floor(m / 1440), 'day');
}

/**
 * The mark of a wait. Nobody waits for a draft, nor for what is not to be
 * merged. A review that is owed is marked whoever has the move; the move is not
 * while it is nobody's or its author is asleep; an answer is while it is the
 * move.
 */
export function markOf({ p, of, since }: Stand, now: number): Mark {
  if (!since || p.draft || notToMerge(p) || (of === 'answer' && p.group !== 'awaiting_author')) return '';
  if (of !== 'review' && (!p.mover_role || p.mover_role === 'none' || asleep(p))) return '';
  // the time is read last: it is asked of every pull request, many times
  return markOfAge(since, now);
}

/** Whether it waits too long. */
export const isLate = (x: Stand, now: number): boolean => markOf(x, now) !== '';

const byTime = (a: { since: string | undefined }, b: { since: string | undefined }) =>
  (a.since ?? '~') < (b.since ?? '~') ? -1 : (a.since ?? '~') > (b.since ?? '~') ? 1 : 0;
const byName = (a: Person, b: Person) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0);

export function teamOf(
  pulls: readonly PullView[],
  people: Pick<PeopleList, 'items'> | undefined,
  me: string | undefined,
): Team {
  const by = new Map<string, Person>();
  const person = (login: string, avatar?: string): Person => {
    const key = personKey(login);
    let p = by.get(key);
    if (!p) by.set(key, (p = { key, login, avatar, pulls: [], moves: [], waits: [] }));
    p.avatar ??= avatar || undefined;
    return p;
  };
  for (const x of people?.items ?? []) person(x.login, x.avatar);
  const mine = me ? person(me) : undefined;
  const bots: PullView[] = [];
  const nobody: PullView[] = [];
  let unread = 0;
  let unsupported = 0;

  for (const p of pulls) {
    if (p.reviews === 'unsupported') unsupported++;
    else if (p.reviews !== 'read') unread++;
    const author = p.author && !p.author_bot ? person(p.author, p.author_avatar) : undefined;
    author?.pulls.push(p);
    if (p.author_bot) bots.push(p);
    if (p.orphan) nobody.push(p);
    const waits = (kind: Wait['kind'], what = '', on?: Person) =>
      author?.waits.push({ p, of: 'move', kind, on, what, since: p.waiting_since });

    // the reviews that are owed, also while the move is another's
    for (const r of p.reviewers ?? []) {
      const who = r.team ? undefined : person(r.login, r.avatar);
      if (!r.task || !who) continue;
      const again = r.task === 're_review';
      const verb = again ? 'Review again' : 'Review';
      const review = { p, of: 'review' as const, since: r.task_since };
      who.moves.push({ ...review, slot: 'review', tone: 'acc', verb, words: 'to review' });
      author?.waits.push({ ...review, kind: 'person', on: who, what: again ? 're-review' : 'review' });
    }

    // who asked the author something waits for them, also while the move is another
    for (const r of p.unanswered ?? [])
      if (author && r.login)
        person(r.login, r.avatar).waits.push({
          p,
          of: 'answer',
          kind: 'person',
          on: author,
          what: 'answer',
          since: r.since,
        });

    if (p.mover_role === 'admin') waits('admin', 'to approve');
    else if (p.mover_role === 'reviewer') {
      // the move is theirs, also were no task told
      for (const login of p.movers ?? [])
        if (!p.reviewers?.some((r) => r.task && !r.team && personKey(r.login) === personKey(login)))
          person(login).moves.push({ ...moveOf(p), words: 'to review' });
    } else
      for (const login of p.movers ?? []) {
        const who = person(login);
        const [tone, slot, verb, words] = ownOf(p);
        who.moves.push({ p, of: 'move', slot, tone, verb, words, since: p.waiting_since });
        if (who !== author) waits('person', p.mover_role === 'main_owner' ? 'fix the base' : 'move', who);
      }

    // first of all, as the server counts them
    if (p.orphan) waits('nobody');
    // of one not to be merged too it is not known yet whether a review is owed
    else if (!p.group || p.group === 'reviews_unread' || (p.group === 'dnm' && p.reviews === 'unread')) waits('unread');
    else if (p.group === 'in_progress') waits('ci');
    else if (!p.movers?.length && p.mover_role !== 'admin') waits('rest');
  }

  const all = [...by.values()];
  for (const p of all) {
    p.moves.sort((a, b) => SLOTS.indexOf(a.slot) - SLOTS.indexOf(b.slot) || byTime(a, b));
    p.waits.sort((a, b) => Number(a.kind !== 'person') - Number(b.kind !== 'person') || byTime(a, b));
  }
  all.sort((a, b) => Number(b === mine) - Number(a === mine) || byName(a, b));
  const busy = (p: Person) => !!pulls.length && (p === mine || !!(p.pulls.length || p.moves.length || p.waits.length));
  return {
    people: all.filter(busy),
    free: all.filter((p) => !busy(p)),
    bots: bots.sort((a, b) => byTime({ since: a.waiting_since }, { since: b.waiting_since })),
    nobody: nobody.sort((a, b) => byTime({ since: a.waiting_since }, { since: b.waiting_since })),
    total: pulls.length,
    unread,
    unsupported,
  };
}

/** All whose queue can be looked at, by name: those of Team, whether they have anything to do or not. Bots have none. */
export function peopleOf(
  pulls: readonly PullView[],
  people: Pick<PeopleList, 'items'> | undefined,
  me?: string,
): Person[] {
  const { people: busy, free } = teamOf(pulls, people, me);
  return [...busy, ...free].sort(byName);
}

/** A pull request that waits too long, and who can move it: people by login, or what stands for them. */
export interface LongWait extends Move {
  who: string[] | 'admin' | 'bot' | 'nobody';
}

/** What of a pull request waits too long, the longest: a review of it that is owed, or its move. */
export function longWait(p: PullView, now: number): LongWait | undefined {
  const owed = (p.reviewers ?? []).filter((r) => r.task && !r.team);
  const move = moveOf(p);
  const all: Move[] = owed.map((r) => ({
    ...move,
    of: 'review',
    slot: 'review',
    tone: 'acc',
    verb: 'Review',
    since: r.task_since,
  }));
  // a reminder is for the review, which waits as long
  if (!owed.length || (move.of !== 'review' && p.group !== 'reviewers_silent')) all.push(move);
  const m = all.filter((x) => isLate(x, now)).sort(byTime)[0];
  if (!m) return undefined;
  if (m.of === 'review' && owed.length) return { ...m, who: owed.map((r) => r.login) };
  if (p.mover_role === 'admin') return { ...m, who: 'admin' };
  return { ...m, who: p.movers?.length ? p.movers : p.author_bot ? 'bot' : 'nobody' };
}

/** The pull requests that wait too long, the longest first; each once. */
export const longWaits = (pulls: readonly PullView[], now: number): LongWait[] =>
  pulls.flatMap((p) => longWait(p, now) ?? []).sort(byTime);

/** The one to tell the age of: the oldest of those that are late, else the oldest. */
export function oldest<T extends { since: string | undefined }>(all: readonly T[], late: (x: T) => boolean): T {
  let [first, isLate] = [all[0]!, late(all[0]!)];
  for (const x of all.slice(1)) {
    const y = late(x);
    if (y === isLate ? byTime(x, first) < 0 : y) [first, isLate] = [x, y];
  }
  return first;
}

/** Whether it is to repair the base branch, which is of everybody and no one's pull request. */
export const isBase = (m: Move) => m.slot === 'fix' && m.p.mover_role === 'main_owner';

/** The pull requests in which they have something to do but the base branch, as the server counts them (moves). */
export const myPulls = (moves: readonly Move[]): PullView[] => [
  ...new Set(moves.filter((m) => !isBase(m)).map((m) => m.p)),
];

/** How many things there are to do: a red base branch is one, however many pull requests wait for it. */
export const countOf = (moves: readonly Move[]): number =>
  new Set(moves.map((m) => (isBase(m) ? `${m.p.repo}:${m.p.target_branch}` : m.p))).size;

/** 2 to review, 1 no reviewer; of several things: 3 to sort out */
export function phrase(moves: readonly Move[]): string {
  const words = new Set(moves.map((m) => m.words));
  return `${countOf(moves)} ${words.size === 1 ? moves[0]!.words : 'to sort out'}`;
}

/** Those they wait for, each once, with all that waits for them. */
export interface WaitGroup {
  /** person:anna, ci */
  key: string;
  kind: Wait['kind'];
  on?: Person;
  waits: Wait[];
}

export function groupWaits(waits: readonly Wait[]): WaitGroup[] {
  const by = new Map<string, WaitGroup>();
  for (const w of waits) {
    const key = w.on ? 'person:' + w.on.key : w.kind;
    const g = by.get(key);
    if (g) g.waits.push(w);
    else by.set(key, { key, kind: w.kind, on: w.on, waits: [w] });
  }
  return [...by.values()];
}

/** The same by pull request: one waits for several reviewers at once. */
export function waitsByPull(waits: readonly Wait[]): Wait[][] {
  const by = new Map<PullView, Wait[]>();
  for (const w of waits) {
    const l = by.get(w.p);
    if (l) l.push(w);
    else by.set(w.p, [w]);
  }
  return [...by.values()];
}

export const idOf = (p: { repo: string; number: number }) => `${p.repo}#${p.number}`;

const TO: Record<string, string> = {
  review: 'to review',
  're-review': 'to review again',
  answer: 'to answer',
  'fix the base': 'to fix the base',
  move: 'to move it',
};

/** Who is to do what about one pull request, each thing once with everybody it is waited for of. */
export function tasksOf(waits: readonly Wait[]): { to: string; who: Person[] }[] {
  const by = new Map<string, Set<Person>>();
  for (const { on, what } of waits) if (on) by.set(what, (by.get(what) ?? new Set()).add(on));
  return [...by].map(([what, who]) => ({ to: TO[what] ?? what, who: [...who] }));
}
