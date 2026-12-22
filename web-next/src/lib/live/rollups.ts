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
// queries and marks the others stale). Of the lists of open pull requests only
// the rows the events are of are read (pulls.ts); a list nobody looks at is
// marked stale.
import type { Query, QueryClient } from '@tanstack/react-query';
import { api, keys } from '../api/client';
import type { PipelineEvent, PullDetail } from '../api/types';

/** Events that move a pull request between buckets or a head's strip. */
const MOVING = new Set([
  'pipeline.created',
  'pipeline.started',
  'pipeline.blocked',
  'pipeline.finished',
  'workflow.finished',
  'step.failed',
  'step.explained',
  'pr.updated',
]);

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
  if (state.isInvalidated || state.status === 'error' || state.fetchStatus === 'fetching') return true;
  return d.commits.some((c) => c.attempts.some((a) => a.pipeline.id === ev.pipeline_id));
}

export function createRollupLive(
  qc: QueryClient,
  waitMs = 1500,
  setTimer: (fn: () => void, ms: number) => unknown = (fn, ms) => setTimeout(fn, ms),
  loadPulls: () => Promise<Pick<RollupLive, 'apply'>> = () =>
    import('./pulls').then((m) => m.createPullsLive({ qc, fetchSome: api.pulls })),
): RollupLive {
  let pulls: ReturnType<typeof loadPulls> | undefined;
  /** The rows of the lists on the screen; whole lists when the code for it does not load. */
  const applyPulls = (evs: PipelineEvent[]) => {
    if (!qc.getQueryCache().findAll({ queryKey: keys.allPulls, type: 'active' }).length) return;
    (pulls ??= loadPulls()).then(
      (p) => p.apply(evs),
      () => {
        pulls = undefined;
        void qc.invalidateQueries({ queryKey: keys.allPulls });
      },
    );
  };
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
        void qc.invalidateQueries({ queryKey: keys.allPulls, type: 'inactive' });
        void qc.invalidateQueries({
          queryKey: keys.allPull,
          predicate: (query) => told.some((ev) => concerns(ev, query)),
        });
        if (told.some((ev) => ev.type !== 'pr.updated')) void qc.invalidateQueries({ queryKey: keys.allHeads });
      }, waitMs);
    },
  };
}
