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

// A change of what is set by name. Before one that somebody else may have
// changed too, and after one without an answer, the list is read again: that
// tells what became of it, but for a value, which nobody is told.
import type { FetchQueryOptions, QueryClient } from '@tanstack/react-query';
import { sameName, type Held, type HeldList } from '../model/held';
import { changedIn, type Fields } from '../model/heldForm';
import { reasonOf } from '../reason';
import { HttpError } from './client';
import { allHeld, heldPath, type HeldKind, type Place } from './held';
import { sendV1 } from './v1';

/** How it went. */
export type Went<T> =
  /** id: of one that was added, where it has one */
  | { is: 'done'; id?: number }
  /** somebody else made one of the name meanwhile */
  | { is: 'taken' }
  /** no answer came, and one of the name with the same fields is there: it may be of somebody else */
  | { is: 'unsure'; now: T }
  /** somebody else deleted it */
  | { is: 'gone' }
  /** somebody else changed the same fields */
  | { is: 'met'; now: T; keys: string[] }
  /** known: it did not come through */
  | { is: 'failed'; known: boolean; why: string };

export interface Change<T extends Held> {
  qc: QueryClient;
  kind: HeldKind;
  place: Place;
  /** of its list */
  query: FetchQueryOptions<HeldList<T>, Error, HeldList<T>, (string | number)[]>;
  /** what of one is told */
  fields: (of: T) => Fields;
}

/** Whether it may have come through though no good answer did. */
export const isLost = (e: unknown) => !(e instanceof HttpError) || [408, 502, 503, 504].includes(e.status);
const refusedAs = (e: unknown, status: number) => e instanceof HttpError && e.status === status;

export const whyOf = (e: unknown, { level }: Pick<Place, 'level'>) =>
  refusedAs(e, 401)
    ? 'You are signed out: sign in again in another tab, then try again here.'
    : refusedAs(e, 403)
      ? level === 'repo'
        ? 'You need push access to the repository for that.'
        : `Only an admin of the ${level === 'server' ? 'server' : 'organization'} may do that.`
      : reasonOf(e);

/** Those of the level itself, as they are now. */
const read = async <T extends Held>({ qc, query }: Change<T>) =>
  (await qc.fetchQuery({ ...query, staleTime: 0 })).items.filter((x) => x.mine);
const find = <T extends Held>(all: readonly T[], name: string) => all.find((x) => sameName(x.name, name));

/** Those of other levels may hold otherwise now, as they are looked at next. */
async function done<T extends Held>(c: Change<T>): Promise<Went<T>> {
  await c.qc.invalidateQueries({ queryKey: allHeld });
  return { is: 'done' };
}

/** was: the one that is changed, as it was opened; to: the fields as they are to be; value: what nobody is told, if it is given. */
export async function save<T extends Held>(
  c: Change<T>,
  { was, name, to, value }: { was?: T; name: Fields; to: Fields; value: Fields },
): Promise<Went<T>> {
  const called = was?.name ?? String(Object.values(name)[0]);
  const failed = (e: unknown, known = !isLost(e)): Went<T> => ({ is: 'failed', known, why: whyOf(e, c.place) });
  const holds = (x: T) => !changedIn(c.fields(x), to).length;
  let body = { ...name, ...to, ...value };
  if (was) {
    let now: T | undefined;
    try {
      now = find(await read(c), called);
    } catch (e) {
      return failed(e, true);
    }
    if (!now) return { is: 'gone' };
    const before = c.fields(was);
    const is = c.fields(now);
    const mine = changedIn(before, to);
    const keys = changedIn(before, is).filter((key) => mine.includes(key) && changedIn(is, to).includes(key));
    if (keys.length) return { is: 'met', now, keys };
    // what others changed besides stays
    body = { ...Object.fromEntries(mine.map((key) => [key, to[key]])), ...value };
    if (!Object.keys(body).length) return { is: 'done' };
    to = { ...is, ...body };
    for (const key of Object.keys(value)) delete to[key];
  }
  try {
    await sendV1(c.qc, was ? 'PATCH' : 'POST', heldPath(c.kind, c.place, was && called), body);
  } catch (e) {
    // refused for what is given, or for who asks: nothing of it came through
    if (e instanceof HttpError && [400, 401, 403, 422].includes(e.status)) return failed(e);
    const now = await read(c).then(
      (all) => ({ one: find(all, called) }),
      () => undefined,
    );
    if (!now) return failed(e);
    if (was) {
      if (!now.one) return { is: 'gone' };
      return isLost(e) && !Object.keys(value).length && holds(now.one) ? done(c) : failed(e);
    }
    if (now.one) return isLost(e) && holds(now.one) ? { is: 'unsure', now: now.one } : { is: 'taken' };
    return isLost(e) ? { is: 'failed', known: true, why: 'No answer came, and it is not there.' } : failed(e);
  }
  return done(c);
}

/** One that is gone already is gone. */
export async function drop<T extends Held>(c: Change<T>, name: string): Promise<Went<T>> {
  try {
    await sendV1(c.qc, 'DELETE', heldPath(c.kind, c.place, name));
  } catch (e) {
    const failed: Went<T> = { is: 'failed', known: !isLost(e), why: whyOf(e, c.place) };
    if (!isLost(e) && !refusedAs(e, 404)) return failed;
    try {
      if (find(await read(c), name)) return { ...failed, known: true };
    } catch {
      return failed;
    }
  }
  return done(c);
}
