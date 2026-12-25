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
// What the queue holds, in the words of its section.
import type { QueueRun, QueueView, QueueWait } from '../api/types';
import { count } from '../format';
import { ago } from './days';
import { noAgent } from './noAgent';

/** None of the agents there are takes it: it does not only wait for its turn. */
export const isStuck = (w: QueueWait, now: number) => noAgent({ status: 'pending', waiting: w.waiting }, now);

/** Rows with a key of their own that stays as their reasons change: the pipeline and which of its rows it is. */
export function keyed<T extends { pipeline_id: number }>(rows: readonly T[]): [string, T][] {
  const seen = new Map<number, number>();
  return rows.map((row) => {
    const n = seen.get(row.pipeline_id) ?? 0;
    seen.set(row.pipeline_id, n + 1);
    return [`${row.pipeline_id}/${n}`, row];
  });
}

/** Those that wait for more than their turn first, the others in the order they are handed out. */
export const inOrder = (waits: readonly QueueWait[], now: number): QueueWait[] => [
  ...waits.filter((w) => isStuck(w, now)),
  ...waits.filter((w) => !isStuck(w, now)),
];

/** The workflows by name, with the pid of the first of it; those of a matrix have one name: mtr ×12. */
export function namesOf(workflows: readonly { pid: number; name: string }[]): { pid: number; text: string }[] {
  const all = new Map<string, { pid: number; n: number }>();
  for (const { pid, name } of workflows) {
    const had = all.get(name);
    if (had) had.n++;
    else all.set(name, { pid, n: 1 });
  }
  return [...all].map(([name, { pid, n }]) => ({ pid, text: n > 1 ? `${name} ×${n}` : name }));
}

/** Where the workflows of a pipeline run: on the agent, or on how many. */
export function whereWord({ workflows }: Pick<QueueRun, 'workflows'>): string {
  const on = new Set(workflows.map((w) => w.agent_id));
  const [one] = workflows;
  return on.size > 1 ? `on ${on.size} agents` : one?.agent ? `on ${one.agent}` : 'on an agent that is deleted';
}

/** waits 6 min; '' when it is not known since when */
export function sinceWord(since: string | undefined, now: number): string {
  if (!since) return '';
  const told = ago(since, now);
  return told === 'just now' ? 'since just now' : `waits ${told.replace(/ ago$/, '')}`;
}

/** The free places, and of which platform they are. */
export function freeWord(q: Pick<QueueView, 'places_free' | 'places'>): { n: number; text: string } {
  const all = q.places_free;
  const n = all.reduce((sum, p) => sum + p.free, 0);
  const place = n === 1 ? 'place free' : 'places free';
  const called = (platform: string) => platform || 'platform not told';
  if (!all.length) return { n, text: q.places ? `of ${count(q.places, 'place')} free` : 'places' };
  if (all.length === 1) return { n, text: `${place}, ${n > 1 ? 'all ' : ''}${called(all[0]!.platform)}` };
  return { n, text: `${place}: ${all.map((p) => `${p.free} ${called(p.platform)}`).join(', ')}` };
}

/** Whether the row is of what is typed: a part of its workflow, repository, label, agent or #number. */
export const isOf = (typed: string, ...words: (string | undefined)[]) =>
  words.join('\n').toLowerCase().includes(typed.trim().toLowerCase());

/** How many of the workflows no row tells of: the server tells the first of a long queue. */
export const leftOut = (all: number, rows: readonly { workflows: readonly unknown[] }[]) =>
  Math.max(0, all - rows.reduce((sum, r) => sum + r.workflows.length, 0));
