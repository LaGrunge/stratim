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

// The statistics of the fixtures: runs made up one by one over twelve weeks
// up to yesterday, then summed as the server sums them, so that every number
// of the page adds up. In the last week the arm64 workflows slowed by one
// step, a build got faster, and fewer pipelines were superseded.
import type { StatsPull, StatsReport, StatsStep, StatsSteps } from '../src/lib/api/generated.ts';
import { REPO, REPO_ID } from './data.ts';
import { ME, STR_REPO, STR_REPO_ID } from './history.ts';

/** How far the count is: whole, of 28 days and no more to come, still going (3 days of the last week, or 10 days), or no day yet; and no pipeline at all, or none in 10 days. */
export type StatsMode = 'whole' | 'month' | 'days' | 'week' | 'none' | 'empty' | 'quiet' | 'error';

const ALL = 84;
const DAY_MS = 86_400_000;
/** The weekends are where they are when today is a Wednesday, so that the numbers are the same each day. */
const WEEKDAY_OF_TODAY = 3;
const REPOS = [
  { id: REPO_ID, repo: REPO, branch: 'stable-23.10' },
  { id: STR_REPO_ID, repo: STR_REPO, branch: 'main' },
];

/** The same numbers each time (mulberry32). */
function random(seed: number) {
  let a = seed;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

type Steps = [string, number][];
const BUILD: Steps = [
  ['clone', 20],
  ['submodules', 42],
  ['cmake', 50],
  ['build', 690],
  ['unit-tests', 115],
  ['cmapi-build', 150],
  ['pkg', 62],
  ['smoke', 98],
];
const SUITES: Steps = [
  ['mtr: columnstore/devregression', 470],
  ['mtr: columnstore/autopilot', 330],
  ['mtr: columnstore/bugfixes', 265],
  ['mtr: columnstore/setup', 160],
  ['mtr: columnstore/basic', 125],
  ['mtr: columnstore/1pm', 95],
  ['mtr: columnstore/window', 60],
  ['mtr: columnstore/cpimport', 55],
  ['mtr: columnstore/upgrade', 45],
];
const platform = (k: number): Steps =>
  [...BUILD, ...SUITES, ['publish-logs', 14] as [string, number]].map(([n, s]) => [n, s * k * 0.84]);
const COL: Record<string, Steps> = {
  'rocky9-amd64': platform(1),
  'rocky9-arm64': platform(1.04),
  'ubuntu26.04-amd64': platform(0.97),
  'ubuntu26.04-arm64': platform(1.02),
  'debian12-amd64': platform(0.98),
  packaging: [
    ['clone', 20],
    ['repo-sync', 95],
    ['createrepo', 120],
    ['sign', 45],
    ['publish', 160],
  ],
};
const NIGHT: Record<string, Steps> = {
  'asan-ubuntu26.04-amd64': [
    ['clone', 20],
    ['cmake', 60],
    ['build', 1500],
    ['unit-tests', 420],
    ['mtr: columnstore/basic', 700],
    ['mtr: columnstore/bugfixes', 1300],
    ['mtr: columnstore/devregression', 1900],
  ],
};
const STR: Record<string, Steps> = {
  test: [
    ['clone', 4],
    ['vendor', 35],
    ['lint', 240],
    ['test', 190],
    ['test-e2e-mariadb', 270],
    ['codecov', 4],
  ],
  docs: [
    ['clone', 4],
    ['install-dependencies', 14],
    ['build-cli', 55],
    ['build', 30],
  ],
  web: [
    ['clone', 2],
    ['install-dependencies', 9],
    ['lint', 20],
    ['typecheck', 9],
    ['test', 10],
  ],
  securityscan: [
    ['clone', 4],
    ['backend', 30],
    ['server', 9],
  ],
  static: [
    ['clone', 3],
    ['spellcheck', 12],
    ['prettier', 7],
  ],
};
/** number, title, author, how often it is pushed to */
const PULLS: Record<number, [number, string, string, number][]> = {
  [REPO_ID]: [
    [3312, 'MCOL-5512 Fix join pushdown for outer joins', ME, 9],
    [3315, 'MCOL-5520 Parallel hash join spill', ME, 7],
    [3309, 'MCOL-5498 Bump DuckDB pin', 'denis', 5],
    [3305, 'MCOL-5488 Cache extent map lookups', 'anna', 4],
    [3314, 'MCOL-5517 Window frame RANGE with NULLs', 'roman', 4],
    [3308, 'MCOL-5502 Faster dictionary scans', 'anna', 3],
    [3290, 'MCOL-5401 cmapi TLS reload', 'denis', 2],
    [3307, 'MCOL-5507 Fix cpimport progress output', 'anna', 2],
  ],
  [STR_REPO_ID]: [
    [45, 'fix(mcp): tell the branches of a pull request, and find the work on a branch', ME, 2],
    [44, 'feat(mcp): MCP server for agents in the server', 'anna', 4],
    [43, 'feat(api): contract v2: one error body, open enums', ME, 6],
    [42, 'feat(events): tell steps that stalled', ME, 4],
    [41, 'feat(api): log window v2 and log meta', ME, 4],
  ],
};

interface Run {
  repo: number;
  day: number;
  number: number;
  event: string;
  pull: number;
  superseded: boolean;
  red: boolean;
  verdict: number;
  workflows: { name: string; s: number; steps: Steps }[];
}

function makeRuns(): Run[] {
  const rnd = random(512);
  const near = (spread: number) => 1 + (rnd() + rnd() + rnd() - 1.5) * spread * 2;
  const runs: Run[] = [];
  const next: Record<number, number> = { [REPO_ID]: 3700, [STR_REPO_ID]: 20 };
  for (let day = 0; day < ALL; day++) {
    const dow = (((WEEKDAY_OF_TODAY - (ALL - day)) % 7) + 7) % 7;
    const weekend = dow === 0 || dow === 6;
    const lastWeek = day >= ALL - 7;
    const plan: [number, string][] = [];
    const add = (repo: number, event: string, mean: number) => {
      for (let k = Math.floor(mean + rnd()); k > 0; k--) plan.push([repo, event]);
    };
    add(REPO_ID, 'pull_request', weekend ? 0.8 : 6.3);
    add(REPO_ID, 'push', weekend ? 0.3 : 1.6);
    add(STR_REPO_ID, 'pull_request', weekend ? 0.8 : 5.2);
    add(STR_REPO_ID, 'push', weekend ? 0.3 : 1.7);
    add(REPO_ID, 'manual', 0.1);
    plan.push([REPO_ID, 'cron'], [STR_REPO_ID, 'cron']);
    for (const [repo, event] of plan) {
      const col = repo === REPO_ID;
      const superseded = event === 'pull_request' && rnd() < (lastWeek ? 0.15 : 0.28);
      const limit = superseded ? (0.12 + rnd() * 0.68) * (col ? 2380 : 740) : Infinity;
      const speed = near(0.035);
      const workflows: Run['workflows'] = [];
      for (const [name, planned] of Object.entries(col ? (event === 'cron' ? NIGHT : COL) : STR)) {
        if (superseded && name === 'packaging') continue;
        const g = speed * near(0.02);
        let s = 0;
        const steps: Steps = [];
        for (const [step, mean] of planned) {
          let took = mean * g * near(0.03);
          if (step === 'mtr: columnstore/devregression' && name.endsWith('arm64') && day >= ALL - 6) took *= 1.62;
          if (step === 'build' && name === 'debian12-amd64' && lastWeek) took *= 0.55;
          took = Math.round(Math.min(took, limit - s));
          if (took < 1) break;
          steps.push([step, took]);
          s += took;
        }
        if (steps.length) workflows.push({ name, s, steps });
      }
      const pulls = PULLS[repo]!;
      let at = rnd() * pulls.reduce((a, p) => a + p[3], 0);
      const pull = event === 'pull_request' ? pulls.find((p) => (at -= p[3]) < 0)! : undefined;
      const packaging = workflows.find((w) => w.name === 'packaging')?.s ?? 0;
      runs.push({
        repo,
        day,
        number: next[repo]!++,
        event,
        pull: pull?.[0] ?? 0,
        superseded,
        red: event === 'push' && rnd() < 0.16,
        verdict: Math.round(Math.max(...workflows.map((w) => w.s)) + packaging + 8 + rnd() * 60),
        workflows,
      });
    }
  }
  return runs;
}

const sum = (a: number[]) => a.reduce((x, y) => x + y, 0);
function quantile(values: number[], q: number): number | null {
  const v = [...values].sort((a, b) => a - b);
  return v.length ? v[Math.max(0, Math.ceil(v.length * q) - 1)]! : null;
}

/** Sums the runs of one name by day. */
class Series {
  agent_s: number[];
  superseded_s: number[];
  runs = 0;
  superseded_runs = 0;
  durations: number[][];
  constructor(n: number) {
    this.agent_s = Array<number>(n).fill(0);
    this.superseded_s = Array<number>(n).fill(0);
    this.durations = Array.from({ length: n }, () => []);
  }
  add(day: number, s: number, superseded: boolean, lasted?: number) {
    this.agent_s[day]! += s;
    this.runs++;
    if (superseded) {
      this.superseded_s[day]! += s;
      this.superseded_runs++;
    }
    if (lasted !== undefined) this.durations[day]!.push(lasted);
  }
  sums() {
    const { agent_s, superseded_s, runs, superseded_runs } = this;
    return { agent_s, superseded_s, runs, superseded_runs };
  }
  week(back: number): number[] {
    const n = this.durations.length;
    return this.durations.slice(n - 7 * (back + 1), n - 7 * back).flat();
  }
  medians(prevCounted: boolean) {
    return {
      p50_s: quantile(this.week(0), 0.5),
      p50_prev_s: prevCounted ? quantile(this.week(1), 0.5) : null,
      p50_day_s: this.durations.map((d) => quantile(d, 0.5)),
    };
  }
}

class Names extends Map<string, Series> {
  readonly n: number;
  constructor(n: number) {
    super();
    this.n = n;
  }
  of(name: string): Series {
    let s = this.get(name);
    if (!s) this.set(name, (s = new Series(this.n)));
    return s;
  }
  most(): [string, Series][] {
    return [...this].sort((a, b) => sum(b[1].agent_s) - sum(a[1].agent_s));
  }
}

let made: Run[] | undefined;

/** The runs of the last days, their day counted from the first of them, and how far they are counted. */
function windowOf(days: number, mode: StatsMode, now: number) {
  const today = Math.floor(now / DAY_MS) * DAY_MS;
  made ??= makeRuns();
  const date = (ms: number) => new Date(ms).toISOString().slice(0, 10);
  const back = { whole: ALL, month: 28, days: 3, week: 10, none: 0, empty: ALL, quiet: 10, error: 0 }[mode];
  // the day being counted has a part of its pipelines already
  const from = Math.max(days - back - 1, 0);
  const runs =
    mode === 'empty' || mode === 'quiet' || mode === 'none'
      ? []
      : made.map((r) => ({ ...r, day: r.day - (ALL - days) })).filter((r) => r.day >= from);
  return {
    runs,
    back,
    prevCounted: back >= 14,
    dateOf: (day: number) => date(today - (days - day) * DAY_MS),
    range: {
      from: date(today - days * DAY_MS),
      to: date(today - DAY_MS),
      counted_since: back ? date(today - back * DAY_MS) : undefined,
      counting: back < 28,
      history_from: date(today - Math.max(back, 28) * DAY_MS),
    },
    endedAt: (r: Run) => new Date(today - (days - r.day) * DAY_MS + 15 * 3600_000 + r.verdict * 1000).toISOString(),
  };
}

export function statsReport(repos: ReadonlySet<string>, days: number, mode: StatsMode, now: number): StatsReport {
  const w = windowOf(days, mode, now);
  const { prevCounted } = w;
  const scope = REPOS.filter((r) => repos.has(r.repo));
  const runs = w.runs.filter((r) => scope.some((x) => x.id === r.repo));
  const [workflows, events, archs, byRepo] = [new Names(days), new Names(days), new Names(days), new Names(days)];
  const pipelines = Array<number>(days).fill(0);
  const pulls = new Map<string, StatsPull>();
  const waits = (r: Run) =>
    !r.superseded && (r.event === 'push' || r.event === 'pull_request') ? r.verdict : undefined;
  for (const r of runs) {
    const s = sum(r.workflows.map((x) => x.s));
    pipelines[r.day]!++;
    events.of(r.event).add(r.day, s, r.superseded);
    byRepo.of(String(r.repo)).add(r.day, s, r.superseded, waits(r));
    for (const x of r.workflows) {
      workflows.of(`${r.repo}/${x.name}`).add(r.day, x.s, r.superseded, r.superseded ? undefined : x.s);
      archs.of(x.name.endsWith('arm64') ? 'arm64' : 'amd64').add(r.day, x.s, r.superseded);
    }
    if (!r.pull) continue;
    const key = `${r.repo}/${r.pull}`;
    const [, title, author] = PULLS[r.repo]!.find((p) => p[0] === r.pull)!;
    const p = pulls.get(key) ?? {
      repo_id: r.repo,
      number: r.pull,
      title,
      author,
      agent_s: 0,
      superseded_s: 0,
      runs: 0,
    };
    p.agent_s! += s;
    if (r.superseded) p.superseded_s! += s;
    p.runs!++;
    pulls.set(key, p);
  }
  const total = new Series(days);
  for (const s of byRepo.values())
    for (let d = 0; d < days; d++) {
      total.agent_s[d]! += s.agent_s[d]!;
      total.superseded_s[d]! += s.superseded_s[d]!;
    }
  const rows = workflows.most().map(([key, s]) => ({
    repo_id: Number(key.slice(0, key.indexOf('/'))),
    name: key.slice(key.indexOf('/') + 1),
    ...s.sums(),
    ...s.medians(prevCounted),
  }));
  const growth = (r: { p50_s?: number | null; p50_prev_s?: number | null }) =>
    r.p50_s && r.p50_prev_s && r.p50_s - r.p50_prev_s >= 10 ? r.p50_s / r.p50_prev_s - 1 : 0;
  const slowed = rows
    .filter((r) => sum(r.agent_s) > 36_000 && growth(r) >= 0.05)
    .sort((a, b) => growth(b) - growth(a))[0];
  const grown = (s: StatsStep) => (s.p50_s ?? 0) - (s.p50_prev_s ?? 0);
  const step =
    slowed && statsSteps(slowed.repo_id, slowed.name, days, mode, now).steps!.sort((a, b) => grown(b) - grown(a))[0];
  return {
    ...w.range,
    total: { agent_s: total.agent_s, superseded_s: total.superseded_s, pipelines },
    slowed_most: slowed && {
      repo_id: slowed.repo_id,
      workflow: slowed.name,
      p50_s: slowed.p50_s ?? 0,
      p50_prev_s: slowed.p50_prev_s ?? 0,
      step: step?.name,
      step_p50_s: step?.p50_s ?? undefined,
      step_p50_prev_s: step?.p50_prev_s ?? undefined,
    },
    workflows: rows,
    events: events.most().map(([event, s]) => ({ event, ...s.sums() })),
    archs: archs.most().map(([arch, s]) => ({ arch, ...s.sums() })),
    repos: scope.map((x) => {
      const s = byRepo.of(String(x.id));
      const mine = runs.filter((r) => r.repo === x.id);
      const slow = mine
        .filter((r) => r.day >= days - 7 && waits(r) !== undefined)
        .sort((a, b) => b.verdict - a.verdict)[0];
      const trunk = mine.filter((r) => r.event === 'push' && r.day >= days - 14);
      const red = (rs: Run[]) => rs.filter((r) => r.red).length;
      const [now7, before] = [trunk.filter((r) => r.day >= days - 7), trunk.filter((r) => r.day < days - 7)];
      return {
        repo_id: x.id,
        repo: x.repo,
        default_branch: x.branch,
        verdict: {
          ...s.medians(prevCounted),
          p90_s: quantile(s.week(0), 0.9),
          max_s: slow?.verdict ?? null,
          max_pipeline: slow?.number,
          week_runs: s.week(0).length,
        },
        default_branch_runs: trunk.map((r) => ({
          number: r.number,
          red: r.red,
          duration_s: r.verdict,
          ended_at: w.endedAt(r),
        })),
        red: {
          count: red(now7),
          of: now7.length,
          prev_count: prevCounted ? red(before) : null,
          prev_of: prevCounted ? before.length : null,
        },
        weeks: Array.from({ length: days / 7 }, (_, i) => {
          const from = w.dateOf(i * 7);
          // not all of its days are counted
          if (i * 7 < days - w.back)
            return { from, agent_s: null, runs: null, superseded_s: null, superseded_runs: null };
          const of = mine.filter((r) => Math.floor(r.day / 7) === i);
          const week = (a: number[]) => sum(a.slice(i * 7, i * 7 + 7));
          return {
            from,
            agent_s: week(s.agent_s),
            runs: of.length,
            superseded_s: week(s.superseded_s),
            superseded_runs: of.filter((r) => r.superseded).length,
          };
        }),
      };
    }),
    pulls: [...pulls.values()].sort((a, b) => b.agent_s! - a.agent_s!).slice(0, 20),
  };
}

export function statsSteps(repo: number, workflow: string, days: number, mode: StatsMode, now: number): StatsSteps {
  const w = windowOf(days, mode, now);
  const steps = new Names(days);
  for (const r of w.runs) {
    if (r.repo !== repo) continue;
    for (const x of r.workflows)
      if (x.name === workflow)
        for (const [step, s] of x.steps) steps.of(step).add(r.day, s, r.superseded, r.superseded ? undefined : s);
  }
  return {
    ...w.range,
    repo_id: repo,
    workflow,
    steps: steps.most().map(([name, s]) => ({ name, ...s.sums(), ...s.medians(w.prevCounted) })),
  };
}
