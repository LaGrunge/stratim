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

// The settings of the repositories and of their organizations, for the
// fixture server: what each level sets, and what holds of it.
import { REPO_ID } from './data.ts';
import { STR_REPO } from './history.ts';
import type { SettingsPatch } from '../src/lib/api/types.ts';

/** Who asks: an admin of all, or one who reads; or what goes wrong: POST /__fixture/settings?mode=. */
/** asking: the forge tells the rights once the settings were read twice. */
export type SettingsMode = 'admin' | 'reader' | 'asking' | 'down' | 'refused';
let asked = 0;
let mode: SettingsMode = 'admin';
export const settingsMode = () => mode;

type Rule = 'required' | 'not_required';
interface Own {
  review?: Rule;
  timeout?: number;
}
/** By the id of an organization, and of a repository. */
let org = new Map<number, Own>();
let repo = new Map<number, Own>();

/** Whether an organization may have agents of its own. */
let orgAgents = true;

/** org, repo: what they set of the review from the start, timeout: of the repo; agents=0: only the server has any. */
export function setSettings(
  m: SettingsMode,
  given: { org?: string; repo?: string; timeout?: string; agents?: string } = {},
) {
  mode = m;
  asked = 0;
  orgAgents = given.agents !== '0';
  org = new Map(given.org ? [[1, { review: given.org as Rule }]] : []);
  repo = new Map([
    [REPO_ID, { review: given.repo as Rule | undefined, timeout: given.timeout ? Number(given.timeout) : undefined }],
  ]);
}

export const ORGS = [
  { id: 1, name: 'mariadb-corporation' },
  { id: 2, name: STR_REPO.split('/')[0]! },
];
export const orgOf = (fullName: string) => ORGS.find((o) => o.name === fullName.split('/')[0])!;

/** Of the sections, the one the page asks for. */
export const settingsSchema = () => ({
  sections: [
    { key: 'agents', title: 'Agents', levels: [...(orgAgents ? ['org'] : []), 'server'].map((level) => ({ level })) },
  ],
  settings: [],
});

export function orgList() {
  const rights = { admin: mode === 'admin', state: 'fresh' };
  return { items: ORGS.map((o) => ({ ...o, personal: o.id === 2, rights })) };
}

/** A setting as the server tells it. */
function setting(level: 'repo' | 'org', id: number, name: string, change: boolean, key: keyof Own, byDefault: unknown) {
  const own = (level === 'org' ? org : repo).get(id)?.[key];
  const above = level === 'repo' ? orgOf(name) : undefined;
  const ofOrg = above && org.get(above.id)?.[key];
  const from =
    own !== undefined
      ? { from: level, from_id: id, from_name: name }
      : ofOrg !== undefined
        ? { from: 'org', from_id: above!.id, from_name: above!.name }
        : { from: 'default' };
  const inherited = ofOrg ?? byDefault;
  return { value: own ?? inherited, ...from, own, inherited, can_change: change };
}

export function settingsOf(level: 'repo' | 'org', id: number, name: string) {
  const asking = mode === 'asking' && asked++ < 2;
  const can_change = mode !== 'reader' && !asking;
  const of = (key: keyof Own, byDefault: unknown) => setting(level, id, name, can_change, key, byDefault);
  return {
    level,
    id,
    name,
    can_change,
    rights_state: asking ? 'unknown' : 'fresh',
    settings: { review_before_merge: of('review', 'required'), timeout_minutes: of('timeout', 60) },
  };
}

export function changeSettings(level: 'repo' | 'org', id: number, settings: SettingsPatch) {
  const of = level === 'org' ? org : repo;
  if (settings.review_before_merge !== undefined)
    of.set(id, { ...of.get(id), review: (settings.review_before_merge as Rule | null) ?? undefined });
}
