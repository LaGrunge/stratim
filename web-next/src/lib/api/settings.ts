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

// The settings of a repository and of an organization, as they are read. Apart
// from client.ts: only the pages of the settings need them.
import { queryOptions } from '@tanstack/react-query';
import { apiPath } from '../base';
import { get, HttpError, keys } from './client';
import type { SettingsOverrides } from './generated';
import type { LevelSettings, Org, OrgList, RepoList, SettingsSchema } from './types';

/** Who sets: a repository, or an organization for all of its own. */
export type SetsAt = 'repo' | 'org';

export const settingsPath = (at: SetsAt, id: number) => `api/v2/${at}s/${id}/settings`;
/** The key of all of them. */
export const allSettings = ['settings'] as const;

/** The most repositories an answer has. */
export const MOST_REPOS = 200;

export const settingsQ = {
  of: (at: SetsAt, id: number) =>
    queryOptions({
      queryKey: [...allSettings, at, id],
      queryFn: ({ signal }) => get<LevelSettings>(settingsPath(at, id), signal),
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
  /** Which repositories of an organization set their own. */
  overrides: (org: number) =>
    queryOptions({
      queryKey: [...allSettings, 'overrides', org],
      queryFn: ({ signal }) => get<SettingsOverrides>(settingsPath('org', org) + '/overrides', signal),
    }),
  /** What the extensions check with that a request is of this server. */
  publicKey: () =>
    queryOptions({
      queryKey: ['public-key'],
      queryFn: async ({ signal }) => {
        const res = await fetch(apiPath('api/signature/public-key'), { signal, credentials: 'same-origin' });
        if (!res.ok) throw new HttpError(res.status, 'http_' + res.status, res.statusText);
        return res.text();
      },
      staleTime: Infinity,
    }),
  orgs: () =>
    queryOptions({
      queryKey: ['orgs'],
      queryFn: ({ signal }) => get<OrgList>('api/v2/orgs', signal),
      staleTime: 5 * 60_000,
    }),
  /** Any of them by its name, for an admin of the server; forge: the id of another than theirs. */
  org: (name: string, forge?: number) =>
    queryOptions({
      queryKey: ['orgs', name, forge],
      queryFn: ({ signal }) =>
        get<Org>(`api/orgs/lookup/${encodeURIComponent(name)}${forge ? `?forge_id=${forge}` : ''}`, signal),
      staleTime: 5 * 60_000,
      retry: false,
    }),
  /** All repositories of the user: the lists take the newest of them. */
  repos: () =>
    queryOptions({
      queryKey: [...keys.repos, MOST_REPOS],
      queryFn: ({ signal }) => get<RepoList>(`api/v2/repos?limit=${MOST_REPOS}`, signal),
      staleTime: 5 * 60_000,
    }),
};
