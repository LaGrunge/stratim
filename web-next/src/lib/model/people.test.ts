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

import { expect, it } from 'vitest';
import type { ServerRepo, UserRow } from '../api/types';
import {
  adminWord,
  backWord,
  heirsOf,
  isLastAdmin,
  leftBehind,
  linkWord,
  lostWord,
  repoOrder,
  userHas,
} from './people';
import { needsYou, reposMark } from './peopleMark';

const user = (id: number, more: Partial<UserRow> = {}): UserRow => ({
  ...{ id, login: `u${id}`, forge_id: 1, admin: false, signed_in: true, repos: 0, refused: 0, tokens: 0 },
  ...more,
});
const repo = (id: number, state: string | undefined, more: Partial<ServerRepo> = {}): ServerRepo => ({
  ...{ id, full_name: `acme/r${id}`, forge_id: 1, active: true, acts_as_id: 1 },
  ...(state && { forge: { state } }),
  ...more,
});

it('tells why somebody is an admin, or will be again', () => {
  expect(adminWord(user(1))).toBe('');
  expect(adminWord(user(1, { admin: true }))).toBe('Admin');
  expect(adminWord(user(1, { admin: true, admin_by_config: true }))).toContain('by the server’s configuration');
  expect(adminWord(user(1, { admin_by_config: true, admin_again: true }))).toContain('again after a restart');
});

it('finds a user by any of the words', () => {
  const ann = user(1, { login: 'Ann', email: 'a@example.com', admin: true });
  expect(['ann', 'EXAMPLE', 'admin ann', ''].map((t) => userHas(ann, t))).toEqual([true, true, true, true]);
  expect(userHas(ann, 'ann bob')).toBe(false);
});

it('hands over only to who has signed in from the same forge', () => {
  const all = [user(1), user(2), user(3, { forge_id: 2 }), user(4, { signed_in: false })];
  expect(heirsOf(1, 1, all).map((u) => u.id)).toEqual([2]);
  // of one that acts as nobody
  expect(heirsOf(1, undefined, all).map((u) => u.id)).toEqual([1, 2]);
});

it('tells what goes with an organization, and leaves out what it has none of', () => {
  const none = { name: 'acme', repos: 0, pipelines: 0, secrets: 0, registries: 0, agents: 0, unfinished: [] };
  expect(lostWord(none)).toBe('');
  expect(lostWord({ ...none, agents: 2 })).toBe('2 agents');
  expect(lostWord({ ...none, repos: 1 })).toBe('1 repository');
  expect(lostWord({ ...none, repos: 2, pipelines: 1, secrets: 3 })).toBe(
    '2 repositories, 1 pipeline with their logs and 3 secrets',
  );
  const of = (id: number, lost?: boolean) => ({ id, full_name: 'r', state: 'ok', lost });
  expect(leftBehind({ repos: [of(1), of(2, true)], tokens: 0 }).map((r) => r.id)).toEqual([1]);
});

it('has the repositories that need a person first, those turned off last', () => {
  const off = repo(1, undefined, { active: false, acts_as_id: undefined });
  const all = [
    off,
    repo(2, 'ok'),
    repo(3, 'unsettled'),
    repo(4, 'unchecked'),
    repo(5, 'ok', { acts_as_id: undefined }),
  ];
  expect(all.map(needsYou)).toEqual([false, false, true, false, true]);
  expect(repoOrder(all).map((r) => r.id)).toEqual([3, 5, 2, 4, 1]);
  expect(reposMark(all)).toEqual({ text: '2 need you', bad: true });
  expect(reposMark([repo(2, 'ok')])).toEqual({ text: '1', plain: true });
  expect(reposMark([])).toBeUndefined();
});

it('tells how a repository stands with its forge, one it does not know as not looked at', () => {
  const now = Date.parse('2026-12-25T10:00:00Z');
  const last_event_at = '2026-12-25T09:50:00Z';
  expect(linkWord(repo(1, 'ok', { forge: { state: 'ok', last_event_at } }), now)).toEqual({
    word: 'Linked with its forge',
    more: 'last webhook 10 min ago',
  });
  expect(linkWord(repo(1, 'no_access', { forge: { state: 'no_access', reason: 'Why.' } }), now)).toEqual({
    word: 'The forge refuses',
    more: 'Why.',
  });
  expect(linkWord(repo(1, 'of tomorrow'), now).word).toBe('Not looked at yet');
  expect(linkWord(repo(1, 'ok', { active: false }), now)).toEqual({ word: 'Turned off' });
});

it('knows the only admin, and what becomes of one who comes again', () => {
  const root = user(1, { admin: true, forge_remote_id: '1' });
  const added = user(3, { admin: true, signed_in: false });
  expect(isLastAdmin(root, [root, added, user(2, { admin_by_config: true })])).toBe(true);
  expect(isLastAdmin(added, [root, added])).toBe(false);
  expect(isLastAdmin(root, [root, user(2, { admin: true, forge_remote_id: '2' })])).toBe(false);
  expect(isLastAdmin(user(2), [root, user(2)])).toBe(false);
  expect(backWord(root, true)).toContain('may sign in again, as anybody');
  expect(backWord(root, false)).toContain('till they are added here');
  const named = user(1, { admin: true, admin_by_config: true });
  for (const open of [true, false]) expect(backWord(named, open)).toContain('an admin again as they sign in');
  const revoked = user(1, { admin_by_config: true, admin_again: true });
  expect(backWord(revoked, true)).toContain('may sign in again as anybody');
  expect(backWord(revoked, false)).toContain('cannot sign in again until a restart');
});
