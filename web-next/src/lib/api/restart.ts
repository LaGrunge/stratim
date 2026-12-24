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
const slot = (id: number, failedOnly: boolean) => under(id) + (failedOnly ? 'failed' : 'all');

export const restartPipeline = (qc: QueryClient, id: number, failedOnly: boolean): Promise<PipelineSummary> =>
  sendOnce(qc, slot(id, failedOnly), (csrf, key) => api.restart(id, { failed_only: failedOnly }, csrf, key));

/** What to tell beside a restart: again, that it is sent again as it was, else that another choice is another one. */
export interface Lost {
  again: boolean;
  text: string;
}

/** A restart of the pipeline that got no answer, until its end is known; failedOnly is what the page offers now. */
export function useLost(id: number | undefined, failedOnly: boolean): Lost | undefined {
  const kept = useKept(id === undefined ? undefined : under(id));
  if (id === undefined || !kept.length) return undefined;
  const same = kept.find(([k]) => k === slot(id, failedOnly))?.[1];
  if (same)
    return {
      again: true,
      text: `It is not known whether it restarted. Press again: it starts once, even if this one came through.${same.why ? ' ' + same.why : ''}`,
    };
  return {
    again: false,
    text: `May make a second pipeline: the restart of ${failedOnly ? 'all workflows' : 'the failed ones'} got no answer.`,
  };
}
