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

// The form of a cron: its fields, what is asked of the server for them, and
// what its answers mean.
import type { CronNameUse, CronPreview, CronPreviewRequest, CronProblem, CronRequest, CronView } from '../api/types';
import { clockIn, date, DAY_MS, hhmm, WEEK, zoneName } from './crons';
import { newVariable, requestOf, verdict, type Variable } from './run';
import { scheduleWords } from './schedule';
import { expressionOf, USUAL, wordsOf, type Words } from './scheduleForm';

export interface CronForm {
  name: string;
  /** the words, or what they were before an expression they cannot say */
  words: Words;
  /** the words say it */
  said: boolean;
  /** as it is typed, or as the words have it */
  schedule: string;
  /** undefined: not chosen yet */
  timezone?: string;
  /** '': the default one */
  branch: string;
  /** '': all that run on crons */
  workflow: string;
  vars: Variable[];
}

/** A new cron, one that is there, or a copy of it. */
export function formOf(c?: CronView, copy = false): CronForm {
  if (!c)
    return { name: '', words: USUAL, said: true, schedule: expressionOf(USUAL)!, branch: '', workflow: '', vars: [] };
  const words = wordsOf(c.schedule);
  return {
    // the name of one of a file has the workflow before it: here none has a slash
    name: copy ? copyName(c.name) : c.name,
    words: words ?? USUAL,
    said: !!words,
    schedule: c.schedule,
    timezone: c.timezone || 'UTC',
    branch: c.branch,
    workflow: c.workflow,
    vars: Object.entries(c.variables ?? {}).map(([n, v]) => newVariable(n, v)),
  };
}

const copyName = (name: string) => name.replaceAll('/', '-') + '-copy';

/** Words that say nothing yet leave the expression as it was. */
export const withWords = (f: CronForm, to: Partial<Words>): CronForm => {
  const words = { ...f.words, ...to };
  return { ...f, words, said: true, schedule: expressionOf(words) ?? f.schedule };
};
export const withSchedule = (f: CronForm, schedule: string): CronForm => {
  const words = wordsOf(schedule, f.words);
  return { ...f, schedule, said: !!words, words: words ?? f.words };
};

/** The words are chosen, but have no time, or no day. */
export function wordsFault(f: CronForm): string | undefined {
  if (!f.said || expressionOf(f.words)) return undefined;
  return f.words.kind === 'days' && !f.words.days.length ? 'Choose a day.' : 'A time is as 02:30.';
}

/** Its variables are there, and their values are not told: they stay as they are. */
export const valuesHidden = (c: CronView | undefined): boolean => !!c?.variable_names?.length && !c.variables;

const varsOf = (f: CronForm): Record<string, string> => requestOf({ workflow: '', vars: f.vars }).variables ?? {};

/** What the runs depend on: asked with each change, for it costs nothing. */
export const scheduleRequest = (f: CronForm, timezone: string, id?: number): CronPreviewRequest => ({
  ...(id !== undefined && { id }),
  name: f.name.trim(),
  schedule: f.schedule.trim(),
  timezone,
  // the runs of one that is off are told as if it were on
  enabled: true,
});

/** What a run starts depends on: the forge is asked, so the schedule is not among it. */
export const runRequest = (f: CronForm, was?: CronView): CronPreviewRequest => ({
  ...(was && { id: was.id }),
  name: f.name.trim(),
  branch: f.branch,
  workflow: f.workflow,
  ...varsTo(f, was),
});

/** The variables that were added or changed, and null for those removed: others may change the rest meanwhile. */
function changed(f: CronForm, was: CronView): Record<string, string | null> {
  const out: Record<string, string | null> = {};
  if (valuesHidden(was)) return out;
  const [now, before] = [varsOf(f), was.variables ?? {}];
  for (const [n, v] of Object.entries(now)) if (before[n] !== v) out[n] = v;
  for (const n of Object.keys(before)) if (!(n in now)) out[n] = null;
  return out;
}
const varsTo = (f: CronForm, was?: CronView): Pick<CronRequest, 'variables'> => {
  if (!was) return { variables: varsOf(f) };
  const variables = changed(f, was);
  return Object.keys(variables).length ? { variables } : {};
};

const FIELDS = {
  name: 'Name',
  schedule: 'Schedule',
  timezone: 'Time zone',
  branch: 'Branch',
  workflow: 'What to run',
} as const;
type Field = keyof typeof FIELDS;
const fieldsOf = (f: CronForm): Record<Field, string | undefined> => ({
  name: f.name.trim(),
  schedule: f.schedule.trim(),
  timezone: f.timezone,
  branch: f.branch,
  workflow: f.workflow,
});

/** What somebody else changed since the form had it: in words, and what the form has of its own instead. */
export interface Met {
  /** a field, or a variable as =NAME */
  key: string;
  label: string;
  now: string;
  mine?: string;
}

const valueWords = (v: string | null | undefined) => v ?? 'removed';
function fieldWords(k: Field, v: string): string {
  if (k === 'schedule') return scheduleWords(v) || v;
  return v || (k === 'branch' ? 'the default one' : k === 'workflow' ? 'all that run on crons' : 'UTC');
}

/** The form over the cron as it is now: what was not changed here is as others have it, and that is told. */
export function meet(f: CronForm, was: CronView | undefined, now: CronView): { form: CronForm; met: Met[] } {
  if (!was) return { form: { ...f, timezone: f.timezone ?? now.timezone }, met: [] };
  const met: Met[] = [];
  let form = f;
  const mine = fieldsOf(f);
  for (const k of Object.keys(FIELDS) as Field[]) {
    if (now[k] === was[k] || now[k] === mine[k]) continue;
    const touched = mine[k] !== was[k];
    met.push({
      key: k,
      label: FIELDS[k],
      now: fieldWords(k, now[k]),
      mine: touched ? fieldWords(k, mine[k]!) : undefined,
    });
    if (!touched) form = take(form, now, k);
  }
  if (valuesHidden(was) || valuesHidden(now)) return { form, met };
  const [before, is, own] = [was.variables ?? {}, now.variables ?? {}, changed(f, was)];
  for (const n of new Set([...Object.keys(before), ...Object.keys(is)])) {
    if (is[n] === before[n] || (n in own && own[n] === (is[n] ?? null))) continue;
    const key = '=' + n;
    met.push({ key, label: n, now: valueWords(is[n]), mine: n in own ? valueWords(own[n]) : undefined });
    if (!(n in own)) form = take(form, now, key);
  }
  return { form, met };
}

/** The form with what the cron has now of a field, or of a variable. */
export function take(f: CronForm, now: CronView, key: string): CronForm {
  if (key === 'schedule') return withSchedule(f, now.schedule);
  if (!key.startsWith('=')) return { ...f, [key]: now[key as Field] };
  const name = key.slice(1);
  const value = now.variables?.[name];
  if (value === undefined) return { ...f, vars: f.vars.filter((v) => v.name !== name) };
  const there = f.vars.some((v) => v.name === name);
  return {
    ...f,
    vars: there ? f.vars.map((v) => (v.name === name ? { ...v, value } : v)) : [...f.vars, newVariable(name, value)],
  };
}

/** What is saved: all of a new one, of one that is there only what differs, so that what others change stays. */
export function saveRequest(f: CronForm, timezone: string, was?: CronView): CronRequest {
  const now = { ...fieldsOf(f), timezone };
  if (!was) return { ...now, ...varsTo(f) };
  const out: CronRequest = varsTo(f, was);
  for (const k of Object.keys(now) as Field[]) if (now[k] !== was[k]) out[k] = now[k];
  return out;
}

/** The zone most crons of the repository have; undefined with none. */
export function usualZone(crons: readonly CronView[]): string | undefined {
  const n = new Map<string, number>();
  for (const { timezone: z } of crons) n.set(z || 'UTC', (n.get(z || 'UTC') ?? 0) + 1);
  return [...n].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))[0]?.[0];
}

/** What stops saving, by its field. */
export function blocks(...told: (CronPreview | undefined)[]): Map<string, CronProblem> {
  const out = new Map<string, CronProblem>();
  for (const p of told) for (const x of p?.problems ?? []) if (x.blocks && !out.has(x.field)) out.set(x.field, x);
  return out;
}

/** What does not stop it, though it will not start. */
export const lets = (p: CronPreview | undefined, field: string): CronProblem | undefined =>
  p?.problems.find((x) => !x.blocks && x.field === field);

/** It could be saved, and would start nothing as the files are now. */
export const startsNothing = (p: CronPreview | undefined): boolean =>
  !!p && (p.problems.some((x) => !x.blocks && x.field !== 'repo') || (!!p.run && verdict(p.run) !== 'starts'));

/* When it runs. */

/** The zone of the clock of the reader. */
export const ownZone = (): string => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

/** The zone reads as the clock of the reader at these times. */
export const sameClock = (next: readonly string[], zone: string, own: string): boolean =>
  next.every((iso) => clockIn(Date.parse(iso), zone).getTime() === clockIn(Date.parse(iso), own).getTime());

export interface NextRun {
  day: string;
  time: string;
  /** by the clock of the reader; with its day where that is another */
  own: string;
}
export const nextRuns = (next: readonly string[], zone: string, own: string): NextRun[] =>
  next.map((iso) => {
    const [d, mine] = [clockIn(Date.parse(iso), zone), clockIn(Date.parse(iso), own)];
    const other = d.getUTCDate() !== mine.getUTCDate();
    return {
      day: `${WEEK[d.getUTCDay()]} ${date(d)}`,
      time: hhmm(d),
      own: (other ? WEEK[mine.getUTCDay()] + ' ' : '') + hhmm(mine),
    };
  });

/** "tomorrow at 02:30", "on Fri 1 Jan at 09:00 Berlin": the zone whenever it is not the reader's clock. */
export function whenWords(iso: string, now: number, zone: string, own: string): string {
  const d = clockIn(Date.parse(iso), zone);
  const days = Math.floor(d.getTime() / DAY_MS) - Math.floor(clockIn(now, zone).getTime() / DAY_MS);
  const day = days === 0 ? 'today' : days === 1 ? 'tomorrow' : `on ${WEEK[d.getUTCDay()]} ${date(d)}`;
  return `${day} at ${hhmm(d)}${sameClock([iso], zone, own) ? '' : ' ' + (zoneName(zone) || 'UTC')}`;
}

const LONG = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];
/** Times of one night told one by one: more are counted. */
const TIMES = 3;

/** "28 March": its times, of "2027-03-28 02:30". */
export function byNight(clocks: readonly string[] | undefined): { night: string; times: string }[] {
  const nights = new Map<string, string[]>();
  for (const c of clocks ?? []) {
    const [d, time] = c.split(' ') as [string, string];
    nights.set(d, [...(nights.get(d) ?? []), time]);
  }
  return [...nights].map(([d, times]) => {
    const [, month, day] = d.split('-').map(Number);
    const more = times.length - TIMES;
    const told = more > 0 ? [...times.slice(0, TIMES), `${more} more`] : times;
    return {
      night: `${day} ${LONG[month! - 1]}`,
      times: told.length > 1 ? `${told.slice(0, -1).join(', ')} and ${told.at(-1)}` : told[0]!,
    };
  });
}
/** Agents are shared: others that start so near to it wait beside it. */
const NEAR_MS = 30 * 60_000;
export const near = (crons: readonly CronView[], first: string | undefined, id?: number): string[] =>
  first === undefined
    ? []
    : crons
        .filter((c) => c.id !== id && c.next_at && Math.abs(Date.parse(c.next_at) - Date.parse(first)) <= NEAR_MS)
        .map((c) => c.name);

/* The names the files ask for. */

const pattern = (name: string) => /[*?[{]/.test(name);
const fits = (use: string, name: string) =>
  use === name ||
  (use.includes('*') &&
    new RegExp('^' + use.replace(/[\\^$.|?+()[\]{}]/g, '\\$&').replaceAll('*', '.*') + '$').test(name));

/** Names a `when` waits for that no cron has; a pattern is no name to give. */
export function waited(names: readonly CronNameUse[] | undefined, crons: readonly CronView[]): CronNameUse[] {
  const out = new Map<string, CronNameUse>();
  for (const n of names ?? [])
    if (!pattern(n.name) && !out.has(n.name) && !crons.some((c) => c.name === n.name)) out.set(n.name, n);
  return [...out.values()];
}

/** What waits for a name: "the step big-tests of mtr". */
export const waits = (names: readonly CronNameUse[] | undefined, name: string): CronNameUse[] =>
  name ? (names ?? []).filter((n) => fits(n.name, name)) : [];
export const waiter = (n: CronNameUse): string =>
  n.steps?.length
    ? `the step${n.steps.length > 1 ? 's' : ''} ${n.steps.join(', ')} of ${n.workflow}`
    : `the workflow ${n.workflow}`;
