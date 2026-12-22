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
// readSteps. Pure, so it is tested without a browser.
import type { StatsEvent, StatsReport, StatsStep, StatsSteps } from '../api/generated';
import { count, dayName, hours, long, longPair } from '../format';
import { repoTag } from './pipeline';
import { lastWeeks, sum, WEEK, weeksOf } from './weeks';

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
  /** the server still counts days from before it began to, back to historyFrom */
  counting: boolean;
  historyFrom?: string;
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
    counting: !!r.counting,
    historyFrom: r.history_from || undefined,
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

/** The steps of a workflow, and from which day on they are counted: read apart from the report, it may be another. */
export function readSteps(r: StatsSteps): { rows: Row[]; counted: number } {
  const counted = countedFrom(datesOf(r.from, r.to), r.counted_since);
  const rows = (r.steps ?? []).map((s) => ({
    key: s.name ?? '',
    name: s.name ?? '',
    ...sumsOf(s),
    medians: mediansOf(s, counted),
  }));
  return { rows, counted };
}

// ---------- words ----------

export interface Said {
  text: string;
  tone?: 'ok' | 'bad';
}
export const SAME: Said = { text: 'no change' };

/**
 * The server's own bounds (server/view/stats.go; the test compares them): from
 * when a median has changed, of which workflows it tells the one that slowed
 * most, and how many pull requests. Times in seconds.
 */
export const BOUNDS = { part: 0.05, seconds: 10, agent: 10 * 3600, runs: 5, pulls: 20 } as const;
/** The days the runs of a default branch are told of. */
export const TRUNK_DAYS = 14;

/** The last n days (all without it) as far as they are counted: these 28 days, the last 14 days, the 3 days counted so far. */
export function daysSaid(s: Pick<Stats, 'dates' | 'counted' | 'counting'>, n = s.dates.length): string {
  const all = s.dates.length;
  const whole = Math.min(n, all - s.counted);
  if (whole < n) return `the ${count(whole, 'day')} counted${s.counting ? ' so far' : ''}`;
  return n < all ? `the last ${n} days` : `these ${n} days`;
}

/** From when a change of a sum is told. */
const SUM_PART = 0.03;

/** 4m slower, 40s faster, no change; nothing when either week is not known. */
export function slower(now: number | null, before: number | null): Said | undefined {
  if (now === null || before === null) return undefined;
  const d = Math.abs(now - before);
  if (d < BOUNDS.seconds || d < BOUNDS.part * before) return SAME;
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
  const percent = Math.round(Math.abs(part) * 100);
  // something is left: never 100% less
  return { text: part > 0 ? `${percent}% more` : `${Math.min(99, percent)}% less` };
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
  const last = weeksOf(s.total.agent, s.counted).at(-1) ?? { first: 0, days: 0, sum: 0 };
  const [now, before] = lastWeeks(s.total.agent, s.counted);
  const pipelines = weeksOf(s.total.pipelines, s.counted);
  const n = pipelines.at(-1)?.sum ?? 0;
  const [, was] = lastWeeks(s.total.pipelines, s.counted);
  const [, value, unit] = /^(<?[\d.]+)(\w)$/.exec(hours(last.sum))!;
  let title = 'of agent time in 7 days';
  if (now === null) title = `of agent time in ${daysSaid(s, WEEK)}`;
  else if (before === 0) title += ', none in the week before';
  else if (now === 0) title += `, ${hours(before!)} in the week before`;
  else if (before !== null) {
    const m = more(now, before)!;
    title += m === SAME ? ', about as much as the week before' : `, ${m.text} than the week before`;
  }
  const a: Answer = { value: value!, unit: unit!, title, pipelines: { now: n, before: was ?? undefined } };
  if (n) {
    const each = last.sum / n;
    a.each = { now: long(each) };
    if (before && was) {
      const eachWas = before / was;
      const said = more(each, eachWas)!;
      a.each.before = long(eachWas);
      if (said !== SAME) {
        [a.each.now, a.each.before] = longPair(each, eachWas);
        a.each.said = { ...said, tone: each > eachWas ? 'bad' : 'ok' };
      }
    }
  }
  return a;
}

/** What slowed most: the step of the workflow when one did, else the workflow itself. */
export function slowedWords(s: Stats): { workflow: string; step?: string; now: string; before: string } | undefined {
  if (!s.slowed) return undefined;
  const { workflow, step } = s.slowed;
  const [now, before] = longPair((step ?? s.slowed).now, (step ?? s.slowed).before);
  return { workflow, step: step?.name, now, before };
}

/** A measure of a repository: its number, or in words (none) why there is not one, and what it was. */
export interface Measured {
  now: string;
  none?: boolean;
  before?: Said;
}
const none = (now: string): Measured => ({ now, none: true });

/** How long the pushes of a repository wait: 53m, 4m slower. */
export function verdictWords({ verdict: v, superseded }: RepoStats): Measured {
  if (v.now !== null) return { now: long(v.now), before: slower(v.now, v.before) };
  const week = superseded.at(-1);
  return week ? none(week.ofRuns ? 'no verdict' : 'no runs') : { now: '–' };
}

/** 2 of 10, was 2 of 9: worse or better from 5 points of the share on, less than one run in ten. */
export function redWords(red: RepoStats['red']): Measured {
  if (!red.now) return { now: '–' };
  const now: Measured = red.now[1] ? { now: `${red.now[0]} of ${red.now[1]}` } : none('no runs');
  if (!red.before) return now;
  if (!red.before[1]) return { ...now, before: { text: 'no runs before' } };
  const d = red.now[1] ? red.now[0] / red.now[1] - red.before[0] / red.before[1] : 0;
  return {
    ...now,
    before: { text: `was ${red.before[0]} of ${red.before[1]}`, tone: d > 0.05 ? 'bad' : d < -0.05 ? 'ok' : undefined },
  };
}

type RepoWeek = RepoStats['superseded'][number] | undefined;

/** The share of a week's agent time that was superseded, in percent; null when not counted, or nothing ran. */
export const shareOf = (w: RepoWeek) => (w && w.of ? (w.s / w.of) * 100 : null);

/** The share of a week, or why it has none: 4%, no runs, no agent time, not counted. */
export function shareWords(w: RepoWeek): string {
  const share = shareOf(w);
  if (share !== null) return Math.round(share) + '%';
  return !w ? 'not counted' : w.ofRuns ? 'no agent time' : 'no runs';
}

/** 4%, was 8%: worse or better from 2 points on. */
export function supersededWords(weeks: RepoStats['superseded']): Measured {
  const [last, prev] = [weeks.at(-1), weeks.at(-2)];
  if (!last) return { now: '–' };
  const [now, before] = [shareOf(last), shareOf(prev)];
  if (now === null) return none(shareWords(last));
  const text = shareWords(last);
  if (before === null) return { now: text, before: prev ? { text: 'none before' } : undefined };
  const d = Math.round(now) - Math.round(before);
  return { now: text, before: { text: `was ${shareWords(prev)}`, tone: d >= 2 ? 'bad' : d <= -2 ? 'ok' : undefined } };
}

/** What is not counted in full, said once on top of the page; nothing when all is. */
export function gapWords(s: Stats): string | undefined {
  if (s.counted === 0 || !s.since) return undefined;
  const from = s.historyFrom && dayName(s.historyFrom);
  const before = s.counting
    ? `those ${from ? `back to ${from}` : 'before'} are still being counted`
    : 'none from before';
  return (
    `Every pipeline since ${dayName(s.since)} is counted, ${before}. ` +
    `Sums over the ${s.dates.length} days hold only what is counted; a week not counted in full is not compared.`
  );
}

/** The repositories that ran anything, the most agent time first, as the server orders them. */
export const activeRepos = (s: Stats) => {
  const worked = new Set(s.workflows.map((w) => w.repoId));
  // a week not counted tells nothing
  return s.repos.filter((r) => worked.has(r.id) || r.trunk.length > 0 || r.superseded.some((w) => w && w.ofRuns > 0));
};

/** The red runs of the default branches, the newest first, of the days counted. */
export const redRuns = (s: Stats, repos: readonly RepoStats[]) =>
  repos
    .flatMap((r) =>
      r.trunk.filter((t) => t.red && (!s.since || (t.endedAt ?? '') >= s.since)).map((t) => ({ ...t, r })),
    )
    .sort((a, b) => ((a.endedAt ?? '') < (b.endedAt ?? '') ? 1 : -1));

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
