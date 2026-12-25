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
// Who is signed in, and the logins of the server, for the pages that nobody needs to be signed in for.
import { queryOptions } from '@tanstack/react-query';
import { apiPath } from '../base';
import { HttpError } from './client';
import type { ApiError, Whoami } from './types';
import { allV1 } from './v1';

/** Who is signed in; none for nobody. Not as other reads: those lead away to the login. */
export async function whoIsIn(signal?: AbortSignal): Promise<Whoami | null> {
  const res = await fetch(apiPath('api/v2/whoami'), { signal, credentials: 'same-origin' });
  // the 401 of a proxy is not of our login
  if (res.status === 401) {
    const said = (await res.json().catch(() => undefined)) as Partial<ApiError> | undefined;
    if (said?.error?.code === 'unauthorized') return null;
  }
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
  type: string;
  url: string;
  oauth_host?: string;
}

/** The kinds of forges whose names are not their types. */
const KINDS: Record<string, string> = {
  github: 'GitHub',
  gitlab: 'GitLab',
  'bitbucket-dc': 'Bitbucket Data Center',
};

/** The logins of the server, each leading back to the address when there is one. */
export async function logins(back: string | undefined, signal?: AbortSignal): Promise<Login[]> {
  return (await allV1<Forge>(apiPath('api/forges'), signal)).map(({ id, type, url, oauth_host }) => {
    const at = oauth_host || url;
    const query = new URLSearchParams({ forge_id: String(id), ...(back && { return_to: back }) });
    return {
      id,
      name: URL.canParse(at) ? new URL(at).host : (KINDS[type] ?? type.charAt(0).toUpperCase() + type.slice(1)),
      url: apiPath('authorize?' + query.toString()),
    };
  });
}

export const whoQ = () =>
  queryOptions({ queryKey: ['login', 'who'], queryFn: ({ signal }) => whoIsIn(signal), retry: false });
export const loginsQ = (back?: string) =>
  queryOptions({ queryKey: ['login', 'forges', back], queryFn: ({ signal }) => logins(back, signal), retry: false });
