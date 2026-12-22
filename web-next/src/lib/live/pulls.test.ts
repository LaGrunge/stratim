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
import { keys, type PullsQuery } from '../api/client';
import type { PipelineEvent, PullList, PullView } from '../api/types';
import { event } from '../testing';
import { createPullsLive, merged } from './pulls';

const pull = (number: number, bucket = 'green', extra: Partial<PullView> = {}) =>
  ({
    repo: 'o/r',
    number,
    title: 't' + number,
    bucket,
    since: '2026-12-01T10:00:00Z',
    head: { id: 100 + number },
    ...extra,
  }) as PullView;
const list = (event_id: number, ...items: PullView[]) =>
  ({ items, counts: { total: items.length }, event_id }) as unknown as PullList;
const updated = (id: number, number: number, repo = 'o/r') =>
  event(id, 'pr.updated', { pipeline_id: 0, pull: number, repo });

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
  expect(now.event_id).toBe(9);
});

it('reads only what the events name, with the query of the list, once for a batch', async () => {
  const s = screen(list(1, pull(1), pull(2)), list(12, pull(2, 'running'), pull(3, 'fix_ci')));
  s.apply(updated(10, 3), updated(11, 3), event(12, 'workflow.finished', { pipeline_id: 102 }));
  s.apply(updated(13, 8, 'o/other'), event(14, 'workflow.finished', { pipeline_id: 999 }));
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

it('reads the whole list when it cannot do with the rows', async () => {
  const failed = screen(list(1, pull(1)), new Error('502'));
  failed.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(300);
  expect(failed.whole).toHaveBeenCalledOnce();

  const behind = screen(list(1, pull(1)), list(9, pull(1)));
  behind.apply(updated(10, 1));
  await vi.advanceTimersByTimeAsync(20_000);
  expect(behind.fetchSome).toHaveBeenCalledTimes(6);
  expect(behind.whole).toHaveBeenCalledOnce();

  const many = screen(list(1, pull(1)), list(99));
  many.apply(...Array.from({ length: 51 }, (_, i) => updated(10 + i, i + 1)));
  await vi.advanceTimersByTimeAsync(300);
  expect(many.fetchSome).not.toHaveBeenCalled();
  expect(many.whole).toHaveBeenCalledOnce();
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

it('reads nothing for a list nobody looks at', async () => {
  const qc = new QueryClient();
  qc.setQueryData(keys.pulls({ repo: ['o/r'] }), list(1, pull(1)));
  const fetchSome = vi.fn();
  createPullsLive({ qc, fetchSome }).apply([updated(10, 1)]);
  await vi.advanceTimersByTimeAsync(5000);
  expect(fetchSome).not.toHaveBeenCalled();
});
