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

// API v1, which some of the settings are read and changed with: it answers
// errors in plain text, and lists by pages.
import type { QueryClient } from '@tanstack/react-query';
import { rests, stays } from '../signedOut';
import { HttpError, postHeaders, withCsrf } from './client';

/** The server gives no more at once. */
const PAGE = 50;

/** The answer; undefined when it is empty (204). */
export async function askV1<T>(url: string, init?: RequestInit): Promise<T | undefined> {
  if (!init?.method && rests()) throw new HttpError(401, 'http_401', '');
  const res = await fetch(url, { headers: { Accept: 'application/json' }, credentials: 'same-origin', ...init });
  if (!res.ok) {
    // of the reads of a change
    if (res.status === 401 && !init?.method) stays();
    const said = (await res.text()).trim();
    // a page is of a proxy, not of our server
    throw new HttpError(res.status, 'http_' + res.status, said.startsWith('<') ? '' : said);
  }
  return res.status === 204 ? undefined : ((await res.json()) as T);
}

/** All of a list, page after page. */
export async function allV1<T>(url: string, signal?: AbortSignal): Promise<T[]> {
  const all: T[] = [];
  for (let page = 1; ; page++) {
    const some = (await askV1<T[]>(`${url}?page=${page}&perPage=${PAGE}`, { signal })) ?? [];
    all.push(...some);
    if (some.length < PAGE) return all;
  }
}

export const sendV1 = <T>(qc: QueryClient, method: string, url: string, body?: unknown) =>
  withCsrf(qc, (csrf) =>
    askV1<T>(url, {
      method,
      headers: postHeaders(csrf),
      body: body === undefined ? undefined : JSON.stringify(body),
    }),
  );
