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

// A pipeline started by hand: what it would run, and its start. Apart from
// client.ts, which every page loads.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { get, post, postHeaders, q, withCsrf } from './client';
import { pipelineIdOf } from './resolve';
import type { BranchList, PipelineSummary, RunPreview, RunRequest } from './types';

/** A branch gets commits meanwhile: what it would run is asked again. */
const MOVED_MS = 60_000;

export const runQ = {
  branches: (repo: number) =>
    queryOptions({
      queryKey: ['branches', repo],
      queryFn: ({ signal }) => get<BranchList>(`api/v2/repos/${repo}/branches`, signal),
      staleTime: 60_000,
      retry: false,
    }),
  /** What a start now would run. Another value of a variable leaves the answer there until the next is in. */
  preview: (qc: QueryClient, repo: number, req: RunRequest) =>
    queryOptions({
      queryKey: ['run-preview', repo, req.branch ?? '', req],
      // aborted once the form asks for another: the server builds one at a time
      queryFn: ({ signal }) =>
        withCsrf(qc, (csrf) =>
          post<RunPreview>(`api/v2/repos/${repo}/pipelines/preview`, req, postHeaders(csrf), signal),
        ),
      staleTime: 10_000,
      gcTime: 60_000,
      refetchInterval: MOVED_MS,
      refetchOnWindowFocus: true,
      retry: false,
      placeholderData: (prev, was) => (was?.queryKey[2] === (req.branch ?? '') ? prev : undefined),
    }),
};

/** Who may push gets the values of the variables; the server may first have to ask the forge whether they may. */
const VALUES_AFTER_MS = [500, 1500];
export const valuesMissing = (p: PipelineSummary) => !!p.variable_names?.length && !p.variables;

/** The pipeline to repeat, null for none. */
export async function repeated(qc: QueryClient, repo: string, number: number): Promise<PipelineSummary | null> {
  const id = await pipelineIdOf(qc, repo, number);
  if (id === undefined) return null;
  let p = await qc.fetchQuery(q.pipeline(id));
  for (const ms of VALUES_AFTER_MS) {
    if (!valuesMissing(p)) break;
    await new Promise((done) => setTimeout(done, ms));
    p = await qc.fetchQuery({ ...q.pipeline(id), staleTime: 0 });
  }
  return p;
}

/** Starts it; the same key for the same start sent again, so that it starts once. */
export const startRun = (qc: QueryClient, repo: number, req: RunRequest, key: string) =>
  withCsrf(qc, (csrf) => post<PipelineSummary>(`api/v2/repos/${repo}/pipelines`, req, postHeaders(csrf, key)));
