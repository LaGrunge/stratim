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
import { api, cancelPipeline, keys, postHeaders } from './client';
import { LOG_PAGE, fetchLogPage } from './logs';
import { restartPipeline } from './restart';
import { pipelineIdOf } from './resolve';
import { qs } from './client';
import type { LogWindow, Pipeline, PipelinePage } from './types';

const lines = (from: number, n: number) => Array.from({ length: n }, (_, i) => ({ n: from + i, t_s: 0, text: 'x' }));

describe('fetchLogPage', () => {
  it('completes a page the server cut by max_bytes', async () => {
    const asks: { from?: number; lines?: number; styles?: 1 }[] = [];
    const page = await fetchLogPage(7, 2, undefined, async (_id, q) => {
      asks.push({ from: q.from, lines: q.lines, styles: q.styles });
      const n = asks.length === 1 ? 120 : q.lines!;
      const w: LogWindow = {
        step_id: 7,
        step_status: 'success',
        lines: lines(q.from!, n),
        eof: false,
        untrusted: true,
      };
      if (asks.length === 1) Object.assign(w, { stopped_by: 'max_bytes', next_from: q.from! + n });
      return w;
    });
    expect(asks).toEqual([
      { from: 2 * LOG_PAGE + 1, lines: LOG_PAGE, styles: 1 },
      { from: 2 * LOG_PAGE + 121, lines: LOG_PAGE - 120, styles: 1 },
    ]);
    expect(page.lines).toHaveLength(LOG_PAGE);
    expect(page.lines.at(-1)!.n).toBe(3 * LOG_PAGE);
  });

  it('stops at the end of the log', async () => {
    let asks = 0;
    const page = await fetchLogPage(7, 0, undefined, async () => {
      asks++;
      return { step_id: 7, step_status: 'success', lines: lines(1, 30), eof: true, untrusted: true };
    });
    expect(asks).toBe(1);
    expect(page.lines).toHaveLength(30);
  });
});

describe('qs', () => {
  it('repeats the parameters of a list and leaves out empty ones', () => {
    expect(qs({ repo: ['a/b', 'c/d'], status: [], branch: '', author: undefined, limit: 40 })).toBe(
      '?repo=a%2Fb&repo=c%2Fd&limit=40',
    );
  });
});

describe('pipelineIdOf', () => {
  const item = (id: number, number: number, repo = 'o/r') => ({ id, number, repo }) as Pipeline;
  const page = (items: Pipeline[]): PipelinePage => ({ items, event_id: 1 });
  afterEach(() => vi.unstubAllGlobals());

  it('finds the number in a cached list without a request', async () => {
    const qc = new QueryClient();
    qc.setQueryData(keys.pipelines({ repo: ['o/r', 'o/x'] }), {
      pages: [page([item(8, 45, 'o/x'), item(9, 45)])],
      pageParams: [''],
    });
    const fetch = vi.fn();
    vi.stubGlobal('fetch', fetch);
    expect(await pipelineIdOf(qc, 'o/r', 45)).toBe(9);
    expect(fetch).not.toHaveBeenCalled();
  });

  it('else asks the list for that repository and number only, once', async () => {
    const qc = new QueryClient();
    const fetch = vi.fn(async (_url: string) => new Response(JSON.stringify(page([item(3, 12)]))));
    vi.stubGlobal('fetch', fetch);
    expect(await pipelineIdOf(qc, 'o/r', 12)).toBe(3);
    expect(await pipelineIdOf(qc, 'o/r', 12)).toBe(3);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch.mock.calls[0]![0]).toBe('/api/v2/pipelines?repo=o%2Fr&number=12');
  });

  it('is undefined for a number the repository does not have', async () => {
    const qc = new QueryClient();
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify(page([]))));
    expect(await pipelineIdOf(qc, 'o/r', 99999)).toBeUndefined();
  });
});

describe('restart and cancel: the CSRF header', () => {
  afterEach(() => vi.unstubAllGlobals());
  const summary = { id: 12, number: 46, repo: 'o/r', workflows: [], event_id: 1 };

  /** A server: whoami answers `who` (or 401), every POST the summary. */
  function server(who: object | undefined) {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push({ url, init });
      if (url.endsWith('/whoami'))
        return who
          ? new Response(JSON.stringify(who))
          : new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'no' } }), { status: 401 });
      return new Response(JSON.stringify(summary), { status: init?.method === 'POST' ? 201 : 200 });
    });
    return calls;
  }
  const headers = (c: { init?: RequestInit }) => c.init!.headers as Record<string, string>;

  it('reads whoami once, right before the first POST, and sends its csrf', async () => {
    const calls = server({ user: { id: 1, login: 'me' }, csrf: 'tok' });
    const qc = new QueryClient();
    expect(calls).toHaveLength(0);
    expect((await restartPipeline(qc, 9, true)).id).toBe(12);
    await cancelPipeline(qc, 9);
    expect(calls.map((c) => c.url)).toEqual([
      '/api/v2/whoami',
      '/api/v2/pipelines/9/restart',
      '/api/v2/pipelines/9/cancel',
    ]);
    expect(headers(calls[1]!)['X-CSRF-TOKEN']).toBe('tok');
    expect(headers(calls[2]!)['X-CSRF-TOKEN']).toBe('tok');
    expect(JSON.parse(calls[1]!.init!.body as string)).toEqual({ failed_only: true });
  });

  it('sends a new Idempotency-Key with each restart, none with a cancel', async () => {
    const calls = server({ user: { id: 1, login: 'me' } });
    const qc = new QueryClient();
    await restartPipeline(qc, 9, false);
    await restartPipeline(qc, 9, false);
    await cancelPipeline(qc, 9);
    const [a, b, c] = calls.filter((x) => x.init?.method === 'POST').map(headers);
    expect(a!['Idempotency-Key']).toBeTruthy();
    expect(a!['Idempotency-Key']).not.toBe(b!['Idempotency-Key']);
    expect(c!['Idempotency-Key']).toBeUndefined();
  });

  it('sends no CSRF header for a token (whoami without csrf) or when whoami fails', async () => {
    for (const who of [{ user: { id: 1, login: 'bot' } }, undefined]) {
      const calls = server(who);
      await cancelPipeline(new QueryClient(), 9);
      const post = calls.find((c) => c.init?.method === 'POST')!;
      expect(headers(post)['X-CSRF-TOKEN']).toBeUndefined();
      vi.unstubAllGlobals();
    }
  });

  it('throws the API error of a refused action', async () => {
    vi.stubGlobal('fetch', async (url: string) =>
      url.endsWith('/whoami')
        ? new Response('{}')
        : new Response(JSON.stringify({ error: { code: 'forbidden', message: 'restarting needs push access' } }), {
            status: 403,
          }),
    );
    await expect(restartPipeline(new QueryClient(), 9, true)).rejects.toMatchObject({ status: 403, code: 'forbidden' });
  });

  /** A server whose session token changed: a POST with any csrf but the current one is a 401, without a body. */
  function renewed(tokens: string[]) {
    const calls: { url: string; init?: RequestInit }[] = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push({ url, init });
      if (url.endsWith('/whoami')) {
        const csrf = tokens.shift() ?? 'new';
        return new Response(JSON.stringify({ user: { id: 1, login: 'me' }, csrf }));
      }
      if ((init!.headers as Record<string, string>)['X-CSRF-TOKEN'] !== 'new')
        return new Response(null, { status: 401 });
      return new Response(JSON.stringify(summary), { status: 201 });
    });
    return calls;
  }

  it('reads whoami again on a 401 and sends the POST once more with the new token and the same key', async () => {
    const calls = renewed(['old', 'new']);
    const qc = new QueryClient();
    expect((await restartPipeline(qc, 9, true)).id).toBe(12);
    expect(calls.map((c) => c.url)).toEqual([
      '/api/v2/whoami',
      '/api/v2/pipelines/9/restart',
      '/api/v2/whoami',
      '/api/v2/pipelines/9/restart',
    ]);
    const [a, b] = calls.filter((x) => x.init?.method === 'POST').map(headers);
    expect(a!['X-CSRF-TOKEN']).toBe('old');
    expect(b!['X-CSRF-TOKEN']).toBe('new');
    expect(b!['Idempotency-Key']).toBe(a!['Idempotency-Key']);
    // the cache holds the new token: the next POST reads no whoami
    await cancelPipeline(qc, 9);
    expect(calls.slice(4).map((c) => c.url)).toEqual(['/api/v2/pipelines/9/cancel']);
  });

  it('retries a 401 once, and not when whoami gives the same token', async () => {
    const calls = renewed(['old', 'old']);
    await expect(cancelPipeline(new QueryClient(), 9)).rejects.toMatchObject({ status: 401 });
    expect(calls.filter((c) => c.init?.method === 'POST')).toHaveLength(1);
    expect(calls.filter((c) => c.url.endsWith('/whoami'))).toHaveLength(2);
  });

  it('does not retry a 403', async () => {
    const calls: string[] = [];
    vi.stubGlobal('fetch', async (url: string) => {
      calls.push(url);
      return url.endsWith('/whoami')
        ? new Response(JSON.stringify({ csrf: 't' }))
        : new Response(JSON.stringify({ error: { code: 'forbidden', message: 'no' } }), { status: 403 });
    });
    await expect(cancelPipeline(new QueryClient(), 9)).rejects.toMatchObject({ status: 403 });
    expect(calls).toEqual(['/api/v2/whoami', '/api/v2/pipelines/9/cancel']);
  });

  it('postHeaders: csrf and key only when there are some', () => {
    expect(postHeaders(undefined)).toEqual({ Accept: 'application/json', 'Content-Type': 'application/json' });
    expect(postHeaders('t', 'k')).toMatchObject({ 'X-CSRF-TOKEN': 't', 'Idempotency-Key': 'k' });
  });
});

describe('the event an answer is as of', () => {
  afterEach(() => vi.unstubAllGlobals());
  const answers = (body: unknown, headers: Record<string, string> = {}) =>
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(body), { headers })));

  it('is the header’s: the body of one that did not change is that kept from before', async () => {
    answers({ items: [], counts: {}, event_id: 10 }, { 'X-Stratim-Event-ID': '12' });
    expect((await api.pulls({ repo: [] })).event_id).toBe(12);
    expect((await api.heads({})).event_id).toBe(12);
    expect((await api.pull('o/r', 1)).event_id).toBe(12);
    expect((await api.pipelines({ repo: [] })).event_id).toBe(12);
  });

  it('is the body’s when there is none, and is put in no other answer', async () => {
    answers({ items: [], counts: {}, event_id: 10 });
    expect((await api.pulls({ repo: [] })).event_id).toBe(10);
    answers({ items: [] }, { 'X-Stratim-Event-ID': '12' });
    expect(await api.pulls({ repo: [] })).toEqual({ items: [] });
  });
});
