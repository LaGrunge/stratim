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

// The views the server computes over many pipelines (open pull requests,
// default branches and crons) are not patched event by event: a batch of
// events that changes a pipeline's state reads them again, at most once per
// window, and only those somebody looks at (TanStack Query refetches active
// queries and marks the others stale).
import type { QueryClient } from '@tanstack/react-query';
import { keys } from '../api/client';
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
]);

export interface RollupLive {
  apply(evs: readonly PipelineEvent[]): void;
}

/** Whether an event may change a pull request's details: it is of a run of theirs, or a new run of their repository. */
function concerns(ev: PipelineEvent, repo: unknown, d: PullDetail | undefined): boolean {
  if (ev.repo !== repo) return false;
  // not read yet, or the read under way may miss it
  if (!d || ev.type === 'pipeline.created' || ev.type === 'pipeline.blocked') return true;
  return d.commits.some((c) => c.attempts.some((a) => a.pipeline.id === ev.pipeline_id));
}

export function createRollupLive(
  qc: QueryClient,
  waitMs = 1500,
  setTimer: (fn: () => void, ms: number) => unknown = (fn, ms) => setTimeout(fn, ms),
): RollupLive {
  let due = false;
  let moved: PipelineEvent[] = [];
  return {
    apply(evs) {
      const moving = evs.filter((ev) => MOVING.has(ev.type));
      moved.push(...moving);
      if (due || !moving.length) return;
      due = true;
      setTimer(() => {
        due = false;
        const told = moved;
        moved = [];
        void qc.invalidateQueries({ queryKey: keys.allPulls });
        void qc.invalidateQueries({
          queryKey: keys.allPull,
          predicate: ({ queryKey, state }) =>
            told.some((ev) => concerns(ev, queryKey[1], state.data as PullDetail | undefined)),
        });
        void qc.invalidateQueries({ queryKey: keys.allHeads });
      }, waitMs);
    },
  };
}
