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

// The crons of a repository as its settings have them, for who may push. This
// API answers errors in plain text.
import { queryOptions } from '@tanstack/react-query';
import { apiPath } from '../base';
import { HttpError } from './client';

export interface Cron {
  id: number;
  name: string;
  schedule: string;
  timezone: string;
  enabled: boolean;
  /** of a file of the repository: only turned off and on here */
  managed: boolean;
}

/** The server gives no more at once. */
const PAGE = 50;
/** Who may not push, or is not signed in: they are told the rows of Main only. */
const REFUSED = [401, 403, 404];

export const cronPath = (repoId: number, cron?: number) =>
  apiPath(`api/repos/${repoId}/cron${cron === undefined ? '' : `/${cron}`}`);

/** The answer; undefined when it is empty (204). */
export async function askCrons<T>(url: string, init?: RequestInit): Promise<T | undefined> {
  const res = await fetch(url, { headers: { Accept: 'application/json' }, credentials: 'same-origin', ...init });
  if (!res.ok) throw new HttpError(res.status, 'http_' + res.status, (await res.text()).trim());
  return res.status === 204 ? undefined : ((await res.json()) as T);
}

/** All crons of a repository; null for who may not push. */
export async function readCrons(repoId: number, signal?: AbortSignal): Promise<Cron[] | null> {
  const all: Cron[] = [];
  try {
    for (let page = 1; ; page++) {
      const some = (await askCrons<Cron[]>(`${cronPath(repoId)}?page=${page}&perPage=${PAGE}`, { signal })) ?? [];
      all.push(...some);
      if (some.length < PAGE) return all;
    }
  } catch (e) {
    if (e instanceof HttpError && REFUSED.includes(e.status)) return null;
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
