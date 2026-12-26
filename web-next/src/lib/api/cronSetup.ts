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

// The crons of a repository as they are set up, what one would do, and the
// change of one: for its form. Apart from crons.ts, which the list reads.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { askAgain } from '../reason';
import { get, post, postHeaders, withCsrf } from './client';
import { forgetRun } from './cronActions';
import { cronsKey } from './crons';
import type { CronList, CronPreview, CronPreviewRequest, CronRequest, CronView } from './types';

/** A branch gets commits meanwhile: what it would start is asked again. */
const MOVED_MS = 60_000;

const path = (repo: number) => `api/v2/repos/${repo}/crons`;
const preview = (qc: QueryClient, repo: number, req: CronPreviewRequest, signal: AbortSignal) =>
  withCsrf(qc, (csrf) => post<CronPreview>(path(repo) + '/preview', req, postHeaders(csrf), signal), false);

export const setupQ = {
  // under the key of the list: what changes one changes the other
  list: (repo: number) =>
    queryOptions({
      queryKey: [...cronsKey(repo), 'setup'],
      queryFn: ({ signal }) => get<CronList>(path(repo), signal),
      staleTime: 10_000,
      retry: false,
      // somebody may have changed one meanwhile
      refetchOnWindowFocus: 'always',
    }),
  /** Its next runs, and what is wrong with its own fields: the forge is not asked. */
  schedule: (qc: QueryClient, repo: number, req: CronPreviewRequest) =>
    queryOptions({
      queryKey: ['cron-schedule', repo, req],
      // one the form no longer waits for is let go of: the server builds them one after another
      queryFn: ({ signal }) => preview(qc, repo, { ...req, schedule_only: true }, signal),
      staleTime: 30_000,
      gcTime: 60_000,
      ...askAgain,
      placeholderData: (prev) => prev,
    }),
  /** What a run would start now. Another branch has no answer till its own is there. */
  run: (qc: QueryClient, repo: number, req: CronPreviewRequest) =>
    queryOptions({
      queryKey: ['cron-run', repo, req.branch ?? '', req],
      queryFn: ({ signal }) => preview(qc, repo, req, signal),
      staleTime: 10_000,
      gcTime: 60_000,
      refetchInterval: MOVED_MS,
      refetchOnWindowFocus: true,
      ...askAgain,
      placeholderData: (prev, was) => (was?.queryKey[2] === (req.branch ?? '') ? prev : undefined),
    }),
};

/** Makes a cron, or changes what is given of one. */
export function saveCron(qc: QueryClient, repo: number, id: number | undefined, req: CronRequest): Promise<CronView> {
  // it is another run from here on, also if the answer to this is lost
  if (id !== undefined && Object.keys(req).length) forgetRun(id);
  return withCsrf(qc, (csrf) =>
    id === undefined
      ? post<CronView>(path(repo), req, postHeaders(csrf))
      : post<CronView>(`${path(repo)}/${id}`, req, postHeaders(csrf), undefined, 'PATCH'),
  );
}

/** Puts one that was saved among those read, till they are read again. */
export const keepCron = (qc: QueryClient, repo: number, c: CronView) =>
  qc.setQueryData(
    setupQ.list(repo).queryKey,
    (was) => was && { ...was, items: [...was.items.filter((x) => x.id !== c.id), c] },
  );
