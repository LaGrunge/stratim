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
import { configQuery, putFirst } from './menu';

afterEach(() => vi.unstubAllGlobals());

it('puts a pipeline first with the token of the session', async () => {
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { user: { id: 1, login: 'me' }, csrf: 'tok' });
  const fetch = vi.fn(async (_url: string, _init: RequestInit) => new Response('{"moved":3}'));
  vi.stubGlobal('fetch', fetch);
  expect(await putFirst(qc, 7)).toBe(3);
  const [url, init] = fetch.mock.calls.at(-1)!;
  expect(url).toMatch(/\/api\/v2\/pipelines\/7\/prioritize$/);
  expect(init).toMatchObject({ method: 'POST', headers: { 'X-CSRF-TOKEN': 'tok' } });
});

it('reads the config of a pipeline once', async () => {
  const qc = new QueryClient();
  const fetch = vi.fn(async () => new Response('{"pipeline_id":7,"files":[]}'));
  vi.stubGlobal('fetch', fetch);
  await qc.fetchQuery(configQuery(7));
  expect((await qc.fetchQuery(configQuery(7))).files).toEqual([]);
  expect(fetch).toHaveBeenCalledTimes(1);
});
