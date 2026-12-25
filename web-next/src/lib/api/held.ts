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

// The secrets that hold at a level, without a value: those of a repository
// from API v2, which knows who asks for them; those of the other levels from
// v1, with those further away.
import { queryOptions } from '@tanstack/react-query';
import { apiPath } from '../base';
import { inPath, nearest, type Held, type HeldList, type Secret } from '../model/held';
import type { Level } from '../model/settings';
import { get } from './client';
import type { SecretList } from './types';
import { allV1 } from './v1';

/** The kinds of them, as their addresses have them. */
export type HeldKind = 'secrets';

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

/** Of the level itself, and of the server above it. */
async function readLevels<T extends Held, V>(
  kind: HeldKind,
  place: Place,
  row: (v: V, mine: boolean) => T,
  signal?: AbortSignal,
): Promise<HeldList<T>> {
  const all = (of: Place) => allV1<V>(heldPath(kind, of), signal);
  const own = place.level !== 'server';
  const [mine, above] = await Promise.all([all(place), own ? all({ level: 'server', id: 0 }) : []]);
  return {
    items: nearest(
      mine.map((v) => row(v, true)),
      above.map((v) => row(v, false)),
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

/** The key of all of them: what changes at one level may hold at others. */
export const allHeld = ['held'] as const;

export const secretsQ = (place: Place) =>
  queryOptions({
    queryKey: [...allHeld, 'secrets', place.level, place.id],
    queryFn: ({ signal }) => readSecrets(place, signal),
    staleTime: 10_000,
    retry: false,
    // somebody may have changed one meanwhile
    refetchOnWindowFocus: 'always',
  });
