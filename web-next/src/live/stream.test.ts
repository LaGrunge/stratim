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

import { describe, expect, it } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { keys } from '../api/client';
import type { PipelineEvent, PipelineSummary } from '../api/types';
import { CLOSED, createLiveStream, type Source } from './stream';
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

function setup() {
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
  });
  const flush = () => queued.splice(0).forEach((f) => f());
  return { qc, live, sources, timers, flush };
}

const p0 = () => summary([workflow(1, [step(11, 'running', { duration_s: undefined })], 'running')]);
const finished = (id: number) =>
  event(id, 'step.finished', { workflow_id: 1, step_id: 11, status: 'success', duration_s: 5 });

describe('createLiveStream', () => {
  it('opens one stream per repository from the cursor given', () => {
    const { live, sources } = setup();
    live.watchRepo('o/r', 100);
    live.watchRepo('o/r', 100);
    expect(sources).toHaveLength(1);
    expect(sources[0]!.url).toContain('since=100');
    live.watchRepo('o/other');
    expect(sources).toHaveLength(2);
    expect(sources[0]!.closed).toBe(true);
  });

  it('patches a cached summary in place once per batch', () => {
    const { qc, live, sources, flush } = setup();
    qc.setQueryData(keys.pipeline(7), p0());
    live.watchRepo('o/r', 100);
    sources[0]!.send(finished(101));
    expect(qc.getQueryData<PipelineSummary>(keys.pipeline(7))!.event_id).toBe(100);
    flush();
    const p = qc.getQueryData<PipelineSummary>(keys.pipeline(7))!;
    expect(p.event_id).toBe(101);
    expect(p.workflows[0]!.steps[0]!.status).toBe('success');
  });

  it('holds the events of a summary being read and applies those after it', async () => {
    const { qc, live, sources, flush } = setup();
    live.watchRepo('o/r', 100);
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

  it('reads a summary again when an event names a step it does not have', () => {
    const { qc, live, sources, flush } = setup();
    qc.setQueryData(keys.pipeline(7), p0());
    live.watchRepo('o/r', 100);
    sources[0]!.send(event(101, 'step.finished', { workflow_id: 1, step_id: 99 }));
    flush();
    const state = qc.getQueryState(keys.pipeline(7))!;
    expect(state.isInvalidated).toBe(true);
    expect((state.data as PipelineSummary).event_id).toBe(100);
  });

  it('a reset, a frame it cannot read, or too many events read the summaries again', () => {
    for (const trigger of ['reset', 'garbage', 'flood'] as const) {
      const { qc, live, sources } = setup();
      qc.setQueryData(keys.pipeline(7), p0());
      qc.setQueryData(keys.pipelines('o/r'), { items: [], event_id: 100 });
      live.watchRepo('o/r', 100);
      const s = sources[0]!;
      if (trigger === 'reset') s.emit('reset', '{}');
      if (trigger === 'garbage') s.emit('step.finished', '{not json');
      if (trigger === 'flood') for (let i = 0; i < 11; i++) s.send(finished(101 + i));
      expect(qc.getQueryState(keys.pipeline(7))!.isInvalidated).toBe(true);
      if (trigger === 'reset') expect(qc.getQueryState(keys.pipelines('o/r'))!.isInvalidated).toBe(true);
    }
  });

  it('pipeline.created reads the list again', () => {
    const { qc, live, sources } = setup();
    qc.setQueryData(keys.pipelines('o/r'), { items: [], event_id: 100 });
    live.watchRepo('o/r', 100);
    sources[0]!.send(event(101, 'pipeline.created', { pipeline_id: 8 }));
    expect(qc.getQueryState(keys.pipelines('o/r'))!.isInvalidated).toBe(true);
  });

  it('reopens a closed stream after a wait, from the last event', () => {
    const { live, sources, timers } = setup();
    live.watchRepo('o/r', 100);
    const s = sources[0]!;
    s.emit('hello', '{}', '100');
    s.send(finished(105));
    s.readyState = CLOSED;
    s.onerror!(new Event('error'));
    expect(live.state()).toBe('down');
    // watching again while it waits does not open a second stream
    live.watchRepo('o/r', 100);
    expect(sources).toHaveLength(1);
    timers.shift()!();
    expect(sources).toHaveLength(2);
    expect(sources[1]!.url).toContain('since=105');
  });

  it('stops on an end that is not retryable', () => {
    const { live, sources, timers } = setup();
    live.watchRepo('o/r');
    sources[0]!.emit('end', JSON.stringify({ v: 1, code: 'unauthorized', retryable: false }));
    expect(live.state()).toBe('down');
    expect(timers).toHaveLength(0);
  });
});
