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
import type { SettingsPatch, Tracker } from '../src/lib/api/types.ts';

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
  trackers?: Record<string, Tracker>;
}
const JIRA = { url: 'https://jira.example.com/browse/{key}' };
/** By the id of an organization, and of a repository. */
let org = new Map<number, Own>();
let repo = new Map<number, Own>();

/** Whether an organization may have agents of its own. */
let orgAgents = true;

/** org, repo: what they set of the review from the start, timeout: of the repo; agents=0: only the server has any;
 * trackers=mixed: of both, one of each kind. */
export function setSettings(
  m: SettingsMode,
  given: { org?: string; repo?: string; timeout?: string; agents?: string; trackers?: string } = {},
) {
  mode = m;
  asked = 0;
  orgAgents = given.agents !== '0';
  org = new Map(given.org ? [[1, { review: given.org as Rule }]] : []);
  repo = new Map([
    [REPO_ID, { review: given.repo as Rule | undefined, timeout: given.timeout ? Number(given.timeout) : undefined }],
  ]);
  if (given.trackers !== 'mixed') return;
  org.set(1, { ...org.get(1), trackers: { MCOL: JIRA, MDEV: JIRA, TEST: JIRA } });
  repo.set(REPO_ID, {
    ...repo.get(REPO_ID),
    trackers: { MDEV: { url: 'https://tickets.example.com/issue/{key}' }, TEST: { off: true } },
  });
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

/** The trackers of both, each as a setting is told. */
function trackers(level: 'repo' | 'org', id: number, name: string, can_change: boolean) {
  const ownT = (level === 'org' ? org : repo).get(id)?.trackers ?? {};
  const above = level === 'repo' ? orgOf(name) : undefined;
  const orgT = (above && org.get(above.id)?.trackers) ?? {};
  const entries = Object.fromEntries(
    Object.keys({ ...orgT, ...ownT }).map((prefix) => {
      const who = ownT[prefix]
        ? { from: level, from_id: id, from_name: name }
        : { from: 'org', from_id: above!.id, from_name: above!.name };
      const is = { value: ownT[prefix] ?? orgT[prefix], ...who, own: ownT[prefix], can_change };
      return [prefix, { ...is, inherited: orgT[prefix]?.off ? undefined : orgT[prefix] }];
    }),
  );
  return { can_change, ...(Object.keys(entries).length ? { entries } : {}) };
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
    settings: {
      review_before_merge: of('review', 'required'),
      timeout_minutes: of('timeout', 60),
      trackers: trackers(level, id, name, can_change),
    },
  };
}

/** What is wrong with the change; none: it is made. */
export function changeSettings(level: 'repo' | 'org', id: number, settings: SettingsPatch): string | undefined {
  const of = level === 'org' ? org : repo;
  const trackers = { ...of.get(id)?.trackers };
  for (const [prefix, to] of Object.entries((settings.trackers ?? {}) as Record<string, Tracker | null>)) {
    if (/^\w+:\/\/[^/]*[{}]/.test(to?.url ?? ''))
      return `trackers: ${prefix}: url: want the ticket after the host, not in it`;
    if (to) trackers[prefix] = to;
    else delete trackers[prefix];
  }
  of.set(id, { ...of.get(id), trackers });
  if (settings.review_before_merge !== undefined)
    of.set(id, { ...of.get(id), review: (settings.review_before_merge as Rule | null) ?? undefined });
}
