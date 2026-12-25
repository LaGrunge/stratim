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

// The agents in the settings: whether each is at work, in words, those of the
// pools apart, and one as it is typed.
import type { Agent } from '../api/types';
import { count } from '../format';
import { ago } from './days';
import { isAway } from './agentsMark';

/** Whether an agent does what it is there for: at work, off on purpose, on its way, or not though it should. */
export type Stand = 'ok' | 'off' | 'wait' | 'bad';

/** Not known when the clock of the browser is behind. */
const since = (iso: string | undefined, now: number) => {
  const word = ago(iso, now);
  return word.endsWith(' ago') ? ` for ${word.slice(0, -4)}` : '';
};

export const isAtWork = (a: Agent) => !a.turned_off && a.state === 'here';

export function standOf(a: Agent): Stand {
  if (a.turned_off) return 'off';
  if (isAway(a)) return 'bad';
  return a.state === 'here' ? 'ok' : 'wait';
}

/** What is told first of it. */
export function stateWord(a: Agent, now: number): string {
  const away = {
    here: '',
    silent: `silent${since(a.last_contact_at, now)}`,
    outdated: 'outdated',
    new: 'not connected yet',
    never: 'never connected',
  }[a.state];
  if (a.turned_off) return [a.pool ? 'Being removed' : 'Turned off', away].filter(Boolean).join(', ');
  if (away) return away[0]!.toUpperCase() + away.slice(1);
  return a.running ? 'At work' : 'Free';
}

/** What there is to know besides. */
export function stateMore(a: Agent, now: number): string {
  if (a.state === 'new' || a.state === 'never') return `added ${ago(a.created_at, now)}`;
  if (a.state === 'outdated') return 'update it to the release of the server';
  return '';
}

/** Of one that was just added, whose token is shown; old: the list could not be read since. */
export function addedWord(a: Agent | undefined, old: boolean): string {
  if (!a && !old) return 'It was deleted meanwhile, and its token is good for nothing.';
  if (a?.state === 'here') return 'It has connected.';
  if (a?.state === 'silent') return 'It has connected, and is silent now.';
  if (a?.state === 'outdated') return 'It is of another release than the server, which refuses it: update it.';
  return 'Start an agent on its machine with this token as WOODPECKER_AGENT_SECRET, and the address of the server as WOODPECKER_SERVER.';
}

/** What it runs, for the button that tells more. */
export function runsWord(a: Agent): string {
  if (!a.running) return '';
  const all = a.capacity ? `${a.running} of ${a.capacity}` : String(a.running);
  return a.turned_off || a.state !== 'here'
    ? `${count(a.running, 'workflow')} not ended`
    : `${all} ${(a.capacity || a.running) === 1 ? 'place' : 'places'} taken`;
}

/** linux/arm64 · docker · 4 at once */
export const machineWord = (a: Agent) =>
  [a.platform, a.backend, a.capacity && `${a.capacity} at once`].filter(Boolean).join(' · ');

const sorted = (labels: Record<string, string>) => Object.entries(labels).sort(([x], [y]) => (x < y ? -1 : 1));
const pairs = (labels: Record<string, string>) => sorted(labels).map(([key, value]) => `${key}=${value}`);

/** The labels it goes by: what the server sets takes the place of its own. */
export const labelsOf = (a: Agent) => pairs({ ...a.labels, ...a.filters });

/** The same in a row: one with ! is what a workflow has to ask for. */
export const labelsWord = (a: Agent) =>
  labelsOf(a)
    .map((l) => (l.startsWith('!') ? `takes only ${l.slice(1)}` : l))
    .join(', ');

export const ownLabels = (a: Agent) => pairs(a.labels);

export const nameOf = (a: Pick<Agent, 'id' | 'name'>) => a.name || `Agent ${a.id}`;

/** How many there are, and how much they do. */
export function sumWord(all: readonly Agent[]): string {
  const at = all.filter(isAtWork);
  const places = at.reduce((n, a) => n + a.capacity, 0);
  const taken = at.reduce((n, a) => n + Math.min(a.running, a.capacity), 0);
  const word = count(all.length, 'agent');
  return places ? `${word}, ${taken} of ${count(places, 'place')} taken` : word;
}

export interface Pool {
  name: string;
  agents: Agent[];
}

/** Those somebody added by their names, and those of the autoscaler by its pools, as they were made. */
export function apart(all: readonly Agent[]): { own: Agent[]; pools: Pool[] } {
  const own = all
    .filter((a) => !a.pool)
    .sort((a, b) => nameOf(a).localeCompare(nameOf(b), 'en', { numeric: true }) || a.id - b.id);
  const names = [...new Set(all.flatMap((a) => a.pool ?? []))].sort();
  return { own, pools: names.map((name) => ({ name, agents: all.filter((a) => a.pool === name) })) };
}

/** What the agents of a pool do, in a line: 3 at work, 1 starting. */
export function poolWord(agents: readonly Agent[]): string {
  const n = (is: (a: Agent) => boolean) => agents.filter(is).length;
  return [
    [n((a) => isAtWork(a) && !!a.running), 'at work'],
    [n((a) => isAtWork(a) && !a.running), 'free'],
    [n((a) => !a.turned_off && a.state === 'new'), 'starting'],
    [n((a) => a.turned_off), 'being removed'],
  ]
    .flatMap(([many, word]) => (many ? `${many} ${word}` : []))
    .join(', ');
}

export function matches(a: Agent, typed: string): boolean {
  const text = [nameOf(a), a.org?.name, a.platform, a.backend, a.version, ...labelsOf(a), ...a.runs.map((r) => r.repo)];
  const what = typed.trim().toLowerCase();
  return !what || text.join(' ').toLowerCase().includes(what);
}

/** A label the server sets, as it is typed. */
export interface FilterRow {
  key: string;
  value: string;
}

export interface AgentDraft {
  name: string;
  no_schedule: boolean;
  /** the last is empty, for one more */
  filters: readonly FilterRow[];
}

/** What of an agent is changed here. */
export interface AgentFields {
  name: string;
  no_schedule: boolean;
  filters: Record<string, string>;
}

const NONE: FilterRow = { key: '', value: '' };
const isNone = (r: FilterRow) => !r.key.trim() && !r.value.trim();

export const withSpare = (rows: readonly FilterRow[]): FilterRow[] =>
  rows.length && isNone(rows.at(-1)!) ? [...rows] : [...rows, NONE];

export const draftOf = (a?: Agent): AgentDraft => ({
  name: a?.name ?? '',
  no_schedule: a?.turned_off ?? false,
  filters: withSpare(sorted(a?.filters ?? {}).map(([key, value]) => ({ key, value }))),
});

/** In one order, to be compared. */
const ordered = (labels: Record<string, string>) => Object.fromEntries(sorted(labels));

export const fieldsOf = (a: Agent): AgentFields => ({
  name: a.name,
  no_schedule: a.turned_off,
  filters: ordered(a.filters),
});

export const typedOf = (d: AgentDraft): AgentFields => ({
  name: d.name.trim(),
  no_schedule: d.no_schedule,
  filters: ordered(Object.fromEntries(d.filters.filter((r) => !isNone(r)).map((r) => [r.key.trim(), r.value.trim()]))),
});

/** The server sets it itself, whatever is typed. */
const OF_SERVER = 'org-id';

export interface AgentFaults {
  name?: string;
  /** and of which row, the first that is wrong; value: of it, not of the name of its label */
  filters?: { at: number; value?: boolean; text: string };
}

export function faultsOf(d: AgentDraft): AgentFaults {
  const faults: AgentFaults = {};
  if (!d.name.trim()) faults.name = 'It needs a name.';
  const keys = d.filters.map((r) => r.key.trim());
  const say = (at: number, text: string, value?: boolean) =>
    void (faults.filters ??= { at, text, ...(value && { value }) });
  d.filters.forEach((r, i) => {
    if (isNone(r)) return;
    const key = keys[i]!;
    if (!key || key === '!') say(i, `“${r.value.trim()}” needs the name of its label.`);
    else if (keys.indexOf(key) < i) say(i, `“${key}” is there twice.`);
    else if (key === OF_SERVER) say(i, `The server sets “${OF_SERVER}” itself.`);
    else if (!r.value.trim()) say(i, `“${key}” needs a value; * is any.`, true);
  });
  return faults;
}

const WORDS: Record<keyof AgentFields, (f: AgentFields) => string> = {
  name: (f) => `its name is “${f.name}” now`,
  no_schedule: (f) => `it is turned ${f.no_schedule ? 'off' : 'on'} now`,
  filters: (f) => `its labels are ${pairs(f.filters).join(', ') || 'none'} now`,
};
/** What somebody else made of the fields, in words. */
export const nowWord = (keys: readonly string[], f: AgentFields) =>
  keys.map((key) => WORDS[key as keyof AgentFields](f)).join('; ');
