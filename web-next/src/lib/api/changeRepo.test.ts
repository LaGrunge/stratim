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
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cancelUnfinished } from './cancelUnfinished';
import { connect, contentsQ, move, remove, takeOver, turnOff, turnOn, turnOnAgain, whyNot } from './changeRepo';
import { HttpError, keys } from './client';
import type { RepoView } from './repository';

const REPO: RepoView = {
  id: 7,
  full_name: 'o/n',
  active: true,
  forge: { state: 'ok', checked_at: 'a', acts_as: 'al' },
};
type Answer = Partial<RepoView> | number | 'lost' | [number, string];

/** Answers by the method and the end of the path; asked: what was asked for, in order. */
function server(answers: Record<string, Answer>) {
  const asked: string[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const what = `${init?.method ?? 'GET'} ${url.replace(/^\/api\//, '')}`;
    asked.push(what);
    const a = answers[what];
    if (a === 'lost') throw new TypeError('Failed to fetch');
    if (a === undefined) return new Response('no such thing in the test: ' + what, { status: 500 });
    if (Array.isArray(a)) return new Response(a[1], { status: a[0] });
    if (typeof a === 'number') return new Response(a === 204 ? null : '', { status: a });
    const body = what.startsWith('GET v2/repos') ? { items: [{ ...REPO, ...a }] } : a;
    return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } });
  });
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { user: { login: 'me' }, csrf: 'c' } as never);
  return { qc, asked };
}
afterEach(() => vi.unstubAllGlobals());
const READ = 'GET v2/repos?repo=7';

describe('without an answer the repository tells what became of it', () => {
  it('when it is turned off', async () => {
    const off = 'DELETE repos/7?remove=false';
    expect(await turnOff(server({ [off]: 'lost', [READ]: { active: false } }).qc, REPO)).toMatchObject({ is: 'done' });
    expect(await turnOff(server({ [off]: 'lost', [READ]: {} }).qc, REPO)).toMatchObject({ is: 'failed', known: true });
    expect(await turnOff(server({ [off]: 'lost', [READ]: 'lost' }).qc, REPO)).toMatchObject({ known: false });
    expect(await turnOff(server({ [off]: 504, [READ]: { active: false } }).qc, REPO)).toMatchObject({ is: 'done' });
  });
  it('when it is connected: only a later look of the server tells', async () => {
    const again = 'POST repos/7/repair';
    const now = (forge: object) => ({ [again]: 'lost' as const, [READ]: { forge } });
    expect(await connect(server(now({ state: 'ok', checked_at: 'b' })).qc, REPO)).toMatchObject({ is: 'done' });
    expect(await connect(server(now({ state: 'ok', checked_at: 'a' })).qc, REPO)).toMatchObject({ known: false });
    expect(await connect(server(now({ state: 'unchecked' })).qc, REPO)).toMatchObject({ known: false });
  });
  it('when it is moved', async () => {
    const to = 'POST repos/7/move?to=o%2Fm';
    const went = await move(server({ [to]: 'lost', [READ]: { full_name: 'o/m' } }).qc, REPO, 'o/m');
    expect(went).toMatchObject({ is: 'done', now: { full_name: 'o/m' } });
    expect(await move(server({ [to]: 'lost', [READ]: {} }).qc, REPO, 'o/m')).toMatchObject({ known: true });
  });
  it('when it is deleted', async () => {
    const gone = 'DELETE repos/7?remove=true';
    expect(await remove(server({ [gone]: 404 }).qc, REPO)).toEqual({ is: 'done' });
    expect(await remove(server({ [gone]: 'lost', [READ]: 404 }).qc, REPO)).toEqual({ is: 'done' });
    expect(await remove(server({ [gone]: 'lost', [READ]: {} }).qc, REPO)).toMatchObject({ known: true });
    // it is turned off first, and the rest takes a while
    expect(await remove(server({ [gone]: 'lost', [READ]: { active: false } }).qc, REPO)).toMatchObject({
      known: false,
    });
    expect(await remove(server({ [gone]: 'lost', [READ]: 'lost' }).qc, REPO)).toMatchObject({ known: false });
  });
});

it('connects with the login that takes over only where the other did not work', async () => {
  const answers = {
    'POST repos/7/chown': REPO,
    'POST repos/7/repair': [409, 'Refused.'] as [number, string],
    [READ]: {},
  };
  let s = server(answers);
  expect(await takeOver(s.qc, REPO, 'me')).toMatchObject({ is: 'done' });
  expect(s.asked.filter((a) => a.startsWith('POST'))).toEqual(['POST repos/7/chown']);
  s = server(answers);
  const went = await takeOver(s.qc, { ...REPO, forge: { state: 'no_access' } }, 'me');
  expect(went).toMatchObject({ is: 'done', connected: { is: 'failed', known: true, why: 'Refused.' } });
});

it('turns on by what the forge calls it now', async () => {
  const s = server({
    'POST repos/7/repair': 204,
    'GET repos/7': { forge_remote_id: 'new id' } as Partial<RepoView>,
    'POST repos?forge_remote_id=new%20id': REPO,
    [READ]: {},
  });
  expect(await turnOnAgain(s.qc, { ...REPO, active: false }, true)).toMatchObject({ is: 'done' });
  expect(s.asked.filter((a) => a !== READ).slice(0, 3)).toEqual([
    'POST repos/7/repair',
    'GET repos/7',
    'POST repos?forge_remote_id=new%20id',
  ]);
});

it('tells what was done though not all of it', async () => {
  const to = { 'POST repos/7/move?to=o%2Fm': [409, 'It is called o/m, but not connected'] as [number, string] };
  expect(await move(server({ ...to, [READ]: { full_name: 'o/m' } }).qc, REPO, 'o/m')).toMatchObject({
    is: 'done',
    now: { full_name: 'o/m' },
    but: 'It is called o/m, but not connected.',
  });
  expect(await move(server({ ...to, [READ]: {} }).qc, REPO, 'o/m')).toMatchObject({ is: 'failed', known: true });
  const left = await remove(server({ 'DELETE repos/7?remove=true': { webhook_left: true } as object }).qc, REPO);
  expect(left).toMatchObject({ is: 'done', but: expect.stringContaining('webhook') });
});

it('takes one that somebody else turned on as turned on', async () => {
  const on = 'POST repos?forge_remote_id=f';
  const by = 'GET v2/repos?repo=o%2Fn';
  const already = { [on]: [409, 'Repository is already active.'] as [number, string] };
  expect(await turnOn(server({ ...already, [by]: {} }).qc, 'f', 'o/n')).toMatchObject({ is: 'done' });
  expect(await turnOn(server({ ...already, [by]: 404 }).qc, 'f', 'o/n')).toMatchObject({ is: 'failed', status: 409 });
});

it('tells why in words', () => {
  const of = (status: number, message = '') => whyNot(new HttpError(status, 'http_' + status, message));
  expect(of(401)).toContain('signed out');
  expect(of(403, 'User not authorized')).toBe('Only an admin of the repository may do that.');
  expect(of(403, 'You need to administer o/m on the forge.')).toBe('You need to administer o/m on the forge.');
  expect(of(409, 'the forge refused')).toBe('The forge refused.');
  expect(whyNot(new TypeError('Failed to fetch'))).toBe('The server cannot be reached.');
});

it('cancels those that no cancel reached, and tells why one was not', async () => {
  const at = (id: number) => `POST v2/pipelines/${id}/cancel`;
  const left = [{ id: 1 }, { id: 2, canceled: true }, { id: 3 }, { id: 4 }];
  const over = { [at(1)]: {}, [at(3)]: [409, 'It has finished'] as [number, string], [at(4)]: {} };
  const { qc, asked } = server(over);
  expect(await cancelUnfinished(qc, contentsQ(7).queryKey, left, whyNot)).toEqual(
    new Map([[3, 'The server answered 409.']]),
  );
  expect(asked.filter((a) => a.endsWith('/cancel'))).toEqual([at(1), at(3), at(4)]);
  const refused = server({ ...over, [at(1)]: [403, 'needs push access'] as [number, string] });
  expect((await cancelUnfinished(refused.qc, contentsQ(7).queryKey, left, whyNot)).get(1)).toBe(
    'Only an admin of the repository may do that.',
  );
  expect(refused.asked).toContain(at(4));
});
