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
import { fetchLogPage, keys, LOG_PAGE } from './client';
import { pipelineIdOf } from './resolve';
import { qs } from './client';
import type { LogWindow, Pipeline, PipelinePage } from './types';

const lines = (from: number, n: number) => Array.from({ length: n }, (_, i) => ({ n: from + i, t_s: 0, text: 'x' }));

describe('fetchLogPage', () => {
  it('completes a page the server cut by max_bytes', async () => {
    const asks: { from?: number; lines?: number }[] = [];
    const page = await fetchLogPage(7, 2, undefined, async (_id, q) => {
      asks.push({ from: q.from, lines: q.lines });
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
      { from: 2 * LOG_PAGE + 1, lines: LOG_PAGE },
      { from: 2 * LOG_PAGE + 121, lines: LOG_PAGE - 120 },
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
