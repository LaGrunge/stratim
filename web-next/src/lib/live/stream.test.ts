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

import { describe, expect, it, vi } from 'vitest';
import { InfiniteQueryObserver, QueryClient, QueryObserver } from '@tanstack/react-query';
import { keys } from '../api/client';
import type { PipelineEvent, PipelineSummary } from '../api/types';
import { CLOSED, createLiveStream, type LiveDeps, type Source } from './stream';
import { readOn } from '../readOn';
import { event, step, summary, workflow } from '../testing';

class FakeSource implements Source {
  readyState = 1;
  onerror: ((e: Event) => void) | null = null;
  onopen: ((e: Event) => void) | null = null;
  closed = false;
  private listeners = new Map<string, ((e: MessageEvent<string>) => void)[]>();
  readonly url: string;
  constructor(url: string) {
    this.url = url;
  }
  addEventListener(type: string, l: (e: MessageEvent<string>) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), l]);
  }
  close() {
    this.closed = true;
    this.readyState = CLOSED;
  }
  emit(type: string, data: string, lastEventId = '') {
    for (const l of this.listeners.get(type) ?? []) l({ data, lastEventId } as MessageEvent<string>);
  }
  send(ev: PipelineEvent) {
    this.emit(ev.type, JSON.stringify(ev), String(ev.id));
  }
}

const LQ = { repo: ['o/r'] };

function setup(extra: Partial<LiveDeps> = {}) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const sources: FakeSource[] = [];
  const timers: (() => void)[] = [];
  const queued: (() => void)[] = [];
  const live = createLiveStream({
    qc,
    openSource: (url) => {
      const s = new FakeSource(url);
      sources.push(s);
      return s;
    },
    schedule: (fn) => queued.push(fn),
    setTimer: (fn) => timers.push(fn),
    maxPending: 10,
    ...extra,
  });
  const flush = () => queued.splice(0).forEach((f) => f());
  return { qc, live, sources, timers, flush };
}

const p0 = () => summary([workflow(1, [step(11, 'running', { duration_s: undefined })], 'running')]);
const finished = (id: number) =>
  event(id, 'step.finished', { workflow_id: 1, step_id: 11, status: 'success', duration_s: 5 });

describe('createLiveStream', () => {
  it('opens one stream per tab at notice, from the cursor given', () => {
    const { live, sources } = setup();
    live.start(100);
    live.start(120);
    expect(sources).toHaveLength(1);
    const u = new URL(sources[0]!.url, 'http://x');
    expect(u.pathname).toBe('/api/v2/events');
    expect(u.searchParams.get('min_severity')).toBe('notice');
    expect(u.searchParams.get('since')).toBe('100');
    expect(u.searchParams.has('repo')).toBe(false);
    expect(u.searchParams.has('focus_pipeline')).toBe(false);
  });

  it('reads again what is from before the stream began, when nobody told where to begin', () => {
    const { qc, live, sources } = setup();
    const stale = (key: readonly unknown[]) => qc.getQueryState(key)!.isInvalidated;
    live.start();
    qc.setQueryData(keys.pipelines(LQ), { pages: [{ items: [], event_id: 50 }], pageParams: [''] });
    qc.setQueryData(['later'], { event_id: 60 });
    live.start(50);
    sources[0]!.emit('hello', '{}', '60');
    expect(sources).toHaveLength(1);
    expect(stale(keys.pipelines(LQ))).toBe(true);
    expect(stale(['later'])).toBe(false);
  });

  it('reads again, once, an answer from before the stream began that comes after it, whoever asked for it', async () => {
    const { qc, live, sources } = setup();
    const answers: ((of: { event_id: number }) => void)[] = [];
    const queryFn = () => new Promise<{ event_id: number }>((r) => answers.push(r));
    const stop = new QueryObserver(qc, { queryKey: keys.allApprovals, queryFn }).subscribe(() => {});
    live.start();
    sources[0]!.emit('hello', '{}', '60');
    answers[0]!({ event_id: 55 });
    await expect.poll(() => answers.length).toBe(2);
    answers[1]!({ event_id: 55 }); // a server that stays behind is not asked for ever
    await expect.poll(() => qc.getQueryState(keys.allApprovals)!.fetchStatus).toBe('idle');
    expect(answers).toHaveLength(2);
    stop();
  });

  it('reads a list again whose further page was being read as the stream began', async () => {
    const { qc, live, sources } = setup();
    const asked: string[] = [];
    let answer = (_: number) => {};
    const list = new InfiniteQueryObserver(qc, {
      queryKey: keys.pipelines(LQ),
      initialPageParam: '',
      queryFn: ({ pageParam }) => {
        asked.push(pageParam);
        return new Promise<{ event_id: number }>((r) => (answer = (event_id) => r({ event_id })));
      },
      getNextPageParam: () => 'next',
    });
    const stop = list.subscribe(() => {});
    answer(50);
    await expect.poll(() => list.getCurrentResult().isSuccess).toBe(true);
    live.start();
    void list.fetchNextPage();
    expect(asked).toEqual(['', 'next']);
    sources[0]!.emit('hello', '{}', '60');
    answer(61);
    await expect.poll(() => asked).toEqual(['', 'next', '']);
    answer(62);
    await expect.poll(() => asked).toEqual(['', 'next', '', 'next']);
    answer(62);
    await expect.poll(() => list.getCurrentResult().data?.pages).toEqual([{ event_id: 62 }, { event_id: 62 }]);
    stop();
  });

  it('a further page does not take the place of the read that brings a list up to date', async () => {
    const { qc, live, sources } = setup();
    const asked: string[] = [];
    let answer = (_: number) => {};
    const list = new InfiniteQueryObserver(qc, {
      queryKey: keys.pipelines(LQ),
      initialPageParam: '',
      queryFn: ({ pageParam }) => {
        asked.push(pageParam);
        return new Promise<{ event_id: number }>((r) => (answer = (event_id) => r({ event_id })));
      },
      getNextPageParam: () => 'next',
    });
    const stop = list.subscribe(() => {});
    live.start();
    sources[0]!.emit('hello', '{}', '100');
    answer(95);
    await expect.poll(() => asked).toEqual(['', '']); // the answer was of before the stream
    readOn(list.getCurrentResult());
    expect(asked).toEqual(['', '']);
    answer(101);
    await expect.poll(() => list.getCurrentResult().isFetching).toBe(false);
    readOn(list.getCurrentResult());
    expect(asked).toEqual(['', '', 'next']);
    answer(101);
    await expect.poll(() => list.getCurrentResult().data?.pages).toEqual([{ event_id: 101 }, { event_id: 101 }]);
    stop();
  });

  it('reads again what a page kept of before the stream began and put in after it', () => {
    const { qc, live, sources } = setup();
    live.start();
    sources[0]!.emit('hello', '{}', '40');
    qc.setQueryData(['heads'], { event_id: 20 });
    live.start(20);
    expect(qc.getQueryState(['heads'])!.isInvalidated).toBe(true);
  });

  it('a focused pipeline reopens the one stream with focus_pipeline, from the older cursor', () => {
    const { live, sources } = setup();
    live.start(100);
    sources[0]!.emit('hello', '{}', '140');
    live.focus(7, 120); // the summary was read at event 120
    expect(sources).toHaveLength(2);
    expect(sources[0]!.closed).toBe(true);
    const u = new URL(sources[1]!.url, 'http://x');
    expect(u.searchParams.get('focus_pipeline')).toBe('7');
    expect(u.searchParams.get('min_severity')).toBe('notice');
    expect(u.searchParams.get('since')).toBe('120');
    // the same focus, or the list again, keeps the stream
    live.focus(7, 130);
    live.start(150);
    expect(sources).toHaveLength(2);
    expect(sources.filter((s) => !s.closed)).toHaveLength(1);
    live.focus(8);
    expect(sources).toHaveLength(3);
    expect(sources.filter((s) => !s.closed)).toHaveLength(1);
  });

  it('hands each batch to the lists', () => {
    const batches: number[][] = [];
    const { live, sources, flush } = setup({ onBatch: (evs) => batches.push(evs.map((e) => e.id)) });
    live.start(100);
    sources[0]!.send(finished(101));
    sources[0]!.send(finished(102));
    flush();
    flush();
    expect(batches).toEqual([[101, 102]]);
  });

  it('patches a cached summary in place once per batch', () => {
    const { qc, live, sources, flush } = setup();
    qc.setQueryData(keys.pipeline(7), p0());
    live.start(100);
    sources[0]!.send(finished(101));
    expect(qc.getQueryData<PipelineSummary>(keys.pipeline(7))!.event_id).toBe(100);
    flush();
    const p = qc.getQueryData<PipelineSummary>(keys.pipeline(7))!;
    expect(p.event_id).toBe(101);
    expect(p.workflows[0]!.steps[0]!.status).toBe('success');
  });

  it('holds the events of a summary being read and applies those after it', async () => {
    const { qc, live, sources, flush } = setup();
    live.start(100);
    let resolve!: (p: PipelineSummary) => void;
    const read = qc.fetchQuery({
      queryKey: keys.pipeline(7),
      queryFn: () => new Promise<PipelineSummary>((r) => (resolve = r)),
    });
    sources[0]!.send(event(100, 'step.started', { workflow_id: 1, step_id: 11, status: 'running' }));
    sources[0]!.send(finished(101));
    flush();
    resolve(p0()); // read at event 100: event 101 is not in it
    await read;
    const p = qc.getQueryData<PipelineSummary>(keys.pipeline(7))!;
    expect(p.event_id).toBe(101);
    expect(p.workflows[0]!.steps[0]!.status).toBe('success');
  });

  it('a workflow that runs again takes the causes, logs and tests of its steps with it', () => {
    for (const known of [true, false]) {
      const { qc, live, sources, flush } = setup();
      if (known) {
        const other = workflow(2, [step(21, 'failure')], 'failure');
        qc.setQueryData(keys.pipeline(7), summary([workflow(1, [step(11, 'failure')], 'running'), other]));
      }
      const of = (id: number) => [
        keys.explain(id),
        keys.logMeta(id),
        keys.logPage(id, 0),
        keys.logAround(id),
        keys.tests(id, 'failed'),
      ];
      for (const k of [...of(11), ...of(21), keys.pipelineTests(7), keys.pipelineTests(8)]) qc.setQueryData(k, {});
      live.start(100);
      sources[0]!.send(event(101, 'workflow.requeued', { workflow_id: 1, status: 'pending', attempt: 2 }));
      flush();
      for (const k of [...of(11), keys.pipelineTests(7)]) expect(qc.getQueryData(k), k.join()).toBeUndefined();
      for (const k of of(21)) expect(qc.getQueryData(k), k.join()).toEqual(known ? {} : undefined);
      expect(qc.getQueryData(keys.pipelineTests(8))).toEqual({});
    }
  });

  it('a log that was deleted is let go of, whichever pipeline it is shown in', async () => {
    const { qc, live, sources, flush } = setup();
    let reads = 0;
    const stop = new QueryObserver(qc, { queryKey: keys.logMeta(11), queryFn: () => ++reads }).subscribe(() => {});
    for (const id of [11, 12]) for (const k of [keys.explain(id), keys.logPage(id, 0)]) qc.setQueryData(k, {});
    await vi.waitFor(() => expect(qc.getQueryData(keys.logMeta(11))).toBe(1));
    live.start(100);
    sources[0]!.send(event(101, 'step.log_deleted', { workflow_id: 1, step_id: 11, status: 'failure' }));
    flush();
    await vi.waitFor(() => expect(reads).toBe(2));
    for (const k of [keys.explain(11), keys.logPage(11, 0)]) expect(qc.getQueryData(k), k.join()).toBeUndefined();
    for (const k of [keys.explain(12), keys.logPage(12, 0)]) expect(qc.getQueryData(k), k.join()).toEqual({});
    stop();
  });

  it('a log shown is read again once for a batch of its workflows, and not for a pipeline not known', async () => {
    const { qc, live, sources, flush } = setup({ maxPending: 100 });
    const steps = Array.from({ length: 20 }, (_, i) => workflow(i + 1, [step(100 + i, 'failure')], 'running'));
    qc.setQueryData(keys.pipeline(7), summary(steps));
    const reads = { log: 0, tests: 0 };
    const watch = (queryKey: readonly unknown[], read: () => number) =>
      new QueryObserver<number>(qc, { queryKey, queryFn: () => Promise.resolve(read()) }).subscribe(() => {});
    const stop = [watch(keys.logPage(100, 0), () => ++reads.log), watch(keys.pipelineTests(7), () => ++reads.tests)];
    const settle = () => new Promise((r) => setTimeout(r, 10));
    await settle();
    expect(reads).toEqual({ log: 1, tests: 1 });
    qc.setQueryData(keys.explain(100), {});
    live.start(100);

    const other = { ...event(101, 'workflow.requeued', { workflow_id: 90, status: 'pending' }), pipeline_id: 8 };
    sources[0]!.send(other);
    flush();
    expect(qc.getQueryData(keys.logPage(100, 0))).toBe(1);
    expect(qc.getQueryData(keys.explain(100)), 'kept unshown').toBeUndefined();
    await settle();
    expect(reads).toEqual({ log: 1, tests: 1 });

    for (let i = 0; i < 20; i++)
      sources[0]!.send(event(102 + i, 'workflow.requeued', { workflow_id: i + 1, status: 'pending' }));
    flush();
    await settle();
    expect(reads).toEqual({ log: 2, tests: 2 });
    stop.forEach((s) => s());
  });

  it('reads a summary again when an event names a step it does not have', () => {
    const { qc, live, sources, flush } = setup();
    qc.setQueryData(keys.pipeline(7), p0());
    live.start(100);
    sources[0]!.send(event(101, 'step.finished', { workflow_id: 1, step_id: 99 }));
    flush();
    const state = qc.getQueryState(keys.pipeline(7))!;
    expect(state.isInvalidated).toBe(true);
    expect((state.data as PipelineSummary).event_id).toBe(100);
  });

  it('a reset, a frame it cannot read, or too many events read everything again', () => {
    for (const trigger of ['reset', 'garbage', 'flood'] as const) {
      const { qc, live, sources } = setup();
      qc.setQueryData(keys.pipeline(7), p0());
      qc.setQueryData(keys.pipelines(LQ), { pages: [{ items: [], event_id: 100 }], pageParams: [''] });
      const views = [keys.pipelines(LQ), keys.pulls({ repo: [] }), keys.pull('o/r', 1), keys.heads([])];
      for (const k of views.slice(1)) qc.setQueryData(k, {});
      live.start(100);
      const s = sources[0]!;
      if (trigger === 'reset') s.emit('reset', '{}');
      if (trigger === 'garbage') s.emit('step.finished', '{not json');
      if (trigger === 'flood') for (let i = 0; i < 11; i++) s.send(finished(101 + i));
      expect(qc.getQueryState(keys.pipeline(7))!.isInvalidated).toBe(true);
      for (const k of views) expect(qc.getQueryState(k)!.isInvalidated, `${trigger} ${k[0]}`).toBe(true);
    }
  });

  it('what waits for an approval is read again with everything', () => {
    const { qc, live, sources } = setup();
    qc.setQueryData(keys.approvals([]), { items: [], total: 0, asking: [], event_id: 1 });
    live.start(100);
    sources[0]!.emit('reset', '{}');
    expect(qc.getQueryState(keys.approvals([]))?.isInvalidated).toBe(true);
  });

  it('reopens a closed stream after a wait, from the last event', () => {
    const { live, sources, timers } = setup();
    live.start(100);
    const s = sources[0]!;
    s.emit('hello', '{}', '100');
    s.send(finished(105));
    s.readyState = CLOSED;
    s.onerror!(new Event('error'));
    expect(live.state()).toBe('down');
    // watching again while it waits does not open a second stream
    live.start(100);
    expect(sources).toHaveLength(1);
    timers.shift()!();
    expect(sources).toHaveLength(2);
    expect(sources[1]!.url).toContain('since=105');
  });

  it('stops on an end that is not retryable', () => {
    const { live, sources, timers } = setup();
    live.start();
    sources[0]!.emit('end', JSON.stringify({ v: 1, code: 'unauthorized', retryable: false }));
    expect(live.state()).toBe('down');
    expect(timers).toHaveLength(0);
  });
});
