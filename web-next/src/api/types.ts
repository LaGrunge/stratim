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

// Types of API v2 as the server answers it (server/view, server/explain,
// server/events). Hand-written: the server publishes Swagger 2.0, which
// openapi-typescript (OpenAPI 3 only) does not read. Field names and comments
// follow the Go structs; keep them in step with cmd/server/testdata/api-v2.contract.json.

/** Statuses of pipelines, workflows and steps; the API may add new ones. */
export type Status =
  | 'created'
  | 'pending'
  | 'running'
  | 'success'
  | 'failure'
  | 'timeout'
  | 'killed'
  | 'canceled'
  | 'error'
  | 'blocked'
  | 'declined'
  | 'skipped'
  | (string & {});

export type Confidence = 'high' | 'medium' | 'low' | (string & {});

/** A log line quoted by a cause: text of the log, untrusted. */
export interface CauseLine {
  n: number;
  text: string;
}

/** The first cause of a failed step, as explain finds it (explain.Cause). */
export interface Cause {
  kind: string;
  title: string;
  line?: number;
  confidence: Confidence;
  excerpt?: CauseLine[];
  /** Always true: the title and excerpt quote the log. */
  untrusted?: boolean;
}

/** view.StepView */
export interface Step {
  id: number;
  name: string;
  workflow_id: number;
  workflow: string;
  status: Status;
  exit_code?: number;
  ignored?: boolean;
  started_at?: string;
  finished_at?: string;
  duration_s?: number;
  error?: string;
  /**
   * G2, being added on the server: the first cause of a failed step, without
   * its excerpt. When absent the UI calls explain for one step only.
   */
  cause?: Cause;
  /**
   * Not in API v2 yet: how many times the step ran when it was retried.
   * The fixture sets it to model "passed on retry".
   */
  attempts?: number;
}

/** view.WorkflowView */
export interface Workflow {
  id: number;
  name: string;
  status: Status;
  started_at?: string;
  finished_at?: string;
  error?: string;
  steps: Step[];
}

/** view.PipelineView */
export interface Pipeline {
  id: number;
  repo_id: number;
  repo: string;
  number: number;
  trigger: string;
  branch?: string;
  source_branch?: string;
  target_branch?: string;
  commit: string;
  pull_request?: string;
  title?: string;
  author?: string;
  status: Status;
  created_at?: string;
  started_at?: string;
  finished_at?: string;
  steps_total: number;
  steps_ok: number;
  steps_failed: number;
  eta_s?: number;
  failed_steps?: Step[];
  url: string;
  commit_url?: string;
  pull_request_url?: string;
}

/** view.PipelineSummary: GET /api/v2/pipelines/{pipeline_id} */
export interface PipelineSummary extends Pipeline {
  event_id: number;
  workflows: Workflow[];
}

/** view.PipelinePage: GET /api/v2/pipelines?repo= */
export interface PipelinePage {
  items: Pipeline[];
  next_cursor?: string;
  event_id: number;
}

/** explain.Result: GET /api/v2/steps/{step_id}/explain */
export interface ExplainResult {
  step_id: number;
  step_status: Status;
  exit_code?: number;
  causes: Cause[];
  line_count: number;
  from?: number;
  whole: boolean;
  untrusted: boolean;
}

/** explain.WindowLine */
export interface LogLine {
  n: number;
  t_s: number;
  text: string;
  match?: boolean;
}

/** explain.Window: GET /api/v2/steps/{step_id}/log */
export interface LogWindow {
  step_id: number;
  step_status: Status;
  lines: LogLine[];
  next_from?: number;
  eof: boolean;
  stopped_by?: 'lines' | 'max_bytes' | 'timeout' | (string & {});
  around?: number;
  untrusted: boolean;
}

/** explain.LogMeta: GET /api/v2/steps/{step_id}/log/meta */
export interface LogMeta {
  step_id: number;
  step_status: Status;
  line_count: number;
  bytes: number;
  last_line_t_s: number;
}

/** apiv2.Error */
export interface ApiError {
  error: { code: string; message: string; retryable?: boolean };
}

/** The types of events /api/v2/events names; the server may add more. */
export const EVENT_TYPES = [
  'pipeline.created',
  'pipeline.blocked',
  'pipeline.started',
  'pipeline.finished',
  'workflow.started',
  'workflow.finished',
  'step.started',
  'step.finished',
  'step.failed',
  'step.explained',
  'step.stalled',
  'step.resumed',
] as const;

export type EventType = (typeof EVENT_TYPES)[number] | (string & {});

/** events.Event: the data of a frame of /api/v2/events whose name has a dot. */
export interface PipelineEvent {
  v: number;
  id: number;
  type: EventType;
  severity: string;
  ts: string;
  repo_id: number;
  repo: string;
  pipeline_id: number;
  pipeline_number: number;
  branch?: string;
  workflow?: string;
  workflow_id?: number;
  step?: string;
  step_id?: number;
  status: Status;
  exit_code?: number;
  ignored?: boolean;
  duration_s?: number;
  silent_s?: number;
  summary: string;
  truncated?: boolean;
  cause?: Cause;
}

/** The hello and reset frames. */
export interface StreamHello {
  v: number;
  server: string;
  epoch: number;
  head: number;
  oldest: number;
}
export interface StreamReset extends StreamHello {
  reason: 'restart' | 'expired' | 'invalid' | (string & {});
}
export interface StreamEnd {
  v: number;
  code: string;
  retryable: boolean;
}
