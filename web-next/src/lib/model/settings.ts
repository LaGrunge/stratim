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
import { isOther, TRACKERS_KEY, trackersOf } from './trackers';

export type Level = 'repo' | 'org' | 'you' | 'server';

export interface Section {
  /** in its address */
  key: string;
  title: string;
  /** a setting of it: who is not told of that does not see the section */
  needs?: string;
}

/** A section of the old UI. */
export interface OldSection {
  title: string;
  about: string;
  /** from the settings of its level there */
  path: string;
}

export const TITLES: Record<Level, string> = {
  repo: 'Settings',
  org: 'Settings of the organization',
  you: 'Your settings',
  server: 'Server',
};

const PULLS: Section = { key: 'pull-requests', title: 'Pull requests' };
const BUILDS: Section = { key: 'builds', title: 'Builds' };
const ACCESS: Section = { key: 'access', title: 'Access', needs: 'approval.required_for' };
const EXTENSIONS: Section = { key: 'extensions', title: 'Extensions', needs: 'extensions.config.url' };
export const CRONS: Section = { key: 'crons', title: 'Crons' };

/** The sections that are here; the first is what a wide page opens with. */
export const SECTIONS: Record<Level, readonly Section[]> = {
  repo: [PULLS, BUILDS, ACCESS, CRONS, EXTENSIONS],
  org: [PULLS, BUILDS, ACCESS],
  you: [],
  server: [],
};

/** Those the reader sees. */
export const sectionsOf = (level: Level, s: LevelSettings | undefined) =>
  SECTIONS[level].filter((of) => !of.needs || (s && of.needs in s.settings));

const SECRETS = { title: 'Secrets', path: '/secrets' };
const REGISTRIES = { title: 'Registries', path: '/registries' };
const LOGINS = 'Logins that steps pull their images with';

const OLD: Record<Level, readonly OldSection[]> = {
  repo: [
    { ...SECRETS, about: 'Values that steps get by name' },
    { ...REGISTRIES, about: LOGINS },
    { title: 'Badge', about: 'The state of a branch, for a README', path: '/badge' },
    { title: 'Repair and delete', about: 'Its webhook made anew; turn off, delete', path: '/actions' },
  ],
  org: [
    { ...SECRETS, about: 'Values that the steps of its repositories get by name' },
    { ...REGISTRIES, about: LOGINS },
    { title: 'Agents', about: 'Machines that run the pipelines of its repositories only', path: '/agents' },
  ],
  you: [
    { title: 'Language and theme', about: 'Of the old UI', path: '' },
    { title: 'Tokens for bots', about: 'Each with its own rights, repositories and end', path: '/bot-tokens' },
    { title: 'Your own token', about: 'For the command line and the API', path: '/cli-and-api' },
    { ...SECRETS, about: 'Values that the steps of your own repositories get by name' },
    { ...REGISTRIES, about: LOGINS },
    { title: 'Agents', about: 'Machines that run the pipelines of your own repositories only', path: '/agents' },
  ],
  server: [
    { title: 'Queue', about: 'What runs and what waits, over all repositories', path: '/queue' },
    { title: 'Agents', about: 'Machines that run the pipelines of every repository', path: '/agents' },
    { title: 'Users', about: 'Who has logged in, and who is an admin of the server', path: '/users' },
    { title: 'Organizations', about: 'Those of the repositories on this server', path: '/orgs' },
    { title: 'Repositories', about: 'All that are turned on, and their repair', path: '/repos' },
    { title: 'Forges', about: 'Where the repositories are, and the logins come from', path: '/forges' },
    { ...SECRETS, about: 'Values that the steps of every repository get by name' },
    { ...REGISTRIES, about: LOGINS },
    { title: 'About', about: 'The version of the server', path: '' },
  ],
};

/** agents: whether the server lets users and organizations have their own. */
export const oldSections = (level: Level, agents: boolean) =>
  OLD[level].filter((o) => agents || level === 'server' || o.path !== '/agents');

/** The settings of a level in the old UI, under its base. */
export const oldPath = (level: Level, id?: number) =>
  'legacy/' + { repo: `repos/${id}/settings`, org: `orgs/${id}/settings`, you: 'user', server: 'admin' }[level];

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
/** How long a workflow may run. */
const TIMEOUT_KEY = 'timeout_minutes';
export const reviewOf = (s: LevelSettings) => s.settings[REVIEW_KEY] as SettingValue<string> | undefined;

/** A section with something to tell: how much is set there, or is broken. */
export interface Mark {
  text: string;
  bad?: boolean;
}

interface Own {
  /** in a few words; none of what only its number is told of */
  words?: string;
  /** it is not as it is inherited */
  other: boolean;
}

/** What the level sets itself of the settings of these keys, or of all it is told of. */
function ownOf(s: LevelSettings, keys = Object.keys(s.settings)): Own[] {
  return keys.flatMap((key): Own[] => {
    if (key === TRACKERS_KEY)
      return trackersOf(s).flatMap((t) =>
        t.own
          ? {
              words: `${t.prefix} ${t.own.off ? 'has no links' : t.inherited ? 'has its own address' : 'has links'}`,
              other: isOther(t),
            }
          : [],
      );
    const is = s.settings[key];
    return (is?.entries ? Object.values(is.entries) : is ? [is] : [])
      .filter((v) => v.own !== undefined)
      .map(({ own, inherited }) => ({
        words:
          key === REVIEW_KEY
            ? `review is ${own === 'required' ? 'required' : 'not required'}`
            : key === TIMEOUT_KEY
              ? `the timeout is ${own === 1 ? '1 minute' : `${String(own)} minutes`}`
              : undefined,
        other: !same(own, inherited),
      }));
  });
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
    ).length;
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

/** Phrases told of a repository; the others are counted. */
const TOLD = 4;

export function summaryOf(level: 'repo' | 'org', s: LevelSettings): Summary {
  const own = ownOf(s);
  if (level === 'org')
    return own.length
      ? [
          own.length === 1 ? '1 setting is set here.' : `${own.length} settings are set here.`,
          `${own.length === 1 ? 'It holds' : 'They hold'} for every repository of the organization that sets nothing itself.`,
        ]
      : ['Nothing is set here.', 'The repositories of the organization have the defaults of the server.'];
  const other = own.filter((o) => o.other);
  if (!own.length) return ['Nothing is set here.', 'Everything is inherited.'];
  if (!other.length) return ['Nothing differs from what is inherited.', ''];
  const words = other.flatMap((o) => o.words ?? []).slice(0, TOLD);
  const more = other.length - words.length;
  const n =
    other.length === 1
      ? '1 setting differs from what is inherited'
      : `${other.length} settings differ from what is inherited`;
  if (!words.length) return [n + '.', ''];
  return [n + ':', `${words.join(', ')}${more ? `, and ${more} more` : ''}.`];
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
