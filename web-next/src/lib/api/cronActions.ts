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

// What is done with a cron from the list: run, turned off and on, deleted.
import type { QueryClient } from '@tanstack/react-query';
import { isUnknown } from '../reason';
import { HttpError, keys, postHeaders, withCsrf } from './client';
import { askCrons, cronPath, cronsKey, type Cron } from './crons';
import { forget, sendOnce, useKept } from './kept';
import type { HeadList } from './types';

const send = <T>(qc: QueryClient, method: string, url: string, body?: unknown) =>
  withCsrf(qc, (csrf) =>
    askCrons<T>(url, {
      method,
      headers: postHeaders(csrf),
      body: body === undefined ? undefined : JSON.stringify(body),
    }),
  );

/** API v1 gives no codes: its 500 tells that nothing started, and any later one is of a proxy, or of a start not known. */
const unknownRun = (e: unknown, again?: boolean) =>
  isUnknown(e instanceof HttpError && e.status === 500 ? new HttpError(500, 'internal', e.message) : e, again);

/** The run of a cron that is kept, see useKept. */
const runOf = (cron: number) => `cron/${cron}/`;
/** The cron is another now, or its run without an answer is let go of: a run of it is a new one. */
export const forgetRun = (cron: number) => forget(runOf(cron));
/** What to tell of a run of the cron that got no answer, until its end is known. */
export function useRunLost(cron: number | undefined): string | undefined {
  const s = useKept(cron === undefined ? undefined : runOf(cron))[0]?.[1];
  return s && runLost(s.why);
}

/** Runs it now: the number of its pipeline, none when no workflow runs on it. */
export const runCron = async (qc: QueryClient, repoId: number, cron: number): Promise<number | undefined> =>
  (
    await sendOnce(
      qc,
      runOf(cron),
      (csrf, key) =>
        askCrons<{ number: number }>(cronPath(repoId, cron), { method: 'POST', headers: postHeaders(csrf, key) }),
      { unknown: unknownRun },
    )
  )?.number;

export const enableCron = (qc: QueryClient, repoId: number, cron: number, enabled: boolean) =>
  send<Cron>(qc, 'PATCH', cronPath(repoId, cron), { enabled });

export const deleteCron = (qc: QueryClient, repoId: number, cron: number) => send(qc, 'DELETE', cronPath(repoId, cron));

/** Takes one that is gone out of what was read, before it is read again. */
export function dropCron(qc: QueryClient, repoId: number, name: string): void {
  qc.setQueriesData<HeadList>(
    { queryKey: keys.allHeads },
    (was) =>
      was && { ...was, items: was.items.filter((h) => h.kind !== 'cron' || h.repo_id !== repoId || h.name !== name) },
  );
  qc.setQueryData<Cron[] | null>(cronsKey(repoId), (was) => was?.filter((c) => c.name !== name) ?? was);
}

export type CronAction = 'run' | 'turn on' | 'turn off' | 'delete';

/** Whether the refusal tells that what the page shows is of before: rights lost, a cron deleted or changed. */
export const isStale = (e: unknown) => e instanceof HttpError && [401, 403, 404, 409].includes(e.status);
export const isGone = (e: unknown) => e instanceof HttpError && e.status === 404;

const runLost = (why = 'No answer came.') =>
  `It is not known whether it started. ${why} If it did, it is among its runs; run again now, it starts no second one. Close this to make the next run a new one.`;

/** Why an action was not done, as a sentence. */
export function cronError(action: CronAction, repo: string, e: unknown): string {
  const does = action.startsWith('turn') ? action.replace('turn', 'turn it') : `${action} it`;
  if (!(e instanceof HttpError)) return `Could not reach the server to ${does}. Check the connection and try again.`;
  switch (e.status) {
    case 401:
      return `Sign in to ${does}.`;
    case 403:
      return `To ${does} you need push access to ${repo}.`;
    case 404:
      return 'It is gone: somebody has deleted it.';
    default:
      return `Could not ${does}: ${e.message || 'the server answered ' + e.status}`.replace(/\.?$/, '.');
  }
}
