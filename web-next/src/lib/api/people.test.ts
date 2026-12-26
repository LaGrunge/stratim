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

import { QueryClient } from '@tanstack/react-query';
import { afterEach, expect, it, vi } from 'vitest';
import { keys } from './client';
import { addUser, deleteOrg, deleteUser, handOver, resetToken, setAdmin } from './people';
import type { UserRow } from './types';

afterEach(() => vi.unstubAllGlobals());

const ann: UserRow = {
  ...{ id: 1, login: 'ann', forge_id: 2, forge_remote_id: '7', email: 'a@x', admin: false },
  ...{ signed_in: true, repos: 0, refused: 0, tokens: 0 },
};
/** Answers of the server: to a change the given one, to each read the list. */
function server(change: Response | Error, items: unknown[] | Error) {
  const sent: string[] = [];
  let body: unknown;
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const { method = 'GET' } = init ?? {};
    const next = method === 'GET' ? items : change;
    if (method !== 'GET') {
      sent.push(`${method} ${url}`);
      body = init?.body && JSON.parse(String(init.body));
    }
    if (next instanceof Error) throw next;
    return next instanceof Response ? next : new Response(JSON.stringify({ items: next }));
  });
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { csrf: 'token' });
  return { qc, sent, body: () => body };
}
const lost = () => new TypeError('Failed to fetch');
const status = (n: number, text = '') => new Response(n === 204 ? null : text, { status: n });
const DONE = { is: 'done' };

it('changes whether one is an admin, and gives nothing else of them', async () => {
  const s = server(new Response('{}'), []);
  expect(await setAdmin(s.qc, ann, true)).toEqual(DONE);
  expect(s.sent).toEqual(['PATCH /api/users/ann']);
  expect(s.body()).toEqual({ forge_id: 2, forge_remote_id: '7', admin: true });
  expect(await setAdmin(server(lost(), [{ ...ann, admin: true }]).qc, ann, true)).toEqual(DONE);
  expect(await setAdmin(server(lost(), [ann]).qc, ann, true)).toMatchObject({ is: 'failed', known: false });
  expect(await setAdmin(server(status(404), []).qc, ann, true)).toMatchObject({ is: 'failed', known: true });
  expect(await setAdmin(server(status(409, 'ann is the only admin'), [ann]).qc, ann, false)).toEqual({
    ...{ is: 'failed', known: true, why: 'Ann is the only admin.' },
  });
});

it('tells what became of a deletion without an answer by the list', async () => {
  expect(await deleteUser(server(lost(), []).qc, ann)).toEqual(DONE);
  expect(await deleteUser(server(status(404), []).qc, ann)).toEqual(DONE);
  // the server may be at it still
  expect(await deleteUser(server(lost(), [ann]).qc, ann)).toMatchObject({ is: 'failed', known: false });
  expect(await deleteOrg(server(lost(), [{ id: 4 }]).qc, 4)).toMatchObject({ is: 'failed', known: false });
  expect(await deleteUser(server(lost(), lost()).qc, ann)).toMatchObject({ is: 'failed', known: false });
  expect(await deleteOrg(server(status(504), [{ id: 3 }]).qc, 4)).toEqual(DONE);
  const s = server(status(204), []);
  await deleteUser(s.qc, ann);
  // of two with a login on two forges it is the one that is meant
  expect(s.sent).toEqual(['DELETE /api/users/ann?forge_id=2&forge_remote_id=7']);
});

it('does not claim to know of a token, or of one who was added, without an answer', async () => {
  expect(await resetToken(server(lost(), [ann]).qc, ann)).toMatchObject({ is: 'failed', known: false });
  expect(await resetToken(server(status(204), [ann]).qc, ann)).toEqual(DONE);
  const to = { login: 'ann', forge_id: 2, admin: false };
  expect(await addUser(server(lost(), [ann]).qc, to)).toMatchObject({ is: 'failed', known: false });
  expect(await addUser(server(lost(), []).qc, to)).toMatchObject({ is: 'failed', known: false });
  expect(await addUser(server(status(409, 'There is one.'), [ann]).qc, to)).toEqual({
    ...{ is: 'failed', known: true, why: 'There is one.' },
  });
});

it('hands a repository over, and tells why not in the words of the server', async () => {
  const s = server(status(204), []);
  expect(await handOver(s.qc, 9, 1)).toEqual(DONE);
  expect([s.sent, s.body()]).toEqual([['PUT /api/v2/repos/9/acts-as'], { user_id: 1 }]);
  const says = (n: number, code: string) => status(n, JSON.stringify({ error: { code, message: 'no' } }));
  for (const answer of [says(409, 'conflict'), says(503, 'unavailable')])
    expect(await handOver(server(answer, [{ id: 9, acts_as_id: 1 }]).qc, 9, 1)).toEqual({
      ...{ is: 'failed', known: true, why: 'No.' },
    });
  expect(await handOver(server(lost(), [{ id: 9, acts_as_id: 1 }]).qc, 9, 1)).toEqual(DONE);
  expect(await handOver(server(lost(), [{ id: 9, acts_as_id: 2 }]).qc, 9, 1)).toMatchObject({ known: false });
  expect(await handOver(server(lost(), lost()).qc, 9, 1)).toMatchObject({ known: false });
});
