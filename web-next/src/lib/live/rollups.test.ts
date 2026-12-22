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

import { expect, it, vi } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { keys, pullsEvery } from '../api/client';
import type { PipelineEvent } from '../api/types';
import { event } from '../testing';
import { createRollupLive } from './rollups';

const detail = (repo: string, ...ids: number[]) => ({
  pull: { repo },
  commits: [{ attempts: ids.map((id) => ({ pipeline: { id } })) }],
});

/** The pull requests whose details are read again after the events: o/r#1 of pipelines 7 and 8, o/r#2 of 9, o/other#1 of 7. */
function reread(...batches: PipelineEvent[][]): string[] {
  const qc = new QueryClient();
  const of: [string, number, number[]][] = [
    ['o/r', 1, [7, 8]],
    ['o/r', 2, [9]],
    ['o/other', 1, [77]],
  ];
  for (const [repo, n, ids] of of) qc.setQueryData(keys.pull(repo, n), detail(repo, ...ids));
  const timers: (() => void)[] = [];
  const live = createRollupLive(qc, 1000, (fn) => timers.push(fn));
  for (const b of batches) live.apply(b);
  timers.forEach((t) => t());
  return of.filter(([r, n]) => qc.getQueryState(keys.pull(r, n))!.isInvalidated).map(([r, n]) => `${r}#${n}`);
}
const ev = (type: string, pipeline_id: number, repo = 'o/r') => event(1, type, { pipeline_id, repo });

it('reads only the details of the pull request whose run the event is of', () => {
  expect(reread([ev('step.failed', 8)])).toEqual(['o/r#1']);
  expect(reread([ev('step.failed', 1234)])).toEqual([]);
});

it('reads those of the repository when a run is new', () => {
  expect(reread([ev('pipeline.created', 1234)])).toEqual(['o/r#1', 'o/r#2']);
  expect(reread([ev('pipeline.created', 1234, 'o/none')])).toEqual([]);
});

/** Applies the events to the details of a pull request as they stand in the cache; whether they are read again. */
function readsAgain(key: readonly unknown[], state: object, ...evs: PipelineEvent[]): boolean {
  const qc = new QueryClient();
  qc.setQueryData(key, detail('o/r', 7));
  qc.getQueryCache().find({ queryKey: key })!.setState(state);
  const spy = vi.spyOn(qc.getQueryCache().find({ queryKey: key })!, 'invalidate');
  createRollupLive(qc, 0, (fn) => fn()).apply(evs);
  return spy.mock.calls.length > 0;
}

it('reads details that are behind again for a run they do not know: they missed it', () => {
  const key = keys.pull('o/r', 1);
  const unknown = ev('pipeline.finished', 1234);
  expect(readsAgain(key, {}, unknown)).toBe(false);
  // the read after its pipeline.created failed, waits for a viewer, or is under way
  expect(readsAgain(key, { status: 'error', error: new Error('502') }, unknown)).toBe(true);
  expect(readsAgain(key, { isInvalidated: true }, unknown)).toBe(true);
  expect(readsAgain(key, { fetchStatus: 'fetching' }, unknown)).toBe(true);
  expect(readsAgain(key, { status: 'error' }, ev('pipeline.finished', 1234, 'o/other'))).toBe(false);
});

it('knows the repository by the name the server gave, not the one in the URL', () => {
  expect(readsAgain(keys.pull('O/R', 1), {}, ev('step.failed', 7))).toBe(true);
  expect(readsAgain(keys.pull('o/old-name', 1), {}, ev('pipeline.created', 9))).toBe(true);
  expect(readsAgain(keys.pull('o/old-name', 1), {}, ev('step.failed', 7, 'o/old-name'))).toBe(false);
});

it('minds the events that came while it waited', () => {
  expect(reread([ev('step.failed', 8)], [ev('step.failed', 9)], [ev('step.started', 77, 'o/other')])).toEqual([
    'o/r#1',
    'o/r#2',
  ]);
});

it('the list is read again each minute, sooner while it is not whole', () => {
  const every = (...codes: string[]) =>
    pullsEvery({ items: [], counts: {} as never, event_id: 1, errors: codes.map((code) => ({ repo: 'o/r', code })) });
  expect([pullsEvery(undefined), every()]).toEqual([60_000, 60_000]);
  expect([every('stale'), every('forge_unavailable'), every('stale', 'warming')]).toEqual([10_000, 10_000, 1000]);
});
