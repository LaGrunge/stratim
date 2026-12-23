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

// What the rows, the cards and the details of Team tell of the moves and the
// waits of a person: which of them are one, and in what words.
import type { PullView } from '../api/types';
import { count } from '../format';
import {
  countOf,
  groupWaits,
  isBase,
  phrase,
  waitsByPull,
  type Move,
  type Person,
  type Wait,
  type WaitGroup,
} from './team';

/** How many pull requests wait: one may for a review and for its base at once. */
export const pullsOf = (waits: readonly Wait[]): number => new Set(waits.map((w) => w.p)).size;

/** What is waited for of somebody, in two words: review, 3 reviews, 2 PRs */
export function whatOf(waits: readonly Wait[]): string {
  const what = [...new Set(waits.map((w) => w.what))];
  const n = pullsOf(waits);
  if (what.length === 1 && (n === 1 || what[0] === 'fix the base')) return what[0]!;
  if (what.every((w) => w.endsWith('review'))) return `${n} reviews`;
  return what.length === 1 && what[0] === 'answer' ? `${n} answers` : count(n, 'PR');
}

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

/** Those they wait for, as a row tells them; what waits for nothing is told in the details only. */
export const waitedFor = (p: Person): WaitGroup[] => groupWaits(p.waits.filter((w) => w.kind !== 'rest'));

/** Several kinds of moves in one: 3 in own PRs, unless one of them is the base branch, which is not. */
export const mixed = (moves: readonly Move[]): string =>
  moves.some(isBase) || new Set(moves.map((m) => m.slot)).size === 1 ? phrase(moves) : `${countOf(moves)} in own PRs`;

/** The moves of a person in two short lines at most: the reviews by themselves, then a failed CI while there is room. */
export function moveLines(moves: readonly Move[]): { moves: Move[]; words: string }[] {
  const of = (f: (m: Move) => boolean) => moves.filter(f);
  const fix = of((m) => m.slot === 'fix');
  const rest = of((m) => m.slot !== 'fix' && m.slot !== 'review');
  let lines = [of((m) => m.slot === 'review'), fix, rest].filter((x) => x.length);
  if (lines.length > 2) lines = [lines[0]!, [...fix, ...rest]];
  return lines.map((x) => ({ moves: x, words: mixed(x) }));
}

export const idOf = (p: PullView) => `${p.repo}#${p.number}`;

/** So many lines of a side are shown until all are asked for. */
export const MANY = 20;

/** A pull request in what a row opens into: a move, or all that it waits for. */
export interface Line {
  key: string;
  p: PullView;
  m?: Move;
  ws?: Wait[];
}

/** What a row opens into, by the keys the cursor goes over: of a person their moves and their waits. */
export function linesOf(of: Person | string, pulls: readonly PullView[] = []): Line[][] {
  if (typeof of === 'string') return [pulls.map((p) => ({ key: `${of}/${idOf(p)}`, p }))];
  return [
    of.moves.map((m) => ({ key: `${of.key}/m:${idOf(m.p)}:${m.slot}`, p: m.p, m })),
    waitsByPull(of.waits).map((ws) => ({ key: `${of.key}/w:${idOf(ws[0]!.p)}`, p: ws[0]!.p, ws })),
  ];
}
