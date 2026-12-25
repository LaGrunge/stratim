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

// The login of the command line: `setup` of the CLI listens on this computer
// and opens /cli/auth?port=, which gives it the user's own token. It is sent
// to that port of localhost and to nowhere else.
import type { QueryClient } from '@tanstack/react-query';
import { APP_BASE, apiPath } from '../base';
import { HttpError, keys } from './client';
import type { Whoami } from './types';
import { ownToken } from './tokens';
import { allV1 } from './v1';

/** The port the CLI listens on; none for what is no port. */
export function cliPort(asked: unknown): number | undefined {
  const text = String(asked ?? '');
  const port = /^\d{1,5}$/.test(text) ? Number(text) : 0;
  return port >= 1 && port <= 65535 ? port : undefined;
}

/** Who is signed in; none for nobody. Not as other reads: those lead away to the login, and the port would be lost. */
export async function whoIsIn(signal?: AbortSignal): Promise<Whoami | null> {
  const res = await fetch(apiPath('api/v2/whoami'), { signal, credentials: 'same-origin' });
  if (res.status === 401) return null;
  if (!res.ok) throw new HttpError(res.status, 'http_' + res.status, '');
  return (await res.json()) as Whoami;
}

export interface Login {
  id: number;
  name: string;
  url: string;
}

interface Forge {
  id: number;
  url: string;
  oauth_host?: string;
}

/** The logins of the server, each leading back here with the port. */
export async function logins(port: number, signal?: AbortSignal): Promise<Login[]> {
  const back = `${APP_BASE}cli/auth?port=${port}`;
  return (await allV1<Forge>(apiPath('api/forges'), signal)).map(({ id, url, oauth_host }) => {
    const at = oauth_host || url;
    return {
      id,
      name: URL.canParse(at) ? new URL(at).host : `forge ${id}`,
      url: apiPath('authorize?' + new URLSearchParams({ forge_id: String(id), return_to: back }).toString()),
    };
  });
}

/** Whether the CLI took it. An empty token tells it that the user declined. */
async function tell(port: number, token: string): Promise<boolean> {
  const res = await fetch(`http://localhost:${port}/token`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token }),
    // the CLI answers itself: nothing is sent on, and it is told no more than the token
    redirect: 'error',
    credentials: 'omit',
    referrerPolicy: 'no-referrer',
    cache: 'no-store',
  });
  return ((await res.json()) as { ok?: string }).ok === 'true';
}

/** Another is signed in than the one who was asked. */
export class AnotherUser extends Error {
  constructor() {
    super('Another user is signed in by now: look whose token it is, and answer again.');
  }
}

/**
 * Gives the CLI the token of the user who was asked, by their id. Throws when the server does not tell it, or
 * another is signed in by now; false when the CLI did not take it.
 */
export async function signIn(qc: QueryClient, port: number, asked: number | undefined): Promise<boolean> {
  // read here first: whoami of the cache would lead away to the login
  const who = await whoIsIn();
  if (!who) throw new HttpError(401, 'unauthorized', '');
  qc.setQueryData(keys.whoami, who);
  const same = (now: Whoami | undefined) => asked !== undefined && now?.user?.id === asked;
  if (!same(who)) throw new AnotherUser();
  const token = await ownToken(qc);
  // whoami is read again when the session is another since
  if (!same(qc.getQueryData(keys.whoami))) throw new AnotherUser();
  return tell(port, token).catch(() => false);
}

export const decline = (port: number) => tell(port, '').catch(() => false);
