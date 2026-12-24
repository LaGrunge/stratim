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

// A typed client of API v2 and the TanStack Query keys and options built on it.
import {
  infiniteQueryOptions,
  keepPreviousData,
  queryOptions,
  type QueryClient,
  type QueryState,
} from '@tanstack/react-query';
import { apiPath } from '../base';
import { clearSnapshots } from '../snapshot';
import type {
  ApiError,
  ExplainResult,
  ApprovalList,
  HeadList,
  RepoStateList,
  LogMeta,
  Output,
  OutputFile,
  OutputPage,
  OutputsPage,
  PeopleList,
  TestHistory,
  TestsPage,
  PullDetail,
  PullList,
  LogWindow,
  Pipeline,
  PipelinePage,
  PipelinesQuery,
  PipelineSummary,
  RepoList,
  RestartRequest,
  Whoami,
} from './types';
import type {
  FlakeFailurePage,
  FlakesReport,
  FlakyStepBrief,
  FlakyStepReport,
  StatsReport,
  StatsSteps,
} from './generated';
import type { ReportQuery } from '../model/reportQuery';
import { flakesAre, statsAre } from './statsHold';

export class HttpError extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(apiPath(path), {
    signal,
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
  if (res.status === 401) toLogin();
  return answer<T>(res);
}

let leaving = false;

/**
 * The session ended (a read answered 401): to the server's login, which
 * brings the browser back signed in. Once: a page's other reads that fail
 * meanwhile do not start it again.
 */
function toLogin() {
  if (leaving || typeof window === 'undefined') return;
  leaving = true;
  clearSnapshots();
  window.location.assign(apiPath('login'));
}

/** The body of an answer, or its API v2 error as an HttpError. */
async function answer<T>(res: Response): Promise<T> {
  if (!res.ok) {
    let code = 'http_' + res.status;
    let message = res.statusText;
    try {
      const body = (await res.json()) as ApiError;
      code = body.error.code;
      message = body.error.message;
    } catch {
      // not an API v2 error body
    }
    throw new HttpError(res.status, code, message);
  }
  const body = (await res.json()) as T;
  // of an answer that did not change (304) the browser gives the body it kept:
  // only the header tells the event it is as of now
  const asOf = Number(res.headers.get('X-Stratim-Event-ID'));
  if (asOf && body && typeof body === 'object' && 'event_id' in body) body.event_id = asOf;
  return body;
}

/**
 * The headers of a POST: the session's CSRF token when there is one (a
 * session cookie; a token needs none), and an idempotency key when given.
 */
export function postHeaders(csrf: string | undefined, idempotencyKey?: string): Record<string, string> {
  const h: Record<string, string> = { Accept: 'application/json', 'Content-Type': 'application/json' };
  if (csrf) h['X-CSRF-TOKEN'] = csrf;
  if (idempotencyKey) h['Idempotency-Key'] = idempotencyKey;
  return h;
}

export async function post<T>(
  path: string,
  body: unknown,
  headers: Record<string, string>,
  signal?: AbortSignal,
  method = 'POST',
): Promise<T> {
  const res = await fetch(apiPath(path), {
    method,
    signal,
    headers,
    body: JSON.stringify(body),
    credentials: 'same-origin',
  });
  return answer<T>(res);
}

/** A random key: the same click sent twice restarts once. */
export function idempotencyKey(): string {
  const c = globalThis.crypto;
  if (c?.randomUUID) return c.randomUUID();
  return Date.now().toString(36) + Math.random().toString(36).slice(2);
}

type Param = string | number | boolean | undefined | readonly (string | number)[];

/** A query string; an array is a repeated parameter (repo=a&repo=b). */
export function qs(params: Record<string, Param>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (Array.isArray(v)) for (const x of v) p.append(k, String(x));
    else if (v !== undefined && v !== '') p.set(k, String(v));
  }
  const s = p.toString();
  return s ? '?' + s : '';
}

/** The query of GET /api/v2/pulls. */
export interface PullsQuery {
  repo?: string[];
  author?: string;
  /** only those with one of the numbers */
  number?: number[];
}

/** The query of GET /api/v2/flakes. */
export interface FlakesQuery extends ReportQuery {
  workflow?: string;
  /** the pipelines started by hand too */
  manual?: true;
}
/** The days a flaky step is told of. */
export type StepDays = Pick<FlakesQuery, 'days' | 'manual'>;

/** The lines of a log told around its cause. */
const AROUND_CAUSE = 12;

/** Pipelines a page of the list asks for. */
export const LIST_PAGE = 40;

/** How often a list with repositories still warming is asked again. */
const WARMING_MS = 1000;

/** How often a restart is read again while a workflow it took over runs. */
const TAKEN_OVER_MS = 10_000;

const awaitsOthers = (p?: PipelineSummary) =>
  !!p?.reused?.some((r) => r.status === 'running' || r.status === 'pending');

/** Whether the server still reads the pull requests of a repository of the list. */
export function warming(list: PullList | undefined): boolean {
  return list?.errors?.some((e) => e.code === 'warming') ?? false;
}

/** How often the list of open pull requests is read again: while its forge does not answer, and otherwise. */
const FORGE_DOWN_MS = 10_000;
const PULLS_MS = 60_000;
/** A cron that did not start is no event: the heads are asked for this often too, and sooner when they were not read. */
const HEADS_MS = 60_000;
const HEADS_AGAIN_MS = 30_000;
export const headsInterval = (status: string) => (status === 'error' ? HEADS_AGAIN_MS : HEADS_MS);

/**
 * How often the page of the open pull requests reads its list again besides
 * the rows its events name: a forge that answers again makes no event, and
 * there is none while the stream is down.
 */
export function pullsEvery(list: PullList | undefined): number {
  return warming(list) ? WARMING_MS : list?.errors?.length ? FORGE_DOWN_MS : PULLS_MS;
}

/** When a list was last read, the whole of it or a row alone, whose answer has the counts of all. */
export const pullsAt = (q: { data?: PullList; dataUpdatedAt: number }) =>
  Math.max(q.dataUpdatedAt, q.data?.live?.at ?? 0);

/**
 * How long until then: from the last read of the whole list, as each row put
 * in it starts the wait anew.
 */
export function pullsLeft({
  state,
}: {
  state: Pick<QueryState<PullList>, 'data' | 'dataUpdatedAt' | 'errorUpdatedAt'>;
}) {
  const last = Math.max(state.dataUpdatedAt, state.errorUpdatedAt);
  return Math.max(250, last + pullsEvery(state.data) - Date.now());
}

export const api = {
  pipelines: (query: PipelinesQuery, signal?: AbortSignal) =>
    get<PipelinePage>('api/v2/pipelines' + qs({ ...query }), signal),
  /** The pipeline of a repository by its number (one repo and number: that pipeline only). */
  pipelineByNumber: async (repo: string, number: number, signal?: AbortSignal): Promise<Pipeline | undefined> =>
    (await api.pipelines({ repo: [repo], number }, signal)).items.find((p) => p.number === number),
  pipeline: (id: number, signal?: AbortSignal) => get<PipelineSummary>(`api/v2/pipelines/${id}`, signal),
  whoami: (signal?: AbortSignal) => get<Whoami>('api/v2/whoami', signal),
  repos: (signal?: AbortSignal) => get<RepoList>('api/v2/repos', signal),
  repoStates: (query: { repo?: string[] }, signal?: AbortSignal) =>
    get<RepoStateList>('api/v2/repos/state' + qs({ ...query }), signal),
  explain: (stepId: number, signal?: AbortSignal) => get<ExplainResult>(`api/v2/steps/${stepId}/explain`, signal),
  logMeta: (stepId: number, signal?: AbortSignal) => get<LogMeta>(`api/v2/steps/${stepId}/log/meta`, signal),
  /** The tests of a step, as its log told them; status "all" lists every test that did not pass. */
  tests: (stepId: number, query: { status?: string; limit?: number }, signal?: AbortSignal) =>
    get<TestsPage>(`api/v2/steps/${stepId}/tests` + qs({ ...query }), signal),
  /** The tests of a pipeline's steps, summed, and those of a status. */
  pipelineTests: (pipelineId: number, query: { status?: string; limit?: number }, signal?: AbortSignal) =>
    get<TestsPage>(`api/v2/pipelines/${pipelineId}/tests` + qs({ ...query }), signal),
  /** The outputs of a pipeline's steps, of each attempt. */
  outputs: (pipelineId: number, signal?: AbortSignal) =>
    get<OutputsPage>(`api/v2/pipelines/${pipelineId}/outputs`, signal),
  /** An output with a page of its files. */
  output: (o: Output, query: { limit?: number; cursor?: string }, signal?: AbortSignal) =>
    get<OutputPage>(`api/v2/steps/${o.step_id}/outputs/${o.name}` + qs({ attempt: o.attempt, ...query }), signal),
  /** The runs of a test in the steps of the same name, up to the step, the newest first. */
  testHistory: (stepId: number, name: string, framework: string | undefined, limit: number, signal?: AbortSignal) =>
    get<TestHistory>(`api/v2/steps/${stepId}/tests/history` + qs({ name, framework, limit }), signal),
  log: (
    stepId: number,
    q: {
      from?: number;
      lines?: number;
      max_bytes?: number;
      grep?: string;
      regex?: string;
      ignore_case?: boolean;
      around?: string;
    },
    signal?: AbortSignal,
  ) => get<LogWindow>(`api/v2/steps/${stepId}/log` + qs(q), signal),
  /** Open pull requests with their head pipelines; author is a forge login, none = everybody's. */
  pulls: (query: PullsQuery, signal?: AbortSignal) => get<PullList>('api/v2/pulls' + qs({ ...query }), signal),
  /** One pull request: its commits, their attempts and the checks of each. */
  pull: (repo: string, number: number, signal?: AbortSignal) =>
    get<PullDetail>(`api/v2/pulls/${repo.split('/').map(encodeURIComponent).join('/')}/${number}`, signal),
  /** Who took part in the pull requests of the repositories in the last 90 days. */
  people: (query: { repo?: string[] }, signal?: AbortSignal) =>
    get<PeopleList>('api/v2/people' + qs({ ...query }), signal),
  /** The default branches and the crons of the repositories, with their last runs. */
  approvals: (query: { repo?: string[] }, signal?: AbortSignal) =>
    get<ApprovalList>('api/v2/approvals' + qs({ ...query }), signal),
  heads: (query: { repo?: string[] }, signal?: AbortSignal) => get<HeadList>('api/v2/heads' + qs({ ...query }), signal),
  /** What the pipelines of the repositories took, by whole days up to yesterday. */
  stats: (query: ReportQuery, signal?: AbortSignal) => get<StatsReport>('api/v2/stats' + qs({ ...query }), signal),
  /** The same of the steps of a workflow; repo is an id or a full name. */
  statsSteps: (repo: number, workflow: string, days: number, signal?: AbortSignal) =>
    get<StatsSteps>('api/v2/stats/steps' + qs({ repo, workflow, days }), signal),
  /** The steps that failed and passed on the same code, by whole days up to today. */
  flakes: (query: FlakesQuery, signal?: AbortSignal) => get<FlakesReport>('api/v2/flakes' + qs({ ...query }), signal),
  /** One of them, by its id there; its failures, a page at a time; and the task for an agent. */
  flakyStep: (id: number, days: StepDays, signal?: AbortSignal) =>
    get<FlakyStepReport>(`api/v2/flakes/steps/${id}` + qs({ ...days }), signal),
  flakeFailures: (id: number, query: StepDays & { day?: string; cursor?: string }, signal?: AbortSignal) =>
    get<FlakeFailurePage>(`api/v2/flakes/steps/${id}/failures` + qs({ ...query }), signal),
  flakyBrief: (id: number, days: StepDays, signal?: AbortSignal) =>
    get<FlakyStepBrief>(`api/v2/flakes/steps/${id}/brief` + qs({ ...days }), signal),
  /** 201: the new pipeline's summary. */
  restart: (id: number, req: RestartRequest, csrf: string | undefined, key: string) =>
    post<PipelineSummary>(`api/v2/pipelines/${id}/restart`, req, postHeaders(csrf, key)),
  /** 200: the pipeline's summary, canceled; 409 once it has finished. */
  cancel: (id: number, csrf: string | undefined) =>
    post<PipelineSummary>(`api/v2/pipelines/${id}/cancel`, {}, postHeaders(csrf)),
  /** 200: the pipeline's summary, approved or declined; 409 once somebody decided, or it does not wait any more. */
  decide: (id: number, decision: Decision, csrf: string | undefined) =>
    post<PipelineSummary>(`api/v2/pipelines/${id}/${decision}`, {}, postHeaders(csrf)),
};

/** What a pipeline that waits for an approval is answered. */
export type Decision = 'approve' | 'decline';

/**
 * The CSRF token to send with a POST: whoami is read once, lazily, right
 * before the first one, never before the page's content.
 */
export async function csrfOf(qc: QueryClient): Promise<string | undefined> {
  try {
    return (await qc.fetchQuery(q.whoami())).csrf || undefined;
  } catch {
    // no whoami: the POST goes without, and its answer says why it failed
    return undefined;
  }
}

/**
 * Sends a POST with the CSRF token. A 401 is what the server answers a stale
 * token with (the session was renewed since whoami was read): whoami is then
 * read again, and the POST sent once more if that gives another token.
 */
export async function withCsrf<T>(qc: QueryClient, send: (csrf: string | undefined) => Promise<T>): Promise<T> {
  const csrf = await csrfOf(qc);
  try {
    return await send(csrf);
  } catch (e) {
    if (!(e instanceof HttpError) || e.status !== 401) throw e;
    await qc.invalidateQueries({ queryKey: keys.whoami, refetchType: 'none' });
    const fresh = await csrfOf(qc);
    if (fresh === csrf) throw e;
    return send(fresh);
  }
}

export async function cancelPipeline(qc: QueryClient, id: number): Promise<PipelineSummary> {
  return withCsrf(qc, (csrf) => api.cancel(id, csrf));
}

export async function decidePipeline(qc: QueryClient, id: number, decision: Decision): Promise<PipelineSummary> {
  return withCsrf(qc, (csrf) => api.decide(id, decision, csrf));
}

/** Keeps the answer to an action, unless what is kept has later events in it. */
export function keepAnswer(qc: QueryClient, s: PipelineSummary) {
  qc.setQueryData<PipelineSummary>(keys.pipeline(s.id), (old) => (old && old.event_id > s.event_id ? old : s));
}

/** The query keys: every cache read and write goes through these. */
export const keys = {
  allPipelines: ['pipeline'] as const,
  allLists: ['pipelines'] as const,
  /** A list: its key holds the query (without the cursor), which the live layer reads to place new pipelines. */
  pipelines: (query: Omit<PipelinesQuery, 'cursor'>) => ['pipelines', query] as const,
  /** The id of a repository's pipeline by number. */
  pipelineId: (repo: string, number: number) => ['pipelineId', repo, number] as const,
  pipeline: (id: number) => ['pipeline', id] as const,
  whoami: ['whoami'] as const,
  repos: ['repos'] as const,
  repoStates: (repo: readonly string[]) => ['repoStates', repo] as const,
  explain: (stepId: number) => ['explain', stepId] as const,
  logMeta: (stepId: number) => ['logMeta', stepId] as const,
  tests: (stepId: number, status: string) => ['tests', stepId, status] as const,
  pipelineTests: (pipelineId: number) => ['pipeline-tests', pipelineId] as const,
  outputs: (pipelineId: number) => ['outputs', pipelineId] as const,
  outputFiles: (o: Pick<Output, 'step_id' | 'attempt' | 'name'>) =>
    ['outputFiles', o.step_id, o.attempt, o.name] as const,
  testHistory: (stepId: number, name: string, framework?: string) =>
    ['testHistory', stepId, name, framework ?? ''] as const,
  log: (stepId: number) => ['log', stepId] as const,
  logPage: (stepId: number, page: number) => ['log', stepId, page] as const,
  allPulls: ['pulls'] as const,
  pulls: (query: PullsQuery) => ['pulls', query] as const,
  allPull: ['pull'] as const,
  pull: (repo: string, number: number) => ['pull', repo, number] as const,
  people: (repo: readonly string[]) => ['people', repo] as const,
  allApprovals: ['approvals'] as const,
  approvals: (repo: readonly string[]) => ['approvals', repo] as const,
  allHeads: ['heads'] as const,
  heads: (repo: readonly string[]) => ['heads', repo] as const,
  stats: (query: ReportQuery) => ['stats', query] as const,
  statsSteps: (repo: number, workflow: string, days: number) => ['stats-steps', repo, workflow, days] as const,
  flakes: (query: FlakesQuery) => ['flakes', query] as const,
  flakyStep: (id: number, days: StepDays) => ['flaky-step', id, days] as const,
  flakeFailures: (id: number, days: StepDays, day?: string) => ['flaky-step', id, days, 'failures', day ?? ''] as const,
  flakyBrief: (id: number, days: StepDays) => ['flaky-step', id, days, 'brief'] as const,
  logAround: (stepId: number) => ['log', stepId, 'cause'] as const,
};

/**
 * The server's bounds of a log window (server/explain/window.go): at most
 * 500 lines, and max_bytes from 256 to 1 MiB. Larger asks are cut to them.
 */
export const WINDOW_MAX_LINES = 500;
export const WINDOW_MIN_BYTES = 256;
export const WINDOW_MAX_BYTES = 1 << 20;

export const LOG_PAGE = 200;
const PAGE_BYTES = 262_144;
/** A page cut short by max_bytes or the server's time limit is completed in at most this many asks. */
const MAX_PAGE_ASKS = 8;

/**
 * A page of LOG_PAGE lines from its first line. The server may stop a window
 * early (max_bytes, timeout); the page then goes on from next_from until it
 * has its lines or the log ends.
 */
export async function fetchLogPage(
  stepId: number,
  page: number,
  signal?: AbortSignal,
  fetchWindow: typeof api.log = api.log,
): Promise<LogWindow> {
  const first = page * LOG_PAGE + 1;
  let w = await fetchWindow(stepId, { from: first, lines: LOG_PAGE, max_bytes: PAGE_BYTES }, signal);
  const lines = w.lines.slice();
  for (let ask = 1; ask < MAX_PAGE_ASKS && !w.eof && w.next_from && lines.length < LOG_PAGE; ask++) {
    if (w.stopped_by === 'lines') break;
    w = await fetchWindow(stepId, { from: w.next_from, lines: LOG_PAGE - lines.length, max_bytes: PAGE_BYTES }, signal);
    lines.push(...w.lines);
  }
  return { ...w, lines };
}

/** The files of a page, the most the API gives. */
const FILES_PAGE = 1000;

/** All files of an output, by path. */
async function fetchOutputFiles(o: Output, signal?: AbortSignal): Promise<OutputFile[]> {
  const files: OutputFile[] = [];
  let cursor: string | undefined;
  do {
    const page = await api.output(o, { limit: FILES_PAGE, cursor }, signal);
    files.push(...page.files);
    cursor = page.next;
  } while (cursor);
  return files;
}

export const q = {
  /** A list, newest first, a page at a time (next_cursor). */
  pipelines: (query: Omit<PipelinesQuery, 'cursor'>) =>
    infiniteQueryOptions({
      queryKey: keys.pipelines(query),
      queryFn: ({ signal, pageParam }) =>
        api.pipelines({ limit: LIST_PAGE, ...query, cursor: pageParam || undefined }, signal),
      initialPageParam: '',
      getNextPageParam: (last: PipelinePage) => last.next_cursor || undefined,
      // the event stream keeps a list current; it is not read again on a revisit
      staleTime: 5 * 60_000,
    }),
  /** The id of a pipeline from its number: never changes. */
  pipelineId: (repo: string, number: number) =>
    queryOptions({
      queryKey: keys.pipelineId(repo, number),
      queryFn: async ({ signal }) => (await api.pipelineByNumber(repo, number, signal))?.id ?? null,
      staleTime: Infinity,
    }),
  whoami: () =>
    queryOptions({ queryKey: keys.whoami, queryFn: ({ signal }) => api.whoami(signal), staleTime: Infinity }),
  /** Whether the repositories are green; none given: the user's. */
  repoStates: (repo: readonly string[]) =>
    queryOptions({
      queryKey: keys.repoStates(repo),
      queryFn: ({ signal }) => api.repoStates({ repo: [...repo] }, signal),
      staleTime: 10_000,
      retry: false,
    }),
  /** The user's repositories, the one of the newest pipeline first: read again after a while, not on a revisit. */
  repos: () =>
    queryOptions({
      queryKey: keys.repos,
      queryFn: ({ signal }) => api.repos(signal),
      staleTime: 5 * 60_000,
    }),
  pipeline: (id: number) =>
    queryOptions({
      queryKey: keys.pipeline(id),
      queryFn: ({ signal }) => api.pipeline(id, signal),
      // the events of a workflow it took over are of the pipeline that runs it
      refetchInterval: (q) => (awaitsOthers(q.state.data) ? TAKEN_OVER_MS : false),
    }),
  explain: (stepId: number) =>
    queryOptions({
      queryKey: keys.explain(stepId),
      queryFn: ({ signal }) => api.explain(stepId, signal),
      staleTime: Infinity,
    }),
  /** The outputs of all steps of a pipeline. */
  outputs: (pipelineId: number) =>
    queryOptions({
      queryKey: keys.outputs(pipelineId),
      queryFn: ({ signal }) => api.outputs(pipelineId, signal),
      staleTime: 30_000,
    }),
  /** The files of an output that is kept: they do not change. */
  outputFiles: (o: Output) =>
    queryOptions({
      queryKey: keys.outputFiles(o),
      queryFn: ({ signal }) => fetchOutputFiles(o, signal),
      staleTime: Infinity,
    }),
  /** The meta of a running step's log is asked again every few seconds. */
  logMeta: (stepId: number, running = false) =>
    queryOptions({
      queryKey: keys.logMeta(stepId),
      queryFn: ({ signal }) => api.logMeta(stepId, signal),
      staleTime: running ? 0 : Infinity,
      refetchInterval: running ? 3000 : false,
    }),
  /**
   * Open pull requests: kept current by the event stream (each is read again a
   * moment after it or a pipeline of its head changes), not on a revisit. A
   * repository whose pull requests the server reads for the first time is
   * told as warming: asked again each second until it is not.
   */
  pulls: (query: PullsQuery) =>
    queryOptions({
      queryKey: keys.pulls(query),
      queryFn: ({ signal }) => api.pulls(query, signal),
      staleTime: 60_000,
      refetchInterval: (q) => (warming(q.state.data) ? pullsLeft(q) : false),
    }),
  pull: (repo: string, number: number) =>
    queryOptions({
      queryKey: keys.pull(repo, number),
      queryFn: ({ signal }) => api.pull(repo, number, signal),
      staleTime: 60_000,
    }),
  /**
   * Who there is changes in days, and somebody new comes with the pull request
   * they opened: read again only while the server still reads the history.
   */
  people: (repo: readonly string[]) =>
    queryOptions({
      queryKey: keys.people(repo),
      queryFn: ({ signal }) => api.people({ repo: [...repo] }, signal),
      staleTime: 10 * 60_000,
      refetchInterval: ({ state }) => (state.data?.errors?.length ? PULLS_MS : false),
    }),
  approvals: (repo: readonly string[]) =>
    queryOptions({
      queryKey: keys.approvals(repo),
      queryFn: ({ signal }) => api.approvals({ repo: [...repo] }, signal),
      staleTime: 60_000,
      // the forge is asked for the rights not known, which no event tells
      refetchInterval: ({ state }) => (state.data?.asking.length ? FORGE_DOWN_MS : HEADS_MS),
    }),
  heads: (repo: readonly string[]) =>
    queryOptions({
      queryKey: keys.heads(repo),
      queryFn: ({ signal }) => api.heads({ repo: [...repo] }, signal),
      staleTime: 60_000,
      refetchInterval: ({ state }) => headsInterval(state.status),
    }),
  stats: (query: ReportQuery) =>
    queryOptions({
      queryKey: keys.stats(query),
      queryFn: async ({ signal }): Promise<StatsReport> => statsAre.saw(await api.stats(query, signal)),
      staleTime: statsAre.hold,
      refetchInterval: statsAre.left,
      // a tab in the background does not read: once it is back, if it is time
      refetchOnWindowFocus: true,
      // another period or other repositories: the page stands as it was until they are in
      placeholderData: keepPreviousData,
    }),
  statsSteps: (repo: number, workflow: string, days: number) =>
    queryOptions({
      queryKey: keys.statsSteps(repo, workflow, days),
      queryFn: async ({ signal }): Promise<StatsSteps> =>
        statsAre.saw(await api.statsSteps(repo, workflow, days, signal)),
      staleTime: statsAre.hold,
      refetchInterval: statsAre.left,
      // a tab in the background does not read: once it is back, if it is time
      refetchOnWindowFocus: true,
    }),
  flakes: (query: FlakesQuery) =>
    queryOptions({
      queryKey: keys.flakes(query),
      queryFn: async ({ signal }): Promise<FlakesReport> => flakesAre.saw(await api.flakes(query, signal)),
      staleTime: flakesAre.hold,
      refetchInterval: flakesAre.left,
      refetchOnWindowFocus: true,
      // another filter: the page stands as it was until its answer is in
      placeholderData: keepPreviousData,
    }),
  flakyStep: (id: number, days: StepDays) =>
    queryOptions({
      queryKey: keys.flakyStep(id, days),
      queryFn: async ({ signal }): Promise<FlakyStepReport> => flakesAre.saw(await api.flakyStep(id, days, signal)),
      staleTime: flakesAre.hold,
      refetchInterval: flakesAre.left,
      refetchOnWindowFocus: true,
    }),
  /**
   * The failures of a step, the newest first, a page at a time. The pages are
   * of one list: once the step tells of others (its stamp), the first page is
   * read anew; by themselves they are not read again.
   */
  flakeFailures: (id: number, days: StepDays, day: string | undefined, stamp: string) =>
    infiniteQueryOptions({
      queryKey: [...keys.flakeFailures(id, days, day), stamp],
      queryFn: ({ signal, pageParam }) =>
        api.flakeFailures(id, { ...days, day, cursor: pageParam || undefined }, signal),
      initialPageParam: '',
      getNextPageParam: (last: FlakeFailurePage) => last.next_cursor || undefined,
      staleTime: Infinity,
    }),
  flakyBrief: (id: number, days: StepDays) =>
    queryOptions({
      queryKey: keys.flakyBrief(id, days),
      queryFn: ({ signal }) => api.flakyBrief(id, days, signal),
      // of the step as it is now: read when it is opened, and as the step changes
      staleTime: 0,
    }),
  /** The lines around the first cause of a step that ended; the end of its log when there is none. */
  logAround: (stepId: number) =>
    queryOptions({
      queryKey: keys.logAround(stepId),
      queryFn: ({ signal }) => api.log(stepId, { around: 'cause', lines: AROUND_CAUSE }, signal),
      staleTime: Infinity,
      retry: false,
    }),
  /** A page of the log: final once the step ended; a running step's last page still grows. */
  logPage: (stepId: number, page: number, running = false) =>
    queryOptions({
      queryKey: keys.logPage(stepId, page),
      queryFn: ({ signal }) => fetchLogPage(stepId, page, signal),
      staleTime: running ? 0 : Infinity,
      gcTime: 60_000,
    }),
};
