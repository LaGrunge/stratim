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

// The words of the users, organizations and repositories of the server.
import type { OrgContents, ServerOrg, ServerRepo, UserContents, UserRow } from '../api/types';
import { count } from '../format';
import { ago } from './days';
import { needsYou } from './peopleMark';

const has = (text: string, ...of: (string | undefined)[]) => {
  const words = text.trim().toLowerCase().split(/\s+/);
  const all = of.join(' ').toLowerCase();
  return words.every((w) => all.includes(w));
};
const joined = (all: readonly string[]) =>
  all.length < 2 ? (all[0] ?? '') : `${all.slice(0, -1).join(', ')} and ${all.at(-1)}`;

export const adminWord = (u: UserRow): string =>
  u.admin_again
    ? 'Was an admin; is one again after a restart, by the server’s configuration'
    : !u.admin
      ? ''
      : u.admin_by_config
        ? 'Admin, by the server’s configuration'
        : 'Admin';

export const actsWord = (n: number) => `${count(n, 'repository', 'repositories')} ${n === 1 ? 'acts' : 'act'} as them`;

export const userHas = (u: UserRow, text: string) => has(text, u.login, u.email, adminWord(u));

export function usersWord(all: readonly UserRow[]): string {
  const admins = all.filter((u) => u.admin).length;
  return `${count(all.length, 'user')}, ${count(admins, 'admin')}`;
}

/** Nobody else who has signed in is an admin: the server lets them neither be none any more, nor go. */
export const isLastAdmin = (u: UserRow, all: readonly UserRow[]) =>
  u.admin && !!u.forge_remote_id && all.every((x) => x.id === u.id || !x.admin || !x.forge_remote_id);

/** What becomes of one who is deleted and comes again; open: registration is. */
export function backWord(u: UserRow, open: boolean): string {
  // it names them still, or is told not to until a restart
  if (u.admin_by_config && !u.admin_again)
    return 'The server’s configuration names them (WOODPECKER_ADMIN): they are an admin again as they sign in.';
  if (u.admin_again)
    return open
      ? 'They may sign in again as anybody, and are an admin again after a restart, by the server’s configuration.'
      : 'They cannot sign in again until a restart; then they are an admin, by the server’s configuration.';
  return open
    ? 'They may sign in again, as anybody here, and begin anew.'
    : 'They cannot sign in again till they are added here.';
}

/** Who may have a repository handed over: of the same forge, with an access there. */
export const heirsOf = (forge: number, now: number | undefined, all: readonly UserRow[]) =>
  all.filter((u) => u.id !== now && u.forge_id === forge && u.signed_in);

/** What is of an organization and goes with it; empty when nothing is. */
export const lostWord = (o: OrgContents) =>
  joined(
    [
      o.repos && count(o.repos, 'repository', 'repositories'),
      o.pipelines && `${count(o.pipelines, 'pipeline')} with their logs`,
      o.secrets && count(o.secrets, 'secret'),
      o.registries && count(o.registries, 'registry', 'registries'),
      o.agents && count(o.agents, 'agent'),
    ].filter((w) => typeof w === 'string'),
  );

/** The repositories that stay once the user is deleted, and act as nobody then. */
export const leftBehind = (c: UserContents) => c.repos.filter((r) => !r.lost);

export const orgHas = (o: ServerOrg, text: string) => has(text, o.name);
export const orgWord = (o: ServerOrg) =>
  o.repos || o.repos_off
    ? [count(o.repos, 'repository', 'repositories'), o.repos_off && `${o.repos_off} turned off`]
        .filter(Boolean)
        .join(', ')
    : 'No repositories';

export const repoHas = (r: ServerRepo, text: string) => has(text, r.full_name, r.forge?.acts_as);

/** Whether it needs another user to act as. */
export const needsHeir = (r: ServerRepo) => r.active && (!r.acts_as_id || r.forge?.state === 'no_access');

/** Those that need a person first, those turned off last. */
export const repoOrder = (all: readonly ServerRepo[]) => {
  const at = (r: ServerRepo) => (needsYou(r) ? 0 : r.active ? 1 : 2);
  return [...all].sort((a, b) => at(a) - at(b));
};

const STATE: Record<string, string> = {
  ok: 'Linked with its forge',
  restored: 'Linked: the server put its webhook right',
  no_access: 'The forge refuses',
  not_found: 'Not found on the forge',
  unsettled: 'Somebody is to settle where it is',
};

/** How it stands with its forge: in a word, and why or when. */
export function linkWord(r: ServerRepo, now: number): { word: string; more?: string } {
  if (!r.active) return { word: 'Turned off' };
  const f = r.forge;
  if (!r.acts_as_id)
    return { word: 'Acts as nobody', more: 'The user is deleted: no pipelines start till it is handed over.' };
  const last = f?.last_event_at ? `last webhook ${ago(f.last_event_at, now)}` : undefined;
  return {
    word: STATE[f?.state ?? ''] ?? 'Not looked at yet',
    more: needsYou(r) || f?.state === 'restored' ? (f?.reason ?? last) : last,
  };
}
