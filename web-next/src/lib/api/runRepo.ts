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
import { q } from './client';
import { repositoryQ } from './repository';
import type { Repo, RepoList } from './types';

export type RunRepo = Pick<Repo, 'id' | 'full_name'> & Partial<Repo>;

/** The repository of the address: one read lately, else any the user may read; an error when there is none. */
async function repoOf(qc: QueryClient, name: string): Promise<RunRepo> {
  for (const { queryKey, staleTime } of [q.allRepos(), q.repos()]) {
    const list = qc.getQueryState<RepoList>(queryKey);
    // an old one, as of the last visit, may have other rights
    if (!list?.data || list.isInvalidated || Date.now() - list.dataUpdatedAt >= (staleTime as number)) continue;
    const known = list.data.items.find((r) => r.full_name === name);
    if (known) return known;
  }
  // by itself: a page does not wait for a list, which may be long
  return (await qc.ensureQueryData(repositoryQ(name))) as RunRepo;
}

export const runRepoQ = (qc: QueryClient, name: string) =>
  queryOptions({
    queryKey: ['run-repo', name],
    queryFn: () => repoOf(qc, name),
    staleTime: Infinity,
    retry: false,
  });
