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

// The settings of a repository and of an organization are changed here alone.
import type { QueryClient } from '@tanstack/react-query';
import { meanwhile } from '../model/fields';
import { holds, ownIn } from '../model/settings';
import { HttpError, keys, post, postHeaders, withCsrf } from './client';
import { allSettings, settingsPath, settingsQ, type SetsAt } from './settings';
import type { LevelSettings, SettingsPatch } from './types';

const send = (qc: QueryClient, at: SetsAt, id: number, body: object, signal?: AbortSignal) =>
  withCsrf(qc, (csrf) => post<LevelSettings>(settingsPath(at, id), body, postHeaders(csrf), signal, 'PATCH'));

/** Asks whether the server would take the change; nothing is changed. */
export const tryChange = (qc: QueryClient, at: SetsAt, id: number, settings: SettingsPatch, signal: AbortSignal) =>
  send(qc, at, id, { settings, dry_run: true }, signal);

/** Others may change something else at the same time: then the change is sent once more, so often at most. */
const MEANWHILE = 3;

const turns = new WeakMap<QueryClient, Map<string, Promise<unknown>>>();

/** A request that has no answer after so long is taken for lost: the ones behind it wait for it. */
const ANSWER_MS = 30_000;

async function answered<T>(does: (signal: AbortSignal) => Promise<T>): Promise<T> {
  const end = new AbortController();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<never>((_, no) => {
    timer = setTimeout(() => {
      no(new Error('The server did not answer in time.'));
      end.abort();
    }, ANSWER_MS);
  });
  try {
    return await Promise.race([does(end.signal), late]);
  } finally {
    clearTimeout(timer);
  }
}

/**
 * One request after the other for each repository or organization: each has the version of the
 * one before it, and the last answer is the newest.
 */
function inTurn<T>(qc: QueryClient, at: SetsAt, id: number, does: () => Promise<T>): Promise<T> {
  const all = turns.get(qc) ?? new Map<string, Promise<unknown>>();
  turns.set(qc, all);
  const key = `${at}/${id}`;
  const turn = (all.get(key) ?? Promise.resolve()).then(does);
  all.set(
    key,
    turn.catch(() => {}),
  );
  return turn;
}

/** As they are now, not by a read that began before a change. */
export const readSettings = (qc: QueryClient, at: SetsAt, id: number) =>
  inTurn(qc, at, id, async () => {
    const query = settingsQ.of(at, id);
    await qc.cancelQueries({ queryKey: query.queryKey });
    return answered((signal) => {
      // ended too, or the next read would wait for this one
      signal.addEventListener('abort', () => void qc.cancelQueries({ queryKey: query.queryKey }));
      return qc.fetchQuery({ ...query, staleTime: 0, retry: false });
    });
  });

/**
 * Changes what is given; null: inherited again. Refused when somebody changed the same since the
 * page showed it: what the page has is then what they set. mine: changes of the page before it
 * that had no answer, and may hold.
 */
export function changeSettings(
  qc: QueryClient,
  at: SetsAt,
  id: number,
  patch: SettingsPatch,
  mine: readonly SettingsPatch[] = [],
) {
  const { queryKey } = settingsQ.of(at, id);
  const shown = qc.getQueryData(queryKey);
  const before = shown && ownIn(shown, patch);
  return inTurn(qc, at, id, async () => {
    const theirs = (is: LevelSettings) =>
      !!before && JSON.stringify(ownIn(is, patch)) !== JSON.stringify(before) && !mine.some((m) => holds(is, m));
    const refusal = (is: LevelSettings) =>
      new HttpError(409, 'conflict', meanwhile(is, patch, before, qc.getQueryData(settingsQ.schema().queryKey)));
    let seen = qc.getQueryData(queryKey);
    let now: LevelSettings | undefined;
    // it came with the answer to another change, while this one waited for its turn
    if (seen && theirs(seen)) {
      if (!holds(seen, patch)) throw refusal(seen);
      now = seen;
    }
    for (let n = 0; !now; n++) {
      try {
        const version = seen?.version;
        now = await answered((signal) => send(qc, at, id, { settings: patch, version }, signal));
      } catch (e) {
        const is = e instanceof HttpError && e.settings;
        if (!is) throw e;
        await qc.cancelQueries({ queryKey });
        qc.setQueryData(queryKey, is);
        // somebody set just that
        if (holds(is, patch)) now = is;
        else if (theirs(is) || n === MEANWHILE) throw refusal(is);
        seen = is;
      }
    }
    // a read that began before would bring back what was
    await qc.cancelQueries({ queryKey });
    qc.setQueryData(queryKey, now);
    // what the repositories inherit, and what their pull requests wait for
    void qc.invalidateQueries({ queryKey: allSettings, predicate: (q) => q.queryKey[1] !== at });
    void qc.invalidateQueries({ queryKey: keys.allPulls });
    void qc.invalidateQueries({ queryKey: keys.allPull });
  });
}
