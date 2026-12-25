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
import { type Secret } from '../model/held';
import { secretFields } from '../model/heldForm';
import { drop, save, type Change } from './changeHeld';
import { keys } from './client';
import { heldPath, secretsQ, type Place } from './held';

afterEach(() => vi.unstubAllGlobals());

const PLACE: Place = { level: 'server', id: 0 };
const v1 = (name: string, events = ['push'], note = '') => ({ id: 1, name, events, images: [], note });

/** Answers of the server: to a read the list, to a change what is given. */
function server(changes: (Response | Error)[], lists: (unknown[] | Error)[]) {
  const sent: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const { method = 'GET', body } = init ?? {};
    const next = method === 'GET' ? (lists.length > 1 ? lists.shift()! : lists[0]!) : changes.shift()!;
    if (method !== 'GET') sent.push({ method, url, body: body && JSON.parse(String(body)) });
    if (next instanceof Error) throw next;
    return next instanceof Response ? next : new Response(JSON.stringify(next));
  });
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { csrf: 'token' });
  const c: Change<Secret> = { qc, kind: 'secrets', place: PLACE, query: secretsQ(PLACE), fields: secretFields };
  return { c, sent };
}
const row = async (name: string, events?: string[], note?: string) =>
  (await server([], [[v1(name, events, note)]]).c.qc.fetchQuery(secretsQ(PLACE))).items[0]!;
const ok = () => new Response('{}');
const lost = () => new TypeError('Failed to fetch');
const status = (n: number, text = '') => new Response(n === 204 ? null : text, { status: n });
const fields = (events = ['push'], note = '') => ({ events, images: [], note });
const name = { name: 'A' };

it('has the address of each level, and of a name with what an address does not take', () => {
  expect(heldPath('secrets', { level: 'repo', id: 2 }, 'a?b c')).toBe('/api/repos/2/secrets/a%3Fb%20c');
  expect(heldPath('secrets', PLACE, 'a/b')).toBe('/api/secrets/a%2Fb');
  expect(heldPath('secrets', { level: 'org', id: 3 })).toBe('/api/orgs/3/secrets');
  expect(heldPath('secrets', { level: 'you', id: 4 })).toBe('/api/orgs/4/secrets');
  expect(heldPath('secrets', PLACE)).toBe('/api/secrets');
});

it('asks for nothing by a name that no path can have', async () => {
  for (const bad of ['.', '..'])
    for (const level of ['repo', 'org', 'you', 'server'] as const)
      expect(() => heldPath('secrets', { level, id: 2 }, bad), bad).toThrow('cannot be reached');
  const was = await row('..');
  const { c, sent } = server([], [[v1('..')]]);
  expect(await save(c, { was, name: { name: '..' }, to: fields(['tag']), value: {} })).toMatchObject({ is: 'failed' });
  expect(await drop(c, '..')).toMatchObject({ is: 'failed', known: true, why: '“..” cannot be reached by its name.' });
  expect(sent).toEqual([]);
});

describe('a change', () => {
  it('sends what differs alone: a value that is not given stays, and so does what others changed', async () => {
    const was = await row('A');
    const { c, sent } = server([ok()], [[v1('A', ['push'], 'of another')]]);
    expect(await save(c, { was, name, to: fields(['tag']), value: {} })).toEqual({ is: 'done' });
    expect(sent).toEqual([{ method: 'PATCH', url: '/api/secrets/A', body: { events: ['tag'] } }]);
  });
  it('sends nothing when nothing differs', async () => {
    const was = await row('A');
    const { c, sent } = server([], [[v1('A')]]);
    expect(await save(c, { was, name, to: fields(), value: {} })).toEqual({ is: 'done' });
    expect(sent).toEqual([]);
  });
  it('is not sent over what somebody else changed too, nor to one that is gone', async () => {
    const was = await row('A');
    const { c, sent } = server([], [[v1('A', ['cron'])]]);
    const went = await save(c, { was, name, to: fields(['tag']), value: { value: 'x' } });
    expect(went).toMatchObject({ is: 'met', keys: ['events'], now: { events: ['cron'] } });
    const gone = server([], [[]]);
    expect(await save(gone.c, { was, name, to: fields(['tag']), value: {} })).toEqual({ is: 'gone' });
    expect([...sent, ...gone.sent]).toEqual([]);
  });
  it('is looked for when no answer came; a value cannot be', async () => {
    const was = await row('A');
    const to = fields(['tag']);
    const there = server([lost()], [[v1('A')], [v1('A', ['tag'])]]);
    expect(await save(there.c, { was, name, to, value: {} })).toEqual({ is: 'done' });
    const not = server([lost()], [[v1('A')]]);
    expect(await save(not.c, { was, name, to, value: {} })).toMatchObject({ is: 'failed', known: false });
    const value = server([lost()], [[v1('A')], [v1('A', ['tag'])]]);
    expect(await save(value.c, { was, name, to, value: { value: 'x' } })).toMatchObject({ known: false });
  });
  it('tells why it was refused', async () => {
    const was = await row('A');
    const { c } = server([status(403, 'User not authorized')], [[v1('A')]]);
    expect(await save(c, { was, name, to: fields(['tag']), value: {} })).toEqual({
      is: 'failed',
      known: true,
      why: 'Only an admin of the server may do that.',
    });
    const down = server([], [status(500, 'the store does not answer') as never]);
    expect(await save(down.c, { was, name, to: fields(['tag']), value: {} })).toMatchObject({
      known: true,
      why: 'The store does not answer.',
    });
  });
});

describe('a new one', () => {
  const value = { value: 'x' };
  it('is sent whole', async () => {
    const { c, sent } = server([ok()], [[]]);
    expect(await save(c, { name, to: fields(), value })).toEqual({ is: 'done' });
    expect(sent[0]).toEqual({ method: 'POST', url: '/api/secrets', body: { name: 'A', ...fields(), value: 'x' } });
  });
  it('is not made when somebody else made one, in any case of the name', async () => {
    const { c } = server([status(409, 'there is one')], [[v1('a')]]);
    expect(await save(c, { name, to: fields(), value })).toEqual({ is: 'taken' });
  });
  it('is looked for when no answer came: whose the one is that is there is not known', async () => {
    const there = server([lost()], [[v1('A')]]);
    expect(await save(there.c, { name, to: fields(), value })).toMatchObject({ is: 'unsure', now: { name: 'A' } });
    const other = server([status(502, '<html>')], [[v1('A', ['cron'])]]);
    expect(await save(other.c, { name, to: fields(), value })).toEqual({ is: 'taken' });
    const not = server([lost()], [[]]);
    expect(await save(not.c, { name, to: fields(), value })).toMatchObject({ is: 'failed', known: true });
    const down = server([status(502, '<html>')], [lost()]);
    expect(await save(down.c, { name, to: fields(), value })).toEqual({
      is: 'failed',
      known: false,
      why: 'The server answered 502.',
    });
  });
});

describe('a deletion', () => {
  it('is done, also of one that is gone', async () => {
    const { c, sent } = server([status(204)], [[]]);
    expect(await drop(c, 'A')).toEqual({ is: 'done' });
    expect(sent[0]).toMatchObject({ method: 'DELETE', url: '/api/secrets/A' });
    expect(await drop(server([status(404)], [[]]).c, 'A')).toEqual({ is: 'done' });
    expect(await drop(server([lost()], [[]]).c, 'A')).toEqual({ is: 'done' });
  });
  it('tells that it is there still, or that this is not known', async () => {
    expect(await drop(server([lost()], [[v1('A')]]).c, 'A')).toMatchObject({ is: 'failed', known: true });
    expect(await drop(server([lost()], [lost()]).c, 'A')).toMatchObject({ is: 'failed', known: false });
    expect(await drop(server([status(500, 'no')], [[v1('A')]]).c, 'A')).toMatchObject({ known: true, why: 'No.' });
  });
});

it('reads all pages of a level and of the server above it', async () => {
  const urls: string[] = [];
  vi.stubGlobal('fetch', async (url: string) => {
    urls.push(url);
    const many = Array.from({ length: 50 }, (_, i) => v1('S' + i));
    return new Response(
      JSON.stringify(
        url.includes('/orgs/')
          ? [v1('s1', ['tag'], 'own')]
          : url.includes('page=1')
            ? many
            : [v1('Z', ['push'], 'of the server')],
      ),
    );
  });
  const { items } = await new QueryClient().fetchQuery(secretsQ({ level: 'org', id: 3 }));
  expect(urls.sort()).toEqual([
    '/api/orgs/3/secrets?page=1&perPage=50',
    '/api/secrets?page=1&perPage=50',
    '/api/secrets?page=2&perPage=50',
  ]);
  expect(items).toHaveLength(51);
  expect(items.find((s) => s.name === 's1')).toMatchObject({
    source: 'org',
    mine: true,
    hides: ['server'],
    note: 'own',
  });
  // the note of another level is not told here
  expect(items.find((s) => s.name === 'Z')).toMatchObject({ source: 'server', mine: false, note: '' });
});
