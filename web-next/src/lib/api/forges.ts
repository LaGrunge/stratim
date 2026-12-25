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

// The forges of the server changed, with API v1. Before a change and after one
// without an answer the list is read again; of a secret it only tells that
// there is one.
import type { QueryClient } from '@tanstack/react-query';
import { apiPath } from '../base';
import { bodyOf, fieldsOf } from '../model/forges';
import { changedIn, type Fields } from '../model/heldForm';
import { isLost, whyOf } from './changeHeld';
import { HttpError } from './client';
import { forgesQ } from './forgeList';
import type { Forge } from './types';
import { sendV1 } from './v1';

/** How a change went. */
export type ForgeWent =
  | { is: 'done'; id?: number }
  /** somebody else deleted it */
  | { is: 'gone' }
  /** somebody else changed the same fields */
  | { is: 'met'; now: Forge; keys: string[] }
  /** known: it did not come through */
  | { is: 'failed'; known: boolean; why: string };

const path = (id?: number) => apiPath('api/forges' + (id === undefined ? '' : `/${id}`));
const read = async (qc: QueryClient) => (await qc.fetchQuery({ ...forgesQ(), staleTime: 0 })).items;
const again = (qc: QueryClient) => qc.invalidateQueries({ queryKey: forgesQ().queryKey });
const is404 = (e: unknown) => e instanceof HttpError && e.status === 404;

const failedBy = (e: unknown, known = !isLost(e)): ForgeWent => ({
  is: 'failed',
  known,
  why: whyOf(e, { level: 'server' }),
});
const done = async (qc: QueryClient, id?: number): Promise<ForgeWent> => {
  await again(qc);
  return { is: 'done', id };
};

export async function addForge(qc: QueryClient, to: Fields, secrets: Fields): Promise<ForgeWent> {
  try {
    return await done(qc, (await sendV1<{ id: number }>(qc, 'POST', path(), bodyOf(to, secrets)))?.id);
  } catch (e) {
    if (isLost(e)) void again(qc);
    return failedBy(e);
  }
}

/** was: as it was opened. The server takes all fields at once: what others changed besides is sent as it is. */
export async function changeForge(qc: QueryClient, was: Forge, to: Fields, secrets: Fields): Promise<ForgeWent> {
  let now: Forge | undefined;
  try {
    now = (await read(qc)).find((f) => f.id === was.id);
  } catch (e) {
    return failedBy(e, true);
  }
  if (!now) return { is: 'gone' };
  const before = fieldsOf(was);
  const is = fieldsOf(now);
  const mine = changedIn(before, to);
  const keys = changedIn(before, is).filter((key) => mine.includes(key) && changedIn(is, to).includes(key));
  if (keys.length) return { is: 'met', now, keys };
  const want = { ...is, ...Object.fromEntries(mine.map((key) => [key, to[key]])) };
  const open = !Object.keys(secrets).length;
  if (open && !changedIn(is, want).length) return done(qc);
  try {
    await sendV1(qc, 'PATCH', path(was.id), bodyOf(want, secrets));
  } catch (e) {
    if (is404(e)) return { is: 'gone' };
    if (!isLost(e)) return failedBy(e);
    const after = await read(qc).then(
      (all) => all.find((f) => f.id === was.id),
      () => undefined,
    );
    // whether a secret came through nobody is told
    return open && after && !changedIn(fieldsOf(after), to).length ? done(qc) : failedBy(e);
  }
  return done(qc);
}

/** One that is gone already is gone. */
export async function deleteForge(qc: QueryClient, id: number): Promise<ForgeWent> {
  try {
    await sendV1(qc, 'DELETE', path(id));
  } catch (e) {
    if (!isLost(e) && !is404(e)) return failedBy(e);
    try {
      if ((await read(qc)).some((f) => f.id === id)) return failedBy(e, true);
    } catch {
      return failedBy(e);
    }
  }
  return done(qc);
}
