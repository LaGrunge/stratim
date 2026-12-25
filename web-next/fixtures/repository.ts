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

// The repositories as a whole, for the fixture server: how each stands with the
// forge, whose access is used, and what is done to it by API v1.
import { REPO_ID } from './data.ts';
import { ME, REPOS } from './history.ts';

interface Is {
  id: number;
  /** what the forge calls it; none: by the id */
  forge?: string;
  name: string;
  off: boolean;
  gone: boolean;
  private: boolean;
  as: string;
  state: string;
  reason?: string;
  checked: number;
  restored?: number;
  /** when its last webhook came */
  last?: number;
  /** what the forge calls it now */
  renamed?: string;
}

const HOUR = 3600_000;
const iso = (at: number | undefined) => at && new Date(at).toISOString();
/** What the server says in each state (server/webhook/check.go). */
const REASONS: Record<string, string> = {
  restored: 'The webhook was missing.',
  not_found:
    'The webhook is missing, though the server put it right less than a day ago. See who changes it on the forge, and press "Connect again".',
  no_access: "The forge refused the access of the repository's owner here. They are to sign in here again.",
  unsettled:
    'The forge tells that the repository is of old-corp now, and here another organization has that name. An administrator of the server is to settle it.',
  unchecked: 'The server does not check repositories on this forge. If no webhooks come, press "Connect again".',
};

let all = new Map<number, Is>();
/** those of the forge that are not here */
let others: { forge_remote_id: string; full_name: string; id?: number; kind?: 'conflict' | 'gone' }[] = [];

/** What does not go: hook=stuck the webhook, neither made nor taken off; logs=down the store of the logs. */
let fails: { hook?: string; logs?: string } = {};

/** of the repository of the pipelines; until: when its agent has stopped */
let unfinished: { id: number; created?: boolean; number: number; canceled: boolean; until?: number }[] = [];
const left = () => (unfinished = unfinished.filter((p) => !p.until || p.until > Date.now()));

let numbers = 5000;

/** A cancel of one of them, the status of the answer: the first waits for its agent, one that is only created is refused. */
export function cancelOf(id: number): number | undefined {
  const p = unfinished.find((p) => p.id === id);
  if (p?.created) return 409;
  if (p) Object.assign(p, { canceled: true, until: Date.now() + (p === unfinished[0] ? 4000 : 0) });
  return p && 200;
}

/** running: how many of its pipelines are not over, created: and how many are only created; state, as: whose access; off=1, private=1; renamed: to what, on the forge; last=none: of the repository of the pipelines; many=1: on the forge. */
export function setRepository(given: Record<string, string>) {
  const now = Date.now();
  fails = given;
  const running = Number(given.running ?? 0);
  unfinished = Array.from({ length: running + Number(given.created ?? 0) }, (_, i) => {
    const number = ++numbers;
    return { id: 985_000 + number, number, canceled: false, created: i >= running };
  });
  all = new Map(
    Object.entries(REPOS).map(([name, id]) => {
      const mine = id === REPO_ID ? given : {};
      const state = mine.state ?? 'ok';
      const is: Is = {
        id,
        name,
        off: mine.off === '1',
        gone: false,
        private: mine.private === '1',
        as: mine.as ?? 'alice',
        state,
        reason: REASONS[state],
        checked: now - 12 * 60_000,
        restored: state === 'restored' ? now - 2 * HOUR : undefined,
        renamed: mine.renamed,
        last: mine.last === 'none' ? undefined : now - 5 * 60_000,
      };
      return [id, is];
    }),
  );
  const more = given.many ? Array.from({ length: 140 }, (_, i) => `mariadb-corporation/tool-${100 + i}`) : [];
  others = [
    { forge_remote_id: 'f1', full_name: 'LaGrunge/notes' },
    { forge_remote_id: 'f2', full_name: 'mariadb-corporation/server-docs' },
    { forge_remote_id: 'f3', full_name: 'mariadb-corporation/a-repository-with-quite-a-long-name-of-its-own' },
    { forge_remote_id: 'f4', full_name: 'mariadb-corporation/remade', id: 71, kind: 'conflict' },
    { forge_remote_id: 'f5', full_name: 'mariadb-corporation/left', id: 72, kind: 'gone' },
    ...more.map((full_name, i) => ({ forge_remote_id: 'm' + i, full_name })),
  ];
}

const named = (v: string) =>
  [...all.values()].find((r) => r.name.toLowerCase() === v.toLowerCase() || String(r.id) === v);
/** The id by the name of now, 0 of one that is gone or has another name; none: it is not one of these. */
export const idOf = (v: string): number | undefined => {
  const is = named(v);
  if (is) return is.gone ? 0 : is.id;
  return REPOS[v] === undefined ? undefined : 0;
};
export const nameNow = (id: number) => all.get(id)?.name;
export const isOff = (id: number) => !!all.get(id)?.off;

export function standsOf(id: number, push: boolean) {
  const r = all.get(id)!;
  const forge = {
    state: r.state,
    reason: r.reason,
    checked_at: r.state === 'unchecked' ? undefined : iso(r.checked),
    restored_at: iso(r.restored),
    last_event_at: iso(r.last),
    acts_as: r.as || undefined,
  };
  return { private: r.private, forge: push && !r.off ? forge : undefined };
}

export const contentsOf = (id: number) =>
  id === REPO_ID
    ? {
        pipelines: 1482,
        secrets: 34,
        registries: 3,
        crons: 8,
        unfinished: left().map(({ id, number, canceled }) => ({ id, number, canceled })),
      }
    : { pipelines: 0, secrets: 0, registries: 0, crons: 1, unfinished: [] };

const v1 = (r: Is) => ({
  id: r.id,
  forge_remote_id: r.forge ?? String(1000 + r.id),
  full_name: r.renamed ?? r.name,
  known_as: r.renamed && r.name,
  active: !r.off,
  private: r.private,
  forge_url: 'https://github.com/' + r.name,
});

export const forgeRepos = () => [
  ...[...all.values()].filter((r) => !r.gone).map(v1),
  ...others.map(({ kind, ...r }) => ({
    ...r,
    forge_url: 'https://github.com/' + r.full_name,
    has_forge_name_conflict: kind === 'conflict' || undefined,
    has_no_forge_repo: kind === 'gone' || undefined,
  })),
];

export function repositoryApi(method: string, path: string, u: URLSearchParams): { status: number; body?: unknown } {
  const [, , , id, what] = path.split('/');
  if (!id) {
    const is = [...all.values()].find((r) => v1(r).forge_remote_id === u.get('forge_remote_id'));
    const other = others.find((o) => o.forge_remote_id === u.get('forge_remote_id'));
    if (is && !is.off) return { status: 409, body: 'Repository is already active.' };
    if (is) Object.assign(is, { off: false, as: ME, name: is.renamed ?? is.name, renamed: undefined });
    if (is) return { status: 200, body: v1(is) };
    if (!other) return { status: 500, body: 'Could not fetch repository from forge.' };
    const made = named(String(500 + others.indexOf(other))) ?? {
      id: 500 + others.indexOf(other),
      forge: other.forge_remote_id,
      name: other.full_name,
      ...{ off: false, gone: false, private: false, as: ME, state: 'ok', checked: Date.now() },
    };
    all.set(made.id, made);
    others = others.filter((o) => o !== other);
    return { status: 200, body: v1(made) };
  }
  const is = all.get(Number(id));
  if (!is || is.gone) return { status: 404, body: '' };
  if (method === 'GET') return { status: 200, body: v1(is) };
  if (method === 'DELETE') {
    if (is.id === REPO_ID && left().length)
      return {
        status: 409,
        body: `${left().length} pipelines have not finished: cancel them first, or wait for them.`,
      };
    is.off = true;
    if (u.get('remove') !== 'true') return { status: 200, body: v1(is) };
    if (fails.logs)
      return {
        status: 500,
        body: 'It is turned off, and deleted only in part: the store of the logs failed. Delete it once more.',
      };
    is.gone = true;
    return { status: 200, body: { ...v1(is), webhook_left: !!fails.hook || undefined } };
  }
  if (what === 'chown') {
    is.as = ME;
    return { status: 200, body: v1(is) };
  }
  if (what === 'move') {
    const to = u.get('to')!;
    if (to.endsWith('/nowhere'))
      return { status: 409, body: `The forge has no such repository, or does not show it to ${ME}.` };
    if (to.endsWith('/other'))
      return { status: 409, body: `${to} is another repository on the forge, not this one under a new name.` };
    is.name = to;
    if (fails.hook) {
      Object.assign(is, { state: 'not_found', reason: 'The webhook could not be made on the forge.' });
      return {
        status: 409,
        body: `The repository is called ${to} here now, but it is not connected to the forge. The forge refused the access of ${ME}, who is to sign in here again.`,
      };
    }
  } else if (is.state === 'no_access' && is.as !== ME)
    return { status: 409, body: `The forge refused the access of ${is.as}, who is to sign in here again.` };
  if (is.state !== 'unchecked')
    Object.assign(is, { state: 'ok', reason: undefined, checked: Date.now(), restored: undefined });
  return { status: 204, body: '' };
}

export const badgeSVG = (name: string) => {
  const w = 12 + name.length * 7;
  const text = 'fill="#fff" font-family="Verdana,sans-serif" font-size="11" y="14"';
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${w + 60}" height="20"><rect width="${w}" height="20" fill="#555"/><rect x="${w}" width="60" height="20" fill="#2e7d32"/><text x="6" ${text}>${name}</text><text x="${w + 7}" ${text}>success</text></svg>`;
};

setRepository({});
