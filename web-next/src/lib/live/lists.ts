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
// pipeline appears that way too.
import type { InfiniteData, QueryClient, QueryKey } from '@tanstack/react-query';
import { keys } from '../api/client';
import type { Pipeline, PipelineEvent, PipelinePage, PipelinesQuery } from '../api/types';
import { matchesQuery } from '../model/pipelines';

type ListData = InfiniteData<PipelinePage, string>;
type ListQuery = Omit<PipelinesQuery, 'cursor'>;

/** More pipelines than this at once, as after a long absence: the lists are read again instead. */
const MANY = 50;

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

export function createListLive(deps: ListLiveDeps): ListLive {
  const { qc, fetchOne } = deps;
  const setTimer = deps.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const now = deps.now ?? Date.now;
  const batchMs = deps.batchMs ?? 250;
  const spacingMs = deps.spacingMs ?? 1000;
  /** Pipelines to read: id → repo and number. */
  const due = new Map<number, { repo: string; number: number }>();
  /** When pipelines were last read: only those within spacingMs, which may not be read yet again. */
  const lastRead = new Map<number, number>();
  let timer = false;
  /** The lists are being read again, or were less than spacingMs ago; and whether they have to be once more. */
  let rereading = false;
  let again = false;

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
    await qc.invalidateQueries({ queryKey: keys.allLists });
    setTimer(() => {
      rereading = false;
      if (again) void rereadLists();
    }, spacingMs);
  }

  async function run() {
    const t = now();
    // a read older than the spacing no longer holds a pipeline back
    for (const [id, at] of lastRead) if (at + spacingMs <= t) lastRead.delete(id);
    const batch: [number, { repo: string; number: number }][] = [];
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
          return; // the next event of the pipeline tries again
        }
        for (const [key, data] of lists(qc)) {
          const belongs = p !== undefined && p.id === id && matchesQuery(p, queryOf(key));
          const next = p ? placeIn(data, p, belongs) : data;
          if (next !== data) qc.setQueryData<ListData>(key, next);
        }
      }),
    );
  }

  return {
    remembered: () => lastRead.size,
    apply(evs) {
      const cached = lists(qc);
      if (!cached.length) return;
      for (const ev of evs) {
        // the lists move at notice; the debug events of a focused pipeline are its page's
        if (ev.severity === 'debug' || ev.severity === 'info' || !ev.pipeline_id) continue;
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
        const wanted = known || cached.some(([key]) => queryOf(key).repo.includes(ev.repo));
        if (wanted) due.set(ev.pipeline_id, { repo: ev.repo, number: ev.pipeline_number });
      }
      if (due.size) schedule(batchMs);
    },
  };
}
