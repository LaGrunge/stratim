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

// The lists of open pull requests, kept current by the event stream without
// reading them again: the pull requests the events name, and those whose head
// a pipeline event is of, are read alone, by number and with the list's own
// query, and put in their places; one no longer told is not open. The answer
// has the counts of the whole scope with it. Loaded with the first event that
// a list on the screen needs.
import type { Query, QueryClient } from '@tanstack/react-query';
import { keys, type PullsQuery } from '../api/client';
import { BUCKETS, type PipelineEvent, type PullList, type PullView } from '../api/types';

export interface PullsLiveDeps {
  qc: QueryClient;
  fetchSome: (query: PullsQuery) => Promise<PullList>;
  setTimer?: (fn: () => void, ms: number) => unknown;
  /** Events are gathered this long before what they name is read. */
  batchMs?: number;
  /** The next read of a list comes this long after one, at the least. */
  spacingMs?: number;
}

/** More than these at once are read with their whole list. */
const MAX_NUMBERS = 50;
/** So often is an answer from before the event asked again; then the whole list is. */
const MAX_TRIES = 5;

const rank = (p: PullView) => {
  const i = (BUCKETS as readonly string[]).indexOf(p.bucket);
  return i < 0 ? BUCKETS.length : i;
};
// the times are RFC 3339 in UTC, which compare as text; none is last
const since = (p: PullView) => p.since || '~';
const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/** The server's order: by bucket, then the longest waiting first. */
const order = (a: PullView, b: PullView) =>
  rank(a) - rank(b) || compare(since(a), since(b)) || compare(a.repo, b.repo) || a.number - b.number;

/** The list with what an answer to the numbers told: those it left out are not open any more. */
export function merged(list: PullList, numbers: readonly number[], told: PullList): PullList {
  const items = list.items.filter((p) => !numbers.includes(p.number)).concat(told.items);
  return { ...told, items: items.sort(order) };
}

export function createPullsLive({ qc, fetchSome, ...o }: PullsLiveDeps) {
  const setTimer = o.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const { batchMs = 250, spacingMs = 1000 } = o;
  /** Of each list, by its hash: what to read, and the newest event that named any. */
  const due = new Map<string, { numbers: Set<number>; after: number; tries: number }>();
  let timer = false;

  function schedule(ms: number) {
    if (timer) return;
    timer = true;
    setTimer(() => void run(), ms);
  }

  async function read(query: Query, hash: string) {
    const d = due.get(hash)!;
    const reading = () => query.state.fetchStatus === 'fetching';
    // a read of the whole list under way may be of before: once it is in
    if (reading()) return;
    due.delete(hash);
    const numbers = [...d.numbers];
    const whole = () => qc.invalidateQueries({ queryKey: query.queryKey, exact: true });
    if (numbers.length > MAX_NUMBERS || d.tries > MAX_TRIES) return whole();
    let told: PullList;
    const readAt = query.state.dataUpdatedAt;
    try {
      told = await fetchSome({ ...(query.queryKey[1] as PullsQuery), number: numbers });
    } catch {
      return whole();
    }
    const list = query.state.data as PullList | undefined;
    if (!list) return;
    if (told.event_id < d.after || reading() || query.state.dataUpdatedAt !== readAt) {
      // of before the event, or the list was read anew meanwhile
      const again = due.get(hash) ?? { numbers: new Set(), after: 0, tries: 0 };
      for (const n of numbers) again.numbers.add(n);
      again.after = Math.max(again.after, d.after);
      again.tries = d.tries + 1;
      due.set(hash, again);
      return;
    }
    qc.setQueryData<PullList>(query.queryKey, merged(list, numbers, told));
  }

  async function run() {
    const cache = qc.getQueryCache();
    await Promise.all(
      [...due.keys()].map((hash) => {
        const query = cache.get(hash);
        if (query) return read(query, hash);
        due.delete(hash);
      }),
    );
    setTimer(() => {
      timer = false;
      if (due.size) schedule(0);
    }, spacingMs);
  }

  return {
    apply(evs: readonly PipelineEvent[]) {
      for (const query of qc.getQueryCache().findAll({ queryKey: keys.allPulls, type: 'active' })) {
        const list = query.state.data as PullList | undefined;
        const { repo } = query.queryKey[1] as PullsQuery;
        for (const ev of evs) {
          const number =
            ev.type === 'pr.updated'
              ? // the user's own repositories, or those named: all of the scope
                (!repo?.length || repo.includes(ev.repo) || list?.items.some((p) => p.repo === ev.repo)) && ev.pull
              : list?.items.find((p) => p.head?.id === ev.pipeline_id)?.number;
          if (!number) continue;
          const d = due.get(query.queryHash) ?? { numbers: new Set(), after: 0, tries: 0 };
          d.numbers.add(number);
          d.after = Math.max(d.after, ev.id);
          due.set(query.queryHash, d);
        }
      }
      if (due.size) schedule(batchMs);
    },
  };
}
