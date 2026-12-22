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

// The header's actions on a pipeline: which ones it offers, and what their
// failures say.
import { HttpError } from '../api/client';
import type { PipelineSummary, Status } from '../api/types';
import { kindOf } from './pipeline';

export type Action = 'restart' | 'cancel';

/**
 * What the server cancels: a running, pending or blocked pipeline. One that
 * is only created has not started yet, and cannot be canceled.
 */
export function canCancel(status: Status): boolean {
  return status === 'pending' || status === 'running' || status === 'blocked';
}

/**
 * The restart a pipeline offers: of the failed workflows when something
 * failed or was killed, else of all. One that did not run (no workflow) has
 * nothing failed to restart: all of it runs. Before it has ended, only one
 * that runs and has a workflow that failed offers it: that one restarts at
 * once, the others run on.
 */
export function restartOffer(
  status: Status,
  failedOrKilled: number,
  workflows = 1,
  failedWorkflows = 0,
): 'failed' | 'all' | undefined {
  if (status === 'running' && failedWorkflows > 0) return 'failed';
  if (canCancel(status) || status === 'created') return undefined;
  if (workflows === 0) return 'all';
  const k = kindOf(status);
  return failedOrKilled > 0 || k === 'fail' || k === 'killed' ? 'failed' : 'all';
}

/**
 * How many workflows failed, its own or taken over, and can restart while the
 * pipeline runs: none of a deployment, whose status on the forge is one for
 * all of them, and none of a pipeline restarted already: the restart took its
 * other workflows over, and offers to restart the ones that fail.
 */
export function restartableWorkflows(p: Pick<PipelineSummary, 'trigger' | 'workflows' | 'reused'>): number {
  if (p.trigger === 'deployment' || p.workflows.some((w) => w.superseded_by)) return 0;
  // as the server counts them: model.StatusValue.IsFailure
  const failed = (w: { status: string }) => ['failure', 'error', 'timeout', 'killed'].includes(w.status);
  return p.workflows.filter(failed).length + (p.reused ?? []).filter((r) => !r.awaits_rerun && failed(r)).length;
}

/** One line about a failed action, for the note under the header. */
export function actionError(action: Action, repo: string, e: unknown): string {
  const verb = action === 'restart' ? 'restart' : 'cancel';
  if (e instanceof HttpError) {
    switch (e.status) {
      case 401:
        return `Sign in to ${verb} pipelines.`;
      case 403:
        return `To ${verb} it you need push access to ${repo}.`;
      case 404:
        return action === 'cancel' && e.code !== 'not_found'
          ? 'This server cannot cancel pipelines from here yet.'
          : 'The pipeline is gone.';
      case 409:
        return action === 'cancel'
          ? 'It has already finished: nothing to cancel.'
          : `It cannot be restarted: ${e.message || 'conflict'}.`;
      case 429:
        return 'Too many requests: try again in a moment.';
      default:
        return `Could not ${verb} it: ${e.message || 'HTTP ' + e.status}.`;
    }
  }
  return `Could not reach the server to ${verb} it. Check the connection and try again.`;
}
