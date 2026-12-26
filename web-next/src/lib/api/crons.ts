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

// The crons of a repository as its settings have them, for who may push.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { apiPath } from '../base';
import { signedOut } from '../signedOut';
import { HttpError, keys } from './client';
import { allV1 } from './v1';

export interface Cron {
  id: number;
  name: string;
  schedule: string;
  timezone: string;
  enabled: boolean;
  /** of a file of the repository: only turned off and on here */
  managed: boolean;
}

/** Who may not push, or is not signed in: they are told the rows of Main only. */
const REFUSED = [401, 403, 404];

export const cronPath = (repoId: number, cron?: number) =>
  apiPath(`api/repos/${repoId}/cron${cron === undefined ? '' : `/${cron}`}`);

/** All crons of a repository; null for who may not push. */
export async function readCrons(repoId: number, signal?: AbortSignal): Promise<Cron[] | null> {
  try {
    return await allV1<Cron>(cronPath(repoId), signal);
  } catch (e) {
    // what was read stays while the page does
    if (e instanceof HttpError && !signedOut() && REFUSED.includes(e.status)) return null;
    throw e;
  }
}

export const cronsKey = (repoId: number) => ['crons', repoId] as const;

export const cronsQuery = (repoId: number) =>
  queryOptions({
    queryKey: cronsKey(repoId),
    queryFn: ({ signal }) => readCrons(repoId, signal),
    staleTime: 60_000,
  });

/** Something was done with one: whatever tells of them is read again, also what the list of places does. */
export const rereadCrons = (qc: QueryClient, repoId?: number) =>
  Promise.all(
    [keys.allHeads, ['repoStates'], ...(repoId === undefined ? [] : [cronsKey(repoId)])].map((queryKey) =>
      qc.invalidateQueries({ queryKey }),
    ),
  );
