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

// The URL names a pipeline by its number; API v2 reads one by id. Until the
// server can look a number up, the repository's pipeline list maps one to
// the other.
import type { QueryClient } from '@tanstack/react-query';
import { api, q } from './client';
import type { PipelinePage } from './types';

/** Pages of the list followed past the cached first one before giving up. */
export const MAX_LOOKUP_PAGES = 5;

export interface ListReads {
  /** The first page, read again (it is cached under the list's key). */
  fresh: () => Promise<PipelinePage>;
  /** A further page. */
  next: (cursor: string) => Promise<PipelinePage>;
}

export async function pipelineIdOf(
  qc: QueryClient,
  repo: string,
  number: number,
  reads: ListReads = {
    fresh: () => qc.fetchQuery({ ...q.pipelines(repo), staleTime: 0 }),
    next: (cursor) => api.pipelines(repo, undefined, cursor),
  },
): Promise<number | undefined> {
  // the cached list first: the way in from the list costs no request
  const cached = qc.getQueryData<PipelinePage>(q.pipelines(repo).queryKey);
  let found = cached?.items.find((p) => p.number === number);
  if (found) return found.id;
  // a pipeline newer than the cached list, or no list yet: read it
  let page = await reads.fresh();
  found = page.items.find((p) => p.number === number);
  // an older one: follow the pages, a few at most
  for (let i = 0; !found && page.next_cursor && i < MAX_LOOKUP_PAGES; i++) {
    page = await reads.next(page.next_cursor);
    found = page.items.find((p) => p.number === number);
  }
  return found?.id;
}
