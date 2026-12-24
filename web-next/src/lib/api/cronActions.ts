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
import { APP_BASE } from '../base';
import { HttpError, keys, postHeaders, withCsrf } from './client';
import { askCrons, cronPath, cronsKey, type Cron } from './crons';
import type { HeadList } from './types';

const send = <T>(qc: QueryClient, method: string, url: string, body?: unknown) =>
  withCsrf(qc, (csrf) =>
    askCrons<T>(url, {
      method,
      headers: postHeaders(csrf),
      body: body === undefined ? undefined : JSON.stringify(body),
    }),
  );

/** Runs it now: the number of its pipeline, none when no workflow runs on it. */
export const runCron = async (qc: QueryClient, repoId: number, cron: number): Promise<number | undefined> =>
  (await send<{ number: number }>(qc, 'POST', cronPath(repoId, cron)))?.number;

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

/** Where crons are made and edited till this page does: the old UI. */
export const cronsFormUrl = (repoId: number) => `${APP_BASE}legacy/repos/${repoId}/settings/crons`;

export type CronAction = 'run' | 'turn on' | 'turn off' | 'delete';

/** Whether the refusal tells that what the page shows is of before: rights lost, a cron deleted or changed. */
export const isStale = (e: unknown) => e instanceof HttpError && [401, 403, 404, 409].includes(e.status);
export const isGone = (e: unknown) => e instanceof HttpError && e.status === 404;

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
