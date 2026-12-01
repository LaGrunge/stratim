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
import { infiniteQueryOptions, queryOptions } from '@tanstack/react-query';
import { apiPath } from '../base';
import type {
  ApiError,
  ExplainResult,
  LogMeta,
  LogWindow,
  Pipeline,
  PipelinePage,
  PipelinesQuery,
  PipelineSummary,
  RepoList,
  Whoami,
} from './types';

export class HttpError extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(apiPath(path), {
    signal,
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
  });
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
  return (await res.json()) as T;
}

type Param = string | number | boolean | undefined | readonly string[];

/** A query string; an array is a repeated parameter (repo=a&repo=b). */
export function qs(params: Record<string, Param>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (Array.isArray(v)) for (const x of v) p.append(k, x);
    else if (v !== undefined && v !== '') p.set(k, String(v));
  }
  const s = p.toString();
  return s ? '?' + s : '';
}

/** Pipelines a page of the list asks for. */
export const LIST_PAGE = 40;

export const api = {
  pipelines: (query: PipelinesQuery, signal?: AbortSignal) =>
    get<PipelinePage>('api/v2/pipelines' + qs({ ...query }), signal),
  /** The pipeline of a repository by its number (one repo and number: that pipeline only). */
  pipelineByNumber: async (repo: string, number: number, signal?: AbortSignal): Promise<Pipeline | undefined> =>
    (await api.pipelines({ repo: [repo], number }, signal)).items.find((p) => p.number === number),
  pipeline: (id: number, signal?: AbortSignal) => get<PipelineSummary>(`api/v2/pipelines/${id}`, signal),
  whoami: (signal?: AbortSignal) => get<Whoami>('api/v2/whoami', signal),
  repos: (signal?: AbortSignal) => get<RepoList>('api/v2/repos', signal),
  explain: (stepId: number, signal?: AbortSignal) => get<ExplainResult>(`api/v2/steps/${stepId}/explain`, signal),
  logMeta: (stepId: number, signal?: AbortSignal) => get<LogMeta>(`api/v2/steps/${stepId}/log/meta`, signal),
  log: (
    stepId: number,
    q: { from?: number; lines?: number; max_bytes?: number; grep?: string; ignore_case?: boolean; around?: string },
    signal?: AbortSignal,
  ) => get<LogWindow>(`api/v2/steps/${stepId}/log` + qs(q), signal),
};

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
  explain: (stepId: number) => ['explain', stepId] as const,
  logMeta: (stepId: number) => ['logMeta', stepId] as const,
  log: (stepId: number) => ['log', stepId] as const,
  logPage: (stepId: number, page: number) => ['log', stepId, page] as const,
};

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
  /** The user's repositories, the one of the newest pipeline first: read again after a while, not on a revisit. */
  repos: () =>
    queryOptions({
      queryKey: keys.repos,
      queryFn: ({ signal }) => api.repos(signal),
      staleTime: 5 * 60_000,
    }),
  pipeline: (id: number) =>
    queryOptions({ queryKey: keys.pipeline(id), queryFn: ({ signal }) => api.pipeline(id, signal) }),
  explain: (stepId: number) =>
    queryOptions({
      queryKey: keys.explain(stepId),
      queryFn: ({ signal }) => api.explain(stepId, signal),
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
  /** A page of the log: final once the step ended; a running step's last page still grows. */
  logPage: (stepId: number, page: number, running = false) =>
    queryOptions({
      queryKey: keys.logPage(stepId, page),
      queryFn: ({ signal }) => fetchLogPage(stepId, page, signal),
      staleTime: running ? 0 : Infinity,
      gcTime: 60_000,
    }),
};
