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

// How the pages read their data fast: the user's login and the views are
// seeded from the last answer kept in this tab (snapshot.ts), so a reload
// paints at once; the server is asked behind it. No repositories chosen: no
// repo parameter, the server takes the user's own.
import { useEffect } from 'react';
import type { QueryClient, QueryKey } from '@tanstack/react-query';
import { q } from './api/client';
import { useMe } from './hooks';
import { narrowCss, WAIT_MS } from './layout';
import { getChosenScope } from './prefs';
import { clearSnapshots, loadSnapshot, saveSnapshot, seed, snapName } from './snapshot';

/** The repositories asked for: those chosen, or none (the server's default, the user's). */
export const askedRepos = (): string[] => getChosenScope() ?? [];

/** The user's login: the one kept from the last visit, else whoami's. */
export async function loadMe(qc: QueryClient): Promise<string> {
  const kept = loadSnapshot<string>('me')?.data;
  if (kept) return kept;
  try {
    const login = (await qc.ensureQueryData(q.whoami())).user?.login ?? '';
    if (login) saveSnapshot('me', login);
    return login;
  } catch {
    return '';
  }
}

/**
 * Checks the login a reload painted with against whoami's, read after the
 * paint: another user signed in now drops every snapshot, and the page loads
 * again from the server. True when it does.
 */
export function checkKeptLogin(kept: string, now: string, reload = () => window.location.reload()): boolean {
  if (!kept || kept === now) return false;
  clearSnapshots();
  reload();
  return true;
}

/**
 * Waits for the first answer of a page, not for long, nor for a good one: a
 * page draws its own skeleton, and tells itself what could not be read.
 */
export const briefly = (read: Promise<unknown>): Promise<unknown> =>
  Promise.race([read.catch(() => undefined), new Promise((done) => setTimeout(done, WAIT_MS))]);

/**
 * What the loader of a screen waits for: its styles in a narrow window (its
 * *Phone.css), and the first answer, when the page is not to be drawn without
 * one. Not for long: the page shows its title and its skeleton then.
 */
export async function loadScreen(css: string, read?: Promise<unknown>): Promise<void> {
  await Promise.all([narrowCss(css), read && briefly(read)]);
}

/** Loads a query for a route: from the kept snapshot when there is one, else from the server. */
export async function loadKept(
  qc: QueryClient,
  options: { queryKey: readonly unknown[]; queryFn?: unknown },
): Promise<void> {
  if (seed(qc, options.queryKey, snapName(options.queryKey))) return;
  await briefly(qc.ensureQueryData(options as Parameters<QueryClient['ensureQueryData']>[0]));
}

/** Keeps a query's data for the next reload, whenever it changes. */
export function useKeep(key: readonly unknown[], data: unknown, at: number): void {
  const name = snapName(key);
  useEffect(() => {
    if (data !== undefined && at > 0) saveSnapshot(name, data, at);
  }, [name, data, at]);
}

/** The snapshot of a report is of a user: their login is in its name. */
const reportName = (key: QueryKey, me: string) => snapName([...key, me]);
const stay = () => undefined;

/**
 * Loads a report for a route: a kept report is read again on opening, and
 * stands in until the answer is here, once whoami has told the login.
 */
export async function openReport(qc: QueryClient, options: { queryKey: QueryKey; queryFn?: unknown }): Promise<void> {
  const key = options.queryKey;
  const read = qc.prefetchQuery(options as Parameters<QueryClient['prefetchQuery']>[0]);
  const kept = loadSnapshot<string>('me')?.data;
  if (kept && qc.getQueryData(key) === undefined && loadSnapshot(reportName(key, kept))) {
    const me = await qc.ensureQueryData(q.whoami()).then(
      (w) => w.user?.login ?? '',
      () => undefined,
    );
    if (me !== undefined && !checkKeptLogin(kept, me, stay) && qc.getQueryData(key) === undefined) {
      seed(qc, key, reportName(key, kept));
      // the read has failed already: once more, so that the page tells it beside the numbers
      if (qc.getQueryState(key)?.fetchStatus === 'idle') void qc.invalidateQueries({ queryKey: key, exact: true });
    }
  }
  await read;
}

/** Keeps a report for the next opening, once the login is known. */
export function useKeepReport(key: QueryKey, data: unknown, at: number): void {
  const me = useMe();
  const name = me && reportName(key, me);
  useEffect(() => {
    if (!me) return;
    checkKeptLogin(loadSnapshot<string>('me')?.data ?? '', me, stay);
    saveSnapshot('me', me);
  }, [me]);
  useEffect(() => {
    if (name && data !== undefined && at > 0) saveSnapshot(name, data, at);
  }, [name, data, at]);
}
