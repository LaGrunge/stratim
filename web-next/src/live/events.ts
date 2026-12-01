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

// One EventSource per tab on /api/v2/events. Events update the cached
// pipeline summaries in place (TanStack Query's setQueryData): the page never
// refetches a summary because something changed, only after a reset.
import type { QueryClient } from '@tanstack/react-query';
import type { PipelineEvent, PipelineSummary, Step, StreamEnd } from '../api/types';
import { mark } from '../perf';

export type LiveState = 'connecting' | 'live' | 'down';

let state: LiveState = 'connecting';
const listeners = new Set<() => void>();
function setState(s: LiveState) {
  if (s === state) return;
  state = s;
  listeners.forEach((l) => l());
}
export const live = {
  get: () => state,
  subscribe: (l: () => void) => {
    listeners.add(l);
    return () => listeners.delete(l);
  },
};

let source: EventSource | null = null;
let sourceRepo = '';
let pending: PipelineEvent[] = [];
let flushScheduled = false;

/**
 * Streams the events of a repository. The stream outlives the pages: going
 * from the list to a pipeline keeps it; only another repository reopens it.
 */
export function watchRepo(qc: QueryClient, repo: string, since?: number): void {
  if (source && sourceRepo === repo) return;
  source?.close();
  sourceRepo = repo;
  setState('connecting');
  const params = new URLSearchParams({ repo, min_severity: 'debug' });
  if (since) params.set('since', String(since));
  const es = new EventSource('/api/v2/events?' + params.toString());
  source = es;

  es.addEventListener('hello', () => setState('live'));
  es.addEventListener('reset', () => {
    // the events after our cursor are lost: load the current state again
    void qc.invalidateQueries({ queryKey: ['pipeline'] });
  });
  es.addEventListener('end', (e) => {
    const end = JSON.parse((e as MessageEvent<string>).data) as StreamEnd;
    if (!end.retryable) {
      es.close();
      setState('down');
    }
  });
  es.onerror = () => setState(es.readyState === EventSource.CLOSED ? 'down' : 'connecting');
  es.onopen = () => setState('live');

  // Every event name has a dot; EventSource needs a listener per name.
  for (const type of [
    'pipeline.created',
    'pipeline.blocked',
    'pipeline.started',
    'pipeline.finished',
    'workflow.started',
    'workflow.finished',
    'step.started',
    'step.finished',
    'step.failed',
    'step.explained',
    'step.stalled',
    'step.resumed',
  ]) {
    es.addEventListener(type, (e) => {
      const ev = JSON.parse((e as MessageEvent<string>).data) as PipelineEvent;
      if (ev.type === 'step.failed' && ev.step_id) mark('sse:step.failed:' + ev.step_id);
      pending.push(ev);
      if (!flushScheduled) {
        flushScheduled = true;
        // a burst (a replay) is applied in one go, once per frame
        requestAnimationFrame(() => flush(qc));
      }
    });
  }
}

function flush(qc: QueryClient) {
  flushScheduled = false;
  const batch = pending;
  pending = [];
  const byPipeline = new Map<number, PipelineEvent[]>();
  for (const ev of batch) {
    const list = byPipeline.get(ev.pipeline_id);
    if (list) list.push(ev);
    else byPipeline.set(ev.pipeline_id, [ev]);
  }
  for (const [id, evs] of byPipeline) {
    qc.setQueryData<PipelineSummary>(['pipeline', id], (old) => (old ? applyEvents(old, evs) : old));
  }
}

/**
 * Applies events to a summary, returning a new one that shares what did not
 * change. Events at or before the summary's event_id are already in it.
 */
export function applyEvents(p: PipelineSummary, evs: PipelineEvent[]): PipelineSummary {
  let next = p;
  for (const ev of evs) {
    if (ev.id <= next.event_id) continue;
    next = applyEvent(next, ev);
  }
  return next;
}

function applyEvent(p: PipelineSummary, ev: PipelineEvent): PipelineSummary {
  const out: PipelineSummary = { ...p, event_id: ev.id };
  if (ev.type.startsWith('pipeline.')) {
    out.status = ev.status;
    if (ev.type === 'pipeline.started') out.started_at ??= ev.ts;
    if (ev.type === 'pipeline.finished') out.finished_at = ev.ts;
    return out;
  }
  const wi = p.workflows.findIndex((w) => w.id === ev.workflow_id);
  if (wi < 0) return out;
  const wf = p.workflows[wi]!;
  let nwf = wf;
  if (ev.type.startsWith('workflow.')) {
    nwf = { ...wf, status: ev.status };
    if (ev.type === 'workflow.started') nwf.started_at ??= ev.ts;
    if (ev.type === 'workflow.finished') nwf.finished_at = ev.ts;
  } else if (ev.step_id !== undefined) {
    const si = wf.steps.findIndex((s) => s.id === ev.step_id);
    if (si < 0) return out;
    const s = wf.steps[si]!;
    const ns: Step = { ...s, status: ev.status };
    switch (ev.type) {
      case 'step.started':
        ns.started_at ??= ev.ts;
        break;
      case 'step.finished':
      case 'step.failed':
        ns.finished_at = ev.ts;
        if (ev.duration_s !== undefined) ns.duration_s = ev.duration_s;
        if (ev.exit_code !== undefined) ns.exit_code = ev.exit_code;
        if (ev.ignored) ns.ignored = true;
        break;
      case 'step.explained':
        if (ev.cause) ns.cause = ev.cause;
        break;
    }
    const steps2 = wf.steps.slice();
    steps2[si] = ns;
    nwf = { ...wf, steps: steps2 };
  }
  const workflows = p.workflows.slice();
  workflows[wi] = nwf;
  out.workflows = workflows;
  return out;
}
