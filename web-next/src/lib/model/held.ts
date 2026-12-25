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

// What is set by name at several levels, as the secrets: of one name the
// nearest holds and hides the others.
import type { SecretAskedBy, SecretUnsure } from '../api/types';

/** Where one is set: file, one of the server that nobody changes here. */
export type Source = 'repo' | 'org' | 'server' | 'server_file';

export interface Held {
  name: string;
  source: Source;
  /** set at the level that is shown: changed there */
  mine: boolean;
  /** where others of the name are, which it hides, the nearest first */
  hides: readonly Source[];
}

export interface Secret extends Held {
  events: readonly string[];
  images: readonly string[];
  /** told of one's own only */
  note: string;
  /** none where it is not known of all repositories */
  asked?: 'yes' | 'no' | 'unknown';
  by: readonly SecretAskedBy[];
}

/** The login of a registry; its name is the address. */
export interface Registry extends Held {
  /** told of one's own only */
  username: string;
}

/** Those that hold, and what else is known of them. */
export interface HeldList<T extends Held> {
  items: T[];
  /** a service outside gives more, which hide these */
  external?: boolean;
  /** why more may ask for them than is told */
  unsure?: readonly SecretUnsure[];
  /** the branch whose files say first who asks */
  main?: string;
}

/** Names are the same in upper and lower case. */
export const sameName = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

/** Whether the API can have a path for it. */
export const inPath = (name: string) => name !== '.' && name !== '..';

export const byName = <T extends Held>(all: readonly T[]): T[] =>
  [...all].sort((a, b) => (a.name.toLowerCase() < b.name.toLowerCase() ? -1 : 1));

/** Docker Hub has two addresses. */
const hostOf = (address: string) => (address === 'index.docker.io' ? 'docker.io' : address);
export const sameHost = (a: string, b: string) => sameName(hostOf(a), hostOf(b));

/** The own of a level and those further away, by name: an own one hides the other. */
export const nearest = <T extends Held>(own: readonly T[], above: readonly T[], same = sameName): T[] =>
  byName([
    ...own.map((o) => ({ ...o, hides: above.filter((a) => same(a.name, o.name)).map((a) => a.source) })),
    ...above.filter((a) => !own.some((o) => same(o.name, a.name))),
  ]);

/** a, b and c; past most, the others are counted. */
export function joined(all: readonly string[], most = Infinity): string {
  const told = all.slice(0, most);
  if (all.length > told.length) told.push(`${all.length - told.length} more`);
  return told.length < 2 ? (told[0] ?? '') : `${told.slice(0, -1).join(', ')} and ${told.at(-1)}`;
}
