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

// Actions: what is the user's to do, how each of it is done, and whom they wait for.
import type { LinkProps } from '@tanstack/react-router';
import type { HeadList, HeadView, Pipeline, PullView } from '../api/types';
import { causeLink } from '../causeLink';
import { pullLink, runLink, startLink } from '../links';
import { nextMove } from './pulls';
import { isReady } from './ready';
import { groupWaits, idOf, isBase, personKey, teamOf, type Move, type Person, type WaitGroup } from './team';

/** A default branch or a cron that the user is to repair. */
export interface Broken {
  repo: string;
  name: string;
  /** not known while the lists tell of two moments */
  h?: HeadView;
  /** how many of the pull requests wait for it */
  blocked: number;
}

export interface Mine {
  me: Person;
  /** the others, for their pictures */
  person: (login: string) => Person | undefined;
  broken: Broken[];
  /** their moves in their own pull requests: to fix, to sort out, to merge */
  own: Move[];
  /** the reviews they owe */
  reviews: Move[];
  /** whom and what they wait for, people first */
  waits: WaitGroup[];
  /** how many of their pull requests wait for others alone */
  waiting: number;
}

const OTHERS: readonly string[] = ['person', 'ci', 'admin'];

/** Of the user, or of another whose queue is looked at: their login as the pull requests have it. */
export function mineOf(
  pulls: readonly PullView[],
  heads: Pick<HeadList, 'items'> | undefined,
  held: readonly Pick<Pipeline, 'id'>[],
  login: string,
): Mine {
  const team = teamOf(pulls, undefined, undefined);
  const by = new Map([...team.people, ...team.free].map((p) => [p.key, p]));
  const key = personKey(login);
  const me = by.get(key) ?? { key, login, avatar: undefined, pulls: [], moves: [], waits: [] };
  const broken: Broken[] = (heads?.items ?? [])
    .filter((h) => !h.disabled && h.break && personKey(h.break.owner) === key)
    .map((h) => ({ repo: h.repo, name: h.name, h, blocked: 0 }));
  for (const { p } of me.moves.filter(isBase)) {
    let b = broken.find((b) => b.repo === p.repo && b.h?.kind !== 'cron');
    if (!b) broken.push((b = { repo: p.repo, name: p.target_branch || 'its base branch', blocked: 0 }));
    b.blocked++;
  }
  // a run that the user is to approve is among those: it does not wait for an admin
  const mayApprove = new Set(held.map((p) => p.id));
  const waits = me.waits.filter((w) => !(w.kind === 'admin' && w.p.head && mayApprove.has(w.p.head.id)));
  const moving = new Set(me.moves.map((m) => m.p));
  const waiting = waits.filter(
    (w) => OTHERS.includes(w.kind) && !moving.has(w.p) && personKey(w.p.author ?? '') === key,
  );
  return {
    me,
    person: (l) => by.get(personKey(l)),
    broken,
    own: me.moves.filter((m) => m.slot !== 'review' && !isBase(m)),
    reviews: me.moves.filter((m) => m.slot === 'review'),
    waits: groupWaits(waits),
    waiting: new Set(waiting.map((w) => w.p)).size,
  };
}

/** A restart: of the failed workflows of a pipeline, or of all. */
export interface Again {
  /** of the row it is in */
  key: string;
  repo: string;
  id: number;
  failedOnly: boolean;
}

/** How a move is done: here, by a link or a restart, or on the forge, which alone can do it. */
export type Do =
  | { t: 'link'; is: 'cause' | 'error' | 'run' | 'pull'; label: string; to: LinkProps }
  | { t: 'restart'; label: string; again: Again }
  | { t: 'forge'; label: string; href: string };

/** Whether it is of CI: that is started and mended here. */
export const ofCI = ({ slot, verb }: Move) => slot === 'fix' || verb === 'Rerun CI' || verb === 'Run CI';

export function doOf(m: Move): Do {
  const { p, verb } = m;
  const forge = (label = verb): Do =>
    p.url ? { t: 'forge', label, href: p.url } : { t: 'link', is: 'pull', label, to: pullLink(p.repo, p.number) };
  if (!ofCI(m) || isReady(p)) return forge();
  const n = nextMove(p);
  switch (n.t) {
    case 'cause':
      return { t: 'link', is: 'cause', label: verb, to: causeLink(p)! };
    case 'error':
      // the pipeline's page, whose overview tells its errors
      return { t: 'link', is: 'error', label: verb, to: runLink(p.repo, p.head!.number) };
    case 'restart':
      return { t: 'restart', label: n.label, again: againOf(m)! };
    default:
      // the state of its run does not tell the move: it is of a moment before, or of an older commit
      if (verb === 'Fix CI' && p.head)
        return { t: 'link', is: 'cause', label: verb, to: runLink(p.repo, p.head.number) };
      // no run, and none can be started by hand: of a fork
      if (p.from_fork || !p.source_branch) return forge('Push');
      return { t: 'link', is: 'run', label: verb, to: startLink(p.repo, { branch: p.source_branch }) };
  }
}

/** The restart that a row offers, or that r does beside its cause: none for an error to read first, nor without a run. */
export function againOf(m: Move): Again | undefined {
  const { p } = m;
  const n = ofCI(m) ? nextMove(p) : undefined;
  if (!p.head || (n?.t !== 'restart' && n?.t !== 'cause')) return undefined;
  // the failed workflows of a failed head, all of a stopped one or of one in which no workflow ran
  return { key: idOf(p), repo: p.repo, id: p.head.id, failedOnly: n.t === 'cause' || n.failedOnly };
}
