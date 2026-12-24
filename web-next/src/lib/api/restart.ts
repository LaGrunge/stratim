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

// A restart that is made once, however often its button is pressed until an answer comes.
import type { QueryClient } from '@tanstack/react-query';
import { api } from './client';
import { sendOnce, useKept } from './kept';
import type { PipelineSummary } from './types';

const under = (id: number) => `restart/${id}/`;
/** What a restart runs: all of the pipeline, or its failed workflows, from their failed steps or from the start. */
export type Way = 'all' | 'failed' | 'start';
const wayOf = (failedOnly: boolean): Way => (failedOnly ? 'failed' : 'all');
const slot = (id: number, way: Way) => under(id) + way;

/** plan: the key of the plan of the failed steps that was looked at; the restart does that one or nothing. */
export const restartAs = (qc: QueryClient, id: number, way: Way, plan?: string): Promise<PipelineSummary> =>
  sendOnce(
    qc,
    slot(id, way),
    (csrf, key, note) =>
      api.restart(
        id,
        {
          failed_only: way !== 'all',
          ...(way === 'start' && { from_start: true }),
          ...(note?.plan && { plan_key: note.plan }),
        },
        csrf,
        key,
      ),
    { note: plan ? { plan } : undefined },
  );

export const restartPipeline = (qc: QueryClient, id: number, failedOnly: boolean): Promise<PipelineSummary> =>
  restartAs(qc, id, wayOf(failedOnly));

const OF: Record<Way, string> = {
  all: 'all workflows',
  failed: 'the failed ones',
  start: 'the failed ones from the start',
};

/** What to tell beside a restart: again, that it is sent again as it was, else that another choice is another one. */
export interface Lost {
  again: boolean;
  /** the restart that got no answer */
  way: Way;
  text: string;
}

/** A restart of the pipeline that got no answer, until its end is known; failedOnly is what the page offers now. */
export function useLost(id: number | undefined, failedOnly: boolean): Lost | undefined {
  const kept = useKept(id === undefined ? undefined : under(id));
  if (id === undefined || !kept.length) return undefined;
  const same = kept.find(([k]) => k === slot(id, wayOf(failedOnly)))?.[1];
  if (same)
    return {
      again: true,
      way: wayOf(failedOnly),
      text: `It is not known whether it restarted. Press again: it starts once, even if this one came through.${same.why ? ' ' + same.why : ''}`,
    };
  const way = kept.at(-1)![0].slice(under(id).length) as Way;
  return {
    again: false,
    way,
    text: `May make a second pipeline: the restart of ${OF[way]} got no answer.`,
  };
}
