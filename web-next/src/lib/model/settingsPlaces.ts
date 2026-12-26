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

// The places that have settings, as the list beside them has them: which one is
// open, the repositories under their organizations, and the one opened last.
import type { Org, Repo } from '../api/types';
import { repoParams } from './pipelines';
import { CRONS, REPOSITORY, SECTIONS, type Level } from './settingsSections';

/** One of them; name: of the repository or of the organization, else none. */
export interface SettingsPlace {
  level: Level;
  name: string;
  /** the id of the forge of an organization, when it is another than the user's */
  forge?: number;
}

/** The one that is open, and the section its address names. */
export interface OpenPlace extends SettingsPlace {
  section?: string;
}

export const samePlace = (a: SettingsPlace | undefined, b: SettingsPlace | undefined) =>
  a?.level === b?.level && a?.name === b?.name && a?.forge === b?.forge;

/** Whether the level has the section; none is asked for: its first. */
export const isSection = (level: Level, section: string | undefined) =>
  !section || SECTIONS[level].some((s) => s.key === section);

/** What a page of settings is of, by the last match of its route; none is, where the address names nothing there is. */
export function openPlace(at: {
  routeId: string;
  params: Partial<Record<'owner' | 'repo' | 'org' | 'level' | 'section', string>>;
  search: { forge?: number };
}): OpenPlace | undefined {
  const { owner, repo, org, level } = at.params;
  const section = at.routeId.endsWith('/' + CRONS.key) ? CRONS.key : at.params.section;
  const place: OpenPlace | undefined =
    owner && repo
      ? { level: 'repo', name: `${owner}/${repo}`, section }
      : org
        ? { level: 'org', name: org, forge: at.search.forge, section }
        : level === 'you' || level === 'server'
          ? { level, name: '', section }
          : undefined;
  return place && isSection(place.level, section) ? place : undefined;
}

/** What is known of a repository in the list. */
export type ListedRepo = Pick<Repo, 'full_name'> & Partial<Pick<Repo, 'active' | 'org_id'>>;

export interface Group {
  /** of the organization */
  name: string;
  forge?: number;
  /** the user is in it: its settings are a place of their own */
  mine: boolean;
  repos: ListedRepo[];
}

const ownerOf = (full: string) => repoParams(full).owner;

/**
 * The repositories under their organizations, in the order they come in: an organization stands where its first
 * repository does, those of the user without one come last. open: the one that is open is there also when it is
 * none of these; first, as nothing tells how new it is.
 */
export function groupsOf(repos: readonly ListedRepo[], orgs: readonly Org[] = [], open?: SettingsPlace): Group[] {
  const by = new Map<string, Group>();
  const group = (owner: string, of?: ListedRepo) => {
    const org = orgs.find((o) => o.id === of?.org_id) ?? orgs.find((o) => o.name === owner);
    // its own name is the one its address has: that of a repository may be written otherwise
    const name = org?.name ?? owner;
    let g = by.get(name);
    if (!g) by.set(name, (g = { name, mine: !!org, repos: [] }));
    return g;
  };
  for (const r of repos) group(ownerOf(r.full_name), r).repos.push(r);
  for (const o of orgs) if (!repos.some((r) => r.org_id === o.id)) group(o.name);
  if (open?.level === 'repo' && !repos.some((r) => r.full_name === open.name)) {
    const name = ownerOf(open.name);
    const there = by.get(name) ?? [...by.values()].find((g) => g.repos.some((r) => ownerOf(r.full_name) === name));
    if (there) there.repos.unshift({ full_name: open.name });
    else return [{ name, mine: false, repos: [{ full_name: open.name }] }, ...by.values()];
  }
  // of somebody else, or of another forge: an admin of the server opens it by its address
  if (open?.level === 'org' && (open.forge || !by.get(open.name)?.mine))
    return open.forge || !by.has(open.name)
      ? [{ name: open.name, forge: open.forge, mine: true, repos: [] }, ...by.values()]
      : [...by.values()].map((g) => (g.name === open.name ? { ...g, mine: true } : g));
  return [...by.values()];
}

/** The place and the section kept from the last visit; none, if it is not what this page has kept. */
export function readPlace(kept: string | null): OpenPlace | undefined {
  try {
    const { level, name, forge, section } = JSON.parse(kept ?? '') as Record<string, unknown>;
    if (typeof level !== 'string' || !Object.hasOwn(SECTIONS, level) || typeof name !== 'string') return undefined;
    const at = level as Level;
    if (at === 'repo' ? !/^[^/]+(\/[^/]+)+$/.test(name) : at === 'org' ? !name : name) return undefined;
    return {
      level: at,
      name,
      forge: typeof forge === 'number' ? forge : undefined,
      section: typeof section === 'string' && isSection(at, section) ? section : undefined,
    };
  } catch {
    return undefined;
  }
}

/** What the settings open with when nothing is kept: the repository of the newest pipeline, else one's own. */
export const firstPlace = ([repo]: readonly ListedRepo[] = []): OpenPlace =>
  repo ? { level: 'repo', name: repo.full_name, section: firstSection(repo) } : { level: 'you', name: '' };

/** Where the link of a repository leads: one that is off has but one thing to do there; else to the first one. */
export const firstSection = ({ active }: ListedRepo) => (active === false ? REPOSITORY.key : undefined);
