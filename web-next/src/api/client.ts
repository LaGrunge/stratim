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
import { queryOptions } from '@tanstack/react-query';
import type { ApiError, ExplainResult, LogMeta, LogWindow, PipelinePage, PipelineSummary } from './types';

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
  const res = await fetch(path, { signal, headers: { Accept: 'application/json' }, credentials: 'same-origin' });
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

function qs(params: Record<string, string | number | boolean | undefined>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== '') p.set(k, String(v));
  }
  const s = p.toString();
  return s ? '?' + s : '';
}

export const api = {
  pipelines: (repo: string, signal?: AbortSignal, cursor?: string) =>
    get<PipelinePage>('/api/v2/pipelines' + qs({ repo, limit: 100, cursor }), signal),
  pipeline: (id: number, signal?: AbortSignal) => get<PipelineSummary>(`/api/v2/pipelines/${id}`, signal),
  explain: (stepId: number, signal?: AbortSignal) => get<ExplainResult>(`/api/v2/steps/${stepId}/explain`, signal),
  logMeta: (stepId: number, signal?: AbortSignal) => get<LogMeta>(`/api/v2/steps/${stepId}/log/meta`, signal),
  log: (
    stepId: number,
    q: { from?: number; lines?: number; max_bytes?: number; grep?: string; ignore_case?: boolean; around?: string },
    signal?: AbortSignal,
  ) => get<LogWindow>(`/api/v2/steps/${stepId}/log` + qs(q), signal),
};

/** The query keys: every cache read and write goes through these. */
export const keys = {
  allPipelines: ['pipeline'] as const,
  allLists: ['pipelines'] as const,
  pipelines: (repo: string) => ['pipelines', repo] as const,
  pipeline: (id: number) => ['pipeline', id] as const,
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
  pipelines: (repo: string) =>
    queryOptions({ queryKey: keys.pipelines(repo), queryFn: ({ signal }) => api.pipelines(repo, signal) }),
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
