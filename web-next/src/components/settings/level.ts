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

// The settings of a repository or an organization by its name, for the frame
// and for a section in it alike.
import { createContext, useContext } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { HttpError, q } from '../../lib/api/client';
import { runRepoQ } from '../../lib/api/runRepo';
import { agentsQ, registriesQ, secretsQ, type Place } from '../../lib/api/held';
import { settingsQ, type SetsAt } from '../../lib/api/settings';
import type { LevelSettings } from '../../lib/api/types';
import type { Level } from '../../lib/model/settings';

export const UNREAD = 'The settings could not be read.';

export interface LevelRead {
  id?: number;
  settings?: LevelSettings;
  /** not there, or not for the reader to know of: told alike */
  gone: boolean;
  /** of the last read, when there is nothing to show */
  error?: Error;
  retry: () => void;
}

const is404 = (e: unknown) => e instanceof HttpError && e.status === 404;

/** The id of the forge of the organization whose settings are open, when it is another than the user's. */
export const OrgForge = createContext<number | undefined>(undefined);

/** An organization by its name: one of the reader's; to an admin of the server, any. */
function useOrg(name: string, on: boolean) {
  const forge = useContext(OrgForge);
  const orgs = useQuery({ ...settingsQ.orgs(), enabled: on && !forge });
  // the list of the reader's may be there though it is not asked for
  const own = forge ? undefined : orgs.data?.items.find((o) => o.name === name)?.id;
  const other = on && (!!forge || (!!orgs.data && own === undefined));
  const who = useQuery({ ...q.whoami(), enabled: other });
  const any = useQuery({ ...settingsQ.org(name, forge), enabled: other && !!who.data?.user?.admin });
  return {
    id: own ?? any.data?.id,
    gone: other && ((!!who.data && !who.data.user?.admin) || is404(any.error)),
    reads: other ? [who, any] : [orgs],
  };
}

/** on: no: it is of something without them. */
export function useLevel(at: SetsAt, name: string, on = true): LevelRead {
  const repoQ = useQuery({ ...runRepoQ(useQueryClient(), name), enabled: on && at === 'repo' });
  const org = useOrg(name, on && at === 'org');
  const id = at === 'repo' ? repoQ.data?.id : org.id;
  const setQ = useQuery({ ...settingsQ.of(at, id ?? 0), enabled: id !== undefined });
  const failed = [...(at === 'repo' ? [repoQ] : org.reads), setQ].find((r) => !r.data && r.error && !r.isFetching);
  return {
    id,
    settings: setQ.data,
    gone: is404(repoQ.error) || is404(setQ.error) || org.gone,
    error: failed?.error ?? undefined,
    retry: () => void failed?.refetch(),
  };
}

/** Not for the reader to see. */
const isRefused = (e: unknown) => e instanceof HttpError && [403, 404].includes(e.status);

export interface Lists {
  /** whose they are; none until that is known */
  place?: Place;
  /** the reader may not see them */
  refused: boolean;
}

/** The lists of what is set by name at a level: for who may push, or is an admin of the organization. */
export function useLists(level: Level, name: string): Lists {
  const repo = useQuery({ ...runRepoQ(useQueryClient(), name), enabled: level === 'repo' }).data;
  const you = useQuery({ ...q.whoami(), enabled: level === 'you' }).data?.user;
  const org = useOrg(name, level === 'org').id;
  const ofOrg = useQuery({ ...settingsQ.of('org', org ?? 0), enabled: org !== undefined }).data;
  const { push, state } = repo?.rights ?? {};
  const refused =
    level === 'repo'
      ? push === false && state === 'fresh'
      : level === 'org' && ofOrg?.can_change === false && ofOrg.rights_state === 'fresh';
  const id = { repo: repo?.id, org: ofOrg?.can_change ? org : undefined, you: you?.org_id, server: 0 }[level];
  return { place: refused || id === undefined ? undefined : { level, id }, refused };
}

/** Its secrets, for the count of the section and for the section alike. */
export function useSecrets(level: Level, name: string) {
  const { place, refused } = useLists(level, name);
  const read = useQuery({ ...secretsQ(place ?? { level, id: 0 }), enabled: !!place });
  // one that is there stays, with what is typed in it: the next change tells why it is refused
  return { place, read, refused: refused || (!read.data && isRefused(read.error)) };
}

/** Its registries, as its secrets. */
export function useRegistries(level: Level, name: string) {
  const { place, refused } = useLists(level, name);
  const read = useQuery({ ...registriesQ(place ?? { level, id: 0 }), enabled: !!place });
  return { place, read, refused: refused || (!read.data && isRefused(read.error)) };
}

/** Its agents, as its secrets; none at a repository, and where nobody may have their own. live: read again and again. */
export function useAgents(level: Level, name: string, live = false) {
  const { place, refused } = useLists(level, name);
  const own = useOwnAgents(level === 'org' || level === 'you');
  const may = level === 'server' || own;
  const read = useQuery({ ...agentsQ(place ?? { level, id: 0 }, live), enabled: !!place && !!may && level !== 'repo' });
  return { place, read, may, refused: refused || (!read.data && isRefused(read.error)) };
}

/** Whether organizations and users may have agents of their own; not told until it is known. */
export function useOwnAgents(asked: boolean): boolean | undefined {
  const { data, error } = useQuery({ ...settingsQ.schema(), enabled: asked });
  if (!data) return error ? true : undefined;
  return !!data.sections?.some((s) => s.key === 'agents' && s.levels?.some((l) => l.level === 'org'));
}
