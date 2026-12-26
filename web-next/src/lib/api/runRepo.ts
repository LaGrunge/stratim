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

// The repository of the form that starts a pipeline: its route asks for it
// before the form is there, so apart from run.ts.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { api, q } from './client';
import type { Repo } from './types';

export type RunRepo = Pick<Repo, 'id' | 'full_name'> & Partial<Repo>;

/** The repository of the address: of the user's, else any they may read; an error when there is none. */
async function repoOf(qc: QueryClient, name: string, signal?: AbortSignal): Promise<RunRepo> {
  // the longer list, where the page reads that one anyway
  const list = qc.getQueryState(q.allRepos().queryKey) ? q.allRepos() : q.repos();
  const mine = await qc.fetchQuery(list as ReturnType<typeof q.repos>).catch(() => undefined);
  const known = mine?.items.find((r) => r.full_name === name);
  if (known) return known;
  const { items } = await api.repoStates({ repo: [name] }, signal);
  return { id: items[0]!.repo_id, full_name: name };
}

export const runRepoQ = (qc: QueryClient, name: string) =>
  queryOptions({
    queryKey: ['run-repo', name],
    queryFn: ({ signal }) => repoOf(qc, name, signal),
    staleTime: Infinity,
    retry: false,
  });
