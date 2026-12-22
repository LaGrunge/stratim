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

// The flakes as data: the answers of GET /api/v2/flakes and of a step read
// into what the page draws, and the words it says about them. A number the
// server does not know yet is never told as none. Pure, so it is tested
// without a browser.
import type {
  FailedStep,
  FlakeFailure,
  FlakeFailurePage,
  FlakesReport,
  FlakeRunRef,
  FlakeStepRun,
  FlakesWeek,
  FlakyStep,
  FlakyStepReport,
} from '../api/generated';
import { count, dayName, hours, long } from '../format';
import { countedFrom, datesOf, daysSaid, sum, WEEK, weeksOf, type Counted, type Gap } from './weeks';

// ---------- the answers, read ----------

export interface Step {
  id: number;
  repo: string;
  /** with the values of its matrix */
  workflow: string;
  name: string;
  /** those on code that is known */
  runs: number;
  flakes: number;
  real: number;
  unknownRuns: number;
  unknownFailures: number;
  pulls: number;
  lost: number;
  lastAt?: string;
  days: { runs: number[]; flakes: number[]; real: number[]; unknown: number[] };
}

/** A step that failed and did not flake. */
export type Failed = Pick<Step, 'id' | 'repo' | 'workflow' | 'name' | 'real' | 'unknownFailures'>;

/** Up to where the days are counted, and how far back they will be. */
export interface Range extends Counted {
  /** YYYY-MM-DD; undefined when no day is counted in full yet */
  since?: string;
  historyFrom?: string;
  /** the pipelines of the days counted that are not in the numbers */
  missed: number;
}

export interface Flakes extends Range {
  days: number[];
  /** the pipelines of each day, and those of them whose code is known: a flake shows only in those */
  ran: { all: number[]; known: number[] };
  total: { flakes: number; real: number; unknownFailures: number };
  /** the runs of workflows, and those of them whose code is known */
  workflowRuns: number;
  workflowRunsKnown: number;
  commits: number;
  commitsRerun: number;
  /** the last week and the one before it: null in a number that is not counted */
  week: FlakesWeek;
  before: FlakesWeek;
  /** all of the range, the oldest first */
  weeks: FlakesWeek[];
  steps: Step[];
  /** all that flaked: more than are listed */
  stepsTotal: number;
  failed: Failed[];
  failedTotal: number;
  latest: Failure[];
  workflows: string[];
}

export interface StepReport extends Range {
  step: Step;
  first?: Failure;
  recent: Run[];
  causes: { signature: string; flakes: number; example: Failure; excerpt: Line[] }[];
  withoutCause: number;
  latest: Failure[];
}

export interface Line {
  n: number;
  text: string;
}

const KIND = { passed: 'ok', flake: 'flaky', real: 'fail' } as const;
export type RunKind = (typeof KIND)[keyof typeof KIND] | 'unknown';
export const runKind = (outcome: string | undefined): RunKind => KIND[outcome as keyof typeof KIND] ?? 'unknown';

type OfMatrix = Pick<FlakyStep, 'workflow' | 'matrix'>;
const matrixOf = ({ matrix = {} }: OfMatrix): string =>
  Object.keys(matrix)
    .sort()
    .map((k) => `${k}=${matrix[k]}`)
    .join(', ');
const workflowOf = (s: OfMatrix): string => {
  const values = matrixOf(s);
  return values ? `${s.workflow ?? ''} (${values})` : (s.workflow ?? '');
};

/** A run of a step: its number leads to the log, unless the pipeline is deleted. */
export interface RunRef {
  step: number;
  number: number;
  deleted: boolean;
}
export interface Run extends RunRef {
  kind: RunKind;
  at?: string;
  seconds?: number;
}

/** A failure of a step, with the run that passed on its code if there is one. */
export interface Failure {
  /** the step among the flaky ones */
  of: number;
  repo: string;
  workflow: string;
  matrix: string;
  name: string;
  kind: RunKind;
  at?: string;
  failed: RunRef;
  passed?: RunRef;
  /** both in the order they came: it may have passed before it failed */
  runs: (RunRef & { kind: 'fail' | 'ok' })[];
  /** which of the runs on its code it was */
  nth: string;
  commit: string;
  pull?: number;
  /** where it came from when it is of no pull request */
  origin: string;
  /** of the build: shown as text only */
  cause?: string;
  line?: number;
}

const refOf = (r: FlakeRunRef = {}): RunRef => ({
  step: r.step_id ?? 0,
  number: r.pipeline_number ?? 0,
  deleted: !!r.deleted,
});

const runOf = (r: FlakeStepRun): Run => ({
  ...refOf(r),
  kind: runKind(r.outcome),
  at: r.finished_at,
  seconds: r.duration_s,
});

export function failureOf(f: FlakeFailure): Failure {
  const failed = refOf(f.failed);
  const passed = f.passed && refOf(f.passed);
  const pull = Number(f.pull_request);
  const runs: Failure['runs'] = [{ ...failed, kind: 'fail' }];
  if (passed) {
    // by time: a step restarted late has a greater id, whichever ended first
    const before = !!f.passed_at && !!f.failed_at && Date.parse(f.passed_at) < Date.parse(f.failed_at);
    runs.splice(before ? 0 : 1, 0, { ...passed, kind: 'ok' });
  }
  return {
    of: f.flaky_step_id ?? 0,
    repo: f.repo ?? '',
    workflow: workflowOf(f),
    matrix: matrixOf(f),
    name: f.name ?? '',
    kind: runKind(f.outcome),
    at: f.failed_at,
    failed,
    passed,
    runs,
    nth: !f.runs || !f.run ? 'code not known' : f.runs === 1 ? '1 run' : `run ${f.run} of ${f.runs}`,
    commit: f.commit ?? '',
    pull: f.pull_request && f.repo && Number.isSafeInteger(pull) ? pull : undefined,
    origin: f.trigger === 'manual' ? 'manual run' : f.branch || (f.trigger ?? ''),
    cause: f.cause?.title || undefined,
    line: f.cause?.line,
  };
}

/** The failures of the pages read so far. */
export const readFailures = (pages: readonly FlakeFailurePage[]): Failure[] =>
  pages.flatMap((p) => (p.items ?? []).map(failureOf));

function rangeOf(
  r: Pick<FlakesReport, 'from' | 'to' | 'counted_since' | 'counting' | 'history_from' | 'uncounted_pipelines'>,
): Range {
  const dates = datesOf(r.from, r.to);
  return {
    dates,
    counted: countedFrom(dates, r.counted_since),
    since: r.counted_since || undefined,
    counting: !!r.counting,
    historyFrom: r.history_from || undefined,
    missed: r.uncounted_pipelines ?? 0,
  };
}

const failedOf = (s: FailedStep): Failed => ({
  id: s.id ?? 0,
  repo: s.repo ?? '',
  workflow: workflowOf(s),
  name: s.name ?? '',
  real: s.real ?? 0,
  unknownFailures: s.unknown_failures ?? 0,
});

/** The numbers of the days: null before `counted`, where none is read. */
const numbers = (days: readonly (number | null)[] | undefined) => (days ?? []).map((n) => n ?? 0);

const stepOf = (s: FlakyStep): Step => ({
  ...failedOf(s),
  runs: s.runs ?? 0,
  flakes: s.flakes ?? 0,
  unknownRuns: s.unknown_runs ?? 0,
  pulls: s.pulls_hit ?? 0,
  lost: s.lost_s ?? 0,
  lastAt: s.last_flake_at,
  days: {
    runs: numbers(s.runs_day),
    flakes: numbers(s.flakes_day),
    real: numbers(s.real_day),
    unknown: numbers(s.unknown_runs_day),
  },
});

export function readFlakes(r: FlakesReport): Flakes {
  const t = r.total ?? {};
  const steps = (r.steps ?? []).map(stepOf);
  const failed = (r.never_flaked ?? []).map(failedOf);
  return {
    ...rangeOf(r),
    days: numbers(t.flakes_day),
    ran: { all: numbers(t.pipelines_day), known: numbers(t.pipelines_known_day) },
    total: { flakes: t.flakes ?? 0, real: t.real ?? 0, unknownFailures: t.unknown_failures ?? 0 },
    workflowRuns: t.workflow_runs ?? 0,
    workflowRunsKnown: t.workflow_runs_known ?? 0,
    commits: t.commits ?? 0,
    commitsRerun: t.commits_rerun ?? 0,
    week: r.weeks?.at(-1) ?? {},
    before: r.weeks?.at(-2) ?? {},
    weeks: r.weeks ?? [],
    steps,
    stepsTotal: r.steps_total ?? steps.length,
    failed,
    failedTotal: r.never_flaked_total ?? failed.length,
    latest: (r.latest ?? []).map(failureOf),
    workflows: r.workflows ?? [],
  };
}

export const linesOf = (lines: readonly { n?: number; text?: string }[] | undefined): Line[] =>
  (lines ?? []).map((l) => ({ n: l.n ?? 0, text: l.text ?? '' }));

export function readStep(r: FlakyStepReport): StepReport {
  return {
    ...rangeOf(r),
    step: stepOf(r.step ?? {}),
    first: r.first && failureOf(r.first),
    recent: (r.recent ?? []).map(runOf),
    causes: (r.causes ?? []).map((c) => {
      const kind = c.example?.cause?.kind;
      const signature = c.signature ?? '';
      return {
        // the kind is of the server's own, not of the log
        signature: kind && signature.startsWith(kind + ': ') ? signature.slice(kind.length + 2) : signature,
        flakes: c.flakes ?? 0,
        example: failureOf(c.example ?? {}),
        excerpt: linesOf(c.excerpt),
      };
    }),
    withoutCause: r.without_cause ?? 0,
    latest: (r.latest ?? []).map(failureOf),
  };
}

/** The steps whose name has the text, in the order asked for: the server's is by flakes. */
export function listed(steps: readonly Step[], q: string | undefined, byLost: boolean): Step[] {
  const has = named(q);
  const out = steps.filter((s) => has(s.name));
  return byLost ? out.sort((a, b) => b.lost - a.lost) : out;
}

/** Whether a name has the text, in any case. */
export function named(q: string | undefined): (name: string | undefined) => boolean {
  const text = q?.trim().toLowerCase();
  return (name) => !text || !!name?.toLowerCase().includes(text);
}

// ---------- words ----------

/** 8.7%, 10%; less than what it shows, never none */
export function percent(part: number, of: number): string {
  if (!of) return '–';
  const p = (part / of) * 100;
  if (p >= 9.95) return Math.round(p) + '%';
  return part && p < 0.05 ? '<0.1%' : p.toFixed(1) + '%';
}

/** 6h 05m, 24m */
export const lost = (s: number) => (s >= 59.5 * 60 ? long(s) : hours(s));

/** 9 flakes, 1 real failure and 2 on code not known */
export function failuresSaid(s: Pick<Step, 'flakes' | 'real' | 'unknownFailures'>): string {
  const parts = [count(s.flakes, 'flake'), count(s.real, 'real failure')];
  if (s.unknownFailures) parts.push(`${s.unknownFailures} on code not known`);
  const last = parts.pop();
  return `${parts.join(', ')} and ${last}`;
}

export const failuresOf = (s: Pick<Step, 'flakes' | 'real' | 'unknownFailures'>) =>
  s.flakes + s.real + s.unknownFailures;

/** What a step did on a day, for its cell. */
export interface Cell {
  /** none: it did not run, as far as it is counted */
  look: 'none' | 'open' | 'unknown' | 'ran' | 'f1' | 'f2' | 'f3';
  flakes: number;
  real: number;
  words: string;
}

export function cellOf(s: Step, d: number, counted: number): Cell {
  if (d < counted) return { look: 'open', flakes: 0, real: 0, words: 'not counted in full' };
  const [runs, flakes, real, unknown] = [s.days.runs, s.days.flakes, s.days.real, s.days.unknown].map((a) => a[d] ?? 0);
  const words: string[] = [];
  if (runs)
    words.push(`${count(flakes!, 'flake')}${real ? `, ${count(real, 'real failure')}` : ''} in ${count(runs, 'run')}`);
  if (unknown) words.push(`${count(unknown, 'run')} on code not known`);
  return {
    look: flakes ? (`f${Math.min(3, flakes)}` as Cell['look']) : runs ? 'ran' : unknown ? 'unknown' : 'none',
    flakes: flakes!,
    real: real!,
    words: words.join('; ') || 'did not run',
  };
}

/** Why no flakes of some pipelines tells nothing: none ran, or of none the code is known. */
type Untold = 'idle' | 'unknown';
const untold = (all: number | null | undefined, known: number | null | undefined): Untold | undefined =>
  all === 0 ? 'idle' : all && known === 0 ? 'unknown' : undefined;
const untoldWeek = (w: FlakesWeek) => untold(w.pipelines, w.pipelines_known);
/** The same of the days counted from one on. */
const untoldFrom = ({ ran }: Pick<Flakes, 'ran'>, from: number) =>
  ran.all.length ? untold(sum(ran.all.slice(from)), sum(ran.known.slice(from))) : undefined;

const UNTOLD: Record<Untold, string> = { idle: 'no pipeline ran', unknown: 'the code that ran is not known' };

/** Why no flakes are told of a day, if none are. */
export function dayGap(f: Pick<Flakes, 'counted' | 'ran'>, d: number): Gap | undefined {
  if (d < f.counted) return { words: 'not counted in full' };
  const why = untold(f.ran.all[d], f.ran.known[d]);
  return why && { words: UNTOLD[why], idle: why === 'idle' };
}

/** A share under 4 fifths of another: fewer flakes there may only be fewer known, so they are not compared. */
const under = (a: number, b: number) => 5 * a < 4 * b;

/** Why the last week is not compared with the one before; nothing when it is. */
function apart({ week, before }: Pick<Flakes, 'week' | 'before'>): Untold | 'less' | 'more' | undefined {
  const why = untoldWeek(before);
  if (why) return why;
  if (!week.pipelines || !before.pipelines) return undefined;
  // the shares, both times all of the two: whole numbers
  const now = (week.pipelines_known ?? 0) * before.pipelines;
  const was = (before.pipelines_known ?? 0) * week.pipelines;
  return under(was, now) ? 'less' : under(now, was) ? 'more' : undefined;
}

export interface Lead {
  value: string;
  title: string;
  /** what it is compared with, or why it is not */
  before: string;
  change?: { text: string; tone: 'ok' | 'bad' };
}

/** The flakes of the last 7 days, or of its days counted so far, against the 7 before. */
export function lead(f: Flakes): Lead {
  const last = weeksOf(f.days, f.counted).at(-1);
  const n = f.week.flakes ?? undefined;
  if (n === undefined) {
    if (!last?.days) return { value: '–', title: 'flakes in 7 days', before: 'not counted in full yet' };
    const why = untoldFrom(f, last.first + WEEK - last.days);
    const days = daysSaid(f, WEEK);
    if (why) return { value: '–', title: `flakes in ${days}`, before: UNTOLD[why] };
    return {
      value: String(last.sum),
      title: `${last.sum === 1 ? 'flake' : 'flakes'} in ${days}`,
      before: 'a week is compared once it is counted in full',
    };
  }
  const none = untoldWeek(f.week);
  if (none) return { value: '–', title: 'flakes in 7 days', before: UNTOLD[none] };
  const title = `${n === 1 ? 'flake' : 'flakes'} in 7 days`;
  const was = f.before.flakes ?? undefined;
  if (was === undefined) return { value: String(n), title, before: 'the week before is not counted in full' };
  const why = apart(f);
  if (why)
    return {
      value: String(n),
      title,
      before:
        why === 'idle'
          ? 'no pipeline ran the week before'
          : why === 'unknown'
            ? 'the code of the week before is not known'
            : `${was} the week before, when ${why} of the code was known`,
    };
  const change = was && was !== n ? Math.round(((n - was) / was) * 100) : 0;
  return {
    value: String(n),
    title,
    before: `${was} the week before`,
    change: change
      ? { text: `${change < 0 ? '−' : '+'}${Math.abs(change)}%`, tone: change < 0 ? 'ok' : 'bad' }
      : undefined,
  };
}

/** A number of the last week, and what is said after it. */
export interface Fact {
  value: string;
  rest?: string;
  /** said where there is room */
  more?: string;
}
const NOT_COUNTED: Fact = { value: '–', rest: 'not counted in full yet' };

/** 1 in 5 pipelines hits a flake: of those whose code is known. */
export function chance({ week }: Pick<Flakes, 'week'>): Fact {
  const { pipelines_known: known, pipelines_hit: hit, pipelines: all } = week;
  if (typeof known !== 'number' || typeof hit !== 'number') return NOT_COUNTED;
  if (!all) return { value: '–', rest: 'no pipeline ran' };
  if (!known) return { value: '–', rest: 'the code of no pipeline is known' };
  if (!hit) return { value: 'none', rest: `of ${count(known, 'pipeline')}`, more: 'hit a flake' };
  // under that a whole number is far off: 33 of 50 is no 1 in 2
  return known / hit >= 2.5
    ? { value: `1 in ${Math.round(known / hit)}`, rest: 'pipelines', more: 'hits a flake' }
    : { value: `${hit} of ${known}`, rest: 'pipelines', more: 'hit a flake' };
}

/** A number of the last week, and that of the week before when the two can be compared. */
export function weekFact(f: Pick<Flakes, 'week' | 'before'>, key: 'lost_s' | 'pulls_hit'): Fact {
  const [now, was] = [f.week[key], f.before[key]];
  if (typeof now !== 'number') return NOT_COUNTED;
  const why = untoldWeek(f.week);
  if (why) return { value: '–', rest: UNTOLD[why] };
  const say = key === 'lost_s' ? lost : String;
  return { value: say(now), rest: typeof was === 'number' && !apart(f) ? `${say(was)} before` : undefined };
}

/** The share of the workflow runs whose code is known under which it is said on top. */
const MOSTLY = 0.9;

/** Where a flake cannot show: said under the list. */
export function reachSaid(f: Flakes): string {
  const unknown = f.workflowRuns - f.workflowRunsKnown;
  return (
    `A flake shows only on code that ran more than once: ${f.commitsRerun} of ${count(f.commits, 'commit')} did.` +
    (unknown > 0 ? ` ${unknownSaid(f)}` : '')
  );
}
const unknownSaid = (f: Flakes) =>
  `The code of ${f.workflowRuns - f.workflowRunsKnown} of ${count(f.workflowRuns, 'workflow run')} is not known: no flake is told in those.`;

const missedSaid = ({ missed }: Range) =>
  `${count(missed, 'pipeline')} of the days counted ${missed === 1 ? 'is' : 'are'} not in the numbers`;

/** Up to where the days are counted, and what of them is not; nothing when all is. */
export function rangeSaid(r: Range): string | undefined {
  const words: string[] = [];
  if (r.counted) {
    const back = r.historyFrom ? `, back to ${dayName(r.historyFrom)},` : '';
    words.push(
      r.since ? `Every day since ${dayName(r.since)} is counted.` : 'No day is counted in full yet.',
      r.counting ? `The days before${back} are still being counted` : 'The days before are not counted.',
    );
  }
  if (r.missed) {
    if (r.counting && r.counted) words.push(words.pop() + '.');
    words.push(missedSaid(r));
  }
  const more = r.missed || (r.counted && r.counting);
  return words.length ? words.join(' ') + (more ? ': there may be more flakes than are shown.' : '') : undefined;
}

/** What a sum of a step is of: also the flakes found so far in days not counted in full are in it. */
export const sumOf = (r: Range): string =>
  !r.counted
    ? `in ${daysSaid(r)}`
    : r.counting
      ? `so far in ${r.dates.length} days`
      : `in what is counted of ${r.dates.length} days`;

/** What is not counted, or cannot be told, said once on top of the page; nothing when little is. */
export function gapSaid(f: Flakes): string | undefined {
  const words: string[] = [];
  const range = rangeSaid(f);
  if (range) words.push(range);
  if (f.workflowRuns && f.workflowRunsKnown < MOSTLY * f.workflowRuns) words.push(unknownSaid(f));
  return words.join(' ') || undefined;
}

export interface Nothing {
  kind: 'counting' | 'idle' | 'unknown' | 'once' | 'none';
  title: string;
  text: string;
}

/** The filters whose answer may be empty for what they leave out. */
export interface Asked {
  workflow?: string;
  manual?: true;
}

/** Why no step is listed: each reason is another thing to do. */
export function nothing(f: Flakes, asked: Asked = {}): Nothing | undefined {
  if (f.steps.length) return undefined;
  const days = daysSaid(f);
  // what the filters leave out may be where the flakes are
  const left =
    (asked.workflow ? ` Only the workflow ${asked.workflow} is looked at.` : '') +
    (asked.manual ? '' : ' Pipelines started by hand are left out.');
  const more =
    (f.counting ? ' Older days are still being counted.' : '') + (f.missed ? ` ${missedSaid(f)}.` : '') + left;
  if (f.counting && f.counted >= f.dates.length)
    return {
      kind: 'counting',
      title: 'The last weeks are being counted',
      text:
        (f.historyFrom ? `Flakes go back to ${dayName(f.historyFrom)}. ` : '') +
        'The workflows that ended before are counted now, the newest first. No flake was found so far; the first ones appear here by themselves.' +
        left,
    };
  if (!f.workflowRuns)
    return {
      kind: 'idle',
      title: asked.workflow ? `No run of ${asked.workflow} ended in ${days}` : `No workflow ended in ${days}`,
      text: 'A step is looked at once its workflow has ended.' + more,
    };
  if (!f.workflowRunsKnown)
    return {
      kind: 'unknown',
      title: 'Flakes cannot be told: the code that ran is not known',
      text:
        `A flake is a step that failed and passed on the same code. None of the ${count(f.workflowRuns, 'workflow run')} in ${days} told which commit it checked out, ` +
        'so their failures are compared with nothing. The agent reports the commit with the clone step: an older agent does not, nor does a workflow without that step.' +
        more,
    };
  const rest = f.workflowRunsKnown < f.workflowRuns ? ' ' + unknownSaid(f) : '';
  if (!f.commitsRerun)
    return {
      kind: 'once',
      title: `Nothing ran twice in ${days}`,
      text: `A flake shows only when the same code runs more than once. ${f.commits === 1 ? 'The one commit' : `Each of the ${f.commits} commits`} ran once, so whether a step flakes is not known.${rest}${more}`,
    };
  return {
    kind: 'none',
    title: `No step was seen to flake in ${days}`,
    text: `A flake shows only when the same code runs more than once. Of ${count(f.commits, 'commit')}, ${f.commitsRerun} did, and no step both failed and passed on one of them.${rest}${more}`,
  };
}

/** Why the list of the failures of a step is empty: of a day, or of all of them. */
export function noFailure(r: Range & Pick<StepReport, 'step'>, day?: string): string {
  const said = (when: string, ran: number) => {
    if (r.missed) return `No ${ran ? 'failure' : 'run'} of it is known ${when}: ${missedSaid(r)}.`;
    return `It did not ${ran ? 'fail' : 'run'} ${when}.`;
  };
  const { runs, unknownRuns, days } = r.step;
  if (day === undefined) return said(`in ${daysSaid(r)}`, runs + unknownRuns);
  const d = r.dates.indexOf(day);
  if (d < 0) return `${dayName(day)} is not one of ${daysSaid({ ...r, counted: 0 })}: its failures are not told here.`;
  if (d < r.counted)
    return `${dayName(day)} is not counted in full${r.counting ? ' yet' : ''}, so whether the step failed then is not known.`;
  return said('on that day', (days.runs[d] ?? 0) + (days.unknown[d] ?? 0));
}

/** That a step has no flake, as far as that is known. */
export function noFlake(r: StepReport): string {
  const { runs, unknownRuns: unknown } = r.step;
  if (unknown && !runs)
    return `Whether it flaked in ${daysSaid(r)} is not known: nor is the code of ${unknown === 1 ? 'its one run' : `any of its ${unknown} runs`}.`;
  return (
    `No flake of it was seen in ${daysSaid(r)}.` +
    (unknown ? ` The code of ${count(unknown, 'run')} is not known: no flake is told in those.` : '')
  );
}

/** Changes with the failures of a step: what was read of them before is of another list. */
export const failuresStamp = ({ dates, since, step: s }: StepReport): string =>
  [dates[0], dates.at(-1), since, s.flakes, s.real, s.unknownFailures, s.lastAt].join();

export const RUN_SAID: Record<RunKind, string> = {
  ok: 'passed',
  flaky: 'flaked',
  fail: 'failed for real',
  unknown: 'failed, code not known',
};

/** Dec 1 and 21:17, UTC as the days are */
export function when(at: string | undefined): [string, string] {
  if (!at) return ['', ''];
  const iso = new Date(at).toISOString();
  return [dayName(iso), iso.slice(11, 16)];
}

/** The lines of a brief: which are heads or quotes, and which are in a fence. */
export function briefLines(text: string): { text: string; look?: 'head' | 'quote' | 'fence' }[] {
  let fence: string | undefined;
  return text.split('\n').map((line) => {
    const ticks = /^`{3,}/.exec(line)?.[0];
    if (fence === undefined ? ticks : line === fence) {
      fence = fence === undefined ? ticks : undefined;
      return { text: line, look: 'fence' };
    }
    if (fence !== undefined) return { text: line };
    return { text: line, look: line.startsWith('#') ? 'head' : line.startsWith('>') ? 'quote' : undefined };
  });
}
