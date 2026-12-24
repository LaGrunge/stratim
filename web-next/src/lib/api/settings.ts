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

// The settings of a repository and of an organization: read and changed here
// alone. Apart from client.ts: only the pages of the settings need them.
import { queryOptions, type QueryClient } from '@tanstack/react-query';
import { get, keys, post, postHeaders, withCsrf } from './client';
import type { LevelSettings, OrgList, RepoList, SettingsPatch, SettingsSchema } from './types';

/** Who sets: a repository, or an organization for all of its own. */
export type SetsAt = 'repo' | 'org';

const path = (at: SetsAt, id: number) => `api/v2/${at}s/${id}/settings`;
const all = ['settings'] as const;

/** The most repositories an answer has. */
export const MOST_REPOS = 200;

export const settingsQ = {
  of: (at: SetsAt, id: number) =>
    queryOptions({
      queryKey: [...all, at, id],
      queryFn: ({ signal }) => get<LevelSettings>(path(at, id), signal),
      // the forge is asked for the rights as the settings are read: seldom, when it does not answer
      refetchInterval: ({ state: { data, dataUpdateCount } }) =>
        !data || data.rights_state === 'fresh' ? false : dataUpdateCount < 5 ? 3_000 : 30_000,
    }),
  /** What there is to set on this server. */
  schema: () =>
    queryOptions({
      queryKey: ['settings-schema'],
      queryFn: ({ signal }) => get<SettingsSchema>('api/v2/settings/schema', signal),
      staleTime: Infinity,
      retry: false,
    }),
  orgs: () =>
    queryOptions({
      queryKey: ['orgs'],
      queryFn: ({ signal }) => get<OrgList>('api/v2/orgs', signal),
      staleTime: 5 * 60_000,
    }),
  /** All repositories of the user: the lists take the newest of them. */
  repos: () =>
    queryOptions({
      queryKey: [...keys.repos, MOST_REPOS],
      queryFn: ({ signal }) => get<RepoList>(`api/v2/repos?limit=${MOST_REPOS}`, signal),
      staleTime: 5 * 60_000,
    }),
};

/** Changes what is given; null: inherited again. */
export async function changeSettings(qc: QueryClient, at: SetsAt, id: number, patch: SettingsPatch) {
  const now = await withCsrf(qc, (csrf) =>
    post<LevelSettings>(path(at, id), { settings: patch }, postHeaders(csrf), undefined, 'PATCH'),
  );
  const { queryKey } = settingsQ.of(at, id);
  // a read that began before would bring back what was
  await qc.cancelQueries({ queryKey });
  qc.setQueryData(queryKey, now);
  // what the repositories inherit, and what their pull requests wait for
  void qc.invalidateQueries({ queryKey: all, predicate: (q) => q.queryKey[1] !== at });
  void qc.invalidateQueries({ queryKey: keys.allPulls });
  void qc.invalidateQueries({ queryKey: keys.allPull });
}
