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

// The agents of the settings: those of each level as API v2 tells them, without
// their tokens, and what a change of API v1 does.
import { FAR, ORGS, OTHER } from './settings.ts';

export type AgentsMode = 'few' | 'none' | 'down' | 'pools';
type Level = 'org' | 'server';

interface Stored {
  id: number;
  name: string;
  /** none: of the server */
  org?: number;
  /** the organization is of another forge */
  far?: boolean;
  no_schedule: boolean;
  filters: Record<string, string>;
  /** s ago */
  heard?: number;
  added: number;
  state?: 'outdated';
  pool?: string;
  shared?: boolean;
  platform?: string;
  backend?: string;
  version?: string;
  capacity: number;
  labels?: Record<string, string>;
  runs?: { repo: string; pipeline: number; workflow: string }[];
  /** and in repositories the user does not see */
  hidden?: number;
}

const DAY = 86_400;
const ES = 'mariadb-corporation/mariadb-columnstore-engine';
const RUNS = { platform: 'linux/amd64', backend: 'docker', version: '4.7.0' };
const of = (id: number, name: string, more: Partial<Stored> = {}): Stored => ({
  id,
  name,
  no_schedule: false,
  filters: {},
  heard: 4,
  added: 40 * DAY,
  capacity: 2,
  ...RUNS,
  ...more,
});
const run = (workflow: string, pipeline = 4524) => ({ repo: ES, pipeline, workflow });

let mode: AgentsMode = 'few';
let all: Stored[] = [];
let only = new Map<number, boolean>();
let last = 100;

const FEW = (): Stored[] => [
  of(1, 'build-01', {
    capacity: 4,
    labels: { disk: 'fast' },
    runs: [run('ubuntu26.04-amd64'), run('rocky9-amd64')],
    hidden: 1,
  }),
  of(2, 'build-02', { capacity: 4, labels: { disk: 'fast' } }),
  of(3, 'sign-01', { heard: 3 * 3600 + 300, capacity: 1, filters: { '!sign': 'yes' } }),
  of(4, 'old-arm', { no_schedule: true, platform: 'linux/arm64', runs: [run('rocky9-arm64', 4519)] }),
  of(5, 'spare', {
    heard: undefined,
    added: 300,
    capacity: 0,
    platform: undefined,
    backend: undefined,
    version: undefined,
  }),
  of(6, 'ip-10-0-4-17.internal', { shared: true, filters: { zone: 'b' } }),
  of(11, 'x86-spot', { org: 1, no_schedule: true }),
  of(12, 'arm-lab', { org: 1, platform: 'linux/arm64', capacity: 3, runs: [run('rocky9-arm64')] }),
  of(13, 'mac-mini', { org: 1, platform: 'darwin/arm64', backend: 'local', version: '4.6.2', state: 'outdated' }),
];
const SUFFIX = 'k3f9 p0wz a81c m4tt q7rs v2xe b6nh'.split(' ');
const POOL = (): Stored[] =>
  SUFFIX.map((s, i) =>
    of(20 + i, `pool-1-agent-${s}`, {
      pool: '1',
      added: 1800 - i * 200,
      capacity: 2,
      ...(i < 4 && { runs: [run('packaging', 4520 + i)] }),
      ...(i === 5 && { no_schedule: true }),
      ...(i === 6 && { heard: undefined, added: 40, capacity: 0, platform: undefined, version: undefined }),
    }),
  );

/** gone: an id; silent, busy, idle: likewise; renamed: id=name; only: id of an organization;
 * other: one of an organization the user is not in; far: one of another forge's; matrix, off: an id; labels: id=zone. */
export function setAgents(to?: AgentsMode, given: Record<string, string> = {}) {
  if (to) {
    mode = to;
    only = new Map();
    last = 100;
    all = to === 'none' ? [] : to === 'pools' ? [...FEW(), ...POOL()] : FEW();
  }
  const one = (key: string) => all.find((a) => a.id === Number(given[key]?.split('=')[0]));
  if (given.gone) all = all.filter((a) => a !== one('gone'));
  if (given.silent) one('silent')!.heard = 7200;
  if (given.heard) Object.assign(one('heard')!, { heard: 1, capacity: 2, ...RUNS });
  if (given.busy) one('busy')!.runs = [run('packaging')];
  if (given.idle) Object.assign(one('idle')!, { runs: undefined, hidden: undefined });
  if (given.renamed) one('renamed')!.name = given.renamed.split('=')[1]!;
  if (given.other) all.push(of(30, 'laptop', { org: OTHER.id }));
  if (given.far) all.push(of(31, 'attic', { org: FAR.id, far: true }));
  // two of a matrix, which have one name
  if (given.matrix) one('matrix')!.runs = [run('tests'), run('tests')];
  if (given.labels) one('labels')!.filters = { zone: given.labels.split('=')[1]! };
  if (given.off) one('off')!.no_schedule = true;
  if (given.only) only.set(Number(given.only), true);
}

const nameOf = (org: number) => [...ORGS, OTHER, FAR].find((o) => o.id === org)?.name ?? '';
const ownOf = (level: Level, id: number) => all.filter((a) => level === 'server' || a.org === id);

export function agentsV2(level: Level, id: number) {
  const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString();
  return {
    items: ownOf(level, id).map((a) => ({
      id: a.id,
      name: a.name,
      ...(a.org && { org: { id: a.org, name: nameOf(a.org), other_forge: a.far, forge_id: a.far ? FAR.forge_id : 1 } }),
      state: a.state ?? (a.heard === undefined ? (a.added > 900 ? 'never' : 'new') : a.heard > 60 ? 'silent' : 'here'),
      turned_off: a.no_schedule,
      ...(a.heard !== undefined && { last_contact_at: ago(a.heard) }),
      created_at: ago(a.added),
      pool: a.pool,
      shared_token: a.shared,
      platform: a.platform,
      backend: a.backend,
      version: a.version,
      capacity: a.capacity,
      labels: a.labels ?? {},
      filters: a.filters,
      running: (a.runs?.length ?? 0) + (a.hidden ?? 0),
      runs: (a.runs ?? []).map((r, i) => ({ id: `${a.id}-${i}`, ...r })),
    })),
  };
}

/** What no page, address or store of the browser may have but when it is asked for. */
export const tokenOf = (id: number) => `FIXTURE-TOKEN-OF-${id}`;

const v1 = (a: Stored) => ({
  id: a.id,
  name: a.name,
  no_schedule: a.no_schedule,
  filters: a.filters,
  owner_id: a.org ? 1 : -1,
  org_id: a.org ?? -1,
  token: tokenOf(a.id),
});

export function agentsApi(
  method: string,
  level: Level,
  org: number,
  id: number | undefined,
  asked: Record<string, unknown>,
): { status: number; body?: unknown } {
  if (mode === 'down') return { status: 500, body: 'the store does not answer' };
  const is = ownOf(level, org).find((a) => a.id === id);
  const { name = '', no_schedule = false, filters = {} } = asked as Partial<Stored>;
  if (method === 'POST') {
    const one = of(++last, name, { no_schedule, filters, added: 1, heard: undefined, capacity: 0 });
    Object.assign(one, { platform: undefined, backend: undefined, version: undefined });
    if (level === 'org') one.org = org;
    all.push(one);
    return { status: 200, body: v1(one) };
  }
  if (id === undefined) return { status: 200, body: ownOf(level, org).map(v1) };
  if (!is) return { status: 404, body: '' };
  if (method === 'DELETE') {
    if (is.runs?.length || is.hidden) return { status: 409, body: 'Agent has running tasks' };
    all = all.filter((a) => a !== is);
    return { status: 204 };
  }
  // it takes all three at once
  if (method === 'PATCH') Object.assign(is, { name, no_schedule, filters });
  return { status: 200, body: v1(is) };
}

/** An organization of API v1: whether its pipelines take its own agents only. */
export function orgApi(method: string, id: number, asked: Record<string, unknown>) {
  if (mode === 'down') return { status: 500, body: 'the store does not answer' };
  if (method === 'PATCH') only.set(id, asked.require_org_agents === true);
  return { status: 200, body: { id, name: nameOf(id), require_org_agents: only.get(id) ?? false } };
}

export const agentsDown = () => mode === 'down';

setAgents('few');
