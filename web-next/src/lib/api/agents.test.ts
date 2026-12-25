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
import { addAgent, changeAgent, deleteAgent, onlyOwnQ, setOnlyOwn, tokenOf } from './agents';
import { keys } from './client';
import { agentsQ, type Place } from './held';
import type { Agent } from './types';

afterEach(() => vi.unstubAllGlobals());

const ORG: Place = { level: 'org', id: 3 };
const TOKEN = 'the-token';
const row = (more: Partial<Agent> = {}) =>
  ({ id: 7, name: 'a', turned_off: false, filters: { zone: 'b' }, running: 0, runs: [], ...more }) as Agent;
const status = (n: number, text = '') => new Response(n === 204 ? null : text, { status: n });
const lost = () => new TypeError('Failed to fetch');

/** Answers in turn, of the changes and of the reads; the last read stays. */
function server(changes: (Response | Error | object)[], reads: (object | Error)[] = [{ items: [row()] }]) {
  const sent: unknown[] = [];
  vi.stubGlobal('fetch', async (url: string, { method = 'GET', body }: RequestInit = {}) => {
    const next = method === 'GET' ? (reads.length > 1 ? reads.shift()! : reads[0]!) : changes.shift()!;
    if (method !== 'GET') sent.push([method, url, body && JSON.parse(String(body))]);
    if (next instanceof Error) throw next;
    return next instanceof Response ? next : new Response(JSON.stringify(next));
  });
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { csrf: 'token' });
  return { qc, sent };
}
const kept = (qc: QueryClient) =>
  JSON.stringify(
    qc
      .getQueryCache()
      .getAll()
      .map((q) => q.state),
  );

it('keeps no token: of one that is added only its id is taken', async () => {
  const { qc } = server([{ id: 9, name: 'n', token: TOKEN }], [{ id: 9, token: TOKEN }]);
  expect(await addAgent(qc, ORG, { name: 'n', no_schedule: false, filters: {} })).toEqual({ is: 'done', id: 9 });
  expect(await tokenOf(ORG, 9)).toBe(TOKEN);
  expect(kept(qc)).not.toContain(TOKEN);
});

describe('a change', () => {
  it('sends all fields, with what others changed besides', async () => {
    const { qc, sent } = server([{}], [{ items: [row({ filters: { zone: 'c' } })] }]);
    expect(await changeAgent(qc, ORG, row(), { no_schedule: true })).toEqual({ is: 'done', id: undefined });
    expect(sent).toEqual([['PATCH', '/api/orgs/3/agents/7', { name: 'a', no_schedule: true, filters: { zone: 'c' } }]]);
  });
  it('sends nothing over what somebody else made of the same field, or if it is so already', async () => {
    const { qc, sent } = server([], [{ items: [row({ name: 'theirs' })] }]);
    expect(await changeAgent(qc, ORG, row(), { name: 'mine' })).toMatchObject({ is: 'met', keys: ['name'] });
    expect(await changeAgent(qc, ORG, row(), { name: 'theirs' })).toMatchObject({ is: 'done' });
    expect(sent).toEqual([]);
  });
  it('tells of one that is gone', async () => {
    expect(await changeAgent(server([], [{ items: [] }]).qc, ORG, row(), { name: 'b' })).toEqual({ is: 'gone' });
    expect(await changeAgent(server([status(404)]).qc, ORG, row(), { name: 'b' })).toEqual({ is: 'gone' });
  });
  it('without an answer is looked for in the list', async () => {
    const came = server([lost()], [{ items: [row()] }, { items: [row({ name: 'b' })] }]);
    expect(await changeAgent(came.qc, ORG, row(), { name: 'b' })).toMatchObject({ is: 'done' });
    const not = server([lost()]);
    expect(await changeAgent(not.qc, ORG, row(), { name: 'b' })).toMatchObject({ is: 'failed', known: false });
  });
});

describe('to delete one', () => {
  const at: Place = { level: 'server', id: 0 };
  it('that is gone already is done', async () => {
    const { qc, sent } = server([status(404)], [{ items: [] }]);
    expect(await deleteAgent(qc, at, 7)).toMatchObject({ is: 'done' });
    expect(sent).toEqual([['DELETE', '/api/agents/7', undefined]]);
  });
  it('that runs something tells what to do', async () => {
    const { qc } = server([status(409, 'Agent has running tasks')]);
    const went = await deleteAgent(qc, at, 7);
    expect(went).toMatchObject({ is: 'failed', known: true });
    expect(went).toHaveProperty('why', expect.stringContaining('Turn it off'));
  });
  it('without an answer is known by the list', async () => {
    expect(await deleteAgent(server([lost()], [{ items: [] }]).qc, at, 7)).toMatchObject({ is: 'done' });
    expect(await deleteAgent(server([lost()]).qc, at, 7)).toMatchObject({ is: 'failed', known: true });
    expect(await deleteAgent(server([lost()], [lost()]).qc, at, 7)).toMatchObject({ is: 'failed', known: false });
  });
});

it('sets whether pipelines run on own agents only, and knows it after a lost answer', async () => {
  const { qc, sent } = server([{}, lost()], [{ require_org_agents: false }]);
  expect(await setOnlyOwn(qc, ORG, true)).toEqual({ is: 'done' });
  expect(sent).toEqual([['PATCH', '/api/orgs/3', { require_org_agents: true }]]);
  expect(qc.getQueryData(onlyOwnQ(3).queryKey)).toBe(true);
  expect(await setOnlyOwn(qc, ORG, true)).toMatchObject({ is: 'failed', known: true });
  expect(qc.getQueryData(onlyOwnQ(3).queryKey)).toBe(false);
});

it('reads the level it is asked for', () => {
  expect(agentsQ(ORG).queryKey).not.toEqual(agentsQ({ level: 'server', id: 0 }).queryKey);
  expect(agentsQ(ORG).refetchInterval).toBe(false);
  expect(agentsQ(ORG, true).refetchInterval).toBe(10_000);
});

it('after a lost answer reads anew, not with a read that was on its way before', async () => {
  let reads = 0;
  let old = (_: Response) => {};
  vi.stubGlobal('fetch', async (_: string, { method = 'GET' }: RequestInit = {}) => {
    if (method !== 'GET') throw lost();
    if (reads++) return new Response(JSON.stringify({ require_org_agents: true }));
    return new Promise<Response>((done) => (old = done));
  });
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { csrf: 'token' });
  void qc.fetchQuery(onlyOwnQ(3)).catch(() => {});
  const went = setOnlyOwn(qc, ORG, true);
  await vi.waitFor(() => expect(reads).toBe(2));
  old(new Response(JSON.stringify({ require_org_agents: false })));
  expect(await went).toEqual({ is: 'done' });
  expect(qc.getQueryData(onlyOwnQ(3).queryKey)).toBe(true);
});
