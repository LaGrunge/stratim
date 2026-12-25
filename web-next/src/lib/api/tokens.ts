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

// The tokens of the user: those of bots and agents, by API v2, and their own.
// A value goes to who asked for it and nowhere else: no query or mutation of
// the cache has one, nor an error, an address or the storage of the browser.
import { infiniteQueryOptions, queryOptions, type QueryClient } from '@tanstack/react-query';
import { apiPath } from '../base';
import type { TokenDraft } from '../model/tokens';
import { isUnknown, reasonOf } from '../reason';
import { get, HttpError, post, postHeaders, qs, withCsrf } from './client';
import type { Meta } from './generated';
import { PATH, tokensQ } from './tokenList';
import type { BotToken, BotTokenCallPage, BotTokenMade } from './types';

/** Calls shown at once. */
const CALLS = 10;

export const callsQ = (id: number) =>
  infiniteQueryOptions({
    queryKey: ['bot-token-calls', id],
    queryFn: ({ pageParam, signal }) =>
      get<BotTokenCallPage>(`${PATH}/${id}/calls` + qs({ limit: CALLS, cursor: pageParam }), signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor,
    staleTime: 0,
    retry: false,
  });

/** Whether the server has a page that describes its API. */
export const apiDocsQ = () =>
  queryOptions({
    queryKey: ['api-docs'],
    queryFn: async ({ signal }) => !!(await get<Meta>('api/v2/meta', signal)).features?.api_docs,
    staleTime: Infinity,
    retry: false,
  });

const send = <T>(qc: QueryClient, method: string, path: string, body?: unknown) =>
  withCsrf(qc, (csrf) => post<T>(path, body, postHeaders(csrf), undefined, method));

/** It was made, but the answer with its value was lost: nobody can use it. */
export class ValueLost extends Error {
  readonly made: BotToken;
  constructor(made: BotToken) {
    super(`The new token, ${made.prefix}…, was made, but its value did not come. Renew it to get one that does.`);
    this.made = made;
  }
}

/** Has a token made; without an answer the list tells which it is, if one was: from what it is now, and was before. */
async function make(
  qc: QueryClient,
  ask: () => Promise<BotTokenMade>,
  which: (now: BotToken[], had: BotToken[] | undefined) => BotToken | undefined | 'unknown',
): Promise<BotTokenMade> {
  const had = qc.getQueryData(tokensQ().queryKey);
  try {
    return await ask();
  } catch (e) {
    if (!isUnknown(e)) throw e;
    const now = await qc.fetchQuery({ ...tokensQ(), staleTime: 0 }).catch(() => undefined);
    const made = now ? which(now, had) : 'unknown';
    if (made === 'unknown')
      throw new Error('It is not known whether it was made: no answer came. Look in the list before you try again.');
    if (made) throw new ValueLost(made);
    throw new Error('No answer came, and it is not in the list. Try again.');
  } finally {
    void qc.invalidateQueries({ queryKey: tokensQ().queryKey });
  }
}

export const makeToken = (qc: QueryClient, { name, scopes, repos, days }: TokenDraft) =>
  make(
    qc,
    () =>
      send(qc, 'POST', PATH, {
        name: name.trim(),
        scopes,
        repo_ids: repos.map((r) => r.id),
        expires_in_days: days,
      }),
    (now, had) => {
      // the newest is first; one that was not in a list that was never read may be an old one
      const made = now.find((t) => t.name === name.trim() && !had?.some((o) => o.id === t.id));
      return made && !had ? 'unknown' : made;
    },
  );

export const renewToken = (qc: QueryClient, { id }: BotToken, days: number) =>
  make(
    qc,
    () => send(qc, 'POST', `${PATH}/${id}/renew`, { expires_in_days: days }),
    (now) => {
      // the old one names the new
      const by = now.find((t) => t.id === id)?.renewed_by;
      return by ? now.find((t) => t.id === by) : undefined;
    },
  );

/** One that is revoked already is. */
export async function revokeToken(qc: QueryClient, id: number): Promise<void> {
  await send(qc, 'DELETE', `${PATH}/${id}`);
  await qc.invalidateQueries({ queryKey: tokensQ().queryKey });
}

/** The user's own token, as text of API v1: POST tells it, DELETE makes it anew. */
const own = (qc: QueryClient, method: 'POST' | 'DELETE') =>
  withCsrf(qc, async (csrf) => {
    const res = await fetch(apiPath('api/user/token'), {
      method,
      headers: { ...postHeaders(csrf), Accept: 'text/plain' },
      credentials: 'same-origin',
      cache: 'no-store',
    });
    const text = (await res.text()).trim();
    if (!res.ok) throw new HttpError(res.status, 'http_' + res.status, text.startsWith('<') ? '' : text);
    return text;
  });

export const ownToken = (qc: QueryClient) => own(qc, 'POST');
/** Every login of the user ends with it, this one too, and all their bot tokens. */
export const resetOwnToken = async (qc: QueryClient): Promise<void> => void (await own(qc, 'DELETE'));

/** Why something of them could not be done. */
export const whyNot = (e: unknown) =>
  e instanceof HttpError && e.status === 401
    ? 'You are signed out: sign in again in another tab, then try again here.'
    : reasonOf(e);
