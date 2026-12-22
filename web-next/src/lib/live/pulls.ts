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
// reading them again. One rule keeps them: of the latest events, a list needs
// those newer than what it tells of the pull requests they concern, and is
// asked for these until its answer is as of them. They are read alone, by
// number and with the list's own query, and put in their places; one no longer
// told is not open. The answer has the counts of the whole scope with it. A
// list nobody looks at is marked stale, and held to the same once one does.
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
/** The latest events remembered. A list behind by more is right again with its next whole read. */
const MAX_EVENTS = 500;
/** Each answer from before the events doubles the wait for the next read, up to this. */
const MAX_WAIT_MS = 10_000;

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
export function merged(list: PullList, numbers: readonly number[], told: PullList, at = Date.now()): PullList {
  const items = list.items.filter((p) => !numbers.includes(p.number)).concat(told.items);
  const upTo = { ...list.live?.upTo };
  for (const n of numbers) upTo[n] = told.event_id;
  // the list as a whole is still as of its own event
  return { ...told, event_id: list.event_id, items: items.sort(order), live: { at, upTo } };
}

const troubles = (l: PullList) => JSON.stringify((l.errors ?? []).map((e) => [e.repo, e.code]).sort());

export function createPullsLive({ qc, fetchSome, ...o }: PullsLiveDeps) {
  const setTimer = o.setTimer ?? ((fn: () => void, ms: number) => setTimeout(fn, ms));
  const { batchMs = 250, spacingMs = 1000 } = o;
  const cache = qc.getQueryCache();
  let latest: PipelineEvent[] = [];
  /** The lists that wait for their next read, by hash. */
  const waiting = new Set<string>();

  /** The pull requests of which the list is behind the events. */
  function behind({ queryKey, state }: Query): number[] {
    const list = state.data as PullList | undefined;
    if (!list) return [];
    const { repo } = queryKey[1] as PullsQuery;
    const repos = new Set(list.items.map((p) => p.repo_id));
    const numbers = new Set<number>();
    for (const ev of latest) {
      // also one the list does not have: it may be new, and the counts are of all
      const n = ev.pull;
      if (!n || ev.id <= Math.max(list.event_id, list.live?.upTo[n] ?? 0)) continue;
      // no repository named: the user's own, all of the scope; a long name is cut
      if (!repo?.length || repo.includes(ev.repo) || repos.has(ev.repo_id) || ev.truncated) numbers.add(n);
    }
    return [...numbers];
  }

  const reading = (query: Query) => query.state.fetchStatus === 'fetching';

  async function read(query: Query, numbers: number[]) {
    const whole = () => qc.invalidateQueries({ queryKey: query.queryKey, exact: true });
    if (numbers.length > MAX_NUMBERS) return whole();
    const told = await fetchSome({ ...(query.queryKey[1] as PullsQuery), number: numbers }).catch(() => undefined);
    const list = query.state.data as PullList | undefined;
    // a whole list that came meanwhile may be newer, one under way will be looked at
    if (!list || reading(query) || (told && told.event_id < list.event_id)) return;
    // the rows of a repository that is told again, or no longer, are not among these
    if (!told || troubles(told) !== troubles(list)) return whole();
    // when the whole list was last read stays
    qc.setQueryData<PullList>(query.queryKey, merged(list, numbers, told), { updatedAt: query.state.dataUpdatedAt });
  }

  /** Reads what the list is behind of, after ms, until it is not. */
  function follow(query: Query, ms: number, tries = 0) {
    const hash = query.queryHash;
    if (waiting.has(hash) || !query.isActive() || !behind(query).length) return;
    waiting.add(hash);
    setTimer(() => {
      void (async () => {
        const numbers = query.isActive() && !reading(query) ? behind(query) : [];
        if (numbers.length) await read(query, numbers);
        const left = numbers.length > 0 && behind(query).some((n) => numbers.includes(n));
        const again = left ? tries + 1 : 0;
        setTimer(
          () => {
            waiting.delete(hash);
            // a read of the whole list under way may be of before: once it is in
            if (!reading(query)) follow(query, 0, again);
          },
          Math.min(spacingMs * 2 ** Math.max(0, again - 1), MAX_WAIT_MS),
        );
      })();
    }, ms);
  }

  // a list that was just opened, or read as a whole, may be behind too
  cache.subscribe((e) => {
    if (e.query.queryKey[0] !== keys.allPulls[0]) return;
    const came = e.type === 'updated' && (e.action.type === 'success' || e.action.type === 'error');
    if ((came || e.type === 'observerAdded') && !reading(e.query)) follow(e.query, batchMs);
  });

  return {
    apply(evs: readonly PipelineEvent[]) {
      latest = latest.concat(evs).slice(-MAX_EVENTS);
      for (const query of cache.findAll({ queryKey: keys.allPulls })) {
        if (query.isActive()) follow(query, batchMs);
        else if (!query.state.isInvalidated && behind(query).length) query.invalidate();
      }
    },
  };
}
