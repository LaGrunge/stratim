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
  /** what was put in by hand: a field, the id of a variable, or =NAME of one that was taken out */
  mine: ReadonlySet<string | number>;
}

const NONE: ReadonlySet<string | number> = new Set();

/** A new cron, one that is there, or a copy of it. */
export function formOf(c?: CronView, copy = false): CronForm {
  if (!c)
    return {
      name: '',
      words: USUAL,
      said: true,
      schedule: expressionOf(USUAL)!,
      branch: '',
      workflow: '',
      vars: [],
      mine: NONE,
    };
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
    mine: NONE,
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

/** The variables put in by hand, and null for those taken out: others may change the rest meanwhile. */
function ownVars(f: CronForm): Record<string, string | null> {
  const out: Record<string, string | null> = {};
  for (const k of f.mine) if (typeof k === 'string' && k.startsWith('=')) out[k.slice(1)] = null;
  return { ...out, ...varsOf({ ...f, vars: f.vars.filter((v) => f.mine.has(v.id)) }) };
}
const varsTo = (f: CronForm, was?: CronView): Pick<CronRequest, 'variables'> => {
  const variables = was ? ownVars(f) : varsOf(f);
  return !was || Object.keys(variables).length ? { variables } : {};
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

const named = (f: CronForm, name: string) => f.vars.some((v) => v.name === name);

/** The form after an input: what that changed is of the person from now on, whatever value it gets. */
export function touch(before: CronForm, after: CronForm, was?: CronView): CronForm {
  const mine = new Set(after.mine);
  const [a, b] = [fieldsOf(before), fieldsOf(after)];
  for (const k of Object.keys(FIELDS) as Field[]) if (a[k] !== b[k]) mine.add(k);
  // a time that is half typed is no other schedule yet
  if (before.words !== after.words) mine.add('schedule');
  const vars = new Map(before.vars.map((v) => [v.id, v]));
  for (const v of after.vars) {
    const x = vars.get(v.id);
    if (x?.name !== v.name || x.value !== v.value) mine.add(v.id);
  }
  // a name that is being typed goes through others, which the cron does not have
  for (const { name } of before.vars) if (!named(after, name) && name in (was?.variables ?? {})) mine.add('=' + name);
  return { ...after, mine };
}

/** The cron may have what was sent, though it is not told: a variable that is taken out now has to be removed there. */
export const maybeSent = (f: CronForm, req: CronRequest): CronForm => ({
  ...f,
  mine: new Set([...f.mine, ...Object.keys(req.variables ?? {}).map((n) => '=' + n)]),
});

/** The form of a cron that was saved: nothing in it waits to be. */
export const settled = (f: CronForm, saved: CronView): CronForm => meet({ ...f, mine: NONE }, undefined, saved).form;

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

/**
 * The form over the cron as it is now: what was not put in here is as others
 * have it, and what they changed since is told. ours: what was sent from here
 * without an answer, which nobody else has changed.
 */
export function meet(
  f: CronForm,
  was: CronView | undefined,
  now: CronView,
  ours?: CronRequest,
): { form: CronForm; met: Met[] } {
  const met: Met[] = [];
  let form = f;
  const own = fieldsOf(f);
  for (const k of Object.keys(FIELDS) as Field[]) {
    const mine = f.mine.has(k);
    if (!mine && own[k] !== now[k]) form = take(form, now, k);
    if (!was || now[k] === was[k] || (mine && (now[k] === own[k] || now[k] === ours?.[k]))) continue;
    met.push({ key: k, label: FIELDS[k], now: fieldWords(k, now[k]), mine: mine ? fieldWords(k, own[k]!) : undefined });
  }
  if (valuesHidden(now)) return { form, met };
  const [is, has, put, sent] = [now.variables ?? {}, varsOf(f), ownVars(f), ours?.variables ?? {}];
  // of values that were not told it is not known whether they changed
  const before = was && !valuesHidden(was) ? (was.variables ?? {}) : is;
  for (const n of new Set([...Object.keys(before), ...Object.keys(is), ...Object.keys(has)])) {
    const mine = n in put;
    if (!mine && n && has[n] !== is[n]) form = take(form, now, '=' + n);
    const theirs = is[n] ?? null;
    if (is[n] === before[n] || (mine && (theirs === put[n] || theirs === sent[n]))) continue;
    met.push({ key: '=' + n, label: n, now: valueWords(theirs), mine: mine ? valueWords(put[n]) : undefined });
  }
  return { form, met };
}

/** The form with what the cron has now of a field, or of a variable. */
export function take(f: CronForm, now: CronView, key: string): CronForm {
  const mine = new Set(f.mine);
  mine.delete(key);
  if (key === 'schedule') return { ...withSchedule(f, now.schedule), mine };
  if (!key.startsWith('=')) return { ...f, [key]: now[key as Field], mine };
  const name = key.slice(1);
  for (const v of f.vars) if (v.name === name) mine.delete(v.id);
  const value = now.variables?.[name];
  if (value === undefined) return { ...f, vars: f.vars.filter((v) => v.name !== name), mine };
  const vars = named(f, name)
    ? f.vars.map((v) => (v.name === name ? { ...v, value } : v))
    : [...f.vars, newVariable(name, value)];
  return { ...f, vars, mine };
}

/** What is saved: all of a new one, of one that is there only what was put in by hand, so that what others change stays. */
export function saveRequest(f: CronForm, timezone: string, was?: CronView): CronRequest {
  const now = { ...fieldsOf(f), timezone };
  if (!was) return { ...now, ...varsTo(f) };
  const out: CronRequest = varsTo(f, was);
  for (const k of Object.keys(now) as Field[]) if (f.mine.has(k)) out[k] = now[k];
  return out;
}

/** The cron is as it was asked to be. */
export const holds = (c: CronView, req: CronRequest): boolean =>
  (Object.keys(FIELDS) as Field[]).every((k) => req[k] === undefined || req[k] === c[k]) &&
  Object.entries(req.variables ?? {}).every(([n, v]) => !valuesHidden(c) && (c.variables?.[n] ?? null) === v);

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
