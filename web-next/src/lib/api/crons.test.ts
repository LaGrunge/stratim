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
import { HttpError, keys } from './client';
import { cronError, enableCron, runCron } from './cronActions';
import { readCrons } from './crons';

afterEach(() => vi.unstubAllGlobals());

const answers = (...all: Response[]) => {
  const fetch = vi.fn(async (_: string, __?: RequestInit) => all.shift()!);
  vi.stubGlobal('fetch', fetch);
  return fetch;
};
const json = (body: unknown) => new Response(JSON.stringify(body));
const signedIn = () => {
  const qc = new QueryClient();
  qc.setQueryData(keys.whoami, { csrf: 'token' });
  return qc;
};

describe('readCrons', () => {
  it('reads page after page', async () => {
    const page = (n: number) => Array.from({ length: n }, (_, id) => ({ id }));
    const fetch = answers(json(page(50)), json(page(3)));
    expect(await readCrons(2)).toHaveLength(53);
    expect(fetch.mock.calls.map((c) => c[0])).toEqual([
      '/api/repos/2/cron?page=1&perPage=50',
      '/api/repos/2/cron?page=2&perPage=50',
    ]);
  });

  it('has none for who may not push, and fails when the server does', async () => {
    for (const status of [401, 403, 404]) {
      answers(new Response('no', { status }));
      expect(await readCrons(2)).toBeNull();
    }
    answers(new Response('the store does not answer\n', { status: 500 }));
    await expect(readCrons(2)).rejects.toMatchObject({ status: 500, message: 'the store does not answer' });
  });
});

describe('an action', () => {
  it('has the token of the session', async () => {
    const fetch = answers(json({ enabled: false }));
    await enableCron(signedIn(), 2, 7, false);
    expect(fetch).toHaveBeenCalledWith(
      '/api/repos/2/cron/7',
      expect.objectContaining({
        method: 'PATCH',
        body: '{"enabled":false}',
        headers: expect.objectContaining({ 'X-CSRF-TOKEN': 'token' }),
      }),
    );
  });

  it('tells the number of the run, or that nothing runs', async () => {
    answers(json({ number: 4712 }), new Response(null, { status: 204 }));
    const qc = signedIn();
    expect(await runCron(qc, 2, 7)).toBe(4712);
    expect(await runCron(qc, 2, 7)).toBeUndefined();
  });

  it('that failed says why', () => {
    const say = (status: number, message = '') => cronError('turn off', 'o/r', new HttpError(status, '', message));
    expect(say(403)).toBe('To turn it off you need push access to o/r.');
    expect(say(409, 'Cron a: try again')).toBe('Could not turn it off: Cron a: try again.');
    expect(say(500)).toBe('Could not turn it off: the server answered 500.');
    expect(cronError('run', 'o/r', new TypeError('Failed to fetch'))).toContain(
      'Could not reach the server to run it.',
    );
  });
});
