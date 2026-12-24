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

// What Stats and Flakes read of one workflow or step, once it is looked at.
// The reports themselves are in client.ts, and so are all keys.
import { infiniteQueryOptions, queryOptions } from '@tanstack/react-query';
import { get, keys, qs, type StepDays } from './client';
import type { FlakeFailurePage, FlakyStepBrief, StatsSteps } from './generated';
import { statsAre } from './statsHold';

/** What the runs took, of the steps of a workflow; repo is an id or a full name. */
const readStatsSteps = (repo: number, workflow: string, days: number, signal?: AbortSignal) =>
  get<StatsSteps>('api/v2/stats/steps' + qs({ repo, workflow, days }), signal);
const readFlakeFailures = (id: number, query: StepDays & { day?: string; cursor?: string }, signal?: AbortSignal) =>
  get<FlakeFailurePage>(`api/v2/flakes/steps/${id}/failures` + qs({ ...query }), signal);
const readFlakyBrief = (id: number, days: StepDays, signal?: AbortSignal) =>
  get<FlakyStepBrief>(`api/v2/flakes/steps/${id}/brief` + qs({ ...days }), signal);

export const reportsQ = {
  statsSteps: (repo: number, workflow: string, days: number) =>
    queryOptions({
      queryKey: keys.statsSteps(repo, workflow, days),
      queryFn: async ({ signal }): Promise<StatsSteps> =>
        statsAre.saw(await readStatsSteps(repo, workflow, days, signal)),
      staleTime: statsAre.hold,
      refetchInterval: statsAre.left,
      // a tab in the background does not read: once it is back, if it is time
      refetchOnWindowFocus: true,
    }),
  /**
   * The failures of a step, the newest first, a page at a time. The pages are
   * of one list: once the step tells of others (its stamp), the first page is
   * read anew; by themselves they are not read again.
   */
  flakeFailures: (id: number, days: StepDays, day: string | undefined, stamp: string) =>
    infiniteQueryOptions({
      queryKey: [...keys.flakeFailures(id, days, day), stamp],
      queryFn: ({ signal, pageParam }) =>
        readFlakeFailures(id, { ...days, day, cursor: pageParam || undefined }, signal),
      initialPageParam: '',
      getNextPageParam: (last: FlakeFailurePage) => last.next_cursor || undefined,
      staleTime: Infinity,
    }),
  flakyBrief: (id: number, days: StepDays) =>
    queryOptions({
      queryKey: keys.flakyBrief(id, days),
      queryFn: ({ signal }) => readFlakyBrief(id, days, signal),
      // of the step as it is now: read when it is opened, and as the step changes
      staleTime: 0,
    }),
};
