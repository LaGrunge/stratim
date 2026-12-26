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
import { environmentManager, QueryClient, QueryObserver } from '@tanstack/react-query';
import { keys, pullsEvery, pullsLeft } from '../api/client';
import type { PipelineEvent } from '../api/types';
import { event } from '../testing';
import { createPullsLive } from './pullsLive';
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
    pullsEvery({
      items: [],
      counts: {} as never,
      moves: 0,
      event_id: 1,
      errors: codes.map((code) => ({ repo: 'o/r', code })),
    });
  expect([pullsEvery(undefined), every()]).toEqual([60_000, 60_000]);
  expect([every('stale'), every('forge_unavailable'), every('stale', 'warming')]).toEqual([10_000, 10_000, 1000]);
});

it('that minute is from the last whole read, however many rows were put in since', async () => {
  vi.useFakeTimers();
  // which reads nothing by the clock
  environmentManager.setIsServer(() => false);
  try {
    const qc = new QueryClient();
    const queryKey = keys.pulls({ repo: ['o/r'] });
    const list = { items: [], counts: {} as never, moves: 0, event_id: 1 };
    const queryFn = vi.fn(() => Promise.resolve(list));
    const off = new QueryObserver(qc, { queryKey, queryFn, staleTime: Infinity, refetchInterval: pullsLeft }).subscribe(
      () => {},
    );
    let id = 9;
    const fetchSome = vi.fn(() =>
      Promise.resolve({
        ...list,
        event_id: id,
        items: [{ number: 1, repo: 'o/r', repo_id: 1, title: 't' + id } as never],
      }),
    );
    const live = createPullsLive({ qc, fetchSome });
    for (let i = 0; i < 20; i++) {
      await vi.advanceTimersByTimeAsync(50_000);
      live.apply([event(++id, 'pr.updated', { pull: 1 })]);
    }
    expect(fetchSome.mock.calls.length).toBeGreaterThanOrEqual(19);
    expect(queryFn.mock.calls.length).toBeGreaterThanOrEqual(15);
    expect(queryFn.mock.calls.length).toBeLessThanOrEqual(18);
    off();
  } finally {
    environmentManager.setIsServer(() => typeof window === 'undefined');
    vi.useRealTimers();
  }
});

it('leaves the lists to pullsLive.ts, also with none on the screen; reads them whole when it does not load', async () => {
  const qc = new QueryClient();
  const list = { items: [], counts: {}, event_id: 1 };
  const [shown, other] = [keys.pulls({ repo: ['o/r'] }), keys.pulls({ repo: ['o/r'], author: 'me' })];
  for (const key of [shown, other]) qc.setQueryData(key, list);
  const queryFn = vi.fn(() => Promise.resolve(list));
  const off = new QueryObserver(qc, { queryKey: shown, queryFn, staleTime: Infinity }).subscribe(() => {});
  const apply = vi.fn();
  createRollupLive(
    qc,
    0,
    (fn) => fn(),
    () => Promise.resolve({ apply }),
  ).apply([ev('pr.updated', 0)]);
  await vi.waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(queryFn).not.toHaveBeenCalled();
  expect([shown, other].map((k) => qc.getQueryState(k)!.isInvalidated)).toEqual([false, false]);
  off();
  createRollupLive(
    qc,
    0,
    (fn) => fn(),
    () => Promise.resolve({ apply }),
  ).apply([ev('pr.updated', 0)]);
  await vi.waitFor(() => expect(apply).toHaveBeenCalledTimes(2));
  const away = new QueryObserver(qc, { queryKey: shown, queryFn, staleTime: Infinity }).subscribe(() => {});
  createRollupLive(
    qc,
    0,
    (fn) => fn(),
    () => Promise.reject(new Error('no such chunk')),
  ).apply([ev('pr.updated', 0)]);
  await vi.waitFor(() => expect(queryFn).toHaveBeenCalled());
  away();
});

it('tells the lists of pull requests of an approval, and reads those to approve again when they may be others', async () => {
  const qc = new QueryClient();
  const apply = vi.fn();
  const live = createRollupLive(
    qc,
    0,
    (fn) => fn(),
    () => Promise.resolve({ apply }),
  );
  const { repo } = ev('pipeline.finished', 7);
  const whole = { items: [{ id: 7, repo, pull_request: '12' }], total: 1, asking: [] };
  const readAgain = (told: PipelineEvent, list: object) => {
    qc.setQueryData(keys.approvals([]), list);
    live.apply([told]);
    return qc.getQueryState(keys.approvals([]))!.isInvalidated;
  };
  const pushed = (pull: number, of = repo) => ({ ...ev('pr.updated', 0), pull, repo: of });

  expect(readAgain(ev('pipeline.blocked', 8), whole)).toBe(true);
  expect(readAgain(ev('pipeline.approved', 7), whole)).toBe(true);
  expect(readAgain(ev('pipeline.finished', 7), whole)).toBe(true);
  expect(readAgain(pushed(12), whole)).toBe(true);
  await vi.waitFor(() => expect(apply).toHaveBeenLastCalledWith([pushed(12)]));

  // of others, that change nothing of it
  expect(readAgain(ev('pipeline.finished', 8), whole)).toBe(false);
  expect(readAgain(pushed(13), whole)).toBe(false);
  expect(readAgain(pushed(12, 'o/another'), whole)).toBe(false);
  expect(readAgain(ev('step.failed', 7), whole)).toBe(false);

  // unless there are more than it has
  for (const list of [
    { ...whole, total: 2 },
    { ...whole, asking: ['o/r'] },
  ]) {
    expect(readAgain(ev('pipeline.finished', 8), list)).toBe(true);
    expect(readAgain(pushed(13), list)).toBe(true);
  }
});

it('reads the details of a pull request that changed, and no heads', () => {
  const qc = new QueryClient();
  for (const n of [1, 2]) qc.setQueryData(keys.pull('o/r', n), detail('o/r', n));
  qc.setQueryData(keys.heads([]), {});
  createRollupLive(qc, 0, (fn) => fn()).apply([event(1, 'pr.updated', { pipeline_id: 0, pull: 2 })]);
  const stale = [keys.pull('o/r', 1), keys.pull('o/r', 2), keys.heads([])].map(
    (k) => qc.getQueryState(k)!.isInvalidated,
  );
  expect(stale).toEqual([false, true, false]);
});

it('has a list that failed to be read read again, though no event came', async () => {
  const qc = new QueryClient();
  const queryKey = keys.pulls({ repo: ['o/r'] });
  const apply = vi.fn();
  const load = vi.fn(() => Promise.resolve({ apply }));
  createRollupLive(qc, 0, (fn) => fn(), load);
  const queryFn = () => Promise.reject(new Error('502'));
  const off = new QueryObserver(qc, { queryKey, queryFn, retry: false }).subscribe(() => {});
  await vi.waitFor(() => expect(apply).toHaveBeenCalledWith([]));
  off();
});

it('reads a list again that failed before it was there', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await qc.prefetchQuery({ queryKey: keys.pulls({}), queryFn: () => Promise.reject(new Error('away')) });
  const apply = vi.fn();
  createRollupLive(
    qc,
    0,
    () => {},
    async () => ({ apply }),
  );
  await vi.waitFor(() => expect(apply).toHaveBeenCalledWith([]));
});
