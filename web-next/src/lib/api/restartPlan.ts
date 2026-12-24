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

// The plan of a restart from what failed. Apart from client.ts: only the page of a pipeline that failed asks for it.
import { queryOptions } from '@tanstack/react-query';
import { askAgain } from '../reason';
import { didFail } from '../model/actions';
import { get } from './client';
import type { PipelineSummary, RestartPlan } from './types';

type Planned = Pick<PipelineSummary, 'id' | 'workflows' | 'reused'>;

/**
 * Of the workflows that did not pass until now, its own and those it took over, and those
 * a cancel kept from starting too: with one more it is another plan.
 */
export const planKey = (p: Planned) =>
  [
    'restart-plan',
    p.id,
    [
      ...p.workflows.map((w) => [w.id, w.status] as const),
      ...(p.reused ?? []).map((r) => [r.workflow_id, r.status] as const),
    ]
      .flatMap(([id, status]) => (didFail(status) || status === 'skipped' || status === 'canceled' ? [id] : []))
      .join(),
  ] as const;

export const planQ = (p: Planned) =>
  queryOptions({
    queryKey: planKey(p),
    queryFn: ({ signal }) => get<RestartPlan>(`api/v2/pipelines/${p.id}/restart-plan`, signal),
    // the server reads the config for it, one at a time; a restart is refused if it does not hold any more
    staleTime: 300_000,
    // the server makes one plan after another: busy (429), or its forge away, it is asked again, ever later
    retry: (failures, error) =>
      askAgain.retry(failures, error) ||
      (failures < 4 && [429, 503, 504].includes((error as { status?: number }).status ?? 0)),
    retryDelay: (failures) => 3_000 * 2 ** failures,
  });
