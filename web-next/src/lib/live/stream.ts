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

// One event stream per tab on /api/v2/events. Its events patch the cached
// pipeline summaries in place (TanStack Query's setQueryData); a summary is
// read again only when the events cannot bring it up to date (a reset, an
// event it cannot place). Created once with what it depends on, so that it
// runs in tests without a browser (stream.test.ts).
import type { Query, QueryClient } from '@tanstack/react-query';
import { asOf } from './asOf';
import { forgetLog, keys } from '../api/client';
import { EVENT_TYPES, type PipelineEvent, type PipelineSummary, type StreamEnd } from '../api/types';
import { applyEvents } from './apply';
import { apiPath } from '../base';

export type LiveState = 'connecting' | 'live' | 'down';

/** What the stream needs of an EventSource. */
export interface Source {
  readonly readyState: number;
  addEventListener(type: string, listener: (e: MessageEvent<string>) => void): void;
  onerror: ((e: Event) => void) | null;
  onopen: ((e: Event) => void) | null;
  close(): void;
}
export const CLOSED = 2;

export interface LiveDeps {
  qc: QueryClient;
  openSource: (url: string) => Source;
  /** Runs fn soon, once per batch: a frame in a visible tab, a timer in a hidden one. */
  schedule?: (fn: () => void) => void;
  /** Timers for reconnecting. */
  setTimer?: (fn: () => void, ms: number) => unknown;
  /** Seen each event as it arrives (the budget tests time the causes from it). */
  onEvent?: (ev: PipelineEvent) => void;
  /** At most this many events wait to be applied; more and the summaries are read again. */
  maxPending?: number;
  /** Takes each batch of events too: the lists of pipelines (lists.ts). */
  onBatch?: (evs: readonly PipelineEvent[]) => void;
  /** The URL of the event stream with its query (the server's root path before it). */
  url?: (query: string) => string;
}

export interface LiveStream {
  /**
   * Opens the tab's one stream, if it is not open: every repository the user
   * reads, at notice. since is the event id of what was just read; the stream
   * outlives pages.
   */
  start(since?: number): void;
  /**
   * Streams a pipeline's events at debug besides the rest at notice: the
   * stream reopens with focus_pipeline, from its last event, when the focus
   * changes. The focus stays when the page goes, until another pipeline's.
   */
  focus(pipelineId: number, since?: number): void;
  state(): LiveState;
  /** Why there is no stream, when only loading the page again may help (later.ts). */
  failed?(): unknown;
  subscribe(listener: () => void): () => void;
  close(): void;
}

function defaultSchedule(fn: () => void) {
  if (typeof document !== 'undefined' && !document.hidden) requestAnimationFrame(fn);
  else setTimeout(fn, 50);
}

const BACKOFF_MS = [1000, 2000, 5000, 10_000, 30_000];

export function createLiveStream(deps: LiveDeps): LiveStream {
  const { qc, openSource, onEvent } = deps;
  const schedule = deps.schedule ?? defaultSchedule;
  const setTimer = deps.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const maxPending = deps.maxPending ?? 5000;

  let state: LiveState = 'connecting';
  const listeners = new Set<() => void>();
  const setState = (s: LiveState) => {
    if (s === state) return;
    state = s;
    listeners.forEach((l) => l());
  };

  const url = deps.url ?? ((query: string) => apiPath('api/v2/events?' + query));
  let source: Source | null = null;
  let focused = 0;
  let lastId = 0;
  /** The event from which on the tab has been told all. */
  let began = 0;
  let failures = 0;
  let reconnecting = false;
  let pending: PipelineEvent[] = [];
  let scheduled = false;
  /** Events of a pipeline whose summary is being read: applied once it is in. */
  const held = new Map<number, PipelineEvent[]>();

  // the events are lost: whatever they keep current is read again
  const rereadAll = () => {
    pending = [];
    held.clear();
    for (const queryKey of [
      keys.allPipelines,
      keys.allLists,
      keys.allPulls,
      keys.allPull,
      keys.allHeads,
      keys.allApprovals,
      keys.allLogMeta,
    ])
      void qc.invalidateQueries({ queryKey });
  };

  // answers from before the stream began: nobody told what came between
  const isOlder = ({ state: { data } }: Query) => (asOf(data) ?? Infinity) < began;
  const rereadOlder = () => void qc.invalidateQueries({ predicate: isOlder }, { cancelRefetch: false });
  /** Those that came older once the stream had begun: read again once, the next answer is newer. */
  const cameOlder = new WeakSet<Query>();

  // a summary that arrives applies the events held for it
  const unsubscribeCache = qc.getQueryCache().subscribe((e) => {
    if (e.type !== 'updated') return;
    // whatever was being read as the stream began. A further page of a list brings back the
    // old ones before it, each time
    const more = !!(e.query.state.fetchMeta as { fetchMore?: unknown } | null)?.fetchMore;
    if (e.action.type === 'success' && !e.action.manual && isOlder(e.query) && (more || !cameOlder.has(e.query))) {
      if (!more) cameOlder.add(e.query);
      void qc.invalidateQueries({ predicate: (q) => q === e.query });
    }
    const key = e.query.queryKey;
    if (key[0] !== keys.allPipelines[0] || typeof key[1] !== 'number') return;
    const id = key[1];
    if (!held.has(id) || e.query.state.fetchStatus !== 'idle' || !e.query.state.data) return;
    const evs = held.get(id)!;
    held.delete(id);
    applyTo(id, evs);
  });

  function applyTo(id: number, evs: PipelineEvent[]) {
    const query = qc.getQueryCache().find({ queryKey: keys.pipeline(id), exact: true });
    if (!query) return; // nobody reads this pipeline: its next read is current
    if (query.state.fetchStatus === 'fetching' || query.state.data === undefined) {
      // the read under way may be older than these events: hold them
      const h = held.get(id) ?? [];
      h.push(...evs);
      if (h.length > maxPending) {
        held.delete(id);
        void qc.invalidateQueries({ queryKey: keys.pipeline(id) });
      } else held.set(id, h);
      return;
    }
    const { summary, stale } = applyEvents(query.state.data as PipelineSummary, evs);
    qc.setQueryData<PipelineSummary>(keys.pipeline(id), summary);
    if (stale) void qc.invalidateQueries({ queryKey: keys.pipeline(id) });
  }

  // workflows run again: what was read of the last run of their steps (causes,
  // logs, tests) is not theirs any more. What is shown is read again, once for
  // all the events; of a pipeline not known here nothing can be told, so only
  // what is kept unshown goes, of any
  const RUN_KINDS = new Set<unknown>([keys.explain(0)[0], keys.logMeta(0)[0], keys.log(0)[0], keys.tests(0, '')[0]]);
  function forgetRuns(evs: PipelineEvent[]) {
    const steps = new Set<unknown>();
    let unknown = false;
    for (const ev of evs) {
      const p = qc.getQueryData<PipelineSummary>(keys.pipeline(ev.pipeline_id));
      const w = p?.workflows.find((w) => w.id === ev.workflow_id);
      if (w) w.steps.forEach((s) => steps.add(s.id));
      else unknown = true;
    }
    if (unknown) qc.removeQueries({ type: 'inactive', predicate: ({ queryKey: [kind] }) => RUN_KINDS.has(kind) });
    if (steps.size)
      void qc.resetQueries({ predicate: ({ queryKey: [kind, step] }) => RUN_KINDS.has(kind) && steps.has(step) });
    for (const id of new Set(evs.map((ev) => ev.pipeline_id)))
      void qc.resetQueries({ queryKey: keys.pipelineTests(id) });
  }

  function flush() {
    scheduled = false;
    const batch = pending;
    pending = [];
    const requeued = batch.filter((ev) => ev.type === 'workflow.requeued');
    if (requeued.length) forgetRuns(requeued);
    // of any pipeline: the page of one that took the step over shows its log too
    for (const ev of batch) if (ev.type === 'step.log_deleted' && ev.step_id) void forgetLog(qc, ev.step_id);
    const byPipeline = new Map<number, PipelineEvent[]>();
    for (const ev of batch) {
      const list = byPipeline.get(ev.pipeline_id);
      if (list) list.push(ev);
      else byPipeline.set(ev.pipeline_id, [ev]);
    }
    for (const [id, evs] of byPipeline) applyTo(id, evs);
    if (batch.length) deps.onBatch?.(batch);
  }

  function onFrame(e: MessageEvent<string>) {
    let ev: PipelineEvent;
    try {
      ev = JSON.parse(e.data) as PipelineEvent;
    } catch {
      rereadAll();
      return;
    }
    if (ev.id > lastId) lastId = ev.id;
    onEvent?.(ev);
    pending.push(ev);
    if (pending.length > maxPending) {
      rereadAll();
      return;
    }
    if (!scheduled) {
      scheduled = true;
      schedule(flush);
    }
  }

  function open() {
    reconnecting = false;
    setState('connecting');
    // every page wants the lists' events (notice); the focused pipeline's come at debug
    const params = new URLSearchParams({ min_severity: 'notice' });
    if (focused) params.set('focus_pipeline', String(focused));
    if (lastId) {
      params.set('since', String(lastId));
      if (!began || lastId < began) began = lastId;
    }
    const es = openSource(url(params.toString()));
    source = es;
    es.addEventListener('hello', (e) => {
      failures = 0;
      setState('live');
      const id = Number(e.lastEventId);
      if (!began) {
        began = id;
        rereadOlder();
      }
      if (id > lastId) lastId = id;
    });
    es.addEventListener('reset', () => {
      // the events after our cursor are lost: read the current state again
      rereadAll();
    });
    es.addEventListener('end', (e) => {
      let end: StreamEnd | undefined;
      try {
        end = JSON.parse(e.data) as StreamEnd;
      } catch {
        end = undefined;
      }
      es.close();
      if (end?.retryable) retry();
      else setState('down');
    });
    es.onopen = () => setState('live');
    es.onerror = () => {
      // the browser reconnects by itself unless the stream is closed (an
      // HTTP error, or it gave up): then this does, from the last event
      if (es.readyState === CLOSED) retry();
      else setState('connecting');
    };
    for (const type of EVENT_TYPES) es.addEventListener(type, onFrame);
  }

  function retry() {
    if (reconnecting || source === null) return;
    reconnecting = true;
    setState('down');
    const wait = BACKOFF_MS[Math.min(failures, BACKOFF_MS.length - 1)]!;
    failures++;
    const was = source;
    setTimer(() => {
      if (source === was) open();
    }, wait);
  }

  return {
    start(since) {
      // what a page kept is put in by hand, which the cache does not tell as an answer
      if (since && since < began) rereadOlder();
      if (source && (source.readyState !== CLOSED || reconnecting)) return;
      if (!lastId && since) lastId = since;
      open();
    },
    focus(id, since) {
      if (source && focused === id && (source.readyState !== CLOSED || reconnecting)) return;
      // from the older of the stream's cursor and the summary's: the focused
      // pipeline's debug events the stream skipped at notice come again, and
      // those its summary has already are passed over (as are repeats)
      if (since && (!lastId || since < lastId)) lastId = since;
      focused = id;
      source?.close();
      open();
    },
    state: () => state,
    subscribe(l) {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    close() {
      unsubscribeCache();
      source?.close();
      source = null;
    },
  };
}
