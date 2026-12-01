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
  pipelines: (repo: string, signal?: AbortSignal) =>
    get<PipelinePage>('/api/v2/pipelines' + qs({ repo, limit: 100 }), signal),
  pipeline: (id: number, signal?: AbortSignal) => get<PipelineSummary>(`/api/v2/pipelines/${id}`, signal),
  explain: (stepId: number, signal?: AbortSignal) => get<ExplainResult>(`/api/v2/steps/${stepId}/explain`, signal),
  logMeta: (stepId: number, signal?: AbortSignal) => get<LogMeta>(`/api/v2/steps/${stepId}/log/meta`, signal),
  log: (
    stepId: number,
    q: { from?: number; lines?: number; max_bytes?: number; grep?: string; ignore_case?: boolean; around?: string },
    signal?: AbortSignal,
  ) => get<LogWindow>(`/api/v2/steps/${stepId}/log` + qs(q), signal),
};

export const LOG_PAGE = 200;

export const q = {
  pipelines: (repo: string) =>
    queryOptions({ queryKey: ['pipelines', repo], queryFn: ({ signal }) => api.pipelines(repo, signal) }),
  pipeline: (id: number) =>
    queryOptions({ queryKey: ['pipeline', id], queryFn: ({ signal }) => api.pipeline(id, signal) }),
  explain: (stepId: number) =>
    queryOptions({
      queryKey: ['explain', stepId],
      queryFn: ({ signal }) => api.explain(stepId, signal),
      staleTime: Infinity,
    }),
  logMeta: (stepId: number) =>
    queryOptions({ queryKey: ['logMeta', stepId], queryFn: ({ signal }) => api.logMeta(stepId, signal) }),
  /** A page of LOG_PAGE lines; pages of a finished step never change. */
  logPage: (stepId: number, page: number) =>
    queryOptions({
      queryKey: ['log', stepId, page],
      queryFn: ({ signal }) =>
        api.log(stepId, { from: page * LOG_PAGE + 1, lines: LOG_PAGE, max_bytes: 262144 }, signal),
      staleTime: Infinity,
      gcTime: 60_000,
    }),
};
