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

// Requests that make a pipeline once, however often their button is pressed until an answer comes.
import { useSyncExternalStore } from 'react';
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { isUnknown, reasonOf } from '../reason';
import { forChange } from '../signedOut';
import { csrfOf, idempotencyKey, keys, q, withCsrf } from './client';
import type { Whoami } from './types';

/** For how long the server knows a key: idempotency_key_ttl_s of its meta. */
const KEY_TTL_MS = 3_600_000;
/** Not one of the snapshots: those go when the session ends, and this is for who signs in again. */
const STORE = 'stratim.requests';

export interface Kept {
  key: string;
  at: number;
  /** the login that sent it, '' when not known */
  me: string;
  /** how many presses with the key got no answer */
  lost: number;
  /** why the last one got none */
  why?: string;
  /** what else is to be known of it after a reload: told only to who sent it */
  note?: Record<string, string>;
}

/**
 * The requests whose end is not known, by slot: what is asked, as in cron/7/. For all pages,
 * as one is left before the answer comes, and kept over a reload.
 */
let sent: Map<string, Kept> | undefined;
/** Forgotten while they were under way: their answers do not bring them back. */
const dropped = new WeakSet<Kept>();
let version = 0;
const listeners = new Set<() => void>();
const isCurrent = (s: Kept) => Date.now() - s.at < KEY_TTL_MS;

function load(): Map<string, Kept> {
  if (sent) return sent;
  try {
    sent = new Map(JSON.parse(sessionStorage.getItem(STORE) ?? '[]') as [string, Kept][]);
    // the page that waited for the answer is gone
    for (const s of sent.values()) s.lost ||= 1;
  } catch {
    sent = new Map(); // no storage, or not ours
  }
  return sent;
}

function changed(): void {
  try {
    sessionStorage.setItem(STORE, JSON.stringify([...load()]));
  } catch {
    // no storage, or full: a reload forgets them
  }
  version++;
  listeners.forEach((l) => l());
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => void listeners.delete(l);
}

/** It is not known whether the request was done: useKept tells of it. */
export class NotKnown extends Error {}

type Send<T> = (csrf: string | undefined, key: string, note?: Kept['note']) => Promise<T>;
interface How {
  note?: Record<string, string>;
  unknown?: typeof isUnknown;
}

/**
 * Sends a request with a key: the same key again while it is not known whether it was done.
 * send gets the note of the first press, which a press again sends as it was.
 */
export const sendOnce = <T>(qc: QueryClient, slot: string, send: Send<T>, how: How = {}): Promise<T> =>
  forChange(() => sends(qc, slot, send, how));

async function sends<T>(qc: QueryClient, slot: string, send: Send<T>, { note, unknown = isUnknown }: How): Promise<T> {
  await csrfOf(qc); // reads whoami, as the request itself would
  const me = qc.getQueryData<Whoami>(keys.whoami)?.user?.login ?? '';
  const all = load();
  for (const [k, s] of all) if (!isCurrent(s) || (me && s.me && s.me !== me)) all.delete(k);
  const before = all.get(slot);
  const now = before ?? { key: idempotencyKey(), at: Date.now(), me, lost: 0, note };
  const { lost } = now;
  // another press with the key that got no answer meanwhile was told to press again
  const done = () => {
    if (now.lost === lost && all.get(slot) === now) all.delete(slot);
    changed();
  };
  all.set(slot, now);
  changed(); // before it is sent: the page may be left meanwhile
  try {
    const got = await withCsrf(qc, (csrf) => send(csrf, now.key, now.note));
    done();
    return got;
  } catch (e) {
    if (!unknown(e, !!before)) {
      done();
      throw e;
    }
    now.lost++;
    now.why = reasonOf(e);
    // another press may have had its answer, and let go of it
    if (!dropped.has(now)) all.set(slot, now);
    changed();
    throw new NotKnown();
  }
}

/** What the slots under the prefix asked is another thing by now, or is let go of: asked for again, it is a new request. */
export function forget(prefix: string): void {
  for (const [k, s] of load()) if (k.startsWith(prefix)) dropped.add(s);
  remove(prefix, () => true);
}

/** Nothing is told any more of the requests under the prefix that got no answer; one that waits for its first stays. */
export function settle(prefix: string): void {
  remove(prefix, (s) => s.lost > 0);
}

function remove(prefix: string, which: (s: Kept) => boolean): void {
  const all = load();
  const gone = [...all].filter(([k, s]) => k.startsWith(prefix) && which(s));
  for (const [k] of gone) all.delete(k);
  if (gone.length) changed();
}

/** The requests under the prefix that got no answer, by slot, the last one last, until their end is known. */
export function useKept(prefix: string | undefined): [slot: string, s: Kept][] {
  useSyncExternalStore(subscribe, () => version);
  const some =
    prefix === undefined ? [] : [...load()].filter(([k, s]) => k.startsWith(prefix) && s.lost > 0 && isCurrent(s));
  // of another login that was signed in here it is not told; who is signed in may not be known
  const me = useQuery({ ...q.whoami(), enabled: some.some(([, s]) => s.me), retry: false }).data?.user?.login;
  return some
    .filter(([, s]) => !s.me || !me || s.me === me)
    .map(([k, s]) => [k, me && s.me === me ? s : { ...s, note: undefined }]);
}
