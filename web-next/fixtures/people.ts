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

// The users, organizations and repositories of the server, for its settings.
import { ME } from './history.ts';
import { FAR, ORGS, settingsName } from './settings.ts';

export type PeopleMode = 'some' | 'many' | 'none' | 'down';

interface User {
  id: number;
  login: string;
  forge_id: number;
  forge_remote_id?: string;
  email?: string;
  avatar_url?: string;
  admin: boolean;
  admin_by_config?: boolean;
  admin_again?: boolean;
  tokens: number;
}
interface Repo {
  id: number;
  full_name: string;
  org: number;
  active: boolean;
  user: number;
  state: string;
  reason?: string;
  event?: number;
}
interface Org {
  id: number;
  name: string;
  forge: string;
  forge_id: number;
  other_forge?: boolean;
}

const FORGES = [
  { id: 1, name: 'github.com' },
  { id: 2, name: 'git.example.com' },
];
/** whose own organization is deleted with them */
const OWN = new Map([[3, 2]]);

let mode: PeopleMode = 'some';
let open = true;
let users: User[] = [];
let orgs: Org[] = [];
let repos: Repo[] = [];
let last = 100;
/** the answers to the next changes: lost: done, with no answer; away: not done, with none */
let answers = '';
/** the pipelines that are not over cannot be canceled yet */
let created = false;
/** the repositories nobody they are handed over to administers on the forge */
let refuses = new Set<number>();
/** the pipelines of each organization that are not over; until: when the agent of one has stopped */
let unfinished: { id: number; number: number; repo: string; canceled: boolean; until?: number }[] = [];
const left = () => (unfinished = unfinished.filter((p) => !p.until || p.until > Date.now()));

const user = (id: number, login: string, more: Partial<User> = {}): User => ({
  id,
  login,
  forge_id: 1,
  forge_remote_id: String(1000 + id),
  email: `${login.toLowerCase()}@example.com`,
  admin: false,
  tokens: 0,
  ...more,
});
const repo = (id: number, org: number, by: number, more: Partial<Repo> = {}): Repo => ({
  id,
  full_name: settingsName('repo', id) ?? `${ORGS.find((o) => o.id === org)?.name ?? 'acme'}/repo-${id}`,
  org,
  active: true,
  user: by,
  state: 'ok',
  event: 300,
  ...more,
});

/** mode, or what becomes of what is there: gone, admin: a user by the id; org: one that is deleted;
 * open=0: registration is closed; twin: another of one's own login; answers=lost|away|slow|refused|part;
 * running: how many pipelines are not over; refuses=id,id: the forge, of repositories. */
export function setPeople(to?: PeopleMode, given: Record<string, string> = {}) {
  if (to) {
    mode = to;
    open = true;
    answers = '';
    refuses = new Set();
    unfinished = [];
    created = false;
    last = 100;
    users = [
      user(1, ME, { admin: true, admin_by_config: true, tokens: 3 }),
      user(3, 'bob', { admin: true }),
      user(4, 'gone-away', { tokens: 1 }),
      user(5, 'carol', { email: undefined }),
      user(6, 'lena', { admin_by_config: true, admin_again: true }),
      user(7, 'newcomer', { forge_remote_id: undefined, email: undefined }),
      user(8, 'elsewhere', { forge_id: 2 }),
    ];
    orgs =
      to === 'none'
        ? []
        : [
            ...ORGS.map((o) => ({ ...o, forge: 'github.com', forge_id: 1 })),
            { ...FAR, forge: 'git.example.com', other_forge: true },
          ];
    repos =
      to === 'none'
        ? []
        : [
            repo(901, 1, 4, {
              state: 'no_access',
              reason:
                'The forge refused the access of the owner of the repo here: somebody who administers it is to take it over.',
            }),
            repo(902, 1, 4, {
              state: 'no_access',
              reason:
                'The forge refused the access of the owner of the repo here: somebody who administers it is to take it over.',
            }),
            repo(903, 1, 3),
            repo(904, 1, 3, { state: 'restored', reason: 'The webhook was turned off: it is turned on again.' }),
            repo(905, 1, 0),
            repo(906, 1, 3, { state: 'unchecked', event: undefined }),
            repo(907, 1, 3, { active: false }),
            repo(908, 2, 3, {
              state: 'unsettled',
              reason: 'The forge tells another owner of the repo, whose name is of another organization here.',
            }),
            repo(909, 2, 1),
          ];
    if (to === 'many') {
      for (let i = 0; i < 150; i++) users.push(user(1000 + i, `person-${i}`));
      for (let i = 0; i < 230; i++) repos.push(repo(2000 + i, 1, 1));
    }
  }
  if (given.gone) users = users.filter((u) => u.id !== Number(given.gone));
  if (given.twin) users.push(user(9, ME, { forge_id: 2 }));
  if (given.org) orgs = orgs.filter((o) => o.id !== Number(given.org));
  if (given.admin) users.find((u) => u.id === Number(given.admin))!.admin = true;
  if (given.email) users.find((u) => u.id === 5)!.email = given.email;
  if (given.open) open = given.open !== '0';
  if (given.answers !== undefined) answers = given.answers;
  if (given.running !== undefined)
    unfinished = Array.from({ length: Number(given.running) }, (_, i) => ({
      id: 980_001 + i,
      number: 412,
      repo: ['notes', 'attic'][i % 2]!,
      canceled: false,
    }));
  created = given.created === '1';
  if (given.refuses !== undefined) {
    refuses = new Set(given.refuses.split(',').filter(Boolean).map(Number));
  }
}

/** A cancel of one of them: the first waits for its agent. */
export function cancelOfOrg(id: number): number | undefined {
  const p = unfinished.find((p) => p.id === id);
  if (p && created) return 409;
  if (p) Object.assign(p, { canceled: true, until: Date.now() + (p === unfinished[0] ? 4000 : 0) });
  return p && 200;
}

export const peopleDown = () => mode === 'down';
const actsAs = (id: number) => repos.filter((r) => r.active && r.user === id);
const orgHas = (id: number) => {
  const of = repos.filter((r) => r.org === id);
  return {
    name: orgs.find((o) => o.id === id)!.name,
    repos: of.length,
    pipelines: of.length * 412,
    secrets: id === 9 ? 0 : 4,
    registries: id === 9 ? 0 : 1,
    agents: id === 1 ? 3 : 0,
    unfinished: left().map(({ until: _, ...p }) => p),
  };
};
const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString();

export function peopleV2(path: string): unknown {
  let m: RegExpExecArray | null;
  if (path === 'users')
    return {
      open,
      forges: FORGES,
      items: [...users]
        .sort((a, b) => a.login.toLowerCase().localeCompare(b.login.toLowerCase()))
        .map((u) => ({
          ...u,
          signed_in: !!u.forge_remote_id,
          repos: actsAs(u.id).length,
          refused: actsAs(u.id).filter((r) => r.state === 'no_access').length,
        })),
    };
  if ((m = /^users\/(\d+)\/contents$/.exec(path))) {
    const u = users.find((x) => x.id === Number(m![1]));
    const org = u && orgs.find((o) => o.id === OWN.get(u.id));
    return (
      u && {
        tokens: u.tokens,
        repos: actsAs(u.id).map((r) => ({
          id: r.id,
          full_name: r.full_name,
          state: r.state,
          lost: org && r.org === org.id ? true : undefined,
        })),
        org: org && orgHas(org.id),
      }
    );
  }
  if ((m = /^orgs\/(\d+)\/contents$/.exec(path)))
    return orgs.some((o) => o.id === Number(m![1])) ? orgHas(Number(m[1])) : undefined;
  if (path === 'server/orgs')
    return {
      items: [...orgs]
        .sort((a, b) => a.name.localeCompare(b.name))
        .map((o) => ({
          ...o,
          repos: repos.filter((r) => r.org === o.id && r.active).length,
          repos_off: repos.filter((r) => r.org === o.id && !r.active).length,
        })),
    };
  if (path === 'server/repos')
    return {
      items: [...repos]
        .sort((a, b) => a.full_name.localeCompare(b.full_name))
        .map((r) => {
          const by = users.find((u) => u.id === r.user);
          return {
            id: r.id,
            full_name: r.full_name,
            forge_id: 1,
            active: r.active,
            ...(r.active && {
              acts_as_id: by?.id,
              forge: {
                state: r.state,
                reason: r.reason,
                last_event_at: r.event ? ago(r.event) : undefined,
                acts_as: by?.login,
              },
            }),
          };
        }),
    };
  return undefined;
}

export interface Answer {
  status: number;
  body?: unknown;
}
/** What a change does, and how it is answered. */
export async function peopleChange(does: () => Answer): Promise<Answer> {
  const how = answers;
  if (['away', 'refused', 'part'].includes(how)) answers = '';
  if (how === 'refused') return { status: 403, body: 'User not authorized' };
  if (how === 'away') return { status: 0 };
  if (how === 'part')
    return {
      status: 500,
      body: 'Its repositories are turned off, and deleted only in part: the store of the logs failed. Delete it once more.',
    };
  if (how === 'slow') await new Promise((r) => setTimeout(r, 700));
  const a = does();
  if (how !== 'lost') return a;
  answers = '';
  return { status: 0 };
}

const isLast = (u: User) =>
  u.admin && !!u.forge_remote_id && users.every((x) => x === u || !x.admin || !x.forge_remote_id);
const onlyAdmin = (u: User) =>
  `${u.login} is the only admin who has signed in: make somebody else who has an admin first`;
const V1 = (u: User) => ({ ...u, avatar_url: '' });
export function usersApi(
  method: string,
  login: string,
  token: boolean,
  q: URLSearchParams,
  asked: Partial<User>,
): Answer {
  if (method === 'POST') {
    if (users.some((u) => u.login === asked.login && u.forge_id === asked.forge_id))
      return { status: 409, body: `There is a user ${asked.login} of this forge here already.` };
    users.push(user(++last, asked.login!, { ...asked, forge_remote_id: undefined, email: undefined }));
    return { status: 200, body: V1(users.at(-1)!) };
  }
  const forge = Number(method === 'PATCH' ? asked.forge_id : q.get('forge_id'));
  const remote = method === 'PATCH' ? asked.forge_remote_id : q.get('forge_remote_id');
  const u = users.find((x) => x.forge_id === forge && (remote ? x.forge_remote_id === remote : x.login === login));
  if (!u) return { status: 404, body: '' };
  if (method === 'PATCH') {
    if (asked.admin === false && isLast(u)) return { status: 409, body: onlyAdmin(u) };
    // what is not given stays
    if (asked.admin !== undefined)
      Object.assign(u, { admin: asked.admin, admin_again: u.admin_by_config && !asked.admin });
    return { status: 200, body: V1(u) };
  }
  if (token) u.tokens = 0;
  else {
    if (isLast(u)) return { status: 409, body: onlyAdmin(u) };
    const own = OWN.get(u.id);
    const kept = own ? dropOrg(own) : undefined;
    if (kept?.status === 409) return kept;
    users = users.filter((x) => x !== u);
    for (const r of repos) if (r.user === u.id) r.user = 0;
  }
  return { status: 204 };
}
export function dropOrg(id: number): Answer {
  if (!orgs.some((o) => o.id === id)) return { status: 404, body: '' };
  const n = left().length;
  if (n)
    return {
      status: 409,
      body:
        n === 1
          ? '1 pipeline has not finished: cancel it first, or wait for it'
          : `${n} pipelines have not finished: cancel them first, or wait for them`,
    };
  orgs = orgs.filter((o) => o.id !== id);
  repos = repos.filter((r) => r.org !== id);
  return { status: 204 };
}
export function handOver(repo: number, to: number): Answer {
  const r = repos.find((x) => x.id === repo);
  const u = users.find((x) => x.id === to);
  const conflict = (message: string): Answer => ({ status: 409, body: { error: { code: 'conflict', message } } });
  if (!r) return { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
  if (!u?.forge_remote_id) return conflict('they have not signed in here yet');
  if (refuses.has(repo)) return conflict(`${u.login} does not administer ${r.full_name} on the forge`);
  Object.assign(r, { user: to, state: 'unchecked', reason: undefined });
  return { status: 204 };
}

setPeople('some');
