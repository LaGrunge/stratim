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

// Builders of summaries and events for the unit tests.
import type { PipelineEvent, PipelineSummary, Status, Step, Workflow } from './api/types';

export function step(id: number, status: Status = 'success', extra: Partial<Step> = {}): Step {
  return { id, name: 'step-' + id, workflow_id: 1, workflow: 'wf', status, duration_s: 10, ...extra };
}

export function workflow(id: number, steps: Step[], status: Status = 'success'): Workflow {
  return { id, name: 'wf-' + id, status, steps: steps.map((s) => ({ ...s, workflow_id: id, workflow: 'wf-' + id })) };
}

/** Of one who may do all. */
const RIGHTS = { pull: true, push: true, admin: true, state: 'fresh' } as const;

export function summary(workflows: Workflow[], extra: Partial<PipelineSummary> = {}): PipelineSummary {
  return {
    id: 7,
    repo_id: 1,
    repo: 'o/r',
    number: 70,
    trigger: 'push',
    commit: 'abcdef0',
    status: 'running',
    steps_total: 0,
    steps_ok: 0,
    steps_failed: 0,
    url: '',
    event_id: 100,
    rights: RIGHTS,
    workflows,
    ...extra,
  };
}

export function event(id: number, type: string, extra: Partial<PipelineEvent> = {}): PipelineEvent {
  return {
    v: 1,
    id,
    type,
    severity: 'info',
    ts: '2026-12-01T10:00:00Z',
    repo_id: 1,
    repo: 'o/r',
    pipeline_id: 7,
    pipeline_number: 70,
    status: 'success',
    summary: '',
    ...extra,
  };
}
