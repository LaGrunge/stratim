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

// The settings by what is typed in Jump to: found by the words of the registry of the
// server, and the place each leads to, or those there are to pick from.
import type { RepoRights, SettingSpec, SettingsSection } from '../api/generated';
import type { Org, SettingsSchema } from '../api/types';
import { FOUND } from './findRepos';
import { repoName } from './kind';
import { REPO_RE } from './pipelines';
import { isRefused, isWithheld, SECTIONS, type Level } from './settingsSections';
import { groupsOf, samePlace, type ListedRepo, type SettingsPlace } from './settingsPlaces';

/** A section, or a setting of one. */
export interface Found {
  key: string;
  title: string;
  section: string;
  /** of a setting: the title of its section */
  of?: string;
  levels: readonly Level[];
  /** the right to see it there, where it is not shown without */
  see: Partial<Record<Level, string>>;
  /** the word it was found by, when its title does not tell */
  why?: string;
  /** what of the text names a repository */
  repo: string[];
}

const LEVELS = Object.keys(SECTIONS) as Level[];
const ORDER = [...new Set(LEVELS.flatMap((l) => SECTIONS[l].map((s) => s.key)))];
const YOU: SettingsPlace = { level: 'you', name: '' };
const SERVER: SettingsPlace = { level: 'server', name: '' };
const atRepo = (name: string): SettingsPlace => ({ level: 'repo', name });

const wordsOf = (text: string) => text.toLowerCase().match(/[\p{L}\p{M}\p{N}]+/gu) ?? [];
/** Its words alone: a name is typed with its slash and its dashes, or without. */
const plainOf = (text: string) => wordsOf(text).join(' ');
const begins = (text: string, typed: string) => wordsOf(text).some((w) => w.startsWith(typed));
const hasAll = (text: string, parts: readonly string[]) => parts.every((p) => text.toLowerCase().includes(p));

/** All there is to find: the sections in the order of the pages, then their settings; the server's for its admins. */
function itemsOf(schema: SettingsSchema, admin: boolean) {
  const levelsOf = (section: string, of: SettingsSection | SettingSpec) =>
    LEVELS.filter(
      (l) =>
        (l !== 'server' || admin) &&
        SECTIONS[l].some((s) => s.key === section) &&
        of.levels?.some((x) => x.level === l),
    );
  const seeOf = (of: SettingsSection | SettingSpec, levels: readonly Level[]): Found['see'] =>
    Object.fromEntries(levels.map((l) => [l, of.levels?.find((x) => x.level === l)?.see]));
  const sections = ORDER.flatMap((key) => {
    const s = schema.sections?.find((x) => x.key === key);
    if (!s) return [];
    const { title = key, words = [] } = s;
    const levels = levelsOf(key, s);
    const withheld = levels.filter((l) => SECTIONS[l].some((x) => x.key === key && isWithheld(x)));
    return { key, title, section: key, of: undefined, levels, see: seeOf(s, withheld), words: [...words, key] };
  });
  const settings = sections.flatMap(({ section, title: of }) =>
    (schema.settings ?? []).flatMap((s) => {
      const { key = '', title = key, words = [], options = [] } = s;
      if (s.section !== section) return [];
      const all = [...words, ...options.map((o) => o.title ?? ''), key];
      const levels = levelsOf(section, s);
      return { key, title, section, of, levels, see: seeOf(s, levels), words: all };
    }),
  );
  return [...sections, ...settings].filter((i) => i.levels.length);
}

/** How well it fits; those of WORD alone are found by none of their title. */
const [WHOLE, START, TITLE, WORD] = [0, 1, 2, 3];

/**
 * Each word typed is the beginning of a word of what is found, or of the name of its section; where nothing is
 * found so, the rest may name one of the repositories. The best first, those alike in the order of the pages.
 */
export function findSettings(schema: SettingsSchema, text: string, repos: readonly string[], admin: boolean): Found[] {
  const typed = wordsOf(text);
  const all = itemsOf(schema, admin).flatMap(({ words, ...i }) => {
    const own: string[] = [];
    const repo: string[] = [];
    let why: string | undefined;
    for (const t of typed) {
      const word = begins(i.title, t) ? undefined : words.find((w) => begins(w, t));
      if (word || begins(i.title, t)) own.push(t);
      else if (!i.of || !begins(i.of, t)) repo.push(t);
      why ??= word;
    }
    if (!own.length || (repo.length && !(i.levels.includes('repo') && repos.some((r) => hasAll(r, repo))))) return [];
    const title = plainOf(i.title);
    const by = own.join(' ');
    const rank = title === by ? WHOLE : why ? WORD : title.startsWith(by) ? START : TITLE;
    return [{ ...i, why, repo, rank }];
  });
  const plain = all.filter((f) => !f.repo.length);
  const found = plain.length ? plain : all;
  // a section found by a word alone says no more than a setting of it that is found by its title
  const told = new Set(found.flatMap((f) => (f.of && f.rank < WORD ? f.section : [])));
  return found
    .filter((f) => f.of || f.rank < WORD || !told.has(f.section))
    .sort((a, b) => a.rank - b.rank)
    .map(({ rank: _, ...f }) => f);
}

/** From where one looks for a setting. */
export interface Around {
  /** the place whose page is open */
  here?: SettingsPlace;
  /** the sections that one does not show to the reader */
  hidden: readonly string[];
  scope: readonly string[];
  /** all that are known, those in scope first */
  repos: readonly string[];
  /** the organizations of the user; none until they are read */
  orgs?: readonly Org[];
  /** what the reader may do at a place, where that is known */
  rights?: (at: SettingsPlace) => Rights | undefined;
}

export type Rights = Pick<RepoRights, 'push' | 'admin' | 'state'>;

/** Whether a place shows it to the reader, as far as is known. */
const shows = (f: Found, at: SettingsPlace, { here, hidden, rights }: Around) =>
  !(samePlace(here, at) && hidden.includes(f.section)) && !isRefused(f.see[at.level], rights?.(at));

/** The repositories, and the organizations, that it may be of. */
const reposFor = (f: Found, around: Around) => around.repos.filter((r) => shows(f, atRepo(r), around));
const orgsFor = (f: Found, around: Around) =>
  f.levels.includes('org') ? around.orgs?.filter(({ name }) => shows(f, { level: 'org', name }, around)) : [];

/** Repositories are told by their name alone, unless another has it too. */
export const calledOf = (repo: string, { repos }: Around) =>
  repos.some((r) => r !== repo && repoName(r) === repoName(repo)) ? repo : repoName(repo);

/** The place a setting leads to; ask: there are several to pick from; undefined: there is none. */
export function placeOf(f: Found, around: Around): SettingsPlace | 'ask' | undefined {
  const { here, scope } = around;
  const repos = reposFor(f, around);
  if (f.repo.length) {
    const named = repos.filter((r) => hasAll(r, f.repo));
    const exact = named.filter((r) => plainOf(r) === f.repo.join(' '));
    const fits = exact.length === 1 ? exact : named;
    return fits.length > 1 ? 'ask' : fits.length ? atRepo(fits[0]!) : undefined;
  }
  if (here && f.levels.includes(here.level) && shows(f, here, around)) return here;
  if (f.levels.includes('repo')) {
    const [one, ...others] = scope.length === 1 ? scope : repos;
    if (one && !others.length && repos.includes(one)) return atRepo(one);
    const own = f.levels.filter((l) => l === 'you' || l === 'server');
    if (repos.length || (orgsFor(f, around)?.length ?? 1) || own.length > 1) return 'ask';
  }
  return f.levels.includes('server') ? SERVER : f.levels.includes('you') ? YOU : undefined;
}

/** A place to pick for a setting. */
export interface Choice {
  to: SettingsPlace;
  /** the organization it is listed under */
  under?: string;
}

/** So many of the repositories in scope come first. */
const NEAR = 5;

/**
 * The places of a setting. Nothing typed: one's own and the server, a few repositories in scope, then the
 * organizations with the others. Typed: one list, the exact name first, then those that begin with it. first: where
 * the cursor begins, -1: there is no repository; more: how many repositories are left out.
 */
export function choicesOf(
  f: Found,
  text: string,
  around: Around,
  { mine = [], whole = false }: { mine?: readonly ListedRepo[]; whole?: boolean },
): { choices: Choice[]; first: number; more: number } {
  const has = (l: Level) => f.levels.includes(l);
  const own = [has('you') && YOU, has('server') && SERVER].filter((p) => !!p);
  const names = has('repo') ? reposFor(f, around) : [];
  const teams = orgsFor(f, around) ?? [];
  const t = text.trim().toLowerCase();
  if (t) {
    const parts = t.split(/\s+/);
    const known = [
      ...own.map((to) => ({ to, name: to === YOU ? 'Your settings' : 'Server', full: '' })),
      ...names.map((full) => ({ to: atRepo(full), name: repoName(full), full })),
      ...teams.map((o) => ({ to: { level: 'org' as const, name: o.name }, name: o.name, full: '' })),
    ];
    const plain = plainOf(t);
    const rank = ({ name, full }: (typeof known)[number]) => {
      const is = [plainOf(name), plainOf(full)];
      return is.includes(plain) ? 0 : is.some((x) => x.startsWith(plain)) ? 1 : 2;
    };
    const fits = known.filter((k) => hasAll(k.full || k.name, parts)).sort((a, b) => rank(a) - rank(b));
    const choices: Choice[] = fits.slice(0, FOUND).map(({ to }) => ({ to }));
    // one the list does not have, by its full name
    const typed = text.trim();
    if (has('repo') && !whole && REPO_RE.test(typed) && !around.repos.some((r) => r.toLowerCase() === t))
      choices.push({ to: atRepo(typed) });
    return { choices, first: 0, more: fits.slice(FOUND).filter((k) => k.full).length };
  }
  const near = around.scope.filter((r) => names.includes(r)).slice(0, NEAR);
  const listed = names.slice(0, FOUND).map((full_name) => mine.find((r) => r.full_name === full_name) ?? { full_name });
  const choices: Choice[] = [
    ...own.map((to) => ({ to })),
    ...near.map((r) => ({ to: atRepo(r) })),
    ...groupsOf(listed, around.orgs).flatMap(({ name, mine: member, repos }): Choice[] => [
      ...(member && teams.some((o) => o.name === name) ? [{ to: { level: 'org' as const, name } }] : []),
      ...repos.flatMap((r) => (near.includes(r.full_name) ? [] : { to: atRepo(r.full_name), under: name })),
    ]),
  ];
  const first = choices.findIndex(({ to }) => to.level === 'repo');
  return { choices, first, more: Math.max(0, names.length - FOUND) };
}

/** Whether what is typed is there at the beginning of a word. */
export function atWord(text: string, typed: string): boolean {
  const all = text.toLowerCase();
  return [...all.matchAll(/[\p{L}\p{M}\p{N}]+/gu)].some((w) => all.startsWith(typed.toLowerCase(), w.index));
}

/** The text in pieces, every other one is what was typed; anywhere: in the midst of a word too. */
export function marked(text: string, typed: string, anywhere = false): string[] {
  const parts = wordsOf(typed).sort((a, b) => b.length - a.length);
  if (!parts.length) return [text];
  return text.split(new RegExp(`(${anywhere ? '' : '(?<![\\p{L}\\p{M}\\p{N}])'}(?:${parts.join('|')}))`, 'iu'));
}

/** Those that have something, one with a match at the beginning of a word before one without; else as given. */
export const inOrder = <T extends { items: readonly unknown[]; atWord: boolean }>(groups: readonly T[]): T[] =>
  groups.filter((g) => g.items.length).sort((a, b) => Number(b.atWord) - Number(a.atWord));
