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

// The home page paints from its last answer on a reload: the views of
// Actions (the user's login, their pull requests, the heads) are kept in
// sessionStorage, so in this tab only, and seed the query cache as stale data, so that the page
// paints at once and is read again behind it. Storage may be absent or full:
// then the page just waits for the server.
import type { QueryClient, QueryKey } from '@tanstack/react-query';

const PREFIX = 'stratim.snap.';
/** Older than this, a snapshot is not shown: the page waits for the server. */
export const MAX_AGE_MS = 24 * 3600_000;
const VERSION = 1;

interface Snap<T> {
  v: number;
  at: number;
  data: T;
}

export function loadSnapshot<T>(name: string, now = Date.now()): { data: T; at: number } | undefined {
  try {
    const raw = sessionStorage.getItem(PREFIX + name);
    if (!raw) return undefined;
    const s = JSON.parse(raw) as Snap<T>;
    if (s.v !== VERSION || typeof s.at !== 'number' || now - s.at > MAX_AGE_MS) return undefined;
    return { data: s.data, at: s.at };
  } catch {
    return undefined;
  }
}

export function saveSnapshot<T>(name: string, data: T, at = Date.now()): void {
  try {
    sessionStorage.setItem(PREFIX + name, JSON.stringify({ v: VERSION, at, data } satisfies Snap<T>));
  } catch {
    // no storage, or full: the next reload waits for the server
  }
}

/**
 * Seeds the cache with a snapshot when the cache has nothing for the key: as
 * data of its time, so it is stale and read again once a page uses it.
 * True when the cache now has data for the key.
 */
export function seed(qc: QueryClient, key: QueryKey, name: string): boolean {
  if (qc.getQueryData(key) !== undefined) return true;
  const s = loadSnapshot(name);
  if (!s) return false;
  qc.setQueryData(key, s.data, { updatedAt: s.at });
  return true;
}

/** Forgets every snapshot: when the session ends or another user signs in. */
export function clearSnapshots(): void {
  try {
    const keys: string[] = [];
    for (let i = 0; i < sessionStorage.length; i++) {
      const k = sessionStorage.key(i);
      if (k?.startsWith(PREFIX)) keys.push(k);
    }
    for (const k of keys) sessionStorage.removeItem(k);
  } catch {
    // no storage: nothing kept
  }
}

/** The name of a snapshot of a query: one per key. */
export const snapName = (key: QueryKey) => JSON.stringify(key);
