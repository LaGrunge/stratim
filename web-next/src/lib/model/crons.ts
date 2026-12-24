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

// The crons of a repository, as its settings list them: what each did last,
// why one is broken and since when, when it runs next, and their order. The
// rows are those of Main (GET /api/v2/heads); the zone, and whether a cron is
// of a file, only who may push is told.
import type { Cron } from '../api/crons';
import type { HeadMissed, HeadView, RunCell } from '../api/types';
import type { Show } from './cronsSearch';
import { heldFor, isEnded, median, newestWord, standOf, streak, streakCount, type Stand } from './heads';
import { kindOf } from './kind';
import { scheduleWords } from './schedule';

// ---- times: in the zone of the cron ----

export const WEEK = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
export const DAY_MS = 86_400_000;
const p2 = (n: number) => String(n).padStart(2, '0');

/** The clock of a zone at a moment, as a Date to be read by its UTC methods. */
export function clockIn(ms: number, zone = 'UTC'): Date {
  if (zone === 'UTC') return new Date(ms);
  try {
    const at: Record<string, number> = {};
    const format = new Intl.DateTimeFormat('en-US', {
      timeZone: zone,
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      hourCycle: 'h23',
    });
    for (const { type, value } of format.formatToParts(ms)) at[type] = Number(value);
    return new Date(Date.UTC(at.year!, at.month! - 1, at.day!, at.hour!, at.minute!));
  } catch {
    // a zone the server knows and the browser does not
    return new Date(ms);
  }
}

export const hhmm = (d: Date) => `${p2(d.getUTCHours())}:${p2(d.getUTCMinutes())}`;
export const date = (d: Date) => `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}`;

/** Berlin of Europe/Berlin; nothing of UTC, which is not told. */
export const zoneName = (zone: string | undefined): string =>
  !zone || zone === 'UTC' ? '' : zone.slice(zone.lastIndexOf('/') + 1).replaceAll('_', ' ');

/** "Fri 01:00" */
export function weekTime(iso: string, zone?: string): string {
  const d = clockIn(Date.parse(iso), zone);
  return `${WEEK[d.getUTCDay()]} ${hhmm(d)}`;
}

/** "19 Dec" */
export const dateOf = (iso: string, zone?: string): string => date(clockIn(Date.parse(iso), zone));

/** "today at 21:00", "yesterday at 21:00", "on Mon 21 Dec at 07:00 Berlin" */
export function dayTime(iso: string, now: number, zone?: string): string {
  const d = clockIn(Date.parse(iso), zone);
  const days = Math.floor(clockIn(now, zone).getTime() / DAY_MS) - Math.floor(d.getTime() / DAY_MS);
  const day = days === 0 ? 'today' : days === 1 ? 'yesterday' : `on ${WEEK[d.getUTCDay()]} ${date(d)}`;
  return `${day} at ${hhmm(d)} ${zoneName(zone)}`.trimEnd();
}

/** "in 27 min", "in 5 h", "in 1 day", "in 3 days"; "now" once it is past. */
export function inWords(iso: string, now: number): string {
  const m = Math.round((Date.parse(iso) - now) / 60_000);
  if (m < 1) return 'now';
  if (m < 60) return `in ${m} min`;
  const h = Math.round(m / 60);
  if (h < 24) return `in ${h} h`;
  const d = Math.round(m / 1440);
  return `in ${d} day${d === 1 ? '' : 's'}`;
}

/** "40 s", "38 min", "1 h 36" */
export function took(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${p2(m % 60)}`;
}

// ---- a row ----

/** Why a cron is broken: in a word, and in full. */
export interface Trouble {
  kind: 'red' | 'branch' | 'filtered' | 'missed';
  word: string;
  /** what happened, and when */
  what: string;
  /** why, and what was before */
  why: string;
}

export interface CronRow {
  name: string;
  h: HeadView;
  /** how it stands, by the rule of Main */
  stand: Stand;
  /** what its newest run does, also of one that is off or red; none that ended */
  going?: 'running' | 'queued' | 'waits';
  /** what only who may push is told, and changes */
  cron?: Cron;
  /** of a file of the repository, not made in the settings */
  file: boolean;
  /** the branch it runs on, when that is not the default one */
  branch?: string;
  zone?: string;
  words?: string;
  expression?: string;
  trouble?: Trouble;
}

/** The newest run that told whether it is green or red. */
export const lastDone = (h: HeadView): RunCell | undefined => h.runs.findLast(isEnded);
const isRed = (r: RunCell | undefined) => !!r && kindOf(r.status) === 'fail';
export const sentence = (s: string) => s[0]!.toUpperCase() + s.slice(1) + (/[.!?…]$/.test(s) ? '' : '.');

function missedWhy(h: HeadView, m: HeadMissed, now: number, zone?: string): Trouble {
  const at = dayTime(m.at, now, zone);
  if (m.code === 'filtered')
    return {
      kind: 'filtered',
      word: 'Did not start',
      what: 'No workflow runs on it.',
      why: `It was due ${at}, and the \`when\` of every workflow leaves it out.`,
    };
  const last = h.runs.at(-1);
  const why = [
    m.code === 'branch'
      ? `The forge has no branch ${h.branch}, or the access token may not read it.`
      : sentence(m.text || 'it could not start'),
    m.retry_at ? `It is tried again ${inWords(m.retry_at, now)}.` : m.code === 'late' ? '' : 'It is not tried again.',
    last?.started_at ? `It ran last on ${dateOf(last.started_at, zone)}.` : '',
  ];
  return {
    kind: m.code === 'branch' ? 'branch' : 'missed',
    word: 'Did not start',
    what: `Did not start ${at}.`,
    why: why.filter(Boolean).join(' '),
  };
}

function redWhy(h: HeadView, zone?: string): Trouble {
  const word = redWord(h);
  const since = h.red_since?.finished_at;
  const step = h.failed_steps[0];
  const cause = step?.cause?.title ?? (step?.exit_code === undefined ? '' : `exit ${step.exit_code}`);
  const what = [
    word + (streak(h.runs) > 1 ? ' in a row' : ''),
    since && `since ${dateOf(since, zone)}`,
    h.break?.confirmed === false && 'not the same failure',
  ];
  const why = [
    step && sentence(`The last: ${step.workflow} › ${step.name}${cause && ': ' + cause}`),
    h.last_green ? `Green last in #${h.last_green.number}.` : 'No green run is known.',
  ];
  return { kind: 'red', word, what: what.filter(Boolean).join(', ') + '.', why: why.filter(Boolean).join(' ') };
}

/** Red 6 times; of one run Red alone. */
const redWord = (h: HeadView) => (streak(h.runs) > 1 ? `Red ${streakCount(h)} times` : 'Red');

/** The newest run by itself, whatever is told of its cron. */
function goingOf(h: HeadView, now: number): CronRow['going'] {
  const kind = kindOf(h.runs.at(-1)?.status ?? '');
  if (kind !== 'run' && kind !== 'pend') return undefined;
  const alone: HeadView = { ...h, state: 'running', disabled: undefined, missed: undefined, red_since: null };
  return standOf(alone, now) as CronRow['going'];
}

export function cronRow(h: HeadView, cron: Cron | undefined, now: number, main?: string): CronRow {
  const zone = cron?.timezone || undefined;
  const expression = h.schedule || cron?.schedule;
  const stand = standOf(h, now);
  return {
    name: h.name,
    h,
    stand,
    going: goingOf(h, now),
    cron,
    // a name with a slash is kept for those of files
    file: cron?.managed ?? h.name.includes('/'),
    branch: main === h.branch ? undefined : h.branch,
    zone,
    expression,
    words: expression && scheduleWords(expression),
    trouble: stand === 'missed' ? missedWhy(h, h.missed!, now, zone) : stand === 'red' ? redWhy(h, zone) : undefined,
  };
}

/** In what the rows and the settings do not agree, as one is read before the other: empty when they do. */
export function cronsApart(heads: readonly HeadView[], crons: readonly Cron[]): string {
  const set = new Map(crons.map((c) => [c.name, c]));
  const apart = heads.filter((h) => {
    const c = set.get(h.name);
    set.delete(h.name);
    return !c || c.enabled === !!h.disabled || (!!h.schedule && c.schedule !== h.schedule);
  });
  return [...apart.map((h) => `${h.name} ${h.schedule} ${h.disabled}`), ...set.keys()].join('\n');
}

export interface Result {
  text: string;
  sub: string;
  tone: 'red' | 'run' | 'calm';
  /** the run `sub` tells of */
  run?: number;
}

const GOING = { running: 'runs', queued: 'is queued', waits: 'waits' };

/** What it did last, or does now; `boxed` when a box under it tells what is wrong. */
export function resultOf(r: CronRow, now: number, boxed: boolean): Result {
  const { h, stand, going } = r;
  if (stand === 'missed') return { text: r.trouble!.word, sub: '', tone: 'red' };
  // no box tells that it is red
  if (stand === 'once') return { text: 'Red once', sub: newestWord(h, now) || 'not confirmed', tone: 'red' };
  // that it runs again does not hide that it is red
  if (going && r.trouble && !boxed) {
    const run = h.runs.at(-1)!.number;
    return { text: r.trouble.word, sub: `#${run} ${GOING[going]}`, tone: 'red', run };
  }
  if (going === 'waits') return { text: 'Waits', sub: 'for an agent', tone: 'run' };
  if (going === 'queued') {
    const held = heldFor(h);
    return { text: held ? 'Waiting' : 'Queued', sub: held ?? '', tone: 'run' };
  }
  if (going) {
    const began = h.runs.at(-1)?.started_at;
    const usual = median(h.runs);
    return {
      text: began ? `Runs, ${took((now - Date.parse(began)) / 1000)}` : 'Runs',
      sub: usual === undefined ? '' : `usually ${took(usual)}`,
      tone: 'run',
    };
  }
  const done = lastDone(h);
  if (!done) return { text: '', sub: '', tone: 'calm' };
  const sub = done.duration_s === undefined ? '' : took(done.duration_s);
  return isRed(done) ? { text: redWord(h), sub, tone: 'red' } : { text: 'Green', sub, tone: 'calm' };
}

/** What stands where the trouble was told, once it is over: the row keeps its place and its height. */
export function overNow(r: CronRow): string {
  if (r.stand === 'off') return 'It is off now.';
  if (r.going) return 'It runs again.';
  const done = lastDone(r.h);
  if (!done) return 'It is to run again.';
  return isRed(done)
    ? `Red once, #${done.number}, not confirmed: it may be a flake.`
    : `Green again in #${done.number}.`;
}

// ---- the list ----

const rank = (r: CronRow) => (r.trouble ? 0 : r.stand === 'off' ? 3 : r.going ? 1 : 2);

/** The broken first, then those that run, then by the next start; those that are off last. */
export function sortCrons(rows: readonly CronRow[]): CronRow[] {
  const next = (r: CronRow) => (r.h.next_at ? Date.parse(r.h.next_at) : Infinity);
  return [...rows].sort(
    (a, b) => rank(a) - rank(b) || (rank(a) && next(a) - next(b)) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0),
  );
}

/**
 * How the list was laid out when it was opened: an update changes what a row
 * says, not where it stands nor whether it is open, till the reader takes
 * another view or comes back.
 */
export interface Held {
  order: readonly string[];
  /** told with why they are broken */
  boxed: ReadonlySet<string>;
  /** not folded on a phone: something is wrong with them, or they run */
  open: ReadonlySet<string>;
}

export function hold(rows: readonly CronRow[]): Held {
  const of = (is: (r: CronRow) => boolean) => new Set(rows.filter(is).map((r) => r.name));
  return {
    order: sortCrons(rows).map((r) => r.name),
    boxed: of((r) => !!r.trouble),
    open: of((r) => !!r.trouble || r.stand === 'once' || !!r.going),
  };
}

/** The rows in their places; those that came since are at the end. */
export function inPlace(rows: readonly CronRow[], held: Held): CronRow[] {
  const at = new Map(held.order.map((name, i) => [name, i]));
  const last = held.order.length;
  return sortCrons(rows).sort((a, b) => (at.get(a.name) ?? last) - (at.get(b.name) ?? last));
}

export const isOf = (show: Show, r: CronRow, held?: Held): boolean =>
  show === 'all' || (show === 'broken' ? !!r.trouble || !!held?.boxed.has(r.name) : r.file === (show === 'files'));

/** Whether a row has the words that are looked for: in its name, its times or its branch. */
export function matches(r: CronRow, text: string | undefined): boolean {
  if (!text) return true;
  const said = [r.name, r.words, r.expression, r.h.branch].join('\n').toLowerCase();
  return text
    .toLowerCase()
    .split(/\s+/)
    .every((w) => said.includes(w));
}
