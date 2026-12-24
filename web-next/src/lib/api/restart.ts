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

// A restart that is made once, however often its button is pressed until an answer comes.
import { useSyncExternalStore } from 'react';
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { isUnknown, reasonOf } from '../reason';
import { api, csrfOf, idempotencyKey, keys, q, withCsrf } from './client';
import type { PipelineSummary, Whoami } from './types';

/** For how long the server knows a key: idempotency_key_ttl_s of its meta. */
const KEY_TTL_MS = 3_600_000;
/** Not one of the snapshots: those go when the session ends, and this is for who signs in again. */
const STORE = 'stratim.restarts';

interface Sent {
  key: string;
  at: number;
  /** the login that sent it, '' when not known */
  me: string;
  /** how many presses with the key got no answer */
  lost: number;
  /** why the last one got none */
  why?: string;
}

/**
 * The restarts whose end is not known, by pipeline and choice. For all pages, as one is
 * left before the answer comes, and kept over a reload.
 */
let sent: Map<string, Sent> | undefined;
let version = 0;
const listeners = new Set<() => void>();
const slot = (id: number, failedOnly: boolean) => `${id}/${failedOnly}`;
const current = (s: Sent | undefined) => (s && Date.now() - s.at < KEY_TTL_MS ? s : undefined);

function load(): Map<string, Sent> {
  if (sent) return sent;
  try {
    sent = new Map(JSON.parse(sessionStorage.getItem(STORE) ?? '[]') as [string, Sent][]);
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

/** It is not known whether a restart was made: useLost tells of it. */
export class NotKnown extends Error {}

export async function restartPipeline(qc: QueryClient, id: number, failedOnly: boolean): Promise<PipelineSummary> {
  await csrfOf(qc); // reads whoami, as the restart itself would
  const me = qc.getQueryData<Whoami>(keys.whoami)?.user?.login ?? '';
  const all = load();
  for (const [k, s] of all) if (!current(s) || (me && s.me && s.me !== me)) all.delete(k);
  const own = slot(id, failedOnly);
  const before = all.get(own);
  const now = before ?? { key: idempotencyKey(), at: Date.now(), me, lost: 0 };
  const { lost } = now;
  // another press with the key that got no answer meanwhile was told to press again
  const done = () => {
    if (now.lost === lost) all.delete(own);
    changed();
  };
  all.set(own, now);
  changed(); // before it is sent: the page may be left meanwhile
  try {
    const s = await withCsrf(qc, (csrf) => api.restart(id, { failed_only: failedOnly }, csrf, now.key));
    done();
    return s;
  } catch (e) {
    if (!isUnknown(e, !!before)) {
      done();
      throw e;
    }
    now.lost++;
    now.why = reasonOf(e);
    all.set(own, now); // another press may have had its answer, and let go of it
    changed();
    throw new NotKnown();
  }
}

/** What to tell beside a restart: again, that it is sent again as it was, else that another choice is another one. */
export interface Lost {
  again: boolean;
  text: string;
}

/** A restart of the pipeline that got no answer, until its end is known; failedOnly is what the page offers now. */
export function useLost(id: number | undefined, failedOnly: boolean): Lost | undefined {
  useSyncExternalStore(subscribe, () => version);
  const of = (choice: boolean) => {
    const s = id === undefined ? undefined : current(load().get(slot(id, choice)));
    return s?.lost ? s : undefined;
  };
  const same = of(failedOnly);
  const s = same ?? of(!failedOnly);
  // of another login that was signed in here it is not told; who is signed in may not be known
  const me = useQuery({ ...q.whoami(), enabled: !!s?.me, retry: false }).data?.user?.login;
  if (!s || (s.me && me && s.me !== me)) return undefined;
  if (same)
    return {
      again: true,
      text: `It is not known whether it restarted. Press again: it starts once, even if this one came through.${s.why ? ' ' + s.why : ''}`,
    };
  return {
    again: false,
    text: `May make a second pipeline: the restart of ${failedOnly ? 'all workflows' : 'the failed ones'} got no answer.`,
  };
}
