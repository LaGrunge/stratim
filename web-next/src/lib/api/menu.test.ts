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
import { keys } from './client';
import { configQuery, putFirst } from './menu';
import type { PipelineSummary } from './types';

afterEach(() => vi.unstubAllGlobals());

it('puts a pipeline first with the token of the session', async () => {
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { user: { id: 1, login: 'me' }, csrf: 'tok' });
  const fetch = vi.fn(async (_url: string, _init: RequestInit) => new Response('{"moved":3}'));
  vi.stubGlobal('fetch', fetch);
  qc.setQueryData(keys.pipeline(7), {});
  expect(await putFirst(qc, 7)).toBe(3);
  expect(qc.getQueryState(keys.pipeline(7))?.isInvalidated).toBe(true);
  const [url, init] = fetch.mock.calls.at(-1)!;
  expect(url).toMatch(/\/api\/v2\/pipelines\/7\/prioritize$/);
  expect(init).toMatchObject({ method: 'POST', headers: { 'X-CSRF-TOKEN': 'tok' } });
});

it.each([
  ['nothing waits', 409, 0],
  ['refused', 403, 'x'],
])('puts nothing first: %s', async (_, status, want) => {
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { user: { id: 1, login: 'me' }, csrf: 'tok' });
  const body = JSON.stringify({ error: { code: 'c', message: 'x' } });
  vi.stubGlobal('fetch', async () => new Response(body, { status }));
  expect(await putFirst(qc, 7).catch((e: Error) => e.message)).toBe(want);
});

describe('the config', () => {
  const p = (status: string, errors?: { type: string; message: string; field: string }[]) =>
    ({ id: 7, status, errors }) as unknown as PipelineSummary;
  const err = { type: 'linter', message: 'm', field: 'steps' };
  const FILES = [{ name: 'a.yaml', data: '', lines: 0 }];

  it.each<[string, PipelineSummary, PipelineSummary, object[], number]>([
    ['kept once it has ended', p('success'), p('success'), FILES, 1],
    ['read again while it runs', p('running'), p('running'), FILES, 2],
    ['read again when there were no files', p('error'), p('error'), [], 2],
    ['read again as it is no longer created', p('created'), p('pending'), FILES, 2],
    ['read again with the errors after an approval', p('blocked'), p('error', [err]), FILES, 2],
    ['read again with other errors', p('error'), p('error', [err]), FILES, 2],
  ])('is %s', async (_, first, then, files, want) => {
    const qc = new QueryClient();
    const fetch = vi.fn(async () => new Response(JSON.stringify({ pipeline_id: 7, files })));
    vi.stubGlobal('fetch', fetch);
    await qc.fetchQuery(configQuery(first));
    await qc.fetchQuery(configQuery(then));
    expect(fetch).toHaveBeenCalledTimes(want);
  });
});
