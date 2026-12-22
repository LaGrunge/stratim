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

// The statistics (Stats) as data: the answers of GET /api/v2/stats and
// /api/v2/stats/steps read into what the page draws, and the words it says
// about them. All that knows the shape of the answers is in readStats and
// readSteps (and stillCounting, statsQuery.ts). Pure, so it is tested without a browser.
import type { StatsEvent, StatsReport, StatsStep, StatsSteps } from '../api/generated';
import { repoTag } from './pipeline';

const WEEK = 7;
const DAY_MS = 86_400_000;

// ---------- the answers, read ----------

/** What runs took by day, the oldest day first, in seconds. */
export interface Sums {
  agent: number[];
  superseded: number[];
  total: number;
  supersededTotal: number;
  runs: number;
  supersededRuns: number;
}

/** How long a run takes by the median, in seconds: null when it cannot be told. */
export interface Medians {
  now: number | null;
  before: number | null;
  days: (number | null)[];
}

/** A row of Where the time goes, or a step under it. */
export interface Row extends Sums {
  key: string;
  name: string;
  /** of a workflow */
  repo?: string;
  repoId?: number;
  /** of a workflow or a step */
  medians?: Medians;
}

export interface TrunkRun {
  number: number;
  red: boolean;
  duration?: number;
  endedAt?: string;
}

export interface RepoStats {
  id: number;
  repo: string;
  branch: string;
  verdict: Medians & { p90: number | null; max: number | null; maxPipeline?: number; runs: number };
  trunk: TrunkRun[];
  /** the red pushes of all, null for a week not counted in full */
  red: { now: [number, number] | null; before: [number, number] | null };
  /** each week, the oldest first; null for one not counted in full */
  superseded: ({ s: number; of: number; runs: number; ofRuns: number } | null)[];
}

export interface PullStats {
  repo: string;
  number: number;
  title: string;
  author: string;
  total: number;
  superseded: number;
  runs: number;
}

export interface Stats {
  /** the days, YYYY-MM-DD, the oldest first */
  dates: string[];
  /** the index of the first day counted in full, with all after it: dates.length when there is none */
  counted: number;
  /** that day, YYYY-MM-DD; undefined when there is none yet */
  since?: string;
  total: { agent: number[]; superseded: number[]; pipelines: number[] };
  slowed?: {
    repo: string;
    workflow: string;
    now: number;
    before: number;
    step?: { name: string; now: number; before: number };
  };
  workflows: Row[];
  events: Row[];
  archs: Row[];
  repos: RepoStats[];
  pulls: PullStats[];
}

const sum = (a: readonly number[]) => a.reduce((x, y) => x + y, 0);
const orNull = (v: number | null | undefined) => v ?? null;

/** The key of a workflow's row, and what its steps are asked by. */
export const workflowKey = (repoId: number, name: string) => `${repoId}/${name}`;

function datesOf(from: string | undefined, to: string | undefined): string[] {
  const a = Date.parse(from ?? '');
  const n = Math.round((Date.parse(to ?? '') - a) / DAY_MS) + 1;
  return Number.isFinite(n) && n > 0
    ? Array.from({ length: n }, (_, i) => new Date(a + i * DAY_MS).toISOString().slice(0, 10))
    : [];
}

/** The index of the first day counted in full. */
function countedFrom(dates: readonly string[], since: string | undefined): number {
  if (!since) return dates.length;
  const i = dates.findIndex((d) => d >= since);
  return i < 0 ? dates.length : i;
}

function sumsOf(r: Omit<StatsEvent, 'event'>): Sums {
  const agent = r.agent_s ?? [];
  const superseded = r.superseded_s ?? [];
  return {
    agent,
    superseded,
    total: sum(agent),
    supersededTotal: sum(superseded),
    runs: r.runs ?? 0,
    supersededRuns: r.superseded_runs ?? 0,
  };
}

/** Of the days and weeks not counted in full no median is told: it would be of a part of the runs. */
function mediansOf(m: StatsStep, counted: number): Medians {
  const days = m.p50_day_s ?? [];
  return {
    now: counted <= days.length - WEEK ? orNull(m.p50_s) : null,
    before: counted <= days.length - 2 * WEEK ? orNull(m.p50_prev_s) : null,
    days: days.map((v, i) => (i < counted ? null : orNull(v))),
  };
}

export function readStats(r: StatsReport): Stats {
  const dates = datesOf(r.from, r.to);
  const n = dates.length;
  const counted = countedFrom(dates, r.counted_since);
  const [lastWhole, prevWhole] = [counted <= n - WEEK, counted <= n - 2 * WEEK];
  const names = new Map((r.repos ?? []).map((x) => [x.repo_id ?? 0, x.repo ?? '']));
  const nameOf = (id: number | undefined) => names.get(id ?? 0) ?? '';
  const s = r.slowed_most;
  return {
    dates,
    counted,
    since: r.counted_since || undefined,
    total: {
      agent: r.total?.agent_s ?? [],
      superseded: r.total?.superseded_s ?? [],
      pipelines: r.total?.pipelines ?? [],
    },
    slowed: s && {
      repo: nameOf(s.repo_id),
      workflow: s.workflow ?? '',
      now: s.p50_s ?? 0,
      before: s.p50_prev_s ?? 0,
      step: s.step ? { name: s.step, now: s.step_p50_s ?? 0, before: s.step_p50_prev_s ?? 0 } : undefined,
    },
    workflows: (r.workflows ?? []).map((w) => ({
      key: workflowKey(w.repo_id ?? 0, w.name ?? ''),
      name: w.name ?? '',
      repo: nameOf(w.repo_id),
      repoId: w.repo_id,
      ...sumsOf(w),
      medians: mediansOf(w, counted),
    })),
    events: (r.events ?? []).map((e) => ({ key: e.event ?? '', name: eventName(e.event ?? ''), ...sumsOf(e) })),
    archs: (r.archs ?? []).map((a) => ({ key: a.arch ?? '', name: a.arch ?? '', ...sumsOf(a) })),
    repos: (r.repos ?? []).map((x) => {
      const v = x.verdict ?? {};
      return {
        id: x.repo_id ?? 0,
        repo: x.repo ?? '',
        branch: x.default_branch ?? '',
        verdict: {
          ...mediansOf(v, counted),
          p90: lastWhole ? orNull(v.p90_s) : null,
          max: lastWhole ? orNull(v.max_s) : null,
          maxPipeline: v.max_pipeline,
          runs: v.week_runs ?? 0,
        },
        trunk: (x.default_branch_runs ?? []).map((t) => ({
          number: t.number ?? 0,
          red: !!t.red,
          duration: t.duration_s,
          endedAt: t.ended_at,
        })),
        red: {
          now: lastWhole ? [x.red?.count ?? 0, x.red?.of ?? 0] : null,
          before: prevWhole && typeof x.red?.prev_of === 'number' ? [x.red.prev_count ?? 0, x.red.prev_of] : null,
        },
        superseded: (x.weeks ?? []).map((w, i) =>
          counted <= i * WEEK && typeof w.agent_s === 'number'
            ? { s: w.superseded_s ?? 0, of: w.agent_s, runs: w.superseded_runs ?? 0, ofRuns: w.runs ?? 0 }
            : null,
        ),
      };
    }),
    pulls: (r.pulls ?? []).map((p) => ({
      repo: nameOf(p.repo_id),
      number: p.number ?? 0,
      title: p.title ?? '',
      author: p.author ?? '',
      total: p.agent_s ?? 0,
      superseded: p.superseded_s ?? 0,
      runs: p.runs ?? 0,
    })),
  };
}

export function readSteps(r: StatsSteps): Row[] {
  const counted = countedFrom(datesOf(r.from, r.to), r.counted_since);
  return (r.steps ?? []).map((s) => ({
    key: s.name ?? '',
    name: s.name ?? '',
    ...sumsOf(s),
    medians: mediansOf(s, counted),
  }));
}

// ---------- weeks ----------

export interface Week {
  /** the index of its first day */
  first: number;
  /** its days counted in full: 7, fewer, or none */
  days: number;
  /** the seconds of those days */
  s: number;
}

/** The weeks of a series, the oldest first: only the days counted in full are summed. */
export function weeksOf(series: readonly number[], counted: number): Week[] {
  const out: Week[] = [];
  for (let first = 0; first < series.length; first += WEEK) {
    const from = Math.min(first + WEEK, Math.max(first, counted));
    out.push({ first, days: first + WEEK - from, s: sum(series.slice(from, first + WEEK)) });
  }
  return out;
}

/** The last week and the one before it; null for one not counted in full. */
export function lastWeeks(series: readonly number[], counted: number): [number | null, number | null] {
  const whole = weeksOf(series, counted).map((w) => (w.days === WEEK ? w.s : null));
  return [whole.at(-1) ?? null, whole.at(-2) ?? null];
}

// ---------- words ----------

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const DOW = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

/** 2026-12-02 → Dec 2 */
export function dayName(date: string): string {
  return `${MONTHS[Number(date.slice(5, 7)) - 1]} ${Number(date.slice(8, 10))}`;
}
export const weekday = (date: string) => DOW[new Date(date).getUTCDay()]!;

/** Agent time: 168h, 9.4h, 12m */
export function hours(s: number): string {
  if (s >= 9.95 * 3600) return Math.round(s / 3600) + 'h';
  if (s >= 59.5 * 60) return (s / 3600).toFixed(1) + 'h';
  return s > 0 && s < 30 ? '<1m' : Math.round(s / 60) + 'm';
}

/** How long a run takes: 1h 47m, 45m, 6m 47s, 12s; none is – */
export function long(s: number | null | undefined): string {
  if (s === null || s === undefined) return '–';
  const r = Math.round(s);
  const m = Math.round(r / 60);
  if (m >= 60) return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`;
  if (r >= 600) return m + 'm';
  return r >= 60 ? `${Math.floor(r / 60)}m ${String(r % 60).padStart(2, '0')}s` : r + 's';
}

export const count = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`;

export interface Said {
  text: string;
  tone?: 'ok' | 'bad';
}
export const SAME: Said = { text: 'no change' };

/** From when a change of a median is told: the server's own bounds for what slowed most. */
const MEDIAN_PART = 0.05;
const MEDIAN_S = 10;
/** From when a change of a sum is told. */
const SUM_PART = 0.03;

/** 4m slower, 40s faster, no change; nothing when either week is not known. */
export function slower(now: number | null, before: number | null): Said | undefined {
  if (now === null || before === null) return undefined;
  const d = Math.abs(now - before);
  if (d < MEDIAN_S || d < MEDIAN_PART * before) return SAME;
  // the difference of two minutes and more in whole ones
  const text = d >= 120 && d < 3570 ? Math.round(d / 60) + 'm' : long(d);
  return now > before ? { text: text + ' slower', tone: 'bad' } : { text: text + ' faster', tone: 'ok' };
}

/** 8% more, 12% less, no change; more agent time is not worse by itself: no tone. */
export function more(now: number | null, before: number | null): Said | undefined {
  if (now === null || before === null) return undefined;
  if (before === 0) return now === 0 ? SAME : { text: 'none before' };
  if (now === 0) return { text: 'none now' };
  const part = (now - before) / before;
  if (Math.abs(part) < SUM_PART) return SAME;
  return { text: `${Math.round(Math.abs(part) * 100)}% ${part > 0 ? 'more' : 'less'}` };
}

export interface Answer {
  /** the agent time of the last week, or of its days counted so far */
  value: string;
  unit: string;
  title: string;
  pipelines: { now: number; before?: number };
  /** what one pipeline costs in agent time */
  each?: { now: string; before?: string; said?: Said };
}

/** The answer on top: what the last 7 days took, how that differs from the 7 before, and whether by runs or by cost. */
export function answer(s: Stats): Answer {
  const last = weeksOf(s.total.agent, s.counted).at(-1) ?? { first: 0, days: 0, s: 0 };
  const [now, before] = lastWeeks(s.total.agent, s.counted);
  const pipelines = weeksOf(s.total.pipelines, s.counted);
  const n = pipelines.at(-1)?.s ?? 0;
  const [, was] = lastWeeks(s.total.pipelines, s.counted);
  const [, value, unit] = /^(<?[\d.]+)(\w)$/.exec(hours(last.s))!;
  let title = 'of agent time in 7 days';
  if (now === null) title = `of agent time in the ${count(last.days, 'day')} counted so far`;
  else if (before === 0) title += ', none in the week before';
  else if (now === 0) title += `, ${hours(before!)} in the week before`;
  else if (before !== null) {
    const m = more(now, before)!;
    title += m === SAME ? ', about as much as the week before' : `, ${m.text} than the week before`;
  }
  const a: Answer = { value: value!, unit: unit!, title, pipelines: { now: n, before: was ?? undefined } };
  if (n) {
    const each = last.s / n;
    a.each = { now: long(each) };
    if (before && was) {
      const said = more(each, before / was)!;
      a.each.before = long(before / was);
      if (said !== SAME) a.each.said = { ...said, tone: each > before / was ? 'bad' : 'ok' };
    }
  }
  return a;
}

/** What slowed most: the step of the workflow when one did, else the workflow itself. */
export function slowedWords(s: Stats): { workflow: string; step?: string; now: string; before: string } | undefined {
  if (!s.slowed) return undefined;
  const { workflow, step } = s.slowed;
  const { now, before } = step ?? s.slowed;
  return { workflow, step: step?.name, now: long(now), before: long(before) };
}

/** 2 of 10, was 2 of 9: worse or better from 5 points of the share on, less than one run in ten. */
export function redWords(red: RepoStats['red']): { now: string; before?: Said } {
  if (!red.now) return { now: '–' };
  const now = red.now[1] ? `${red.now[0]} of ${red.now[1]}` : 'no runs';
  if (!red.before) return { now };
  if (!red.before[1]) return { now, before: { text: 'no runs before' } };
  const d = red.now[1] ? red.now[0] / red.now[1] - red.before[0] / red.before[1] : 0;
  return {
    now,
    before: { text: `was ${red.before[0]} of ${red.before[1]}`, tone: d > 0.05 ? 'bad' : d < -0.05 ? 'ok' : undefined },
  };
}

/** The share of a week's agent time that was superseded, in percent; null when not counted, or nothing ran. */
export const shareOf = (w: RepoStats['superseded'][number] | undefined) => (w && w.of ? (w.s / w.of) * 100 : null);

/** 4%, was 8%: worse or better from 2 points on. */
export function supersededWords(weeks: RepoStats['superseded']): { now: string; before?: Said } {
  const last = weeks.at(-1);
  if (!last) return { now: '–' };
  const [now, before] = [shareOf(last), shareOf(weeks.at(-2))];
  if (now === null) return { now: 'no runs' };
  const text = Math.round(now) + '%';
  if (before === null) return { now: text, before: weeks.at(-2) ? { text: 'no runs before' } : undefined };
  const d = Math.round(now) - Math.round(before);
  return {
    now: text,
    before: { text: `was ${Math.round(before)}%`, tone: d >= 2 ? 'bad' : d <= -2 ? 'ok' : undefined },
  };
}

/** What is not counted in full, said once on top of the page; nothing when all is. */
export function gapWords(s: Stats, counting: boolean): string | undefined {
  if (s.counted === 0 || !s.since) return undefined;
  const more = counting ? ', the days before are still being counted' : '';
  return (
    `Every pipeline since ${dayName(s.since)} is counted${more}. ` +
    `Sums over the ${s.dates.length} days hold only what is counted; a week not counted in full is not compared.`
  );
}

/** The repositories that ran anything, the most agent time first, as the server orders them. */
export const activeRepos = (s: Stats) =>
  s.repos.filter((r) => r.superseded.some((w) => w === null || w.ofRuns > 0) || r.trunk.length > 0);

/** The tags of up to three repositories, or how many they are. */
export function reposShown(repos: readonly string[]): string {
  if (!repos.length) return 'mine';
  return repos.length > 3 ? `${repos.length} repositories` : repos.map(repoTag).join(' + ');
}

/** Pull requests, Pushes, Crons, By hand */
function eventName(event: string): string {
  const known: Record<string, string> = {
    pull_request: 'Pull requests',
    push: 'Pushes',
    cron: 'Crons',
    manual: 'By hand',
    tag: 'Tags',
    release: 'Releases',
    deployment: 'Deployments',
    pull_request_closed: 'Pull requests closed',
    pull_request_metadata: 'Pull requests edited',
  };
  return known[event] ?? event;
}
