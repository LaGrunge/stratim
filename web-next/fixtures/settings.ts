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
// fixture server: what each level sets, and what holds of it, by the registry
// of the server (settings-schema.json, written by a test of server/model).
import schema from './settings-schema.json' with { type: 'json' };
import { REPO_ID } from './data.ts';
import { ME, REPOS, STR_REPO } from './history.ts';
import type { SettingsPatch, Tracker } from '../src/lib/api/types.ts';

/** Who asks: an admin of all, one of the repositories alone (repo-admin), or one who reads; or what goes
 * wrong: POST /__fixture/settings?mode=. asking: the forge tells the rights once the settings were read
 * twice; other: somebody else sets the same just before the first change. */
export type SettingsMode = 'admin' | 'repo-admin' | 'writer' | 'reader' | 'asking' | 'down' | 'refused' | 'other';
type Level = 'repo' | 'org';
type Values = Record<string, unknown>;
interface Changed {
  at: string;
  by: string;
}

let asked = 0;
let mode: SettingsMode = 'admin';
export const settingsMode = () => mode;
/** Whether the server lets organizations have their own. */
export const mayHaveAgents = () => orgAgents;
export const isServerAdmin = () => !['reader', 'repo-admin'].includes(mode);

const TRACKERS = 'trackers';
const JIRA = { url: 'https://jira.example.com/browse/{key}' };
const COLLEAGUE = 'bob';
const DAY = 86_400_000;

/** What the levels set themselves by the key, who did, and how many changes there were: by the level and its id. */
let own: Record<Level, Map<number, Values>>;
let changed: Map<string, Changed>;
let changes: Map<string, number>;

/** Whether an organization may have agents of its own. */
let orgAgents = true;

const valuesOf = (level: Level, id: number): Values => own[level].get(id) ?? {};
const trackersOf = (level: Level, id: number) => (valuesOf(level, id)[TRACKERS] ?? {}) as Record<string, Tracker>;

function set(level: Level, id: number, key: string, value: unknown, by = ME, at = Date.now()) {
  const values = { ...valuesOf(level, id) };
  if (value === null || value === undefined) delete values[key];
  else values[key] = value;
  own[level].set(id, values);
  changed.set(`${level}/${id}/${key}`, { at: new Date(at).toISOString(), by });
  changes.set(`${level}/${id}`, (changes.get(`${level}/${id}`) ?? 0) + 1);
}

/** org, repo: what they set of the review from the start, timeout: of the repo; agents=0: only the server has any;
 * trackers=mixed: of both, one of each kind; own={"repo":{"2":{key: value}},"org":{…}}: the others, by the id. */
export function setSettings(
  m: SettingsMode,
  given: { org?: string; repo?: string; timeout?: string; agents?: string; trackers?: string; own?: string } = {},
) {
  mode = m;
  asked = 0;
  orgAgents = given.agents !== '0';
  own = { repo: new Map(), org: new Map() };
  changed = new Map();
  changes = new Map();
  const before = (level: Level, id: number, key: string, value: unknown) =>
    set(level, id, key, value, COLLEAGUE, Date.now() - 3 * DAY);
  if (given.org) before('org', 1, 'review_before_merge', given.org);
  if (given.repo) before('repo', REPO_ID, 'review_before_merge', given.repo);
  if (given.timeout) before('repo', REPO_ID, 'timeout_minutes', Number(given.timeout));
  if (given.trackers === 'mixed') {
    before('org', 1, TRACKERS, { MCOL: JIRA, MDEV: JIRA, TEST: JIRA });
    before('repo', REPO_ID, TRACKERS, {
      MDEV: { url: 'https://tickets.example.com/issue/{key}' },
      TEST: { off: true },
    });
  }
  const others = JSON.parse(given.own ?? '{}') as Partial<Record<Level, Record<string, Values>>>;
  for (const level of ['repo', 'org'] as const)
    for (const [id, values] of Object.entries(others[level] ?? {}))
      for (const [key, value] of Object.entries(values)) before(level, Number(id), key, value);
}

export const ORGS = [
  { id: 1, name: 'mariadb-corporation' },
  { id: 2, name: STR_REPO.split('/')[0]! },
];
/** One's own of somebody else: only an admin of the server opens it. */
export const OTHER = { id: 3, name: 'somebody' };
/** Of another forge, with the name of one of this. */
export const FAR = { id: 9, name: ORGS[0]!.name, forge_id: 2 };
export const orgOf = (fullName: string) => ORGS.find((o) => o.name === fullName.split('/')[0])!;

/** Repositories that have settings and nothing else here, for an organization with many. */
const MORE = ['buildbot', 'charts', 'connector-c', 'connector-j', 'docs', 'images', 'mcp', 'operator', 'tools', 'web'];
const NAMES = new Map([
  ...Object.entries(REPOS).map(([name, id]) => [id, name] as const),
  ...MORE.map((name, i) => [901 + i, `${ORGS[0]!.name}/${name}`] as const),
]);
export const settingsName = (level: Level, id: number) =>
  level === 'repo' ? NAMES.get(id) : [...ORGS, OTHER, FAR].find((o) => o.id === id)?.name;

export const settingsSchema = () => ({
  ...schema,
  sections: schema.sections.map((s) =>
    s.key === 'agents' && !orgAgents ? { ...s, levels: s.levels.filter((l) => l.level === 'server') } : s,
  ),
});

export function orgList() {
  const rights = { admin: mode === 'admin', state: 'fresh' };
  return { items: ORGS.map((o) => ({ ...o, personal: o.id === 2, rights })) };
}

type Spec = (typeof schema.settings)[number];
const atOf = (spec: Spec, level: Level) => spec.levels.find((l) => l.level === level);
/** Whether who asks has the right. */
const has = (right: string, asking: boolean) =>
  right === 'read' || (right === 'server_admin' ? isServerAdmin() : mode !== 'reader' && !asking);

/** A setting as the server tells it. */
function setting(level: Level, id: number, name: string, spec: Spec, asking: boolean) {
  const { key } = spec;
  const above = level === 'repo' && atOf(spec, 'org') ? orgOf(name) : undefined;
  const is = valuesOf(level, id)[key];
  const ofOrg = above && valuesOf('org', above.id)[key];
  const from =
    is !== undefined
      ? { from: level, from_id: id, from_name: name }
      : ofOrg !== undefined
        ? { from: 'org', from_id: above!.id, from_name: above!.name }
        : { from: 'default' };
  // on the forge of the fixtures every repository is public
  const inherited = ofOrg ?? (key === 'visibility' ? 'public' : 'default' in spec ? spec.default : undefined);
  const can_change = has(atOf(spec, level)!.change, asking);
  return {
    value: is ?? inherited,
    ...from,
    own: is,
    inherited,
    can_change,
    changed: changed.get(`${level}/${id}/${key}`),
  };
}

/** The trackers of both, each as a setting is told. */
function trackers(level: Level, id: number, name: string, can_change: boolean) {
  const ownT = trackersOf(level, id);
  const above = level === 'repo' ? orgOf(name) : undefined;
  const orgT = above ? trackersOf('org', above.id) : {};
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

const versionOf = (level: Level, id: number) => String(changes.get(`${level}/${id}`) ?? 0);

export function settingsOf(level: Level, id: number, name: string) {
  const asking = mode === 'asking' && asked++ < 2;
  const can_change = has('admin', asking);
  return {
    level,
    id,
    name,
    can_change,
    rights_state: asking ? 'unknown' : 'fresh',
    version: versionOf(level, id),
    settings: Object.fromEntries(
      schema.settings.flatMap((spec) => {
        const at = atOf(spec, level);
        if (!at || !has(at.see, asking)) return [];
        const { key } = spec;
        return [
          [key, key === TRACKERS ? trackers(level, id, name, can_change) : setting(level, id, name, spec, asking)],
        ];
      }),
    ),
  };
}

/** Which repositories of the organization set their own. */
export function overridesOf(org: number) {
  const repos = [...NAMES].filter(([, name]) => orgOf(name).id === org).sort(([, a], [, b]) => a.localeCompare(b));
  const settings = schema.settings.flatMap((spec) => {
    const at = atOf(spec, 'repo');
    if (spec.key === TRACKERS || !at || !atOf(spec, 'org') || !has(at.see, false)) return [];
    const set = repos.flatMap(([id, name]) => {
      const value = valuesOf('repo', id)[spec.key];
      const by = changed.get(`repo/${id}/${spec.key}`);
      return value === undefined
        ? []
        : [{ repo_id: id, repo: name, value, can_change: has(at.change, false), changed: by }];
    });
    return [[spec.key, { repos: repos.length, own: set }]];
  });
  return { settings: Object.fromEntries(settings) as Record<string, unknown> };
}

/** More than a year is a mistake, whoever sets it. */
const MOST_MINUTES = 365 * 24 * 60;

/** What the server says to a value it does not take. */
function fault(spec: Spec, value: unknown): string | undefined {
  if (value === null) return undefined;
  if (spec.type === 'minutes' && !(Number.isInteger(value) && Number(value) > 0 && Number(value) <= MOST_MINUTES))
    return `want whole minutes, 1 to ${MOST_MINUTES}, or null to inherit it`;
  if (spec.key.endsWith('.url') && value !== '' && !/^https?:\/\/[^/]+/.test(String(value)))
    return 'want an http or https address';
  return undefined;
}

/** What is wrong with the change; none: it is made, unless it is only tried. */
export function changeSettings(
  level: Level,
  id: number,
  { settings, version, dry_run }: { settings?: SettingsPatch; version?: string; dry_run?: boolean },
): { status: number; code: string; message: string } | undefined {
  const bad = (message: string) => ({ status: 400, code: 'bad_request', message });
  const patch = Object.entries(settings ?? {});
  const trackers = { ...trackersOf(level, id) };
  for (const [key, to] of patch) {
    const spec = schema.settings.find((f) => f.key === key);
    const at = spec && atOf(spec, level);
    if (!at) return bad(`${key}: no such setting here`);
    if (!has(at.change, false))
      return { status: 403, code: 'forbidden', message: `${key}: only an admin of the server changes it` };
    if (key !== TRACKERS) {
      const wrong = fault(spec, to);
      if (wrong) return bad(`${key}: ${wrong}`);
      const { max = Infinity } = spec as { max?: number };
      if (spec.type === 'minutes' && Number(to) > max && !isServerAdmin()) {
        const message = `${key}: you may not change it to more than ${max}: only an admin of the server may`;
        return { status: 403, code: 'forbidden', message };
      }
      continue;
    }
    for (const [prefix, tracker] of Object.entries((to ?? {}) as Record<string, Tracker | null>)) {
      if (/^\w+:\/\/[^/]*[{}]/.test(tracker?.url ?? ''))
        return bad(`trackers: ${prefix}: url: want the ticket after the host, not in it`);
      if (tracker) trackers[prefix] = tracker;
      else delete trackers[prefix];
    }
  }
  if (dry_run) return undefined;
  if (mode === 'other') {
    mode = 'admin';
    for (const [key, to] of patch) set(level, id, key, elseThan(key, to), COLLEAGUE);
  }
  if (version !== undefined && version !== versionOf(level, id))
    return { status: 409, code: 'conflict', message: 'the settings were changed meanwhile' };
  for (const [key, to] of patch) set(level, id, key, key === TRACKERS ? trackers : to);
  return undefined;
}

/** A value of the setting that is not the one given. */
function elseThan(key: string, value: unknown): unknown {
  const spec = schema.settings.find((f) => f.key === key)!;
  if (typeof value === 'boolean') return !value;
  if (spec.type === 'minutes') return Number(value) + 5;
  const other = 'options' in spec ? spec.options?.find((o) => o.value !== value)?.value : undefined;
  return spec.type === 'one_of' ? other : spec.type === 'text' ? '.ci/' : [];
}

/** The key the extensions check the requests with. */
export const PUBLIC_KEY = `-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAGb9ECWmEzf6FQbrBZ9w7lshQhqowtrbLDFw4rXAxZuE=
-----END PUBLIC KEY-----
`;

setSettings('admin');
