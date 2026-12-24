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

// The crons of the fixture: the few that headList has, or the many of a big
// repository, with what goes wrong with them (GET /api/v2/heads), and the
// settings of them (/api/repos/{id}/cron). Runs under plain Node: erasable
// TypeScript only.
import type { HeadList, HeadView, RunCell } from '../src/lib/api/types';
import { REPO, REPO_ID } from './data.ts';

/** many: 20 of all kinds; none; reader: many, for who may not push; down: many, whose settings cannot be read. */
export type CronsMode = 'few' | 'many' | 'none' | 'reader' | 'down';

interface Made {
  id: number;
  name: string;
  schedule: string;
  minutes: number;
  /** of its last runs, the newest first: r red, f flaky, u running, . green */
  runs: string;
  enabled: boolean;
  timezone: string;
  branch?: string;
  missed?: 'branch' | 'filtered' | 'forge';
  /** its red runs did not fail the same */
  differs?: boolean;
  /** pipelines started by hand */
  more: number[];
}

const HOUR = 3_600_000;
const MANY: [string, string, number, string, Partial<Made>?][] = [
  ['mtr/tsan', '30 2 * * *', 96, 'rrrrrr'],
  ['release-10.11', '0 21 * * *', 52, '', { branch: '10.11', missed: 'branch' }],
  ['old-branches', '0 7 * * 1', 0, '', { missed: 'filtered' }],
  ['fuzz-parser', '0 */6 * * *', 38, 'u'],
  ['mirror/hourly', '15 * * * *', 2, ''],
  ['release-11.4', '0 22 * * *', 55, '..r', { branch: '11.4' }],
  ['release-11.8', '0 23 * * *', 58, '', { branch: '11.8' }],
  ['warm-cache', '45 0 * * *', 14, ''],
  ['mtr/nightly', '0 1 * * *', 72, '.f...r'],
  ['mtr/asan', '0 2 * * *', 88, ''],
  ['mtr/ubsan', '0 3 * * *', 84, 'r'],
  ['cleanup-packages', '0 7 * * *', 3, ''],
  ['packages/nightly', '0 9 * * *', 41, ''],
  ['perf/nightly', '30 9 * * *', 63, ''],
  ['coverity/weekly', '0 5 * * 6', 47, ''],
  ['bench/weekly', '0 6 * * 0', 118, ''],
  ['docs/weekly', '0 8 * * 1', 6, ''],
  ['ask-reviews', '0 10 * * 1-5', 1, '', { timezone: 'Europe/Berlin' }],
  ['licenses/monthly', '0 6 1 * *', 4, ''],
  ['mtr/valgrind', '0 4 * * *', 190, '', { enabled: false }],
];

let mode: CronsMode = 'few';
let made: Made[] = [];

/** What happened to one of them since, by its name: its last runs are red, its last one is green, it did not start, somebody deleted it. */
export interface CronsChange {
  red?: string;
  green?: string;
  missed?: string;
  gone?: string;
}

export function setCrons(to: CronsMode, change: CronsChange = {}): void {
  if (!Object.keys(change).length || to !== mode) {
    mode = to;
    made = MANY.map(([name, schedule, minutes, runs, more], i) => ({
      id: 101 + i,
      name,
      schedule,
      minutes,
      runs,
      enabled: true,
      timezone: 'UTC',
      more: [],
      ...more,
    }));
  }
  for (const c of made) {
    if (c.name === change.red) c.runs = 'rrrr' + c.runs;
    if (c.name === change.green) [c.missed, c.runs] = [undefined, '.' + c.runs];
    if (c.name === change.missed) c.missed = 'forge';
  }
  made = made.filter((c) => c.name !== change.gone);
}

const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

function has(field: string, v: number): boolean {
  if (field === '*') return true;
  if (field.startsWith('*/')) return v % Number(field.slice(2)) === 0;
  const [from, to = from] = field.split('-').map(Number);
  return v >= from! && v <= to!;
}

const DAY = 24 * HOUR;
const upTo = (n: number) => [...Array(n).keys()];

/** The nearest time of a schedule after a moment (before it, with by -1). */
function due(c: Made, from: number, by: 1 | -1 = 1): number {
  const [minute, hour, date, , day] = c.schedule.split(' ') as [string, string, string, string, string];
  const zone = c.timezone === 'UTC' ? 0 : HOUR;
  const hours = upTo(24).filter((h) => has(hour, h));
  const minutes = upTo(60).filter((m) => has(minute, m));
  const times = hours.flatMap((h) => minutes.map((m) => h * HOUR + m * 60_000));
  const now = from + zone;
  for (let d = now - (now % DAY); ; d += by * DAY) {
    const at = new Date(d);
    if (!has(date, at.getUTCDate()) || !has(day, at.getUTCDay())) continue;
    const t = by > 0 ? times.find((t) => d + t > now) : times.findLast((t) => d + t < now);
    if (t !== undefined) return d + t - zone;
  }
}

const TEXT = {
  branch: 'the forge has no such branch, or the access token may not read it',
  filtered: 'no workflow can run on this cron: the when of each leaves it out',
  forge: 'the forge did not answer as it should',
};

function headOf(c: Made, at: number, now: number): HeadView {
  const runs: RunCell[] = [];
  let t = now;
  const count = c.missed === 'filtered' ? 0 : 20;
  if (c.missed) t = due(c, t, -1);
  for (let i = 0; i < count; i++) {
    t = due(c, t, -1);
    const what = c.runs[i] ?? '.';
    const last = what === 'u';
    const start = last ? now - 12 * 60_000 : t;
    // some take longer than others, the same each time
    const span = Math.round(c.minutes * 60 * (0.75 + ((i * 7 + at * 3) % 10) / 20));
    runs.unshift({
      id: 700_000 + at * 1000 - i,
      number: 4500 - at - i * 21,
      status: what === 'r' ? 'failure' : last ? 'running' : 'success',
      started_at: iso(start),
      duration_s: last ? undefined : span,
      title: `Cron: ${c.name}`,
      cause_title: what === 'r' ? 'main.join_outer: data race in the scan thread' : undefined,
    });
  }
  for (const number of c.more)
    runs.push({ id: 800_000 + number, number, status: 'running', started_at: iso(now), title: `Cron: ${c.name}` });
  const done = runs.filter((r) => r.duration_s !== undefined);
  const newest = runs.at(-1);
  const red = done.at(-1)?.status === 'failure';
  const green = done.findLast((r) => r.status === 'success');
  const since = red ? done[done.indexOf(green!) + 1]! : undefined;
  const ref = (r: RunCell | undefined) =>
    r ? { id: r.id, number: r.number, finished_at: iso(Date.parse(r.started_at!) + r.duration_s! * 1000) } : null;
  const state = !c.enabled || !newest ? 'none' : newest.status === 'running' ? 'running' : red ? 'red' : 'green';
  const reader = mode === 'reader';
  // red until a run is green, whatever runs now
  const broken = c.enabled && red;
  const at0 = (r: RunCell) => ({ ...ref(r)!, commit: 'e4f5a6b' });
  return {
    repo: REPO,
    repo_id: REPO_ID,
    kind: 'cron',
    name: c.name,
    branch: c.branch ?? 'stable-23.10',
    disabled: c.enabled ? undefined : true,
    schedule: reader ? undefined : c.schedule,
    next_at: reader || !c.enabled ? undefined : iso(due(c, now)),
    missed: c.missed && c.enabled ? { at: iso(due(c, now, -1)), code: c.missed, text: TEXT[c.missed] } : undefined,
    state,
    red_since: broken ? ref(since) : null,
    last_green: broken ? ref(green) : null,
    runs,
    failed_steps: broken
      ? [
          {
            id: 1,
            name: 'rocky9-amd64',
            workflow: 'mtr',
            workflow_id: 1,
            status: 'failure',
            exit_code: 1,
            cause: { kind: 'test', title: 'main.join_outer: data race in the scan thread' },
          } as NonNullable<HeadView['failed_steps']>[number],
        ]
      : [],
    failed_steps_total: broken ? 1 : 0,
    break: broken
      ? {
          owner: 'ines-corte',
          confirmed: since!.id !== done.at(-1)!.id && !c.differs,
          red_since: at0(since!),
          last_green: green ? at0(green) : null,
          compare_url: `https://github.com/${REPO}/compare/a1b2c3d...e4f5a6b`,
          suspects: [],
          suspects_total: 0,
        }
      : null,
    commit: null,
  };
}

/** The rows with the crons of the mode in place of those of the big repository. */
export function cronHeads(list: HeadList, scope: ReadonlySet<string>, now: number): HeadList {
  if (mode === 'few' || !scope.has(REPO)) return list;
  const items = list.items.filter((h) => h.kind === 'branch' || h.repo !== REPO);
  if (mode !== 'none') items.push(...made.map((c, i) => headOf(c, i, now)));
  return { ...list, items };
}

const FEW = [{ id: 1, name: 'nightly', schedule: '0 2 * * *', timezone: 'UTC', enabled: true, managed: false }];
const PAGE = 50;

/** The settings of crons, as the server answers: its errors are plain text. */
export function cronsApi(
  method: string,
  repoId: number,
  id: number | undefined,
  page: number,
  body: Record<string, unknown>,
): { status: number; body?: object | string } {
  if (mode === 'reader') return { status: 403, body: 'User not authorized' };
  if (mode === 'down') return { status: 500, body: 'Error getting cron list. the store does not answer' };
  if (method === 'GET' && id === undefined) {
    const all =
      mode === 'none' && repoId === REPO_ID
        ? []
        : mode === 'few' || repoId !== REPO_ID
          ? FEW
          : made.map(({ more: _, runs: __, minutes: ___, missed: ____, ...c }) => ({
              ...c,
              managed: c.name.includes('/'),
            }));
    return { status: 200, body: all.slice((page - 1) * PAGE, page * PAGE) };
  }
  const c = made.find((c) => c.id === id);
  if (!c || mode === 'few') return { status: 404 };
  if (method === 'POST') {
    if (c.missed === 'filtered') return { status: 204 };
    if (c.missed) return { status: 500, body: `Error creating pipeline for cron "${c.name}". ${TEXT[c.missed]}` };
    const number = 4600 + made.reduce((n, c) => n + c.more.length, 0);
    c.more.push(number);
    return { status: 200, body: { id: 800_000 + number, number } };
  }
  if (method === 'PATCH') {
    c.enabled = body.enabled === true;
    return { status: 200, body: { id: c.id, name: c.name, enabled: c.enabled } };
  }
  if (c.name.includes('/')) return { status: 409, body: `Cron ${c.name}: it comes from the config` };
  made = made.filter((x) => x !== c);
  return { status: 204 };
}
