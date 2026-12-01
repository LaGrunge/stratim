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

// The URL names a pipeline by its repository and number; API v2 reads one by
// id. A list in the cache knows it (the way in from the list costs no
// request); otherwise GET /api/v2/pipelines?repo=…&number=N tells it.
import type { InfiniteData, QueryClient } from '@tanstack/react-query';
import { keys, q } from './client';
import type { Pipeline, PipelinePage } from './types';

/** A pipeline of the cached lists, by repository and number. */
export function cachedPipeline(qc: QueryClient, repo: string, number: number): Pipeline | undefined {
  for (const [, data] of qc.getQueriesData<InfiniteData<PipelinePage>>({ queryKey: keys.allLists })) {
    for (const page of data?.pages ?? []) {
      const p = page.items.find((x) => x.number === number && x.repo === repo);
      if (p) return p;
    }
  }
  return undefined;
}

export async function pipelineIdOf(qc: QueryClient, repo: string, number: number): Promise<number | undefined> {
  const cached = cachedPipeline(qc, repo, number);
  if (cached) return cached.id;
  return (await qc.fetchQuery(q.pipelineId(repo, number))) ?? undefined;
}
