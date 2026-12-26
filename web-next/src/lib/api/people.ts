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

// The users, organizations and repositories of the server: read from API v2, for
// its admins alone, and changed with v1. After a change without an answer the list
// is read again, and tells what became of it.
import type { QueryClient, QueryKey } from '@tanstack/react-query';
import { isLost, whyOf } from './changeHeld';
import { HttpError, post, postHeaders, withCsrf } from './client';
import { apiPath } from '../base';
import { orgContentsQ, orgsQ, people, reposQ, userContentsQ, usersQ, type listQ } from './peopleList';
import type { ServerOrg, ServerRepo, UserList, UserRow } from './types';
import { forChange } from '../signedOut';
import { sendV1 } from './v1';

export type Ended = { is: 'done' } | { is: 'failed'; known: boolean; why: string };

export const whyNot = (e: unknown) => whyOf(e, { level: 'server' });
const failed = (e: unknown, known = !isLost(e)): Ended => ({ is: 'failed', known, why: whyNot(e) });
const isGone = (e: unknown) => e instanceof HttpError && e.status === 404;
const GONE: Ended = { is: 'failed', known: true, why: 'Somebody else deleted it meanwhile.' };
const DONE: Ended = { is: 'done' };

/** As it is now: a read that was on its way before may tell what was. */
async function fresh<T>(qc: QueryClient, query: { queryKey: readonly unknown[] }): Promise<T> {
  await qc.cancelQueries({ queryKey: query.queryKey });
  return qc.fetchQuery({ ...(query as ReturnType<typeof listQ<T>>), staleTime: 0 });
}
const users = async (qc: QueryClient) => (await fresh<UserList>(qc, usersQ())).items;

/** The lists are read again: with one, the numbers of the others change. */
const again = (qc: QueryClient) =>
  Promise.all([
    qc.invalidateQueries({ queryKey: people, predicate: (q) => q.queryKey[1] !== 'contents' }),
    qc.invalidateQueries({ queryKey: ['orgs'] }),
  ]);

/** does: the change; came: whether it came through, by what is there now, when no answer tells. The server may
 * be at it still when it did not. */
async function change(qc: QueryClient, does: () => Promise<unknown>, came: () => Promise<boolean>): Promise<Ended> {
  try {
    await does();
  } catch (e) {
    if (!isLost(e)) {
      void again(qc);
      return isGone(e) ? GONE : failed(e);
    }
    try {
      if (!(await forChange(came))) return failed(e);
    } catch {
      return failed(e);
    }
  }
  await again(qc);
  return DONE;
}

/** One that is gone already is gone. contents: what there was of one that is not: less now, or a pipeline more. */
const drop = async (
  qc: QueryClient,
  path: string,
  contents: { queryKey: QueryKey },
  there: () => Promise<boolean>,
): Promise<Ended> => {
  const r = await change(
    qc,
    () => sendV1(qc, 'DELETE', apiPath(path)),
    async () => !(await there()),
  );
  if (r === GONE) return DONE;
  if (r.is === 'failed') void qc.invalidateQueries({ queryKey: contents.queryKey });
  return r;
};

/** A user by the login and the forge, and by the ID there once it is known. */
const userPath = (u: UserRow, more = '') =>
  `api/users/${encodeURIComponent(u.login)}${more}?` +
  new URLSearchParams({
    forge_id: String(u.forge_id),
    ...(u.forge_remote_id && { forge_remote_id: u.forge_remote_id }),
  });

export interface NewUser {
  login: string;
  forge_id: number;
  admin: boolean;
}

export async function addUser(qc: QueryClient, to: NewUser): Promise<Ended> {
  try {
    await sendV1(qc, 'POST', apiPath('api/users'), to);
  } catch (e) {
    const now = await forChange(() => users(qc)).catch(() => undefined);
    if (!isLost(e) || !now) return failed(e);
    return now.some((u) => u.login === to.login && u.forge_id === to.forge_id)
      ? { is: 'failed', known: false, why: 'No answer came. They are on the list now, maybe added by somebody else.' }
      : failed(e);
  }
  await again(qc);
  return DONE;
}

export const setAdmin = (qc: QueryClient, u: UserRow, admin: boolean): Promise<Ended> =>
  change(
    qc,
    () =>
      sendV1(qc, 'PATCH', apiPath(`api/users/${encodeURIComponent(u.login)}`), {
        forge_id: u.forge_id,
        forge_remote_id: u.forge_remote_id,
        admin,
      }),
    async () => (await users(qc)).find((x) => x.id === u.id)?.admin === admin,
  );

/** Nobody is told whether a token is another one: without an answer it is not known. */
export async function resetToken(qc: QueryClient, u: UserRow): Promise<Ended> {
  return change(
    qc,
    () => sendV1(qc, 'DELETE', apiPath(userPath(u, '/token'))),
    () => Promise.reject(new Error()),
  );
}

export const deleteUser = (qc: QueryClient, u: UserRow) =>
  drop(qc, userPath(u), userContentsQ(u.id), async () => (await users(qc)).some((x) => x.id === u.id));

export const deleteOrg = (qc: QueryClient, id: number) =>
  drop(qc, `api/orgs/${id}`, orgContentsQ(id), async () =>
    (await fresh<{ items: ServerOrg[] }>(qc, orgsQ())).items.some((o) => o.id === id),
  );

/** The server uses the access of that user to the forge for the repository from now on. */
export async function handOver(qc: QueryClient, repo: number, user: number): Promise<Ended> {
  try {
    await withCsrf(qc, (csrf) =>
      post(`api/v2/repos/${repo}/acts-as`, { user_id: user }, postHeaders(csrf), undefined, 'PUT'),
    );
  } catch (e) {
    // it tells itself that nothing was changed
    if (!isLost(e) || (e instanceof HttpError && e.code === 'unavailable')) return failed(e, true);
    try {
      const { items } = await forChange(() => fresh<{ items: ServerRepo[] }>(qc, reposQ()));
      if (items.find((r) => r.id === repo)?.acts_as_id !== user) return failed(e);
    } catch {
      return failed(e);
    }
  }
  return DONE;
}
/** Once all are handed over. */
export const handedOver = again;
