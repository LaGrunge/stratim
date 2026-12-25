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

// The registries of the settings: those of a repository as API v2 tells them,
// those of each level as API v1 does, and what a change does.
import { orgOf, settingsName } from './settings.ts';

export type RegistriesMode = 'few' | 'none' | 'down';
type Level = 'repo' | 'org' | 'server';

interface Stored {
  level: Level;
  id: number;
  address: string;
  username: string;
  /** of the file of the server */
  readonly?: boolean;
}

let mode: RegistriesMode = 'few';
let external = false;
let all: Stored[] = [];

const at = (level: Level, id: number, address: string) =>
  all.find((r) => r.level === level && r.id === id && r.address === address);
const host = (address: string) => (address === 'index.docker.io' ? 'docker.io' : address);

/** gone, made: an address; username: address=login, of another. */
export function setRegistries(
  to?: RegistriesMode,
  given: { external?: string; gone?: string; made?: string; username?: string } = {},
) {
  if (to) {
    mode = to;
    external = given.external === '1';
    all =
      to === 'none'
        ? []
        : [
            { level: 'repo', id: 2, address: 'docker.io', username: 'columnstore-ci' },
            { level: 'repo', id: 2, address: 'registry.example.com:5000', username: 'builder' },
            { level: 'repo', id: 2, address: 'registry', username: 'old-robot' },
            { level: 'org', id: 1, address: 'ghcr.io', username: 'org-robot' },
            { level: 'server', id: 0, address: 'index.docker.io', username: 'pull-only' },
            { level: 'server', id: 0, address: 'quay.io', username: 'server-robot' },
            { level: 'server', id: 0, address: 'mirror.example.com', username: 'file-robot', readonly: true },
          ];
  }
  if (given.gone) all = all.filter((r) => r !== at('repo', 2, given.gone!));
  if (given.made) all.push({ level: 'repo', id: 2, address: given.made, username: 'another' });
  const [address, username] = given.username?.split('=') ?? [];
  const one = address && at('repo', 2, address);
  if (one) one.username = username!;
}

const ownOf = (level: Level, id: number) =>
  all.filter((r) => r.level === level && r.id === id).sort((a, b) => (a.address < b.address ? -1 : 1));

export function registriesV2(repo: number) {
  const name = settingsName('repo', repo)!;
  const near = [ownOf('repo', repo), ownOf('org', orgOf(name).id), ownOf('server', 0)].flat();
  const source = (r: Stored) => (r.readonly ? 'server_file' : r.level);
  return {
    repo: name,
    can_change: true,
    external,
    items: near
      .filter((r, i) => near.findIndex((o) => host(o.address) === host(r.address)) === i)
      .map((r) => ({
        address: r.address,
        source: source(r),
        ...(r.level === 'repo' ? { username: r.username } : { username_hidden: true }),
        never_used: !/[.:]/.test(r.address),
        overrides: near.filter((o) => o !== r && host(o.address) === host(r.address)).map(source),
      }))
      .sort((a, b) => (a.address < b.address ? -1 : 1)),
  };
}

/** API v1 of a level; a password is told to nobody. */
export function registriesApi(
  method: string,
  level: Level,
  id: number,
  address: string | undefined,
  page: number,
  asked: Record<string, unknown>,
): { status: number; body?: unknown } {
  if (mode === 'down') return { status: 500, body: 'Error getting registry list. the store does not answer' };
  if (method === 'GET') return { status: 200, body: ownOf(level, id).slice((page - 1) * 50, page * 50) };
  const { password, ...rest } = asked as Partial<Stored> & { password?: string };
  const is = address === undefined ? undefined : at(level, id, address);
  if (method !== 'POST' && (!is || is.readonly)) return { status: 404, body: '' };
  if (method === 'DELETE') {
    all = all.filter((r) => r !== is);
    return { status: 204 };
  }
  if (method === 'PATCH') {
    Object.assign(is!, rest);
    return { status: 200, body: is };
  }
  if (!password) return { status: 400, body: 'Error inserting registry. invalid registry password' };
  if (at(level, id, rest.address!))
    return { status: 500, body: `Error inserting registry "${rest.address}". UNIQUE constraint failed` };
  const one = { username: '', ...rest, address: rest.address!, level, id };
  all.push(one);
  return { status: 200, body: one };
}

export const registriesDown = () => mode === 'down';

setRegistries('few');
