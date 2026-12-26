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

import { afterEach, describe, expect, it, vi } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { AnotherUser, get, HttpError, keys, q, withCsrf } from './api/client';
import { sendOnce } from './api/kept';
import { forChange, onSignedOut, setOwner, SIGNED_OUT, signedIn, signedOut, stays } from './signedOut';

afterEach(() => {
  signedIn();
  setOwner(undefined);
  vi.unstubAllGlobals();
});

it('a read leads away, unless a change met the end of the session', async () => {
  expect(stays()).toBe(false);
  let told = 0;
  const off = onSignedOut(() => told++);
  await expect(
    forChange(() => {
      expect(stays()).toBe(true);
      return Promise.reject(new Error('401'));
    }),
  ).rejects.toThrow('401');
  expect([signedOut(), stays(), told]).toEqual([SIGNED_OUT, true, 1]);
  signedIn();
  expect([signedOut(), stays(), told]).toEqual([undefined, false, 2]);
  off();
});

it('a change that went well leaves no trace', async () => {
  await forChange(() => Promise.resolve());
  expect(stays()).toBe(false);
});

describe('another user who signed in', () => {
  const ann = { user: { id: 1, login: 'ann' }, csrf: 'a' };
  const bob = { user: { id: 2, login: 'bob' }, csrf: 'b' };
  const TOLD = /^Now bob is signed in, and this page is of ann: /;
  /** The page of ann; who is signed in by now. */
  const page = (now: object) => {
    const who = vi.fn(async () => new Response(JSON.stringify(now)));
    vi.stubGlobal('fetch', who);
    setOwner(ann.user);
    const qc = new QueryClient();
    qc.setQueryData(keys.whoami, ann);
    return { qc, who };
  };

  it('is sent nothing with the token of theirs', async () => {
    const { qc } = page(bob);
    const send = vi.fn(async (csrf?: string) => {
      if (csrf !== 'b') throw new HttpError(401, 'unauthorized', '');
    });
    await expect(withCsrf(qc, send)).rejects.toThrow(TOLD);
    expect(send.mock.calls).toEqual([['a']]);
    // pressed again, and with a key too
    await expect(withCsrf(qc, send)).rejects.toBeInstanceOf(AnotherUser);
    await expect(sendOnce(qc, 'x/', send)).rejects.toBeInstanceOf(AnotherUser);
    expect(send).toHaveBeenCalledTimes(1);
    expect(signedOut()).toMatch(TOLD);
  });

  it('is asked for no more once the first is back', async () => {
    const { qc } = page({ ...ann, csrf: 'a2' });
    qc.setQueryData(keys.whoami, bob);
    await expect(withCsrf(qc, async () => 1)).rejects.toBeInstanceOf(AnotherUser);
    expect(await withCsrf(qc, async (csrf) => csrf)).toBe('a2');
    expect(signedOut()).toBeUndefined();
  });
});

it('a request with a key does not lead away either', async () => {
  vi.stubGlobal('fetch', async () => new Response('', { status: 401 }));
  const send = () => Promise.reject(new HttpError(401, 'unauthorized', ''));
  await expect(sendOnce(new QueryClient(), 'x/', send)).rejects.toMatchObject({ status: 401 });
  expect(signedOut()).toBe(SIGNED_OUT);
});

it('nothing is sent at once for who signed in after whoami had not told whose the page is', async () => {
  let who = () => new Response('', { status: 502 });
  vi.stubGlobal('fetch', async () => who());
  const qc = new QueryClient();
  await expect(qc.fetchQuery(q.whoami())).rejects.toThrow();
  who = () => new Response(JSON.stringify({ user: { id: 2, login: 'bob' }, csrf: 'b' }));
  await qc.fetchQuery(q.whoami());
  const send = vi.fn(async (csrf?: string) => csrf);
  // what the page asks by itself settles nothing, however often
  for (let i = 0; i < 2; i++) await expect(withCsrf(qc, send, false)).rejects.toBeInstanceOf(AnotherUser);
  await expect(withCsrf(qc, send)).rejects.toThrow('Now bob is signed in. If that is you, try again here.');
  expect(send).not.toHaveBeenCalled();
  expect(await withCsrf(qc, send)).toBe('b');
});

describe('a page with something typed', () => {
  /** What its forms answer a browser that leaves. */
  const page = (unsaved: boolean) => {
    const replace = vi.fn();
    const location = { replace, pathname: '/x', search: '', hash: '' };
    vi.stubGlobal('location', location);
    vi.stubGlobal('window', {
      dispatchEvent: () => !unsaved,
      location,
    });
    const fetch = vi.fn(async (_: string) => new Response('', { status: 401 }));
    vi.stubGlobal('fetch', fetch);
    return { replace, fetch };
  };

  it('is not left for a read, and reads no more but who is signed in', async () => {
    const { replace, fetch } = page(true);
    await expect(get('api/v2/agents')).rejects.toMatchObject({ status: 401 });
    expect(signedOut()).toBe(SIGNED_OUT);
    await expect(get('api/v2/agents')).rejects.toMatchObject({ status: 401 });
    expect(fetch).toHaveBeenCalledTimes(1);
    await expect(get('api/v2/whoami')).rejects.toMatchObject({ status: 401 });
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(replace).not.toHaveBeenCalled();
  });

  it('is left when nothing is', async () => {
    const { replace } = page(false);
    await expect(get('api/v2/agents')).rejects.toMatchObject({ status: 401 });
    expect(replace).toHaveBeenCalledOnce();
    expect(signedOut()).toBeUndefined();
  });
});
