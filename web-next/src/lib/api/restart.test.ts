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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { restartAs as As, restartPipeline as Restart } from './restart';

type Answer = 'none' | 'made' | { status: number; code?: string };

/** A server that gives these answers to the restarts, one after another, and what it was sent. */
function server(...answers: Answer[]) {
  const got: { url: string; key: string; body: unknown }[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (init?.method !== 'POST') return new Response(JSON.stringify({ user: { login: me } }));
    const key = (init.headers as Record<string, string>)['Idempotency-Key']!;
    got.push({ url, key, body: JSON.parse(init.body as string) });
    const answer = answers.shift() ?? 'made';
    if (answer === 'none') throw new TypeError('Failed to fetch');
    if (answer === 'made') return new Response(JSON.stringify({ id: 12, number: 12 }), { status: 201 });
    return new Response(answer.code ? JSON.stringify({ error: { code: answer.code, message: 'no' } }) : 'a proxy', {
      status: answer.status,
      statusText: 'Bad Gateway',
    });
  });
  return got;
}

// of its own pipeline each, as the restarts are kept for all pages
let id = 100;
let me = 'ada';
let restartPipeline: typeof Restart;
let restartAs: typeof As;
let NotKnown: new () => Error;
/** The page is loaded anew: the storage stays. */
async function load() {
  vi.resetModules();
  ({ restartAs, restartPipeline } = await import('./restart'));
  ({ NotKnown } = await import('./kept'));
}
const press = (failedOnly = true) => restartPipeline(new QueryClient(), id, failedOnly);

function storage(): Pick<Storage, 'getItem' | 'setItem'> {
  const kept = new Map<string, string>();
  return { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => void kept.set(k, v) };
}

beforeEach(async () => {
  me = 'ada';
  vi.stubGlobal('sessionStorage', storage());
  await load();
});

afterEach(() => {
  id++;
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('a restart that got no answer', () => {
  it.each<[string, Answer]>([
    ['no connection', 'none'],
    ['a proxy', { status: 502 }],
    ['the server does not know', { status: 504, code: 'timeout' }],
  ])('is sent again as it was: %s', async (_, lost) => {
    const got = server(lost, lost, 'made', 'made');
    for (let i = 0; i < 2; i++) {
      await expect(press()).rejects.toBeInstanceOf(NotKnown);
    }
    expect((await press()).id).toBe(12);
    expect(new Set(got.map((g) => g.key)).size).toBe(1);
    expect(got[2]).toEqual(got[0]);
    // it came: the next one is another
    await press();
    expect(got[3]!.key).not.toBe(got[0]!.key);
  });

  it('is another one after a refusal', async () => {
    const got = server('none', { status: 409, code: 'conflict' }, 'made');
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    await expect(press()).rejects.toMatchObject({ status: 409 });
    await press();
    expect(got[1]!.key).toBe(got[0]!.key);
    expect(got[2]!.key).not.toBe(got[0]!.key);
  });

  it.each([
    [429, 'overloaded'],
    [503, 'unavailable'],
    [500, 'internal'],
  ])('stays unknown after a refusal that may come before the key is looked at: %i', async (status, code) => {
    const got = server('none', { status, code }, 'made');
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    await press();
    expect(got[2]!.key).toBe(got[0]!.key);
  });

  it('is forgotten when the server forgets its key', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    const got = server('none', 'made');
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    vi.setSystemTime(Date.now() + 3_600_000);
    await press();
    expect(got[1]!.key).not.toBe(got[0]!.key);
  });

  it('is not that of another choice, and stays when that one is refused', async () => {
    const got = server('none', { status: 403, code: 'forbidden' }, 'made');
    await expect(press(true)).rejects.toBeInstanceOf(NotKnown);
    await expect(press(false)).rejects.toMatchObject({ status: 403 });
    expect(got[1]!.key).not.toBe(got[0]!.key);
    await press(true);
    expect(got[2]).toEqual(got[0]);
  });
});

describe('kept over a reload', () => {
  it('it is the same restart, also after signing in again', async () => {
    const got = server('none', 'made', 'made');
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    await load();
    await press();
    expect(got[1]).toEqual(got[0]);
    await load();
    await press();
    expect(got[2]!.key).not.toBe(got[0]!.key);
  });

  it('but not that of another login, nor one past its hour', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    const got = server('none', 'none', 'made');
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    me = 'bob';
    await load();
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    vi.setSystemTime(Date.now() + 3_600_000);
    await load();
    await press();
    expect(new Set(got.map((g) => g.key)).size).toBe(3);
  });

  it.each<[string, unknown]>([
    ['none', undefined],
    [
      'refused',
      {
        getItem: () => {
          throw new Error('denied');
        },
        setItem: () => {
          throw new Error('denied');
        },
      },
    ],
    ['of something else', { getItem: () => '{"a":1}', setItem: () => {} }],
    ['broken', { getItem: () => '{', setItem: () => {} }],
  ])('a storage that is no use does not keep it from restarting: %s', async (_, broken) => {
    vi.stubGlobal('sessionStorage', broken);
    await load();
    const got = server('none', 'made');
    await expect(press()).rejects.toBeInstanceOf(NotKnown);
    expect((await press()).id).toBe(12);
    expect(got[1]!.key).toBe(got[0]!.key);
  });
});

it.each([
  [403, 'forbidden'],
  [500, 'internal'],
  [503, 'unavailable'],
])('a restart the server refuses at once is known not to be made: %i', async (status, code) => {
  const got = server({ status, code }, 'made');
  await expect(press()).rejects.toMatchObject({ status });
  await press();
  expect(got[1]!.key).not.toBe(got[0]!.key);
});

it.each([['first'], ['last']])(
  'pressed on another page before the answer came, it is the same restart: the lost one %s',
  async (order) => {
    const got: { key: string; end: (made: boolean) => void }[] = [];
    vi.stubGlobal('fetch', async (_: string, init?: RequestInit) => {
      if (init?.method !== 'POST') return new Response('{}');
      const made = await new Promise<boolean>((end) =>
        got.push({ key: (init.headers as Record<string, string>)['Idempotency-Key']!, end }),
      );
      if (!made) throw new TypeError('Failed to fetch');
      return new Response('{"id":12}', { status: 201 });
    });
    const presses = [press(), press()];
    await vi.waitFor(() => expect(got).toHaveLength(2));
    const lost = order === 'first' ? 0 : 1;
    got[0]!.end(lost !== 0);
    await Promise.allSettled([presses[0]]);
    got[1]!.end(lost !== 1);
    await expect(presses[lost]).rejects.toBeInstanceOf(NotKnown);
    await presses[1 - lost];
    for (let i = 2; i < 4; i++) {
      const next = press();
      await vi.waitFor(() => expect(got).toHaveLength(i + 1));
      got[i]!.end(true);
      await next;
    }
    expect(got[2]!.key).toBe(got[0]!.key);
    expect(got[3]!.key).not.toBe(got[0]!.key);
  },
);

describe('a restart by a plan', () => {
  const by = (plan?: string) => restartAs(new QueryClient(), id, 'failed', plan);

  it('names the plan that was looked at, one from the start none', async () => {
    const got = server();
    await by('p1');
    await by();
    await restartAs(new QueryClient(), id, 'start');
    await restartAs(new QueryClient(), id, 'all');
    expect(got.map((g) => g.body)).toEqual([
      { failed_only: true, plan_key: 'p1' },
      { failed_only: true },
      { failed_only: true, from_start: true },
      { failed_only: false },
    ]);
  });

  it('without an answer is sent again with its plan, though there is another by now, also after a reload', async () => {
    const got = server('none', 'none', 'made');
    await expect(by('p1')).rejects.toBeInstanceOf(NotKnown);
    await expect(by('p2')).rejects.toBeInstanceOf(NotKnown);
    await load();
    await press();
    expect(got[1]).toEqual(got[0]);
    expect(got[2]).toEqual(got[0]);
  });

  it('refused for a plan that changed is another one with the plan of now', async () => {
    const got = server({ status: 409, code: 'conflict' }, 'made');
    await expect(by('p1')).rejects.toMatchObject({ status: 409 });
    await by('p2');
    expect(got[1]!.key).not.toBe(got[0]!.key);
    expect(got[1]!.body).toEqual({ failed_only: true, plan_key: 'p2' });
  });
});
