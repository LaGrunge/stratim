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

// The settings on their four levels: a repository, an organization, the user
// and the server. The sections of each, those that are not here yet with where
// they are, and what is set in words.
import type { HeadView, LevelSettings, Repo, RepoState, SettingsPatch, SettingValue } from '../api/types';
import { standOf } from './heads';
import type { HeldKind } from '../api/held';
import type { Level } from './settingsSections';
import { TRACKERS_KEY, trackersOf } from './trackers';
import { joined } from './held';

export * from './settingsSections';

export const TITLES: Record<Level, string> = {
  repo: 'Settings',
  org: 'Settings of the organization',
  you: 'Your settings',
  server: 'Server',
};

const isMap = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
const byKey = (keys: object, value: (key: string) => unknown) =>
  Object.fromEntries(Object.keys(keys).map((key) => [key, value(key)]));

/** What the level itself sets of what the change is about: the change that brings it back. */
export const ownIn = ({ settings }: LevelSettings, patch: SettingsPatch): SettingsPatch =>
  byKey(patch, (key) => {
    const entries = patch[key];
    // a map is changed by its entries; one with none is not told to have any
    return isMap(entries)
      ? byKey(entries, (e) => settings[key]?.entries?.[e]?.own ?? null)
      : (settings[key]?.own ?? null);
  });

/** Whether the level sets what the change asks for. */
export function holds(s: LevelSettings, patch: SettingsPatch): boolean {
  const own = ownIn(s, patch);
  return Object.entries(patch).every(([key, to]) => {
    const is = own[key];
    return isMap(to) && isMap(is) ? Object.keys(to).every((e) => same(to[e], is[e])) : same(to, is);
  });
}

/**
 * The change as it is of the settings of now: of a list what was added to it and removed from it
 * is, not what somebody else did meanwhile. was: the settings it was made of.
 */
export const madeAnew = (patch: SettingsPatch, was: LevelSettings | undefined, now: LevelSettings | undefined) =>
  byKey(patch, (key) => {
    const to = patch[key];
    const [before, is] = [was, now].map((s) => s?.settings[key]?.value);
    if (!Array.isArray(to) || !Array.isArray(before) || !Array.isArray(is)) return to;
    const stays = is.filter((v) => to.includes(v) || !before.includes(v));
    return [...stays, ...to.filter((v) => !before.includes(v) && !is.includes(v))];
  });

/** Whether a pull request waits for a review before it is merged. */
export const REVIEW_KEY = 'review_before_merge';
export const reviewOf = (s: LevelSettings) => s.settings[REVIEW_KEY] as SettingValue<string> | undefined;

/** A section with something to tell: how much is set there, or is broken. */
export interface Mark {
  text: string;
  bad?: boolean;
  /** nothing is broken yet */
  warn?: boolean;
  /** how many there are: nothing to look at */
  plain?: boolean;
}

/** How much the level sets itself of the settings of these keys, or of all it is told of. */
export function ownOf(s: LevelSettings, keys = Object.keys(s.settings)): number {
  const own = keys.flatMap((key): unknown[] => {
    if (key === TRACKERS_KEY) return trackersOf(s).map((t) => t.own);
    const is = s.settings[key];
    return (is?.entries ? Object.values(is.entries) : is ? [is] : []).map((v) => v.own);
  });
  return own.filter((v) => v !== undefined).length;
}

/** The settings of the section Pull requests, which are known without the schema. */
export const PULLS_KEYS = [REVIEW_KEY, TRACKERS_KEY];

/** How much of the settings of a section is set there. */
export function setHere(s: LevelSettings | undefined, keys: readonly string[] | undefined): Mark | undefined {
  const n =
    s &&
    keys &&
    ownOf(
      s,
      keys.filter((key) => key in s.settings),
    );
  return n ? { text: `${n} set here` } : undefined;
}

/** The crons that are red, or did not start, as their list counts them. */
export function brokenCrons(heads: readonly HeadView[] | undefined): Mark | undefined {
  const n = heads?.filter((h) => h.kind === 'cron' && ['red', 'missed'].includes(standOf(h, Date.now()))).length;
  return n ? { text: `${n} broken`, bad: true } : undefined;
}

const plural = (n: number, one: string, more: string) => `${n} ${n === 1 ? one : more}`;

/** The same of a repository in a list: a cron may be both, so they are told apart. */
export function cronsNote(s: Pick<RepoState, 'crons_red' | 'crons_missed'> | undefined): string {
  return [
    s?.crons_red && plural(s.crons_red, 'cron red', 'crons red'),
    s?.crons_missed && plural(s.crons_missed, 'cron did not start', 'crons did not start'),
  ]
    .filter(Boolean)
    .join(', ');
}

/** How many of the repositories are of an organization. */
export const repoCount = (repos: readonly Repo[], org: number) =>
  plural(repos.filter((r) => r.org_id === org).length, 'repository', 'repositories');

/** What a page of settings tells first: in a few words, and the rest. */
export type Summary = readonly [string, string];

/** How many of each kind the level has of its own; none of what the reader is not told of. */
export type HeldHere = Record<HeldKind, number | undefined>;

export function summaryOf(s: LevelSettings, held: HeldHere): Summary {
  const n = ownOf(s);
  const here = [
    held.secrets && plural(held.secrets, 'secret', 'secrets'),
    held.registries && plural(held.registries, 'registry', 'registries'),
    n && plural(n, 'setting', 'settings'),
  ].filter((of) => typeof of === 'string');
  const all = !Object.values(held).includes(undefined);
  if (!here.length) return all ? ['Nothing is set here.', 'Everything is inherited.'] : ['No setting is set here.', ''];
  const one = here.length === 1 && here[0]!.startsWith('1 ');
  return [`${joined(here)} ${one ? 'is' : 'are'} set here.`, all ? 'The rest is inherited.' : ''];
}

export const REVIEW: readonly (readonly [string, string])[] = [
  ['required', 'Required'],
  ['not_required', 'Not required'],
];

/** The name of a value; one this page does not know, as the server has it. */
export const reviewWord = (v: string) => REVIEW.find(([k]) => k === v)?.[1] ?? v;

export const reviewSays = (v: string) =>
  v === 'not_required'
    ? 'A green pull request that nobody was asked to review is ready to merge. If somebody was asked, it still waits for them.'
    : 'A pull request waits until somebody is asked to review it, and approves.';
