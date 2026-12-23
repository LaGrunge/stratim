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
import type { PeopleList, PullView } from '../api/types';
import type { MoveTone } from './moves';

/** The kinds of moves, in the order they are told in. */
export type Slot = 'review' | 'fix' | 'sort' | 'merge';
const SLOTS: Slot[] = ['review', 'fix', 'sort', 'merge'];

export interface Move {
  p: PullView;
  slot: Slot;
  tone: MoveTone;
  /** Review again */
  verb: string;
  /** after a number: 2 to review */
  words: string;
  since: string | undefined;
}

export interface Wait {
  p: PullView;
  /**
   * person: on is who; admin: whoever may approve a run; ci: it runs; unread:
   * what it waits for is not known yet; nobody: nobody will move it; rest: it
   * waits for nothing that is known
   */
  kind: 'person' | 'admin' | 'ci' | 'unread' | 'nobody' | 'rest';
  on: string;
  /** what it waits for of them: re-review */
  what: string;
  since: string | undefined;
}

export interface Person {
  /** the login in lower case: a forge keeps the case of one, and takes any */
  key: string;
  login: string;
  avatar: string | undefined;
  pulls: PullView[];
  moves: Move[];
  waits: Wait[];
}

export interface Team {
  /** who has an open pull request or a move, and the user: they first, the others by name */
  people: Person[];
  /** the others, by name */
  free: Person[];
  /** the pull requests of bots, whoever has the move */
  bots: PullView[];
  /** those of people that nobody will move */
  nobody: PullView[];
  total: number;
  /** of how many the reviews are not read yet */
  unread: number;
  /** of how many the forge does not tell the reviews */
  unsupported: number;
}

/** How long a reviewer may be silent when the server does not tell. */
export const SILENT_AFTER_S = 2 * 86_400;

export const keyOf = (login: string) => login.toLowerCase();

type Own = [tone: MoveTone, slot: Slot, verb: string, words: string, why: string];
const RED: Own = ['bad', 'fix', 'Fix CI', 'to fix', 'CI failed'];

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
const NO_RUN: Own = ['warn', 'sort', 'Run CI', 'to run', 'no run on its head commit'];
const MAIN: Own = ['bad', 'fix', 'Fix the base', 'to fix', 'its base branch is red'];

function ownOf(p: PullView): Own {
  const group = p.group ?? '';
  if (p.mover_role === 'main_owner') return MAIN;
  if (group === 'no_ci' || group === 'draft_no_ci') return p.head ? OWN.no_ci! : NO_RUN;
  if (group === 'no_reviewer' && p.reviewers?.some((r) => r.team && r.requested))
    return ['warn', 'sort', 'Ask a reviewer', 'no reviewer', 'only a team was asked to review it'];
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
      return p.group === 'in_progress' ? move('run', 'CI') : move('idle', p.group === 'dnm' ? 'Parked' : 'Nothing');
  }
}

/** Why it is their move, in words. */
export const whyOf = (p: PullView): string =>
  p.mover_role === 'author' || p.mover_role === 'main_owner' ? ownOf(p)[4] : '';

export const asleep = (p: PullView) => p.group === 'dormant';

/** Whether a wait for it can be too long: nobody waits for a draft, nor for what is not to be merged. */
const inEarnest = (p: PullView) => !p.draft && p.group !== 'dnm';

/** Whether it waits too long since then, of the silence the server allows. */
export function isLong(p: PullView, since: string | undefined, now: number, after = SILENT_AFTER_S): boolean {
  return inEarnest(p) && !!since && now - Date.parse(since) > after * 1000;
}

/**
 * The same of a move. A reminder is not late, the review it is for is; and one
 * whose author has been silent for weeks waits for nobody.
 */
export const isLate = (m: Move, now: number, after?: number) =>
  (m.slot === 'review' || !['reviewers_silent', 'dormant'].includes(m.p.group ?? '')) &&
  isLong(m.p, m.since, now, after);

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
    const key = keyOf(login);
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
    else if (p.orphan) nobody.push(p);
    const waits = (kind: Wait['kind'], on = '', what = '', since = p.waiting_since) =>
      author?.waits.push({ p, kind, on, what, since });

    // the reviews that are owed, also while the move is another's
    for (const r of p.reviewers ?? []) {
      const who = r.team ? undefined : person(r.login, r.avatar);
      if (!r.task || !who) continue;
      const again = r.task === 're_review';
      const verb = again ? 'Review again' : 'Review';
      who.moves.push({ p, slot: 'review', tone: 'acc', verb, words: 'to review', since: r.task_since });
      waits('person', who.login, again ? 're-review' : 'review', r.task_since);
    }

    if (p.mover_role === 'admin') waits('admin', '', 'to approve');
    else if (p.mover_role !== 'reviewer')
      for (const login of p.movers ?? []) {
        const who = person(login);
        const [tone, slot, verb, words] = ownOf(p);
        who.moves.push({ p, slot, tone, verb, words, since: p.waiting_since });
        if (who !== author) waits('person', who.login, p.mover_role === 'main_owner' ? 'fix the base' : 'a move');
      }

    if (!p.group || p.group === 'reviews_unread') waits('unread');
    else if (p.group === 'in_progress') waits('ci');
    else if (p.orphan && p.orphan !== 'parked') waits('nobody');
    else if (p.mover_role === 'none') waits('rest');
  }

  const all = [...by.values()];
  for (const p of all) {
    p.moves.sort((a, b) => SLOTS.indexOf(a.slot) - SLOTS.indexOf(b.slot) || byTime(a, b));
    p.waits.sort((a, b) => Number(a.kind !== 'person') - Number(b.kind !== 'person') || byTime(a, b));
  }
  all.sort((a, b) => Number(b === mine) - Number(a === mine) || byName(a, b));
  const busy = (p: Person) => !!pulls.length && (p === mine || !!(p.pulls.length || p.moves.length));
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

/** A pull request that waits too long, and who can move it: people by login, or what stands for them. */
export interface LongWait extends Move {
  who: string[] | 'admin' | 'bot' | 'nobody';
}

/** The pull requests that wait too long, the longest first; each once. */
export function longWaits(pulls: readonly PullView[], now: number, after?: number): LongWait[] {
  const out: LongWait[] = [];
  for (const p of pulls) {
    const owed = (p.reviewers ?? []).filter((r) => r.task && !r.team);
    const reviews =
      owed.length > 0 && (p.mover_role === 'reviewer' || ['reviewers_silent', 'dormant'].includes(p.group!));
    if (!p.mover_role || p.mover_role === 'none' || (asleep(p) && !reviews)) continue;
    const m = reviews ? { ...moveOf(p), tone: 'acc' as const, slot: 'review' as const, verb: 'Review' } : moveOf(p);
    if (reviews) m.since = owed.map((r) => r.task_since).sort()[0];
    if (!isLong(p, m.since, now, after)) continue;
    const who = reviews
      ? owed.map((r) => r.login)
      : p.mover_role === 'admin'
        ? 'admin'
        : p.movers?.length
          ? p.movers
          : p.author_bot
            ? 'bot'
            : 'nobody';
    out.push({ ...m, who });
  }
  return out.sort(byTime);
}

/** The one to tell the age of: the oldest of those that are late, else the oldest. */
export function oldest<T extends { since: string | undefined }>(all: readonly T[], late: (x: T) => boolean): T {
  return all.reduce((a, b) => {
    const [x, y] = [late(a), late(b)];
    return x === y ? (byTime(b, a) < 0 ? b : a) : y ? b : a;
  });
}

/** How many things there are to do: a red base branch is one, however many pull requests wait for it. */
export const countOf = (moves: readonly Move[]): number =>
  new Set(
    moves.map(({ p, slot }) => (slot === 'fix' && p.mover_role === 'main_owner' ? `${p.repo}:${p.target_branch}` : p)),
  ).size;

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
  on: string;
  waits: Wait[];
}

export function groupWaits(waits: readonly Wait[]): WaitGroup[] {
  const by = new Map<string, WaitGroup>();
  for (const w of waits) {
    const key = w.kind === 'person' ? 'person:' + keyOf(w.on) : w.kind;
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
