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

// The lists of pipelines, kept current by the event stream without reading
// them again. A pipeline event patches the status of the pipeline in every
// cached list at once; the pipeline is then read alone (repo + number: one
// small request, batched and spaced out) for its counts and causes, and put
// in, moved within or taken out of each list by the list's own query. A new
// pipeline appears that way too. An answer may be of before an event that came
// while a list was being read: what it lacks is read the same way.
import type { InfiniteData, Query, QueryClient, QueryKey } from '@tanstack/react-query';
import { keys } from '../api/client';
import type { Pipeline, PipelineEvent, PipelinePage, PipelinesQuery } from '../api/types';
import { matchesQuery } from '../model/pipelines';

type ListData = InfiniteData<PipelinePage, string>;
type ListQuery = Omit<PipelinesQuery, 'cursor'>;

/** More pipelines than this at once, as after a long absence: the lists are read again instead. */
const MANY = 50;
/** The latest events of so many pipelines are remembered: of more an answer that lacks them is read again whole. */
const REMEMBERED = 1000;
/** Each reading of the lists that brings them no further doubles the wait for the next one, up to this. */
const MAX_WAIT_MS = 10_000;

export interface ListLiveDeps {
  qc: QueryClient;
  /** Reads one pipeline by repository and number. */
  fetchOne: (repo: string, number: number) => Promise<Pipeline | undefined>;
  setTimer?: (fn: () => void, ms: number) => unknown;
  now?: () => number;
  /** Events are gathered this long before the pipelines they name are read. */
  batchMs?: number;
  /** A pipeline is read again at most once in this long. */
  spacingMs?: number;
}

interface Due {
  repo: string;
  number: number;
  again?: boolean;
}

export interface ListLive {
  apply(evs: readonly PipelineEvent[]): void;
  /** How many pipelines it remembers the last read of (for the tests: it stays small). */
  remembered(): number;
}

function lists(qc: QueryClient): [QueryKey, ListData][] {
  return qc
    .getQueriesData<ListData>({ queryKey: keys.allLists })
    .filter((e): e is [QueryKey, ListData] => e[1] !== undefined);
}

const queryOf = (key: QueryKey) => key[1] as ListQuery;

function mapItems(data: ListData, fn: (items: Pipeline[], page: number) => Pipeline[]): ListData {
  let changed = false;
  const pages = data.pages.map((pg, i) => {
    const items = fn(pg.items, i);
    if (items === pg.items) return pg;
    changed = true;
    return { ...pg, items };
  });
  return changed ? { ...data, pages } : data;
}

/** The pipeline at its place in a list: replaced where it is, else put in by when it was created, else taken out. */
export function placeIn(data: ListData, p: Pipeline, belongs: boolean): ListData {
  let found = false;
  const out = mapItems(data, (items) => {
    const i = items.findIndex((x) => x.id === p.id);
    if (i < 0) return items;
    found = true;
    const next = items.slice();
    if (belongs) next[i] = p;
    else next.splice(i, 1);
    return next;
  });
  if (found || !belongs || !data.pages.length) return out;
  // a new one: in the first page, by when it was created (newest first)
  const t = Date.parse(p.created_at ?? '') || Infinity;
  return mapItems(out, (items, page) => {
    if (page !== 0) return items;
    const at = items.findIndex((x) => (Date.parse(x.created_at ?? '') || 0) <= t);
    const next = items.slice();
    next.splice(at < 0 ? next.length : at, 0, p);
    return next;
  });
}

function patchStatus(p: Pipeline, ev: PipelineEvent): Pipeline {
  const out: Pipeline = { ...p, status: ev.status };
  if (ev.type === 'pipeline.started') out.started_at ??= ev.ts;
  if (ev.type === 'pipeline.finished') out.finished_at = ev.ts;
  return out;
}

/** The lists move at notice; the debug events of a focused pipeline are its page's. */
const moves = (ev: PipelineEvent) => ev.severity !== 'debug' && ev.severity !== 'info' && !!ev.pipeline_id;

export function createListLive(deps: ListLiveDeps): ListLive {
  const { qc, fetchOne } = deps;
  const setTimer = deps.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const now = deps.now ?? Date.now;
  const batchMs = deps.batchMs ?? 250;
  const spacingMs = deps.spacingMs ?? 1000;
  /** Pipelines to read: id → repo and number; again: a read of it failed. */
  const due = new Map<number, Due>();
  /** When pipelines were last read: only those within spacingMs, which may not be read yet again. */
  const lastRead = new Map<number, number>();
  /** The newest event of each pipeline, those told last at the end, and the count when it last changed the lists. */
  const latest = new Map<number, { ev: PipelineEvent; at: number }>();
  /** Counts the changes made to the lists here; and what it was when a list began to be read. */
  let count = 0;
  const readFrom = new WeakMap<Query, number>();
  let timer = false;
  /** The lists are being read again, or were less than spacingMs ago; and whether they have to be once more. */
  let rereading = false;
  let again = false;
  /** So many readings in a row brought no answer newer than those before. */
  let behind = 0;
  const newest = () => Math.max(0, ...lists(qc).flatMap(([, data]) => data.pages.map((page) => page.event_id)));

  function schedule(ms: number) {
    if (timer) return;
    timer = true;
    setTimer(() => {
      timer = false;
      void run();
    }, ms);
  }

  /** Reads the lists again. A read under way is not canceled for the next one: in a long burst none would come in. */
  async function rereadLists() {
    again = rereading;
    if (rereading) return;
    rereading = true;
    const was = newest();
    await qc.invalidateQueries({ queryKey: keys.allLists });
    behind = newest() > was ? 0 : behind + 1;
    setTimer(
      () => {
        rereading = false;
        if (again) void rereadLists();
      },
      Math.min(spacingMs * 2 ** Math.max(0, behind - 1), MAX_WAIT_MS),
    );
  }

  async function run() {
    const t = now();
    // a read older than the spacing no longer holds a pipeline back
    for (const [id, at] of lastRead) if (at + spacingMs <= t) lastRead.delete(id);
    const batch: [number, Due][] = [];
    let wait = Infinity;
    for (const [id, ref] of due) {
      const next = (lastRead.get(id) ?? -Infinity) + spacingMs;
      if (next <= t) batch.push([id, ref]);
      else wait = Math.min(wait, next - t);
    }
    for (const [id] of batch) {
      due.delete(id);
      lastRead.set(id, t);
    }
    if (wait < Infinity) schedule(wait);
    if (batch.length > MANY) return void rereadLists();
    await Promise.all(
      batch.map(async ([id, ref]) => {
        let p: Pipeline | undefined;
        try {
          p = await fetchOne(ref.repo, ref.number);
        } catch {
          // once more: one that ended has no further event
          if (!ref.again && !due.has(id)) {
            due.set(id, { ...ref, again: true });
            schedule(spacingMs);
          }
          return;
        }
        const last = latest.get(id);
        if (last) last.at = ++count;
        for (const [key, data] of lists(qc)) {
          const belongs = p !== undefined && p.id === id && matchesQuery(p, queryOf(key));
          const next = p ? placeIn(data, p, belongs) : data;
          if (next !== data) qc.setQueryData<ListData>(key, next);
        }
      }),
    );
  }

  const wants = (key: QueryKey, ev: PipelineEvent) => queryOf(key).repo.includes(ev.repo);
  const read = (ev: PipelineEvent) => due.set(ev.pipeline_id, { repo: ev.repo, number: ev.pipeline_number });

  /** What the answer of a list is too old for. */
  function lateFor(query: Query) {
    const { pages } = query.state.data as ListData;
    // a further page comes with those before it as they were when it was asked for
    const more = !!(query.state.fetchMeta as { fetchMore?: unknown } | null)?.fetchMore;
    const from = readFrom.get(query) ?? 0;
    const asOf = Math.min(...(more ? pages.slice(-1) : pages).map((page) => page.event_id));
    const has = new Set(pages.flatMap((page) => page.items.map((p) => p.id)));
    const its = new Set(pages.at(-1)?.items.map((p) => p.id));
    for (const { ev, at } of latest.values()) {
      const late = more ? at > from || (ev.id > asOf && its.has(ev.pipeline_id)) : ev.id > asOf;
      if (late && (has.has(ev.pipeline_id) || wants(query.queryKey, ev))) read(ev);
    }
    if (due.size) schedule(batchMs);
  }
  qc.getQueryCache().subscribe((e) => {
    if (e.query.queryKey[0] !== keys.allLists[0] || e.type !== 'updated') return;
    if (e.action.type === 'fetch') readFrom.set(e.query, count);
    else if (e.action.type === 'success' && !e.action.manual) lateFor(e.query);
  });

  return {
    remembered: () => lastRead.size,
    apply(evs) {
      for (const ev of evs) {
        if (!moves(ev) || ev.id < (latest.get(ev.pipeline_id)?.ev.id ?? 0)) continue;
        latest.delete(ev.pipeline_id);
        latest.set(ev.pipeline_id, { ev, at: ++count });
        if (latest.size > REMEMBERED) latest.delete(latest.keys().next().value!);
      }
      const cached = lists(qc);
      if (!cached.length) return;
      for (const ev of evs) {
        if (!moves(ev)) continue;
        let known = false;
        if (ev.type.startsWith('pipeline.')) {
          for (const [key, data] of cached) {
            const next = mapItems(data, (items) => {
              const i = items.findIndex((x) => x.id === ev.pipeline_id);
              if (i < 0) return items;
              known = true;
              const out = items.slice();
              out[i] = patchStatus(items[i]!, ev);
              return out;
            });
            if (next !== data) qc.setQueryData<ListData>(key, next);
          }
        } else {
          known = cached.some(([, d]) => d.pages.some((pg) => pg.items.some((x) => x.id === ev.pipeline_id)));
        }
        // a pipeline of a list, or a new one of a repository a list shows
        if (known || cached.some(([key]) => wants(key, ev))) read(ev);
      }
      if (due.size) schedule(batchMs);
    },
  };
}
