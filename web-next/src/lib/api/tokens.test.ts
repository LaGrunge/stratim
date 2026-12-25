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
import { AnotherUser, cliPage, cliPort, decline, signIn } from './cliLogin';
import { logins, whoIsIn } from './logins';
import { keys } from './client';
import { tokensQ } from './tokenList';
import { makeToken, ownToken, renewToken, ValueLost } from './tokens';
import type { BotToken } from './types';

const SECRET = 'the-value-itself';
let calls: { url: string; init: RequestInit }[] = [];
type Answers = (url: string, init: RequestInit) => Response | Error;
let answers: Answers;
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const token = (id: number, name = 'bot') => ({ id, name, scopes: ['read'], repo_ids: [2] }) as BotToken;
const draft = { name: ' bot ', scopes: ['read'], repos: [{ id: 2, name: 'a/b' }], days: 30 };

function client() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(keys.whoami, { user: { id: 1, login: 'me' }, csrf: 'c' } as never);
  return qc;
}
beforeEach(() => {
  calls = [];
  vi.stubGlobal('fetch', (url: string, init: RequestInit = {}) => {
    calls.push({ url: String(url), init });
    const a = answers(String(url), init);
    return a instanceof Error ? Promise.reject(a) : Promise.resolve(a);
  });
});
afterEach(() => vi.unstubAllGlobals());

/** Nothing the client keeps has the value. */
const kept = (qc: QueryClient) =>
  JSON.stringify([
    qc
      .getQueryCache()
      .getAll()
      .map((x) => x.state),
    qc
      .getMutationCache()
      .getAll()
      .map((x) => x.state),
  ]);

describe('a new token', () => {
  it('is asked for as typed, and its value is given back alone', async () => {
    const qc = client();
    answers = () => json({ ...token(1), token: SECRET }, 201);
    expect((await makeToken(qc, draft)).token).toBe(SECRET);
    expect(JSON.parse(String(calls[0]!.init.body))).toEqual({
      name: 'bot',
      scopes: ['read'],
      repo_ids: [2],
      expires_in_days: 30,
    });
    expect(kept(qc)).not.toContain(SECRET);
  });

  const lost = (list: () => Response) =>
    (answers = (_, { method }) => (method === 'POST' ? new TypeError('lost') : list()));
  const failed = (p: Promise<unknown>) => p.then(() => undefined).catch((e: unknown) => e as Error);

  it('whose answer was lost is looked for in the list', async () => {
    const qc = client();
    qc.setQueryData(tokensQ().queryKey, [token(1)]);
    lost(() => json({ items: [token(2), token(1)] }));
    const e = await failed(makeToken(qc, draft));
    expect(e).toBeInstanceOf(ValueLost);
    expect((e as ValueLost).made.id).toBe(2);
    qc.setQueryData(tokensQ().queryKey, [token(2), token(1)]);
    await expect(makeToken(qc, draft)).rejects.toThrow('not in the list');
  });

  it('is not told to be made when nothing tells the old ones from it', async () => {
    lost(() => json({ items: [token(1)] }));
    const e = await failed(makeToken(client(), draft));
    expect(e).not.toBeInstanceOf(ValueLost);
    expect(e!.message).toMatch(/^It is not known whether it was made/);
    lost(() => json({}, 500));
    expect((await failed(makeToken(client(), draft)))!.message).toMatch(/^It is not known/);
    // none of the name: it was not
    lost(() => json({ items: [token(1, 'another')] }));
    expect((await failed(makeToken(client(), draft)))!.message).toContain('not in the list');
  });

  it('in place of another is the one that names, and is to be renewed itself', async () => {
    const qc = client();
    // of the same name and as new to the list, but not in its place
    lost(() => json({ items: [token(4), { ...token(3), prefix: 'stb_new' }, { ...token(1), renewed_by: 3 }] }));
    const e = await failed(renewToken(qc, token(1), 30));
    expect((e as ValueLost).made.id).toBe(3);
    expect(e!.message).toContain('stb_new…');
    expect(e!.message).toContain('Renew it');
    expect(e!.message).not.toMatch(/revoke/i);
    lost(() => json({ items: [token(4), token(1)] }));
    expect((await failed(renewToken(qc, token(1), 30)))!.message).toContain('not in the list');
  });
});

describe('the login of the CLI', () => {
  it('takes a port, and nothing that would lead elsewhere', () => {
    expect(cliPort('10000')).toBe(10000);
    for (const bad of [undefined, '', '0', '65536', '-1', '80@evil.example', '80/x', '1e3', ' 80', '123456', '8.0'])
      expect(cliPort(bad), String(bad)).toBeUndefined();
  });

  it('gives the token to that port of this computer', async () => {
    const qc = client();
    answers = (url) =>
      url.startsWith('http://localhost:')
        ? json({ ok: 'true' })
        : url.endsWith('whoami')
          ? json({ user: { id: 1, login: 'me' }, csrf: 'c' })
          : new Response(SECRET);
    expect(await signIn(qc, 12345, 1)).toBe(true);
    const last = calls.at(-1)!;
    expect(last.url).toBe('http://localhost:12345/token');
    expect(last.init).toMatchObject({ method: 'POST', credentials: 'omit', redirect: 'error' });
    expect(JSON.parse(String(last.init.body))).toEqual({ token: SECRET });
    expect(kept(qc)).not.toContain(SECRET);
    expect(calls.map((c) => c.url).join()).not.toContain(SECRET);
  });

  it('tells a CLI that did not take it, or is away', async () => {
    let cli: Response | Error = json({ ok: 'false' });
    answers = (url) =>
      url.startsWith('http://localhost:')
        ? cli
        : url.endsWith('whoami')
          ? json({ user: { id: 1, login: 'me' }, csrf: 'c' })
          : new Response(SECRET);
    expect(await signIn(client(), 12345, 1)).toBe(false);
    cli = new TypeError('refused');
    expect(await signIn(client(), 12345, 1)).toBe(false);
  });

  it('sends nothing of another user than the one who was asked', async () => {
    const who = (id: number, csrf: string) => json({ user: { id, login: 'x' }, csrf });
    answers = (url) => (url.endsWith('whoami') ? who(2, 'c') : new Response(SECRET));
    await expect(signIn(client(), 12345, 1)).rejects.toBeInstanceOf(AnotherUser);
    expect(calls).toHaveLength(1);
    await expect(signIn(client(), 12345, undefined)).rejects.toBeInstanceOf(AnotherUser);
    // signed in between the two reads: the token of the second is let go of
    let reads = 0;
    answers = (url, { headers }) =>
      url.endsWith('whoami')
        ? who(++reads, 'c' + reads)
        : (headers as Record<string, string>)['X-CSRF-TOKEN'] === 'c2'
          ? new Response(SECRET)
          : new Response('', { status: 401 });
    await expect(signIn(client(), 12345, 1)).rejects.toBeInstanceOf(AnotherUser);
    expect(reads).toBe(2);
    expect(calls.some((c) => c.url.startsWith('http://localhost'))).toBe(false);
  });

  it('declines with no token, and asks the server for none', async () => {
    answers = () => json({ ok: 'false' });
    await decline(12345);
    expect(calls).toHaveLength(1);
    expect(JSON.parse(String(calls[0]!.init.body))).toEqual({ token: '' });
  });

  it('sends nothing for nobody', async () => {
    answers = () => json({ error: { code: 'unauthorized', message: 'sign in' } }, 401);
    expect(await whoIsIn()).toBeNull();
    await expect(signIn(client(), 12345, 1)).rejects.toMatchObject({ status: 401 });
    expect(calls.every((c) => c.url.endsWith('whoami'))).toBe(true);
  });

  it('takes the 401 of a proxy for no answer of the server', async () => {
    for (const body of ['<h1>Unauthorized</h1>', '{}']) {
      answers = () => new Response(body, { status: 401 });
      await expect(whoIsIn()).rejects.toMatchObject({ status: 401 });
    }
  });

  it('leads each login back to the page with its port', async () => {
    answers = () =>
      json([
        { id: 1, type: 'github', url: 'https://github.com' },
        { id: 2, type: 'bitbucket', url: '' },
        { id: 3, type: 'bitbucket-dc', url: 'x' },
      ]);
    const [first, ...others] = await logins(cliPage(12345));
    expect(first).toMatchObject({ id: 1, name: 'github.com' });
    expect(others.map((l) => l.name)).toEqual(['Bitbucket', 'Bitbucket Data Center']);
    const to = new URL(first!.url, 'http://ci.example');
    expect(to.pathname).toBe('/authorize');
    expect(to.searchParams.get('return_to')).toBe('/cli/auth?port=12345');
  });
});

it('the own token is text, and a refusal tells its status', async () => {
  answers = () => new Response(SECRET + '\n');
  expect(await ownToken(client())).toBe(SECRET);
  answers = () => new Response('<html>', { status: 500 });
  await expect(ownToken(client())).rejects.toMatchObject({ status: 500 });
});
