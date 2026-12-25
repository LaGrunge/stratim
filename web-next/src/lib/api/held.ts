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

// The secrets and registries that hold at a level, without a value: those of a repository
// from API v2, which knows who asks for them; those of the other levels from
// v1, with those further away.
import { queryOptions } from '@tanstack/react-query';
import { apiPath } from '../base';
import {
  inPath,
  nearest,
  sameHost,
  sameName,
  type Held,
  type HeldList,
  type Registry,
  type Secret,
} from '../model/held';
import type { Level } from '../model/settings';
import { get } from './client';
import type { AgentList, RegistryList, SecretList } from './types';
import { allV1 } from './v1';

/** The kinds of them, as their addresses have them. */
export type HeldKind = 'secrets' | 'registries';

/** Whose they are; id: of the repository or of the organization, of the server 0. */
export interface Place {
  level: Level;
  id: number;
}

/** Where those of a level are read and changed; one of them by its name. */
export function heldPath(kind: HeldKind, { level, id }: Place, name?: string): string {
  if (name !== undefined && !inPath(name)) throw new Error(`“${name}” cannot be reached by its name.`);
  return apiPath(
    `api/${level === 'server' ? '' : level === 'repo' ? `repos/${id}/` : `orgs/${id}/`}${kind}` +
      (name === undefined ? '' : '/' + encodeURIComponent(name)),
  );
}

interface SecretV1 {
  name: string;
  events: string[] | null;
  images: string[] | null;
  note: string;
}

interface RegistryV1 {
  address: string;
  username: string;
  /** of a file of the server */
  readonly?: boolean;
}

/** Of the level itself, and of the server above it. */
async function readLevels<T extends Held, V>(
  kind: HeldKind,
  place: Place,
  row: (v: V, mine: boolean) => T,
  signal?: AbortSignal,
  same = sameName,
): Promise<HeldList<T>> {
  const all = (of: Place) => allV1<V>(heldPath(kind, of), signal);
  const own = place.level !== 'server';
  const [mine, above] = await Promise.all([all(place), own ? all({ level: 'server', id: 0 }) : []]);
  return {
    items: nearest(
      mine.map((v) => row(v, true)),
      above.map((v) => row(v, false)),
      same,
    ),
  };
}

async function readSecrets(place: Place, signal?: AbortSignal): Promise<HeldList<Secret>> {
  if (place.level !== 'repo')
    return readLevels<Secret, SecretV1>(
      'secrets',
      place,
      ({ name, events, images, note }, mine) => ({
        name,
        source: mine && place.level !== 'server' ? 'org' : 'server',
        mine,
        hides: [],
        events: events ?? [],
        images: images ?? [],
        note: mine ? note : '',
        by: [],
      }),
      signal,
    );
  const { items, external, unsure, default_branch } = await get<SecretList>(`api/v2/repos/${place.id}/secrets`, signal);
  return {
    items: items.map(({ name, source, events, images, note = '', asked, asked_by, overrides }) => ({
      name,
      source,
      mine: source === 'repo',
      hides: overrides ?? [],
      events,
      images,
      note,
      asked,
      by: (asked_by ?? []) as Secret['by'],
    })),
    external,
    unsure,
    main: default_branch,
  };
}

async function readRegistries(place: Place, signal?: AbortSignal): Promise<HeldList<Registry>> {
  if (place.level !== 'repo')
    return readLevels<Registry, RegistryV1>(
      'registries',
      place,
      ({ address, username, readonly }, mine) => ({
        name: address,
        source: readonly ? 'server_file' : mine && place.level !== 'server' ? 'org' : 'server',
        mine: mine && !readonly,
        hides: [],
        username: mine && !readonly ? username : '',
      }),
      signal,
      sameHost,
    );
  const { items, external } = await get<RegistryList>(`api/v2/repos/${place.id}/registries`, signal);
  return {
    items: items.map(({ address, source, username = '', overrides }) => ({
      name: address,
      source,
      mine: source === 'repo',
      hides: overrides ?? [],
      username,
    })),
    external,
  };
}

/** The key of all of them: what changes at one level may hold at others. */
export const allHeld = ['held'] as const;

const listQ = <T extends Held>(
  kind: HeldKind,
  read: (place: Place, signal?: AbortSignal) => Promise<HeldList<T>>,
  place: Place,
) =>
  queryOptions({
    queryKey: [...allHeld, kind, place.level, place.id] as (string | number)[],
    queryFn: ({ signal }) => read(place, signal),
    staleTime: 10_000,
    retry: false,
    // somebody may have changed one meanwhile
    refetchOnWindowFocus: 'always',
  });
export const secretsQ = (place: Place) => listQ('secrets', readSecrets, place);
export const registriesQ = (place: Place) => listQ('registries', readRegistries, place);

/** An agent tells every 10 s that it is there. */
const POLL_MS = 10_000;

export const allAgents = ['agents'] as const;
export const agentsAt = ({ level, id }: Place) => (level === 'server' ? 'agents' : `orgs/${id}/agents`);

export const agentsQ = (place: Place, live = false) =>
  queryOptions({
    queryKey: [...allAgents, place.level, place.id] as (string | number)[],
    queryFn: ({ signal }) => get<AgentList>(`api/v2/${agentsAt(place)}`, signal),
    staleTime: 5_000,
    refetchInterval: live ? POLL_MS : false,
    refetchOnWindowFocus: 'always',
    retry: false,
  });
