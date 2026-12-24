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

// What the menus of a pipeline and of a step ask the server for.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { get, HttpError, keys, post, postHeaders, withCsrf } from './client';
import type { PipelineConfig, PipelineSummary, Status } from './types';

/**
 * The config a pipeline ran with. Till it has ended there may be files still to
 * come, and errors, whose lines are told with them: with the status or the
 * errors of the summary it is read anew. After that it is kept.
 */
export const configQuery = (p: Pick<PipelineSummary, 'id' | 'status' | 'errors'>) =>
  queryOptions({
    queryKey: [...keys.config(p.id), p.status, (p.errors ?? []).map((e) => [e.file, e.field])],
    queryFn: ({ signal }) => get<PipelineConfig>(`api/v2/pipelines/${p.id}/config`, signal),
    staleTime: ({ state }) => (ended(p.status) && state.data?.files.length ? Infinity : 0),
    // what was read stays while it is read anew, but not that of another pipeline
    placeholderData: (was) => (was?.pipeline_id === p.id ? was : undefined),
  });

const ended = (status: Status) => !['created', 'blocked', 'pending', 'running'].includes(status);

/** Puts what waits of the pipeline first in the queue: how many workflows that are, 0 when nothing of it waits. */
export async function putFirst(qc: QueryClient, id: number): Promise<number> {
  const send = (csrf: string | undefined) =>
    post<{ moved: number }>(`api/v2/pipelines/${id}/prioritize`, {}, postHeaders(csrf));
  const moved = await withCsrf(qc, send).then(
    (a) => a.moved,
    (e: unknown) => {
      if (e instanceof HttpError && e.status === 409) return 0;
      throw e;
    },
  );
  // why it waits, or that it does, is another now, and no event may tell of it
  void qc.invalidateQueries({ queryKey: keys.pipeline(id), exact: true });
  return moved;
}
