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
import { api, get, idempotencyKey, post, postHeaders, q, withCsrf } from './client';
import type { BranchList, PipelineSummary, Repo, RunPreview, RunRequest } from './types';

export type RunRepo = Pick<Repo, 'id' | 'full_name'> & Partial<Repo>;

/** A branch gets commits meanwhile: what it would run is asked again. */
const MOVED_MS = 60_000;

/** The repository of the address: of the user's, else any they may read; an error when there is none. */
async function repoOf(qc: QueryClient, name: string, signal?: AbortSignal): Promise<RunRepo> {
  const mine = await qc.fetchQuery(q.repos()).catch(() => undefined);
  const known = mine?.items.find((r) => r.full_name === name);
  if (known) return known;
  const { items } = await api.repoStates({ repo: [name] }, signal);
  return { id: items[0]!.repo_id, full_name: name };
}

export const runQ = {
  repo: (qc: QueryClient, name: string) =>
    queryOptions({
      queryKey: ['run-repo', name],
      queryFn: ({ signal }) => repoOf(qc, name, signal),
      staleTime: Infinity,
      retry: false,
    }),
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
      queryFn: () =>
        withCsrf(qc, (csrf) => post<RunPreview>(`api/v2/repos/${repo}/pipelines/preview`, req, postHeaders(csrf))),
      staleTime: 10_000,
      gcTime: 60_000,
      refetchInterval: MOVED_MS,
      refetchOnWindowFocus: true,
      retry: false,
      placeholderData: (prev, was) => (was?.queryKey[2] === (req.branch ?? '') ? prev : undefined),
    }),
};

/** Starts it; the same key for the same start sent again, so that it starts once. */
export const startRun = (qc: QueryClient, repo: number, req: RunRequest, key: string) =>
  withCsrf(qc, (csrf) => post<PipelineSummary>(`api/v2/repos/${repo}/pipelines`, req, postHeaders(csrf, key)));

export { idempotencyKey };
