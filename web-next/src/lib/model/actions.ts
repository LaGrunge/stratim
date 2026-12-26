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
import { HttpError, type Decision } from '../api/client';
import type { PipelineSummary, Status } from '../api/types';
import { kindOf } from './kind';

export type Action = 'restart' | 'cancel' | Decision;

/**
 * What the server cancels: a running, pending or blocked pipeline. One that
 * is only created has not started yet, and cannot be canceled.
 */
export function canCancel(status: Status): boolean {
  return status === 'pending' || status === 'running' || status === 'blocked';
}

/**
 * A pipeline that was canceled, of which agents still run the finishing steps
 * (on_finish, after): a second cancel stops those too.
 */
export const stillFinishing = (p: Pick<PipelineSummary, 'status' | 'canceled' | 'workflows'>): boolean =>
  p.status === 'killed' && !!p.canceled && p.workflows.some((w) => w.stopping && canCancel(w.status));

/**
 * The restart a pipeline offers: of the failed workflows when something
 * failed or was killed, else of all. One that did not run (no workflow) has
 * nothing failed to restart: all of it runs. Before it has ended, only one
 * that has a workflow that failed offers it: that one restarts at once, the
 * others run on. One not started yet may have taken over one that failed.
 */
export function restartOffer(
  status: Status,
  failedOrKilled: number,
  workflows = 1,
  failedWorkflows = 0,
): 'failed' | 'all' | undefined {
  if ((status === 'running' || status === 'pending') && failedWorkflows > 0) return 'failed';
  if (canCancel(status) || status === 'created') return undefined;
  if (workflows === 0) return 'all';
  const k = kindOf(status);
  return failedOrKilled > 0 || k === 'fail' || k === 'killed' ? 'failed' : 'all';
}

/** What a deployment is called: where to, if that is told. */
export const deployment = ({ to }: { to: string }) => (to ? `Deployment to ${to}` : 'Deployment');

/** Why who sees it may not restart it: a restart of a deployment asks what a deployment asks. */
export function noRestart(p: Pick<PipelineSummary, 'number' | 'repo' | 'rights' | 'from_fork' | 'deploy'>): string {
  if (!p.rights.push) return `To restart it you need push access to ${p.repo}.`;
  if (p.from_fork) return `#${p.number} is of a fork: a pipeline of a fork cannot be deployed.`;
  const what = p.deploy?.to ? `a deployment to ${p.deploy.to}` : 'a deployment';
  return (
    `#${p.number} is ${what}, and the repo does not allow deployments. ` +
    'Who administers the repo can allow them in its settings.'
  );
}

/** As the server counts them: model.StatusValue.IsFailure. */
export const didFail = (status: string) => ['failure', 'error', 'timeout', 'killed'].includes(status);

/**
 * How many workflows failed, its own or taken over, and can restart while the
 * pipeline runs: none of a deployment, whose status on the forge is one for
 * all of them, and none restarted already.
 */
export function restartableWorkflows(p: Pick<PipelineSummary, 'trigger' | 'workflows' | 'reused'>): number {
  if (p.trigger === 'deployment') return 0;
  const failed = (w: { status: string; superseded_by?: number }) => !w.superseded_by && didFail(w.status);
  return p.workflows.filter(failed).length + (p.reused ?? []).filter((r) => !r.awaits_rerun && failed(r)).length;
}

/** What canceling the pipeline does to others, for the question: who waits for it, and what it waits for that runs on. */
export function cancelNote(p: Pick<PipelineSummary, 'waited_for_by' | 'reused'>): string | undefined {
  const some = (names: string[]) => (names.length > 2 ? `${names.length} workflows` : names.join(' and '));
  const waiters = p.waited_for_by ?? [];
  const lines: string[] = [];
  if (waiters.length === 1)
    lines.push(`#${waiters[0]!.number} waits for ${some(waiters[0]!.workflows)} here and will not pass`);
  else if (waiters.length > 1)
    lines.push(`${waiters.map((w) => '#' + w.number).join(', ')} wait for it and will not pass`);
  const on = (p.reused ?? []).filter((r) => !r.awaits_rerun && canCancel(r.status));
  if (on.length > 0) {
    const where = [...new Set(on.map((r) => '#' + r.pipeline_number))].join(', ');
    lines.push(`${some(on.map((r) => nameOf(r)))} ${on.length > 1 ? 'run' : 'runs'} on in ${where}`);
  }
  return lines.length > 0 ? lines.join('; ') : undefined;
}

/** A workflow by its name, one of a matrix with its variables. */
export const nameOf = (w: { name: string; variant?: string }): string =>
  w.variant ? `${w.name} ${w.variant}` : w.name;

/** One line about a failed action, for the note under the header. */
export function actionError(action: Action, repo: string, e: unknown): string {
  const verb = action;
  const deciding = action === 'approve' || action === 'decline';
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
        // the server tells what became of it: "the pipeline does not wait for an approval: anna declined it already"
        if (deciding) return sentence(e.message || 'It does not wait for an approval any more');
        return action === 'cancel'
          ? 'It has already finished: nothing to cancel.'
          : `It cannot be restarted: ${e.message || 'conflict'}.`;
      case 429:
        return 'Too many requests: try again in a moment.';
      default:
        // the forge, or what is asked for the secrets, is away: the pipeline waits on
        if (deciding && e.status === 503)
          return `It still waits: ${e.message || 'the forge does not answer'}. Try again in a moment.`;
        return `Could not ${verb} it: ${e.message || 'HTTP ' + e.status}.`;
    }
  }
  return `Could not reach the server to ${verb} it. Check the connection and try again.`;
}

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1) + '.';
