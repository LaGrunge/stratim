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

// Where the settings are, as the router's Link and navigate take it. None of a
// section leads to all of them; a setting is brought into view.
import { repoParams } from './model/pipelines';
import type { Level } from './model/settings';

/** In the address of the agents of an organization: whether it takes others too. */
export const ONLY = 'only';

export const repoSettingsLink = (repo: string, section?: string, setting?: string) => ({
  to: '/r/$owner/$repo/settings/{-$section}' as const,
  params: { ...repoParams(repo), section },
  hash: setting,
});

/** In the address of an organization of another forge than the user's: the id of that. */
export interface OrgSearch {
  forge?: number;
}
export function validateOrgSearch({ forge }: Record<string, unknown>): OrgSearch {
  const id = Number(forge);
  return Number.isInteger(id) && id > 0 ? { forge: id } : {};
}

/** forge: the id of its forge, when it is another than the user's. */
export const orgSettingsLink = (org: string, section?: string, setting?: string, forge?: number) => ({
  to: '/o/$org/settings/{-$section}' as const,
  params: { org, section },
  hash: setting,
  search: (forge ? { forge } : {}) as OrgSearch,
});

export const ownSettingsLink = (level: 'you' | 'server', section?: string, setting?: string) => ({
  to: '/settings/$level/{-$section}' as const,
  params: { level, section },
  hash: setting,
});

/** name: of the repository, or of the organization whose page is open: it stays that of its forge. */
export const settingsLink = (level: Level, name: string, section?: string, setting?: string) =>
  level === 'repo'
    ? repoSettingsLink(name, section, setting)
    : level === 'org'
      ? { ...orgSettingsLink(name, section, setting), search: ({ forge }: OrgSearch) => ({ forge }) }
      : ownSettingsLink(level, section, setting);

/** The address of the place that is open beside the list of them (components/places), '' when none is. */
export const beside = { at: '' };
/** Whether "Settings" leads nowhere else: a place is open, and nobody is on the way from it to another page. */
export const isBeside = () => beside.at === location.pathname;
