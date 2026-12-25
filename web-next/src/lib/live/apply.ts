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

// Applying events to a pipeline summary: pure, so it is tested without a
// browser (apply.test.ts).
import type { PipelineEvent, PipelineSummary, Step, Workflow } from '../api/types';

export interface Applied {
  summary: PipelineSummary;
  /**
   * The summary no longer matches the events: one named a workflow or step
   * it does not have, or changed what a summary does not carry. Load it
   * again; its event_id stays at the last event that applied. So does one
   * that was canceled, or is in error: no event tells by whom, or why.
   */
  stale: boolean;
}

/** Events that change what only a new read of the pipeline tells (its workflows, approval, the steps of a workflow that runs again, how the commands of a step ended). */
const REREAD = new Set([
  'pipeline.created',
  'pipeline.blocked',
  'pipeline.approved',
  'pipeline.started',
  'workflow.requeued',
  'step.after',
]);

/**
 * Applies events in id order to a summary, returning a new one that shares
 * what did not change. Events at or before the summary's event_id are in it
 * already, and so are duplicates.
 */
export function applyEvents(p: PipelineSummary, evs: readonly PipelineEvent[]): Applied {
  let next = p;
  let stale = false;
  const sorted = evs.length > 1 ? [...evs].sort((a, b) => a.id - b.id) : evs;
  for (const ev of sorted) {
    if (ev.id <= next.event_id || ev.pipeline_id !== p.id) continue;
    const out = applyEvent(next, ev);
    if (!out) return { summary: next, stale: true };
    next = out;
    if (ev.type !== 'pipeline.finished') continue;
    if ((wasCanceled(ev.status) && !next.canceled) || (ev.status === 'error' && !next.errors?.length)) stale = true;
    // whether it can be deployed now, no event tells
    if (ev.status === 'success' && next.rights.push && !next.from_fork && !next.may_deploy) stale = true;
  }
  return { summary: next, stale };
}

const wasCanceled = (status: string) => status === 'killed' || status === 'canceled';
const unended = (w: Workflow) => w.status === 'running' || w.status === 'pending';

function applyEvent(p: PipelineSummary, ev: PipelineEvent): PipelineSummary | undefined {
  // a decline is of each workflow, and no event tells who declined it
  if (REREAD.has(ev.type) || (ev.type === 'pipeline.finished' && ev.status === 'declined')) return undefined;
  const out: PipelineSummary = { ...p, event_id: ev.id };
  if (ev.type.startsWith('pipeline.')) {
    out.status = ev.status;
    if (ev.type === 'pipeline.finished') {
      out.finished_at = ev.ts;
      // canceled: the workflows not ended are being stopped by their agents
      if (wasCanceled(ev.status) && p.workflows.some(unended)) {
        out.workflows = p.workflows.map((w) => (unended(w) ? { ...w, stopping: true, stopping_since: ev.ts } : w));
      }
    }
    return out;
  }
  const wi = p.workflows.findIndex((w) => w.id === ev.workflow_id);
  if (wi < 0) return undefined;
  const wf = p.workflows[wi]!;
  let nwf = wf;
  if (ev.type.startsWith('workflow.')) {
    // the event does not tell which agent took it
    if (ev.type === 'workflow.started' && !wf.agent) return undefined;
    nwf = { ...wf, status: ev.status };
    if (ev.type === 'workflow.started') nwf.started_at ??= ev.ts;
    if (ev.type === 'workflow.finished') {
      nwf.finished_at = ev.ts;
      delete nwf.stopping;
      delete nwf.stopping_since;
    }
  } else if (ev.type.startsWith('step.')) {
    const si = wf.steps.findIndex((s) => s.id === ev.step_id);
    if (si < 0) return undefined;
    // the event does not tell how its after ended
    if (wf.steps[si]!.after && (ev.type === 'step.finished' || ev.type === 'step.failed')) return undefined;
    const steps = wf.steps.slice();
    steps[si] = applyStep(wf.steps[si]!, ev);
    nwf = { ...wf, steps };
  } else {
    // a type this client does not know: its event id is passed
    return out;
  }
  const workflows = p.workflows.slice();
  workflows[wi] = nwf;
  out.workflows = workflows;
  return out;
}

function applyStep(s: Step, ev: PipelineEvent): Step {
  const ns: Step = { ...s, status: ev.status };
  switch (ev.type) {
    case 'step.started':
      if (s.finished_at) {
        // started again: a retry; what the last run ended with is gone
        delete ns.finished_at;
        delete ns.duration_s;
        delete ns.exit_code;
        delete ns.cause;
        ns.attempts = (s.attempts ?? 1) + 1;
      }
      ns.started_at = ev.ts;
      break;
    case 'step.finished':
    case 'step.failed':
      ns.finished_at = ev.ts;
      if (ev.duration_s !== undefined) ns.duration_s = ev.duration_s;
      if (ev.exit_code !== undefined) ns.exit_code = ev.exit_code;
      if (ev.ignored) ns.ignored = true;
      break;
    case 'step.explained':
      if (ev.cause) ns.cause = ev.cause;
      break;
    case 'step.log_deleted':
      // the lines of the cause went with it
      if (s.cause) ns.cause = { ...s.cause, excerpt: undefined, line: undefined };
      break;
  }
  return ns;
}
