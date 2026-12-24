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
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { saveCron } from './cronSetup';
import { runCron } from './cronActions';
import type { RunSearch } from '../model/runSearch';
import { EMPTY } from '../model/run';
import { startRun, startSlot } from './run';

const stored = new Map<string, string>();
beforeEach(() => {
  stored.clear();
  vi.stubGlobal('sessionStorage', {
    getItem: (k: string) => stored.get(k) ?? null,
    setItem: (k: string, v: string) => void stored.set(k, v),
  });
});
afterEach(() => vi.unstubAllGlobals());

const json = (body: unknown) => new Response(JSON.stringify(body));

it('a run forgotten while it is under way does not come back once its answer is lost', async () => {
  const sent: string[] = [];
  let lose = (_: Error) => {};
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    if (url.includes('whoami')) return Promise.resolve(json({ user: { login: 'ada' } }));
    if (init?.method !== 'POST') return Promise.resolve(json({ id: 7 }));
    sent.push((init.headers as Record<string, string>)['Idempotency-Key']!);
    return sent.length > 1
      ? Promise.resolve(json({ number: 2 }))
      : new Promise<Response>((_, reject) => (lose = reject));
  });
  const qc = new QueryClient();
  const first = runCron(qc, 2, 7);
  await vi.waitFor(() => expect(sent).toHaveLength(1));
  await saveCron(qc, 2, 7, { schedule: '0 3 * * *' });
  lose(new TypeError('Failed to fetch'));
  await expect(first).rejects.toThrow();
  await runCron(qc, 2, 7);
  expect(sent[1]).not.toBe(sent[0]);
});

it('nothing of a value the address does not tell is kept', async () => {
  vi.stubGlobal('fetch', (url: string) =>
    url.includes('whoami')
      ? Promise.resolve(json({ user: { login: 'ada' } }))
      : Promise.reject(new TypeError('Failed to fetch')),
  );
  const req = (value: string) => ({ branch: 'main', variables: { UPLOAD_TOKEN: value } });
  const slot = startSlot(2, req('abc'), undefined, EMPTY);
  await expect(startRun(new QueryClient(), 2, req('abc'), slot, 'main')).rejects.toThrow();
  expect(startSlot(2, req('abc'), undefined, EMPTY), 'the same start').toBe(slot);
  expect(startSlot(2, req('abd'), undefined, EMPTY)).not.toBe(slot);
  expect(stored.get('stratim.requests')).toContain(slot);
  // the page is loaded anew: were it made of the value, it would be the same
  vi.resetModules();
  const anew = await import('./run');
  expect(anew.startSlot(2, req('abc'), undefined, EMPTY)).not.toBe(slot);
});

it('the place of a start is that of its address and message, whatever their order', () => {
  const at = (address: RunSearch, message?: string, base = EMPTY) => startSlot(2, { message }, address, base);
  const one = at({ branch: 'a', 'v.X': '1', empty: ['P', 'Q'], from: undefined }, 'm');
  expect(at({ empty: ['Q', 'P'], 'v.X': '1', branch: 'a' }, 'm')).toBe(one);
  for (const other of [at({ branch: 'a', 'v.X': '2', empty: ['P', 'Q'] }, 'm'), at({ branch: 'a' }, 'm'), at({}, 'm')])
    expect(other).not.toBe(one);
  expect(at({ branch: 'a', 'v.X': '1', empty: ['P', 'Q'] }, 'n')).not.toBe(one);
  // over another pipeline to repeat the same address asks for something else
  const over = (names: string[]) =>
    at({ from: 5 }, 'm', { ...EMPTY, vars: Object.fromEntries(names.map((n) => [n, n])) });
  expect(over(['A', 'B'])).toBe(over(['B', 'A']));
  expect(over(['A'])).not.toBe(over([]));
  expect(at({}, 'm', { ...EMPTY, branch: 'a' })).not.toBe(at({}, 'm'));
});

it('a start under way is the same one after another one was made', async () => {
  const sent: [branch: string, key: string][] = [];
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    if (url.includes('whoami')) return Promise.resolve(json({ user: { login: 'ada' } }));
    const { branch } = JSON.parse(init!.body as string) as { branch: string };
    sent.push([branch, (init!.headers as Record<string, string>)['Idempotency-Key']!]);
    return sent.length === 1 ? new Promise<Response>(() => {}) : Promise.resolve(json({ id: 1, number: 2 }));
  });
  const qc = new QueryClient();
  const run = (branch: string) => startRun(qc, 2, { branch }, startSlot(2, {}, { branch }, EMPTY));
  void run('a');
  await vi.waitFor(() => expect(sent).toHaveLength(1));
  await run('b');
  await run('a');
  expect(sent.map(([b]) => b)).toEqual(['a', 'b', 'a']);
  expect(sent[2]![1]).toBe(sent[0]![1]);
  expect(sent[1]![1]).not.toBe(sent[0]![1]);
});
