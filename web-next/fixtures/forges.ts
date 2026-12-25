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

// The forges of the server: as API v2 tells them, and what a change with API v1 does.
import type { Forge } from '../src/lib/api/types.ts';

export type ForgesMode = 'few' | 'env' | 'down';

let mode: ForgesMode = 'few';
let all: Forge[] = [];

const one = (id: number, to: Partial<Forge>): Forge => ({
  id,
  type: 'github',
  url: 'https://github.com',
  client_id: '',
  has_secret: true,
  skip_verify: false,
  orgs: [],
  options: {},
  has_git_password: false,
  from_env: id === 1,
  repos: 0,
  users: 0,
  ...to,
});

/** gone: an id; client: id=client ID, of another. */
export function setForges(to?: ForgesMode, given: { gone?: string; client?: string } = {}) {
  if (to) {
    mode = to;
    const env = one(1, {
      client_id: 'Iv1.8a61f9b3a7aba766',
      options: { 'merge-ref': true, 'public-only': false },
      repos: 11,
      users: 25,
    });
    all =
      to === 'env'
        ? [env]
        : [
            env,
            one(2, {
              type: 'gitea',
              url: 'https://git.example.com',
              client_id: 'b4c1',
              orgs: ['tools'],
              repos: 3,
              users: 1,
            }),
            one(3, {
              type: 'bitbucket-dc',
              url: 'https://bitbucket.example.com:7990',
              client_id: 'dc-1',
              options: { 'git-username': 'robot', 'oauth-enable-project-admin-scope': false },
              has_git_password: true,
            }),
            one(4, { type: 'gitlab', url: 'https://gitlab.example.com', client_id: 'gl', has_secret: false }),
          ];
  }
  if (given.gone) all = all.filter((f) => f.id !== Number(given.gone));
  const [id, client] = given.client?.split('=') ?? [];
  const of = all.find((f) => f.id === Number(id));
  if (of) of.client_id = client!;
}

export const forgesDown = () => mode === 'down';
export const forgesV2 = () => ({ items: all, redirect_url: 'https://ci.example.com/authorize' });

interface ForgeV1 {
  type: Forge['type'];
  url: string;
  client?: string;
  oauth_client_secret?: string;
  oauth_host?: string;
  skip_verify?: boolean;
  orgs?: string[];
  additional_options?: Record<string, unknown>;
}

/** API v1; a secret is told to nobody. */
export function forgesApi(method: string, id: number | undefined, asked: unknown): { status: number; body?: unknown } {
  if (method === 'GET') return { status: 200, body: all.map(({ id: of, type, url }) => ({ id: of, type, url })) };
  const is = all.find((f) => f.id === id);
  if (method !== 'POST' && !is) return { status: 404, body: '' };
  if (method === 'DELETE') {
    if (id === 1) return { status: 409, body: 'this forge is set by the environment of the server' };
    all = all.filter((f) => f !== is);
    return { status: 204 };
  }
  const to = asked as ForgeV1;
  const { 'git-password': password, ...options } = to.additional_options ?? {};
  // as the server: the stored secrets are for the same forge only
  if (
    is &&
    (is.type !== to.type ||
      is.url !== to.url ||
      (is.oauth_host ?? '') !== (to.oauth_host ?? '') ||
      (to.skip_verify && !is.skip_verify)) &&
    ((is.has_secret && !to.oauth_client_secret && to.type !== 'addon') ||
      (is.has_git_password && !password && to.type === 'bitbucket-dc'))
  )
    return { status: 422, body: 'the secrets of a forge are to be given again' };
  const f = one(is?.id ?? Math.max(0, ...all.map((x) => x.id)) + 1, {
    ...is,
    type: to.type,
    url: to.url,
    client_id: to.client ?? '',
    has_secret: !!to.oauth_client_secret || !!is?.has_secret,
    oauth_host: to.oauth_host || undefined,
    skip_verify: !!to.skip_verify,
    orgs: to.orgs ?? [],
    options,
    has_git_password: password === undefined ? !!is?.has_git_password && is.type === to.type : !!password,
  });
  all = is ? all.map((x) => (x === is ? f : x)) : [...all, f];
  return { status: 200, body: { id: f.id, type: f.type, url: f.url } };
}

setForges('few');
