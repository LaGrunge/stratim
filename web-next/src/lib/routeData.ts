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

// What the home page and Main read, and how they read it fast: the user's
// login and the views are seeded from the last answer kept in the browser
// (snapshot.ts), so a reload paints at once; the server is asked behind it.
// No repositories chosen: no repo parameter, the server takes the user's own.
import { useEffect } from 'react';
import type { QueryClient } from '@tanstack/react-query';
import { q } from './api/client';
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

/** Loads a query for a route: from the kept snapshot when there is one, else from the server. */
export async function loadKept(
  qc: QueryClient,
  options: { queryKey: readonly unknown[]; queryFn?: unknown },
): Promise<void> {
  if (seed(qc, options.queryKey, snapName(options.queryKey))) return;
  await qc.ensureQueryData(options as Parameters<QueryClient['ensureQueryData']>[0]);
}

/** Keeps a query's data for the next reload, whenever it changes. */
export function useKeep(key: readonly unknown[], data: unknown, at: number): void {
  const name = snapName(key);
  useEffect(() => {
    if (data !== undefined && at > 0) saveSnapshot(name, data, at);
  }, [name, data, at]);
}

/** Actions' loader: the login, then the user's pull requests and the heads, both at once. */
export async function loadActions(qc: QueryClient): Promise<{ me: string }> {
  const repo = askedRepos();
  const me = await loadMe(qc);
  await Promise.all([loadKept(qc, q.pulls({ repo, author: me })), loadKept(qc, q.heads(repo))]);
  return { me };
}

/** Main's loader: the heads. */
export async function loadMain(qc: QueryClient): Promise<void> {
  await loadKept(qc, q.heads(askedRepos()));
}
