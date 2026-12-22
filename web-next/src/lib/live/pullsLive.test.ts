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

import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { QueryClient, QueryObserver } from '@tanstack/react-query';
import { api, keys, type PullsQuery } from '../api/client';
import type { PipelineEvent, PullList, PullView } from '../api/types';
import { event } from '../testing';
import { createPullsLive, merged } from './pullsLive';

const pull = (number: number, bucket = 'green', extra: Partial<PullView> = {}) =>
  ({
    repo: 'o/r',
    repo_id: 1,
    number,
    title: 't' + number,
    bucket,
    since: '2026-12-01T10:00:00Z',
    head: { id: 100 + number },
    ...extra,
  }) as PullView;
const list = (event_id: number, ...items: PullView[]) =>
  ({ items, counts: { total: items.length }, event_id }) as unknown as PullList;
const updated = (id: number, number: number, repo = 'o/r', repo_id = 1) =>
  event(id, 'pr.updated', { pipeline_id: 0, pull: number, repo, repo_id });
/** An event of a pipeline of a pull request, whatever head the list has of it. */
const ran = (id: number, number: number) => event(id, 'step.explained', { pipeline_id: 999, pull: number, repo_id: 1 });

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

/** A list of o/r on the screen, its numbers answered by answers in turn, the last for ever. */
function screen(first: PullList, ...answers: (PullList | Error)[]) {
  const qc = new QueryClient();
  const query: PullsQuery = { repo: ['o/r'], author: 'me' };
  const queryKey = keys.pulls(query);
  qc.setQueryData(queryKey, first);
  const whole = vi.fn(() => Promise.resolve(first));
  new QueryObserver(qc, { queryKey, queryFn: whole, staleTime: Infinity, retry: false }).subscribe(() => {});
  const fetchSome = vi.fn<(q: PullsQuery) => Promise<PullList>>(() => {
    const a = answers.length > 1 ? answers.shift()! : answers[0]!;
    return a instanceof Error ? Promise.reject(a) : Promise.resolve(a);
  });
  const live = createPullsLive({ qc, fetchSome });
  return {
    qc,
    queryKey,
    whole,
    fetchSome,
    apply: (...evs: PipelineEvent[]) => live.apply(evs),
    now: () => qc.getQueryData<PullList>(queryKey)!,
  };
}
const numbers = (l: PullList) => l.items.map((p) => p.number);

it('puts what is told in the server’s order and takes out what is not', () => {
  const was = list(1, pull(1, 'fix_ci'), pull(2, 'running'), pull(3), pull(4));
  const told = list(9, pull(4, 'fix_ci', { since: '2026-12-01T09:00:00Z' }), pull(5, 'rerun_ci', { since: undefined }));
  told.counts.total = 40;
  const now = merged(was, [2, 4, 5], told);
  expect(numbers(now)).toEqual([4, 1, 5, 3]);
  expect(now.counts.total).toBe(40);
  // of the list as a whole nothing new is told
  expect(now.event_id).toBe(1);
  expect(now.live?.upTo).toEqual({ 2: 9, 4: 9, 5: 9 });
});

it('reads only what the events name, with the query of the list, once for a batch', async () => {
  const s = screen(list(1, pull(1), pull(2)), list(12, pull(2, 'running'), pull(3, 'fix_ci')));
  s.apply(updated(10, 3), updated(11, 3), ran(12, 2));
  s.apply(updated(13, 8, 'o/other', 2), event(14, 'workflow.finished', { pipeline_id: 999 }));
  await vi.advanceTimersByTimeAsync(300);
  expect(s.fetchSome.mock.calls).toEqual([[{ repo: ['o/r'], author: 'me', number: [3, 2] }]]);
  expect(numbers(s.now())).toEqual([3, 2, 1]);
  expect(s.whole).not.toHaveBeenCalled();
});

it('asks again when the answer is of before the event', async () => {
  const s = screen(list(1, pull(1)), list(9, pull(1)), list(10));
  s.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(300);
  expect(numbers(s.now())).toEqual([1]);
  await vi.advanceTimersByTimeAsync(1100);
  expect(numbers(s.now())).toEqual([]);
  expect(s.fetchSome).toHaveBeenCalledTimes(2);
  await vi.advanceTimersByTimeAsync(10_000);
  expect(s.fetchSome).toHaveBeenCalledTimes(2);
});

it('asks for what a head it does not know did after the answer', async () => {
  // 13 is of the new head, and came while the answer as of 12 was under way
  const s = screen(list(1, pull(1)), list(12, pull(1, 'running')), list(13, pull(1, 'fix_ci')));
  s.apply(updated(12, 1));
  await vi.advanceTimersByTimeAsync(250);
  s.apply(ran(13, 1));
  await vi.advanceTimersByTimeAsync(1100);
  expect(s.now().items[0]!.bucket).toBe('fix_ci');
});

it('reads the counts for a pull request of another author, too', async () => {
  const told = list(10);
  told.counts.total = 7;
  const s = screen(list(1, pull(1)), told);
  s.apply(ran(10, 33));
  await vi.advanceTimersByTimeAsync(300);
  expect([numbers(s.now()), s.now().counts.total]).toEqual([[1], 7]);
});

it('asks ever less often while the answers stay behind, and never gives up', async () => {
  const s = screen(list(1, pull(1)), list(9, pull(1)));
  s.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(60_000);
  const n = s.fetchSome.mock.calls.length;
  expect(n).toBeGreaterThan(5);
  expect(n).toBeLessThan(12);
  s.fetchSome.mockResolvedValue(list(10));
  await vi.advanceTimersByTimeAsync(10_000);
  expect(numbers(s.now())).toEqual([]);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(s.fetchSome).toHaveBeenCalledTimes(n + 1);
});

it('reads the whole list when the rows cannot be read, until it is as of the events', async () => {
  const failed = screen(list(1, pull(1)), new Error('502'));
  failed.whole.mockResolvedValueOnce(list(9, pull(1))).mockResolvedValue(list(10));
  failed.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(300);
  expect(numbers(failed.now())).toEqual([1]);
  await vi.advanceTimersByTimeAsync(2000);
  expect(numbers(failed.now())).toEqual([]);
  expect(failed.whole).toHaveBeenCalledTimes(2);
});

it('reads the whole list for many, until it is as of the last of them', async () => {
  const s = screen(list(1, pull(1)), list(99, pull(51)));
  s.whole.mockResolvedValue(list(30, pull(1), pull(20)));
  s.apply(...Array.from({ length: 51 }, (_, i) => updated(10 + i, i + 1)));
  await vi.advanceTimersByTimeAsync(300);
  expect(s.whole).toHaveBeenCalledOnce();
  expect(s.fetchSome).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(5000);
  expect(s.fetchSome.mock.calls.map(([q]) => q.number!.length)).toEqual([30]);
  expect(numbers(s.now())).toEqual([1, 20, 51]);
});

it('reads the whole list when other repositories are told than before', async () => {
  const warming = { ...list(1, pull(1)), errors: [{ repo: 'o/b', code: 'warming' }] };
  const s = screen(warming, list(10, pull(1)));
  s.whole.mockResolvedValue(list(10, pull(1), pull(2, 'green', { repo: 'o/b' })));
  s.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(300);
  expect(s.whole).toHaveBeenCalledOnce();
  expect(numbers(s.now())).toEqual([1, 2]);
});

it('keeps a whole list that came while the rows were read, when it is newer', async () => {
  const s = screen(list(1, pull(1)));
  let done = (_: PullList) => {};
  s.fetchSome.mockReturnValueOnce(new Promise((r) => (done = r)));
  s.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(300);
  s.qc.setQueryData(s.queryKey, list(12, pull(3)));
  done(list(11, pull(1)));
  await vi.advanceTimersByTimeAsync(5000);
  expect(numbers(s.now())).toEqual([3]);
});

it('waits for a read of the whole list under way, which may be of before', async () => {
  const s = screen(list(1, pull(1)), list(10));
  let done = (_: PullList) => {};
  s.whole.mockReturnValueOnce(new Promise((r) => (done = r)));
  void s.qc.invalidateQueries({ queryKey: s.queryKey });
  s.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(300);
  expect(s.fetchSome).not.toHaveBeenCalled();
  done(list(9, pull(1)));
  await vi.advanceTimersByTimeAsync(1100);
  expect(numbers(s.now())).toEqual([]);
});

it('a list opened after an event is stale, and held to it as well', async () => {
  const qc = new QueryClient();
  const queryKey = keys.pulls({ repo: ['o/r'] });
  const other = keys.pulls({ repo: ['o/other'] });
  for (const k of [queryKey, other]) qc.setQueryData(k, list(1, ...(k === other ? [] : [pull(1)])));
  const fetchSome = vi.fn(() => Promise.resolve(list(10)));
  createPullsLive({ qc, fetchSome }).apply([updated(10, 1)]);
  await vi.advanceTimersByTimeAsync(400);
  expect(fetchSome).not.toHaveBeenCalled();
  expect([queryKey, other].map((k) => qc.getQueryState(k)!.isInvalidated)).toEqual([true, false]);

  // read whole on opening, of before the event still
  const queryFn = vi.fn(() => Promise.resolve(list(9, pull(1))));
  new QueryObserver(qc, { queryKey, queryFn, staleTime: 60_000 }).subscribe(() => {});
  await vi.advanceTimersByTimeAsync(0);
  expect(queryFn).toHaveBeenCalledOnce();
  await vi.advanceTimersByTimeAsync(400);
  expect(numbers(qc.getQueryData<PullList>(queryKey)!)).toEqual([]);
});

it('so is one read for the first time', async () => {
  const qc = new QueryClient();
  const queryKey = keys.pulls({ repo: ['o/r'] });
  const fetchSome = vi.fn(() => Promise.resolve(list(10)));
  createPullsLive({ qc, fetchSome }).apply([updated(10, 1)]);
  new QueryObserver(qc, { queryKey, queryFn: () => Promise.resolve(list(9, pull(1))) }).subscribe(() => {});
  await vi.advanceTimersByTimeAsync(400);
  expect(numbers(qc.getQueryData<PullList>(queryKey)!)).toEqual([]);
});

it('is done with an answer that did not change since: 304, the old body with the new event', async () => {
  const qc = new QueryClient();
  const queryKey = keys.pulls({ repo: ['o/r'] });
  qc.setQueryData(queryKey, list(1, pull(1)));
  new QueryObserver(qc, { queryKey, queryFn: () => Promise.resolve(list(1)), staleTime: Infinity }).subscribe(() => {});
  let head = 10;
  const fetched = vi.fn(() =>
    Promise.resolve(
      new Response(JSON.stringify(list(10, pull(1))), { headers: { 'X-Stratim-Event-ID': String(head) } }),
    ),
  );
  vi.stubGlobal('fetch', fetched);
  try {
    const live = createPullsLive({ qc, fetchSome: api.pulls });
    live.apply([ran(10, 33)]);
    await vi.advanceTimersByTimeAsync(5000);
    head = 12;
    live.apply([ran(12, 33)]);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(fetched).toHaveBeenCalledTimes(2);
  } finally {
    vi.unstubAllGlobals();
  }
});

it('minds the first of a thousand events told at once, of pull requests and of none', async () => {
  const s = screen(list(1, pull(1)), list(2000));
  s.apply(
    updated(10, 1),
    ...Array.from({ length: 600 }, (_, i) => event(11 + i, 'pipeline.finished', { repo_id: 1 })),
    ...Array.from({ length: 600 }, (_, i) => updated(700 + i, i, 'o/other', 2)),
  );
  await vi.advanceTimersByTimeAsync(300);
  expect(s.fetchSome.mock.calls.map(([q]) => q.number)).toEqual([[1]]);
  expect(numbers(s.now())).toEqual([]);
});

it('reads a list whose whole read failed as a whole, not a row alone', async () => {
  const s = screen(list(1, pull(1), pull(2)), list(20, pull(2, 'running')));
  // reset: what the events lost told is in no event to come
  s.whole.mockRejectedValueOnce(new Error('502')).mockResolvedValue(list(20, pull(2, 'running')));
  await s.qc.invalidateQueries({ queryKey: s.queryKey });
  s.apply(updated(20, 2));
  await vi.advanceTimersByTimeAsync(300);
  expect(s.whole).toHaveBeenCalledTimes(2);
  expect(s.fetchSome).not.toHaveBeenCalled();
  expect(numbers(s.now())).toEqual([2]);
});

it('one that fails while rows are read is not made up for by them', async () => {
  const s = screen(list(1, pull(1), pull(2)));
  let done = (_: PullList) => {};
  s.fetchSome.mockReturnValueOnce(new Promise((r) => (done = r)));
  s.apply(updated(20, 2));
  await vi.advanceTimersByTimeAsync(300);
  s.whole.mockRejectedValueOnce(new Error('502')).mockResolvedValue(list(20, pull(2)));
  await s.qc.invalidateQueries({ queryKey: s.queryKey });
  done(list(20, pull(2)));
  await vi.advanceTimersByTimeAsync(100);
  expect(s.whole).toHaveBeenCalledTimes(2);
  expect(numbers(s.now())).toEqual([2]);
});

it('reads it again until it is in, with no event at all', async () => {
  const s = screen(list(1, pull(1)));
  s.whole.mockRejectedValue(new Error('502'));
  await s.qc.invalidateQueries({ queryKey: s.queryKey });
  await vi.advanceTimersByTimeAsync(60_000);
  const n = s.whole.mock.calls.length;
  expect(n).toBeGreaterThan(5);
  expect(n).toBeLessThan(12);
  s.whole.mockResolvedValue(list(5));
  await vi.advanceTimersByTimeAsync(10_000);
  expect(numbers(s.now())).toEqual([]);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(s.whole).toHaveBeenCalledTimes(n + 1);
});

it('does not slow down while the answers get further, though never up to the last event', async () => {
  const s = screen(list(1, pull(2)));
  let id = 10;
  const at: number[] = [];
  // each answer is as of a moment before
  s.fetchSome.mockImplementation(() => {
    at.push(Date.now());
    return Promise.resolve(list(id - 2, pull(2)));
  });
  for (let i = 0; i < 150; i++) {
    s.apply(updated(++id, 2));
    await vi.advanceTimersByTimeAsync(200);
  }
  expect(Math.max(...at.slice(1).map((t, i) => t - at[i]!))).toBeLessThanOrEqual(1000);
});

it('what is new does not wait for what the answers stay behind of', async () => {
  const s = screen(list(1, pull(1), pull(2)), list(9, pull(1), pull(2)));
  s.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(20_000);
  const n = s.fetchSome.mock.calls.length;
  s.fetchSome.mockResolvedValue(list(11, pull(1)));
  // the last read was more than the spacing ago, the next is seconds away
  await vi.advanceTimersByTimeAsync(1500);
  expect(s.fetchSome).toHaveBeenCalledTimes(n);
  s.apply(updated(11, 2));
  await vi.advanceTimersByTimeAsync(300);
  expect(numbers(s.now())).toEqual([1]);
});
