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

// The tokens of the user: those of bots and agents by API v2, their own, and
// who is signed in at the page of the CLI.
import { isServerAdmin } from './settings.ts';

export type TokensMode = 'few' | 'none' | 'crowd' | 'down';

interface Stored {
  id: number;
  name: string;
  prefix: string;
  scopes: string[];
  repo_ids: number[];
  created: number;
  expires: number;
  used?: number;
  revoked?: number;
  renewed_by: number;
}
type Answer = { status: number; body?: unknown };

const HOUR = 3600_000;
const DAY = 24 * HOUR;
const OWN = 'fixture-own-token';

let mode: TokensMode = 'few';
let all: Stored[] = [];
let calls = 0;
let out = false;
let as = '';
let docs = true;
let anew = 0;

const token = (id: number, name: string, scopes: string[], repo_ids: number[], days: [number, number]): Stored => {
  const now = Date.now();
  return {
    id,
    name,
    prefix: `stb_${String(id).padStart(4, 'x')}`,
    scopes,
    repo_ids,
    created: now + days[0] * DAY,
    expires: now + days[1] * DAY + HOUR / 2,
    renewed_by: 0,
  };
};

/** out: nobody is signed in; as: another user is; docs=0: no description of the API; calls: how many of the first token are kept. */
export function setTokens(to?: TokensMode, given: { out?: string; as?: string; docs?: string; calls?: string } = {}) {
  if (to) {
    mode = to;
    const now = Date.now();
    all =
      to === 'none'
        ? []
        : [
            { ...token(5, 'claude-review', ['read', 'restart'], [2], [-27, 3]), used: now - 4 * 60_000 },
            { ...token(4, 'birdwatcher', ['read'], [2, 3], [-20, 70]), used: now - 3 * HOUR },
            { ...token(3, 'nightly-settings', ['read', 'settings'], [2], [-1, 364]) },
            { ...token(2, 'old-robot', ['read'], [], [-60, -30]), used: now - 31 * DAY },
            { ...token(1, 'lost-laptop', ['read', 'restart'], [2], [-50, 40]), revoked: now - 45 * DAY },
          ];
    if (to === 'crowd')
      for (let i = 0; i < 120; i++) all.push(token(1000 + i, `ended-${i}`, ['read'], [2], [-90, -60]));
    calls = 25;
    out = false;
    as = '';
    docs = true;
    anew = 0;
  }
  if (given.as !== undefined) as = given.as;
  if (given.out !== undefined) out = given.out === '1';
  if (given.docs !== undefined) docs = given.docs === '1';
  if (given.calls !== undefined) calls = Number(given.calls);
}
/** Another user, who signed in since. */
export const signedAs = () => as;
export const signedOut = () => out;
export const hasDocs = () => docs;
/** What the user's own token is now: another after it was made anew. */
export const ownNow = () => OWN + (as && '-of-' + as) + (anew ? '-' + anew : '');

const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
const statusOf = (t: Stored) => (t.revoked ? 'revoked' : t.expires <= Date.now() ? 'expired' : 'active');
const told = (t: Stored) => ({
  id: t.id,
  name: t.name,
  prefix: t.prefix,
  scopes: t.scopes,
  repo_ids: t.repo_ids,
  status: statusOf(t),
  renewed_by: t.renewed_by,
  created_at: iso(t.created),
  expires_at: iso(t.expires),
  last_used_at: t.used ? iso(t.used) : undefined,
  revoked_at: t.revoked ? iso(t.revoked) : undefined,
});
const bad = (status: number, code: string, message: string): Answer => ({ status, body: { error: { code, message } } });

function make(from: Pick<Stored, 'name' | 'scopes' | 'repo_ids'>, days: number): Answer {
  if (isServerAdmin() && !from.repo_ids.length)
    return bad(400, 'bad_request', 'repo_ids: a bot token of an admin has to name its repos');
  const id = Math.max(0, ...all.filter((t) => t.id < 1000).map((t) => t.id)) + 1;
  const one = token(id, from.name, from.scopes, from.repo_ids, [0, days]);
  all.unshift(one);
  return { status: 201, body: { ...told(one), token: `${one.prefix}_fixture-value-${id}` } };
}

/** /api/v2/bot-tokens and what is under it. */
export function tokensApi(
  method: string,
  id: number | undefined,
  what: string | undefined,
  query: URLSearchParams,
  asked: Record<string, unknown>,
): Answer {
  if (mode === 'down') return bad(503, 'unavailable', 'the store does not answer');
  const page = <T>(items: T[]) => {
    const at = Number(query.get('cursor') ?? 0);
    const limit = Number(query.get('limit') ?? 50);
    return {
      items: items.slice(at, at + limit),
      next_cursor: items.length > at + limit ? String(at + limit) : undefined,
    };
  };
  const days = Number(asked.expires_in_days ?? 30);
  if (id === undefined) {
    if (method === 'GET') return { status: 200, body: page(all.map(told)) };
    const { name, scopes, repo_ids } = asked as unknown as Stored;
    return make({ name, scopes, repo_ids }, days);
  }
  const t = all.find((o) => o.id === id);
  if (!t) return bad(404, 'not_found', 'no such token');
  if (what === 'calls') {
    const kept = Array.from({ length: t.id === 5 ? calls : 0 }, (_, i) => ({
      id: 900 - i,
      method: i % 7 === 3 ? 'POST' : 'GET',
      route: i % 7 === 3 ? '/api/v2/pipelines/:pipeline_id/restart' : '/api/v2/steps/:step_id/log',
      http_status: i % 7 === 3 ? 403 : 200,
      reason: i % 7 === 3 ? 'the repo is not one of the token' : undefined,
      repo_id: 2,
      ip: '203.0.113.7',
      created_at: iso(Date.now() - i * 40 * 60_000),
    }));
    return { status: 200, body: page(kept) };
  }
  if (what === 'renew') {
    if (t.revoked || t.renewed_by) return bad(409, 'conflict', 'the token was revoked or renewed already');
    const made = make(t, days);
    if (made.status === 201) {
      t.renewed_by = (made.body as { id: number }).id;
      t.expires = Math.min(t.expires, Date.now() + DAY);
    }
    return made;
  }
  t.revoked ??= Date.now();
  return { status: 204 };
}

/** Made anew, the old one ends, with the bot tokens and the logins. */
export function resetOwn() {
  anew++;
  for (const t of all) t.revoked ??= Date.now();
}

setTokens('few');
