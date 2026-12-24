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
import { get, keys, post, postHeaders, withCsrf } from './client';
import type { PipelineConfig } from './types';

/** The config a pipeline ran with: it never changes. */
export const configQuery = (id: number) =>
  queryOptions({
    queryKey: keys.config(id),
    queryFn: ({ signal }) => get<PipelineConfig>(`api/v2/pipelines/${id}/config`, signal),
    staleTime: Infinity,
  });

/** Puts what waits of the pipeline first in the queue: how many workflows that are. */
export const putFirst = async (qc: QueryClient, id: number): Promise<number> =>
  (await withCsrf(qc, (csrf) => post<{ moved: number }>(`api/v2/pipelines/${id}/prioritize`, {}, postHeaders(csrf))))
    .moved;
