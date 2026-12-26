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

// The views the server computes over many pipelines (a pull request's details,
// default branches and crons) are not patched event by event: a batch of
// events that changes a pipeline's state reads them again, at most once per
// window, and only those somebody looks at (TanStack Query refetches active
// queries and marks the others stale). The lists of open pull requests are left to
// pullsLive.ts, which reads only the rows the events are of.
import type { Query, QueryClient } from '@tanstack/react-query';
import { api, keys } from '../api/client';
import type { ApprovalList, PipelineEvent, PullDetail } from '../api/types';

/** Events that move a pull request between buckets or a head's strip. */
const MOVING = new Set([
  'pipeline.created',
  'pipeline.started',
  'pipeline.blocked',
  'pipeline.approved',
  'pipeline.finished',
  'workflow.finished',
  'step.failed',
  'step.explained',
  'pr.updated',
]);

/** Whether the answer kept is behind the server, or none: an event may be of what it has not. */
const behind = ({ data, isInvalidated, status, fetchStatus }: Query['state']) =>
  !data || isInvalidated || status === 'error' || fetchStatus === 'fetching';

/**
 * Whether an event may change which pipelines wait for the user's approval: a new one
 * does, an end or a commit only by one of the list, or while that does not have them all.
 */
function changesHeld(ev: PipelineEvent, { state }: Query): boolean {
  const push = ev.type === 'pr.updated';
  if (!push && ev.type !== 'pipeline.finished')
    return ev.type === 'pipeline.blocked' || ev.type === 'pipeline.approved';
  if (behind(state)) return true;
  const { items, total, asking } = state.data as ApprovalList;
  return (
    total > items.length ||
    asking.length > 0 ||
    items.some((p) => (push ? p.repo === ev.repo && Number(p.pull_request) === ev.pull : p.id === ev.pipeline_id))
  );
}

export interface RollupLive {
  apply(evs: readonly PipelineEvent[]): void;
}

/** Whether an event may change a pull request's details: it is of a run of theirs, or a new run of their repository. */
function concerns(ev: PipelineEvent, { queryKey, state }: Query): boolean {
  const d = state.data as PullDetail | undefined;
  if (ev.type === 'pr.updated' && ev.pull !== queryKey[2]) return false;
  // the key has the name the URL gave: of any case, or one it had before
  if (ev.repo !== (d?.pull.repo ?? queryKey[1])) return false;
  if (!d || ev.type === 'pr.updated' || ev.type === 'pipeline.created' || ev.type === 'pipeline.blocked') return true;
  // behind the server: a run they do not know may be theirs
  if (behind(state)) return true;
  return d.commits.some((c) => c.attempts.some((a) => a.pipeline.id === ev.pipeline_id));
}

/** The page draws first what the event is of: asking for a file is work in the same frame. */
const spare = () =>
  typeof requestIdleCallback === 'undefined'
    ? Promise.resolve()
    : new Promise<void>((done) => requestIdleCallback(() => done(), { timeout: 200 }));

export function createRollupLive(
  qc: QueryClient,
  waitMs = 1500,
  setTimer: (fn: () => void, ms: number) => unknown = (fn, ms) => setTimeout(fn, ms),
  loadPulls: () => Promise<Pick<RollupLive, 'apply'>> = () =>
    spare()
      .then(() => import('./pullsLive'))
      .then((m) => m.createPullsLive({ qc, fetchSome: api.pulls })),
): RollupLive {
  let pulls: ReturnType<typeof loadPulls> | undefined;
  let again = false;
  /** Also with no list on the screen: one opened next may be of before. Whole lists when the code does not load. */
  const applyPulls = (evs: PipelineEvent[]) => {
    (pulls ??= loadPulls()).then(
      (p) => p.apply(evs),
      () => {
        pulls = undefined;
        if (evs.length) return void qc.invalidateQueries({ queryKey: keys.allPulls });
        if (again) return;
        again = true;
        setTimeout(() => {
          again = false;
          applyPulls([]);
        }, 10_000);
      },
    );
  };
  // a list that failed to be read is read again by that code too, with no event
  qc.getQueryCache().subscribe((e) => {
    if (e.type === 'updated' && e.action.type === 'error' && e.query.queryKey[0] === keys.allPulls[0]) applyPulls([]);
  });
  // or failed before this was there
  if (
    qc
      .getQueryCache()
      .findAll({ queryKey: keys.allPulls })
      .some((q) => q.state.status === 'error')
  )
    applyPulls([]);
  let due = false;
  let moved: PipelineEvent[] = [];
  return {
    apply(evs) {
      const moving = evs.filter((ev) => MOVING.has(ev.type));
      moved.push(...moving);
      if (moving.length) applyPulls(moving);
      if (due || !moving.length) return;
      due = true;
      setTimer(() => {
        due = false;
        const told = moved;
        moved = [];
        void qc.invalidateQueries({
          queryKey: keys.allPull,
          predicate: (query) => told.some((ev) => concerns(ev, query)),
        });
        if (told.some((ev) => ev.type !== 'pr.updated')) void qc.invalidateQueries({ queryKey: keys.allHeads });
        void qc.invalidateQueries({
          queryKey: keys.allApprovals,
          predicate: (query) => told.some((ev) => changesHeld(ev, query)),
        });
      }, waitMs);
    },
  };
}
