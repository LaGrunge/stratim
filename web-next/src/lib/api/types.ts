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

// Thin aliases over the generated types of API v2 (generated.ts, from the
// server's contract). The contract marks no property required, so each alias
// says which ones the server always sends (the Go fields without omitempty),
// and narrows the open string enums to the values the UI knows.
import type * as G from './generated';

/** T with the properties K always present. */
type Req<T, K extends keyof T> = Omit<T, K> & { [P in K]-?: Exclude<T[P], undefined> };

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
export type CauseLine = Req<G.LogLine, 'n' | 'text'> & Pick<LogLine, 's'>;

/**
 * The first cause of a failed step: G.StepCause on steps (no excerpt), G.ExplainCause
 * from explain and G.EventCause on step.explained events (with one).
 */
export interface Cause {
  kind: string;
  title: string;
  line?: number;
  confidence: Confidence;
  excerpt?: CauseLine[];
  /** What to say of its log, if that was deleted: set by the page, not by the server. */
  gone?: string;
  /** Always true: the title and excerpt quote the log. */
  untrusted?: boolean;
}

export type Step = Req<Omit<G.StepView, 'cause' | 'status'>, 'id' | 'name' | 'workflow_id' | 'workflow'> & {
  status: Status;
  /** G2: the first cause of a failed step, without its excerpt. */
  cause?: Cause;
  /**
   * Not in API v2 yet: how many times the step ran when it was retried.
   * The fixture sets it to model "passed on retry".
   */
  attempts?: number;
  /** not in the API: of a step a restart does not run again, the number of the pipeline it ran in (model/credited.ts) */
  ran_in?: number;
  /** of such a step: its pipeline was not deleted, so that there is a page of it */
  there?: boolean;
  /** of such a step: its log is not kept any more */
  log_gone?: boolean;
};

/** Why a workflow does not start, as of the answer. */
export type Waiting = Req<G.Waiting, 'reason' | 'title' | 'message'>;

export type Workflow = Req<
  Omit<G.WorkflowView, 'steps' | 'status' | 'agent' | 'waiting' | 'restart'>,
  'id' | 'name'
> & {
  waiting?: Waiting;
  status: Status;
  steps: Step[];
  restart?: Omit<G.RestartView, 'credited'> & { credited?: CreditedStep[] };
  agent?: Req<G.AgentView, 'id'>;
};

type PipelineRequired = 'id' | 'repo_id' | 'repo' | 'number' | 'trigger' | 'commit' | 'url';
type PipelineCounts = 'steps_total' | 'steps_ok' | 'steps_failed';

/** G.PipelineView: a pipeline in a list. */
export type Pipeline = Req<
  Omit<G.PipelineView, 'approval' | 'canceled' | 'failed_steps' | 'restart' | 'status' | 'tickets' | PipelineCounts>,
  PipelineRequired
> & {
  status: Status;
  tickets?: Ticket[];
  steps_total: number;
  steps_ok: number;
  steps_failed: number;
  failed_steps?: Step[];
  approval?: Approval;
  canceled?: Canceled;
};

/** G.CanceledView: who canceled a pipeline: somebody, a step of it, or a newer pipeline; more may come. */
export type Canceled = Omit<G.CanceledView, 'by'> & { by: 'user' | 'step' | 'newer' | (string & {}) };

/** G.PipelineConfig: GET /api/v2/pipelines/{pipeline_id}/config */
export type PipelineConfig = Omit<
  Req<G.PipelineConfig, 'pipeline_id' | 'repo_id' | 'number' | 'repo'>,
  'files' | 'places' | 'restart_of'
> & {
  files: ConfigFile[];
  places?: ConfigPlace[];
  restart_of?: Req<G.PipelineConfigCompared, 'number' | 'same'>;
};
export type ConfigFile = Required<G.PipelineConfigFile>;
export type ConfigPlace = Required<G.PipelineConfigPlace>;

/** G.ApprovalView: why a pipeline waited for an approval, or waits, and who decided it. */
export type Approval = Req<G.ApprovalView, 'required_for' | 'level' | 'reason'>;

/** G.PipelineSummary: GET /api/v2/pipelines/{pipeline_id} */
export type PipelineSummary = Pipeline & {
  event_id: number;
  workflows: Workflow[];
  rights: G.RepoRights;
  /** of a deployment: where to, and the task */
  deploy?: Req<G.DeploymentView, 'to'>;
  /** by the rights alone: whether there is anything to restart, the plan tells */
  may_restart?: boolean;
  /** it passed, they may push, and the repository allows deployments */
  may_deploy?: boolean;
  restart?: PipelineRestart;
  errors?: PipelineErrorView[];
  errors_total?: number;
  reused?: Reused[];
  waited_for_by?: Required<G.WaiterView>[];
  picked_workflow?: string;
  /** all who may read it are told the names, those who may push the values */
  variable_names?: string[];
  variables?: Record<string, string>;
};

/** G.ReusedView: a workflow a restart took over from the pipeline it runs or ran in. */
export type Reused = Req<Omit<G.ReusedView, 'status'>, 'name'> & { status: Status };

/** G.CreditedStepView: a step a restarted workflow does not run again. */
export type CreditedStep = Req<Omit<G.CreditedStepView, 'status'>, 'step_id' | 'pipeline_number' | 'name'> & {
  status: Status;
};

/** G.PipelineRestart: what a restart from what failed goes on from. */
export type PipelineRestart = Omit<G.PipelineRestart, 'tries'> & { tries: RestartTry[]; tries_total: number };
export type RestartTry = Req<Omit<G.RestartTry, 'status' | 'failed_steps'>, 'id' | 'number'> & {
  status: Status;
  failed_steps?: Step[];
};

/** G.PipelineErrorView: an error or a warning of a pipeline itself. */
export type PipelineErrorView = Req<G.PipelineErrorView, 'type' | 'message'>;

/** G.PipelinePage: GET /api/v2/pipelines */
export interface PipelinePage {
  items: Pipeline[];
  next_cursor?: string;
  event_id: number;
}

/** The query of GET /api/v2/pipelines, as the UI asks it (repeatable parameters as arrays). */
export interface PipelinesQuery {
  repo: string[];
  branch?: string;
  /** a part of the name of the branch, whatever its case; of a pull request, of the one it is from */
  branch_contains?: string;
  status?: string[];
  event?: string[];
  author?: string;
  number?: number;
  /** the pull request's number, as the forge numbers it */
  pull_request?: string;
  cursor?: string;
  limit?: number;
}

/** G.StepExplanation: GET /api/v2/steps/{step_id}/explain */
export type ExplainResult = Req<Omit<G.StepExplanation, 'causes' | 'step_status'>, 'step_id' | 'line_count'> & {
  step_status: Status;
  causes: Cause[];
  whole: boolean;
  untrusted: boolean;
};

/** G.LogWindowLine */
export type LogLine = Req<Omit<G.LogWindowLine, 's'>, 'n' | 't_s' | 'text'> & {
  /** the colored pieces of the text, of a window asked with styles: from, to and the style */
  s?: [number, number, number][];
};

/** G.LogWindow: GET /api/v2/steps/{step_id}/log */
export type LogWindow = Req<Omit<G.LogWindow, 'lines' | 'step_status' | 'stopped_by'>, 'step_id' | 'eof'> & {
  step_status: Status;
  lines: LogLine[];
  stopped_by?: 'lines' | 'max_bytes' | 'timeout' | (string & {});
  untrusted: boolean;
};

/** What became of an output; the API may add new ones. */
export type OutputState = 'pending' | 'kept' | 'empty' | 'skipped' | 'failed' | 'expired' | (string & {});

/** G.OutputSummary: an output of a step, without its files. */
export type Output = Req<
  Omit<G.OutputSummary, 'state' | 'when'>,
  'step_id' | 'attempt' | 'name' | 'file_count' | 'size'
> & {
  state: OutputState;
  when?: 'always' | 'success' | 'failure' | (string & {});
  /** not in the API: of an attempt before the one now (model/outputs.ts) */
  earlier?: boolean;
};

/** G.TakenOverFiles: the files of a workflow a restart took over, in the pipeline it ran in. */
export type TakenOver = Req<G.TakenOverFiles, 'workflow' | 'workflow_id' | 'pipeline_number' | 'file_count' | 'size'>;

/** G.OutputsPage: GET /api/v2/pipelines/{pipeline_id}/outputs */
export interface OutputsPage {
  outputs: Output[];
  taken_over?: TakenOver[];
}

/** G.OutputFile */
export type OutputFile = Req<G.OutputFile, 'path' | 'size' | 'sha256' | 'mode'>;

/** G.TextLine */
export type TextLine = Req<G.TextLine, 'n' | 'text'>;

/** G.OutputText: GET /api/v2/steps/{step_id}/outputs/{output}/text/{path} */
export type OutputText = Req<Omit<G.OutputText, 'lines' | 'kind'>, 'step_id' | 'size' | 'eof'> & {
  kind: 'text' | 'binary';
  lines: TextLine[];
};

/** G.OutputPage: GET /api/v2/steps/{step_id}/outputs/{output} */
export type OutputPage = Output & { files: OutputFile[]; next?: string };

/** How a test ended; the API may add new ones. */
export type TestStatus = 'passed' | 'failed' | 'flaky' | 'skipped' | 'disabled' | (string & {});

/** G.TestCounts */
export type TestCounts = Req<
  G.TestCounts,
  'total' | 'passed' | 'failed' | 'flaky' | 'skipped' | 'disabled' | 'duration_ms'
>;

/** G.StepTestsSummary: the tests a framework ran in a step, counted. */
export type StepTests = Req<
  G.StepTestsSummary,
  'step_id' | 'framework' | 'total' | 'passed' | 'failed' | 'flaky' | 'skipped' | 'disabled' | 'duration_ms'
>;

/** G.TestResultSummary: a test that did not pass. */
export type TestResult = Req<Omit<G.TestResultSummary, 'status'>, 'step_id' | 'name' | 'runs' | 'line'> & {
  status: TestStatus;
};

/** G.TestsPage: GET /api/v2/steps/{step_id}/tests */
export type TestsPage = Req<Omit<G.TestsPage, 'steps' | 'results' | 'total'>, 'pipeline_id' | 'repo_id'> & {
  steps: StepTests[];
  results: TestResult[];
  total: TestCounts;
};

/** G.TestRunSummary: a run of a test in a step of the same name. */
export type TestRun = Req<Omit<G.TestRunSummary, 'status'>, 'step_id' | 'pipeline_id' | 'number' | 'created_at'> & {
  status: TestStatus;
};

/** G.TestHistoryPage: GET /api/v2/steps/{step_id}/tests/history */
export type TestHistory = Req<Omit<G.TestHistoryPage, 'runs'>, 'step_id' | 'name'> & { runs: TestRun[] };

/** G.LogMeta: GET /api/v2/steps/{step_id}/log/meta */
export type LogMeta = Req<Omit<G.LogMeta, 'groups'>, 'step_id' | 'line_count' | 'bytes' | 'last_line_t_s'> & {
  step_status: Status;
  groups?: LogGroup[];
};

/** G.LogGroup: lines of a log that belong together, the first with the title. */
export type LogGroup = Req<G.LogGroup, 'from' | 'to' | 'title' | 'kind' | 't_s'>;

/** G.RepoView: a repository of the user. */
export type Repo = Req<G.RepoView, 'id' | 'full_name' | 'owner' | 'name' | 'default_branch' | 'private'>;

/** G.RepoList: GET /api/v2/repos, the repository of the newest pipeline first. */
export interface RepoList {
  items: Repo[];
}

/** G.BranchList: GET /api/v2/repos/{id}/branches */
export type BranchList = Req<G.BranchList, 'items'>;

/** G.RunRequest: what a pipeline is started with by hand. */
export type RunRequest = G.RunRequest;

/** G.RunLeftOut: why a workflow would not run. */
export type RunLeftOut = Req<G.RunLeftOut, 'kind'>;

export type RunWorkflow = Req<Omit<G.RunWorkflow, 'why'>, 'name' | 'state'> & { why?: RunLeftOut };

export type RunParam = Req<Omit<G.RunParam, 'defaults'>, 'name' | 'default' | 'workflows'> & {
  defaults?: Required<G.RunParamDefault>[];
};

/** G.RunPreview: POST /api/v2/repos/{id}/pipelines/preview, what a start now would run. */
export type RunPreview = Req<Omit<G.RunPreview, 'workflows' | 'params' | 'errors'>, 'branch' | 'commit' | 'starts'> & {
  workflows: RunWorkflow[];
  params: RunParam[];
  errors?: PipelineErrorView[];
};

/** G.Error */
export interface ApiError {
  error: Req<Omit<G.ErrorBody, 'plan' | 'settings'>, 'code' | 'message'> & {
    plan?: RestartPlan;
    settings?: LevelSettings;
  };
}

/** G.BotToken: never its value. */
export type BotToken = Req<
  G.BotToken,
  'id' | 'name' | 'prefix' | 'scopes' | 'repo_ids' | 'status' | 'created_at' | 'expires_at'
>;
export type BotTokenPage = Omit<G.BotTokenPage, 'items'> & { items: BotToken[] };
/** G.BotTokenCreated: with its value, told this once. */
export type BotTokenMade = BotToken & { token: string };
export type BotTokenCall = Req<G.BotTokenCall, 'id' | 'method' | 'route' | 'http_status'>;
export type BotTokenCallPage = Omit<G.BotTokenCallPage, 'items'> & { items: BotTokenCall[] };

/** G.Whoami: GET /api/v2/whoami */
export type Whoami = Omit<G.Whoami, 'user'> & {
  user?: Req<G.WhoamiUser, 'id' | 'login'>;
};

/** G.RestartPlan: GET /api/v2/pipelines/{pipeline_id}/restart-plan */
export type RestartPlan = Omit<G.RestartPlan, 'workflows' | 'reused'> & {
  workflows: PlanWorkflow[];
  reused?: Reused[];
};
export type PlanWorkflow = Req<Omit<G.RestartPlanWorkflow, 'steps' | 'mind'>, 'name' | 'run' | 'credited'> & {
  steps: PlanStep[];
  mind?: PlanNote[];
};
export type PlanStep = Req<G.RestartPlanStep, 'ref' | 'name' | 'kind' | 'action' | 'reason' | 'why'>;
export type PlanNote = Req<G.RestartPlanNote, 'code' | 'text'>;

/** G.RestartRequest: POST /api/v2/pipelines/{pipeline_id}/restart */
export type RestartRequest = G.RestartRequest;

/** The types of events /api/v2/events names; the server may add more. */
export const EVENT_TYPES = [
  'pipeline.created',
  'pipeline.blocked',
  'pipeline.approved',
  'pipeline.started',
  'pipeline.finished',
  'workflow.started',
  'workflow.finished',
  'workflow.requeued',
  'step.started',
  'step.finished',
  'step.after',
  'step.failed',
  'step.explained',
  'step.stalled',
  'step.resumed',
  'step.log_deleted',
  'pr.updated',
] as const;

export type EventType = (typeof EVENT_TYPES)[number] | (string & {});

/** Severities of events, least first (events.severityNames). */
export const SEVERITIES = ['debug', 'info', 'notice', 'warning', 'error'] as const;
export type Severity = (typeof SEVERITIES)[number];

/** G.Event: the data of a frame of /api/v2/events whose name has a dot; of pr.updated the status is the state of the pull request. */
export type PipelineEvent = Req<
  Omit<G.Event, 'cause' | 'status' | 'type'>,
  'v' | 'id' | 'severity' | 'ts' | 'repo_id' | 'repo' | 'pipeline_id' | 'pipeline_number' | 'summary'
> & {
  type: EventType;
  status: Status;
  cause?: Cause;
};

/** The hello and reset frames. */
export type StreamHello = Req<G.EventsHello, 'v' | 'server' | 'epoch' | 'head' | 'oldest'>;
export type StreamReset = StreamHello & { reason: 'restart' | 'expired' | 'invalid' | (string & {}) };
export type StreamEnd = Req<G.EventsEnd, 'v' | 'code' | 'retryable'>;

// ---------- U3: pull requests and heads ----------

export type Bucket = G.Bucket;

/** G.WorkflowChip: a workflow of a PR's head pipeline, a check chip. */
export type PullCheck = Req<Omit<G.WorkflowChip, 'status'>, 'name'> & { status: Status };

/** G.PullReviewer: who was asked for a review or gave one; state is their verdict, none before it. */
export type PullReviewer = Req<G.PullReviewer, 'login' | 'team' | 'requested'>;

/** G.Ticket: http or https is checked by the server. */
export type Ticket = Required<G.Ticket>;

/** G.PullView: an open pull request with the pipeline of its head commit. */
export type PullView = Req<
  Omit<G.PullView, 'bucket' | 'head' | 'workflows' | 'reviewers' | 'tickets'>,
  'repo' | 'repo_id' | 'number' | 'title' | 'draft' | 'head_sha' | 'attempt'
> & {
  bucket: Bucket | (string & {});
  tickets?: Ticket[];
  /** the worst verdict first; none told while reviews_read_at is not */
  reviewers?: PullReviewer[];
  /** the newest pipeline of the PR on its head commit; none when the head has no run */
  head?: Pipeline | null;
  /** of head, worst first, max 12 */
  workflows: PullCheck[];
  /** unknown when only its pipelines tell of it; those of a list are open */
  state?: 'open' | 'closed' | 'merged' | 'unknown' | (string & {});
};

/** G.PullList: GET /api/v2/pulls */
export type PullList = Req<Omit<G.PullList, 'items' | 'counts' | 'errors'>, 'event_id' | 'moves'> & {
  items: PullView[];
  counts: Record<Bucket, number> & { total: number };
  errors?: Req<G.RepoError, 'repo' | 'code'>[];
  /**
   * Not of the server: when rows were last read alone since the whole list was,
   * and the event the answer was as of, by number (live/pullsLive.ts).
   */
  live?: { at: number; upTo: Record<number, number> };
};

/** G.WorkflowCell: one run of a check in the matrix of a PR. */
export type WorkflowCell = Req<Omit<G.WorkflowCell, 'status' | 'failed_step'>, 'name' | 'pid' | 'flaky'> & {
  status: Status;
  failed_step?: Req<G.FailedStepRef, 'id' | 'name'> | null;
};

/** G.PullAttempt: a pipeline of a commit of a PR. */
export type PullAttempt = Req<Omit<G.PullAttempt, 'pipeline' | 'workflows'>, 'attempt' | 'superseded'> & {
  pipeline: Pipeline;
  workflows: WorkflowCell[];
};

/** G.PullCommit: a commit of a PR with its attempts, oldest first. */
export type PullCommit = Req<Omit<G.PullCommit, 'attempts'>, 'sha' | 'is_head'> & { attempts: PullAttempt[] };

/** G.PullDetail: GET /api/v2/pulls/{owner}/{name}/{number} */
export type PullDetail = Req<Omit<G.PullDetail, 'pull' | 'commits'>, 'rows' | 'event_id'> & {
  pull: PullView;
  commits: PullCommit[];
};

/** G.PersonView: an account of a forge. */
export type PersonView = Req<G.PersonView, 'login' | 'forge_id'>;

/** G.PeopleList: GET /api/v2/people */
export type PeopleList = Req<Omit<G.PeopleList, 'items' | 'errors'>, 'since'> & {
  items: PersonView[];
  errors?: Req<G.RepoError, 'repo' | 'code'>[];
};

/** G.PipelineRef: a pipeline named by a head. */
export type PipelineRef = Req<G.PipelineRef, 'id' | 'number'>;

/** G.RunCell: a run in a head's strip. */
export type RunCell = Req<Omit<G.RunCell, 'status'>, 'id' | 'number'> & { status: Status };

/** G.BreakRun: a run a break is told by. */
export type BreakRun = Req<G.BreakRun, 'id' | 'number' | 'commit'>;
/** G.BreakSuspect: a push that may have broken a branch; its title is text of who wrote it. */
export type BreakSuspect = Req<G.BreakSuspect, 'pipeline_id' | 'number' | 'commit'>;
/** G.HeadBreak: how a default branch or a cron is broken. */
export type HeadBreak = Req<
  Omit<G.HeadBreak, 'red_since' | 'last_green' | 'suspects'>,
  'owner' | 'confirmed' | 'suspects_total'
> & { red_since: BreakRun; last_green: BreakRun | null; suspects: BreakSuspect[] };
/** G.CronProblem: what is wrong with a cron; one that does not block can be saved, and does not start. */
export type CronProblem = Req<G.CronProblem, 'field' | 'message' | 'blocks'>;
export type CronNameUse = Req<G.CronNameUse, 'name' | 'workflow'>;

/** G.CronView: a cron as it is set up. */
export type CronView = Req<
  Omit<G.CronView, 'missed' | 'problems'>,
  'id' | 'name' | 'managed' | 'enabled' | 'schedule' | 'timezone' | 'branch' | 'workflow'
> & { problems?: CronProblem[] };

/** G.CronList: GET /api/v2/repos/{id}/crons */
export type CronList = Req<Omit<G.CronList, 'items'>, 'repo' | 'default_branch' | 'can_change'> & { items: CronView[] };

/** G.CronPreview: POST /api/v2/repos/{id}/crons/preview, what a cron would do. */
export type CronPreview = Req<Omit<G.CronPreview, 'problems' | 'run' | 'names'>, 'next' | 'cancels_last'> & {
  problems: CronProblem[];
  run?: RunPreview;
  names?: CronNameUse[];
};
export type CronRequest = G.CronRequest;
export type CronPreviewRequest = G.CronPreviewRequest;

/** G.HeadMissed: the last run of a cron, which could not start. */
export type HeadMissed = Req<Omit<G.HeadMissed, 'code'>, 'at' | 'text'> & { code: MissedCode };
export type MissedCode =
  | 'forge'
  | 'token'
  | 'branch'
  | 'repo'
  | 'owner'
  | 'unsettled'
  | 'store'
  | 'no_config'
  | 'filtered'
  | 'schedule'
  | 'stopped'
  | 'late';

/** G.HeadView: a default branch or a cron with its last runs. */
export type HeadView = Req<
  Omit<
    G.HeadView,
    'runs' | 'failed_steps' | 'red_since' | 'last_green' | 'kind' | 'state' | 'break' | 'commit' | 'missed'
  >,
  'repo' | 'repo_id' | 'name' | 'branch' | 'failed_steps_total'
> & {
  kind: 'branch' | 'cron';
  state: 'green' | 'red' | 'running' | 'none';
  red_since: PipelineRef | null;
  last_green: PipelineRef | null;
  /** last 30, oldest first */
  runs: RunCell[];
  failed_steps: Step[];
  /** null for a moment after the first red run */
  break: HeadBreak | null;
  /** of the newest run */
  commit: Req<G.HeadCommit, 'sha'> | null;
  missed?: HeadMissed;
};

/** G.RepoState: whether a repository is green; its pull requests are counted once they are known. */
export type RepoState = Req<
  Omit<G.RepoState, 'state' | 'main'>,
  'repo' | 'repo_id' | 'main_running' | 'crons_red' | 'crons_missed'
> & { state: 'green' | 'red' | 'none'; main: 'green' | 'red' | 'none' };
/** G.RepoStateList: GET /api/v2/repos/state */
export type RepoStateList = Omit<G.RepoStateList, 'items'> & { items: RepoState[] };

/** G.ApprovalList: GET /api/v2/approvals */
export type ApprovalList = Req<Omit<G.ApprovalList, 'items'>, 'event_id' | 'total' | 'asking'> & { items: Pipeline[] };

/** G.HeadList: GET /api/v2/heads */
export type HeadList = Req<Omit<G.HeadList, 'items'>, 'event_id' | 'moves'> & { items: HeadView[] };

/**
 * G.SettingValue: what holds, and who sets it; own: what the level asked of
 * sets itself. A map has entries, each as a setting is told, and no value.
 */
export type SettingValue<T = unknown> = Omit<
  Req<G.SettingValue, 'can_change'>,
  'value' | 'own' | 'inherited' | 'entries'
> & {
  value?: T;
  own?: T;
  inherited?: T;
  entries?: Record<string, SettingValue>;
};
/**
 * Where the tickets of a prefix are, an entry of the setting trackers: a URL
 * with {key} or {number} in it; off: nowhere, whatever is inherited.
 */
export interface Tracker {
  url?: string;
  off?: boolean;
}
export type TrackerSetting = SettingValue<Tracker> & { value: Tracker };
/** G.SettingsView: GET /api/v2/repos/{id}/settings, and of /orgs/{id} */
export type LevelSettings = Req<Omit<G.SettingsView, 'settings'>, 'id' | 'name' | 'can_change' | 'rights_state'> & {
  /** by key; one the user may not see is absent */
  settings: Record<string, SettingValue>;
};
/** What to change, by key; null: inherited again. Of a map, the entries to change. */
export type SettingsPatch = Record<string, unknown>;
export type SettingsSchema = G.SettingsSchema;

/** G.SecretView: a secret that holds in a repository, and who asks for it. */
export type SecretView = Req<G.SecretView, 'name' | 'source' | 'events' | 'images' | 'asked'>;
export type SecretAskedBy = Req<G.SecretAskedBy, 'workflow' | 'steps' | 'branch'>;
export type SecretUnsure = Req<G.SecretAsksUnsureView, 'reason'>;
/** G.SecretList: GET /api/v2/repos/{id}/secrets */
export type SecretList = Omit<G.SecretList, 'items' | 'unsure'> & { items: SecretView[]; unsure?: SecretUnsure[] };

/** G.RegistryView: a registry whose login holds in a repository. */
export type RegistryView = Req<G.RegistryView, 'address' | 'source'>;
/** G.RegistryList: GET /api/v2/repos/{id}/registries */
export type RegistryList = Omit<G.RegistryList, 'items'> & { items: RegistryView[] };

/** G.AgentRun: a workflow an agent runs. */
export type AgentRun = Req<G.AgentRun, 'id' | 'repo' | 'pipeline' | 'workflow'>;
/** G.AgentRow: an agent, without its token. */
export type Agent = Omit<
  Req<
    G.AgentRow,
    'id' | 'name' | 'state' | 'turned_off' | 'created_at' | 'capacity' | 'labels' | 'filters' | 'running'
  >,
  'runs' | 'org'
> & { runs: AgentRun[]; org?: Req<G.AgentOrg, 'id' | 'name'> };
/** G.AgentList: GET /api/v2/agents, /api/v2/orgs/{id}/agents */
export type AgentList = Omit<G.AgentList, 'items'> & { items: Agent[] };
/** G.UserRow: a user of the server, and what hangs on them. */
export type UserRow = Req<
  G.UserRow,
  'id' | 'login' | 'forge_id' | 'admin' | 'signed_in' | 'repos' | 'refused' | 'tokens'
>;
/** G.UserList: GET /api/v2/users */
export interface UserList {
  items: UserRow[];
  forges: Required<G.ForgeName>[];
  open: boolean;
}
export type OrgContents = Required<G.OrgContents>;
/** G.UserContents: GET /api/v2/users/{id}/contents */
export interface UserContents {
  repos: Req<G.ActingRepo, 'id' | 'full_name' | 'state'>[];
  org?: OrgContents;
  tokens: number;
}
export type ServerOrg = Req<G.ServerOrg, 'id' | 'name' | 'forge' | 'forge_id' | 'repos' | 'repos_off'>;
/** G.ServerRepo: a repository of the server, those turned off too. */
export type ServerRepo = Omit<Req<G.ServerRepo, 'id' | 'full_name' | 'forge_id' | 'active'>, 'forge'> & {
  forge?: Req<G.RepoForge, 'state'>;
};

type QueueOf = 'repo' | 'pipeline_id' | 'pipeline';
/** G.QueueWait: the workflows of a pipeline that wait for the same; pipeline: its number, 0 when it was deleted. */
export type QueueWait = Omit<Req<G.QueueWait, QueueOf>, 'waiting' | 'workflows'> & {
  waiting?: Waiting;
  workflows: QueueWorkflow[];
};
export type QueueWorkflow = Required<G.QueueWorkflow>;
/** G.QueueRunning: a workflow that runs. */
export type QueueRunning = Req<G.QueueRunning, 'pid' | 'name' | 'agent_id'>;
/** G.QueueRun: the workflows of a pipeline that run. */
export type QueueRun = Omit<Req<G.QueueRun, QueueOf>, 'workflows'> & { workflows: QueueRunning[] };
/** G.QueueView: GET /api/v2/queue */
export type QueueView = Omit<Required<G.QueueView>, 'waits' | 'after_others' | 'runs' | 'places_free'> & {
  waits: QueueWait[];
  after_others: QueueWait[];
  runs: QueueRun[];
  places_free: Required<G.QueuePlaces>[];
};

/** G.OrgView: an organization of the user. */
export type Org = Req<G.OrgView, 'id' | 'name'>;
export interface OrgList {
  items: Org[];
}

/** G.ForgeRow: a forge, without its secrets. */
export type Forge = Omit<Req<G.ForgeRow, keyof G.ForgeRow>, 'oauth_host'> & Pick<G.ForgeRow, 'oauth_host'>;
/** G.ForgeList: GET /api/v2/forges */
export type ForgeList = Omit<Req<G.ForgeList, 'redirect_url'>, 'items'> & { items: Forge[] };
