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

import { describe, expect, it } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { fetchLogPage, keys, LOG_PAGE } from './client';
import { pipelineIdOf } from './resolve';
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

describe('pipelineIdOf', () => {
  const item = (id: number, number: number) => ({ id, number }) as Pipeline;
  const pageOf = (items: Pipeline[], next?: string): PipelinePage => ({ items, next_cursor: next, event_id: 1 });

  it('finds the number in the cached list without a request', async () => {
    const qc = new QueryClient();
    qc.setQueryData(keys.pipelines('o/r'), pageOf([item(9, 45)]));
    const no = () => Promise.reject(new Error('no request'));
    expect(await pipelineIdOf(qc, 'o/r', 45, { fresh: no, next: no })).toBe(9);
  });

  it('follows the pages, a few at most', async () => {
    const qc = new QueryClient();
    const fresh = async () => pageOf([item(9, 45)], 'c1');
    let asked = 0;
    const next = async (cursor: string) => {
      asked++;
      return cursor === 'c1' ? pageOf([item(3, 12)], 'c2') : pageOf([item(1, 1)], 'c' + (asked + 1));
    };
    expect(await pipelineIdOf(qc, 'o/r', 12, { fresh, next })).toBe(3);
    asked = 0;
    expect(await pipelineIdOf(qc, 'o/r', 99999, { fresh, next })).toBeUndefined();
    expect(asked).toBe(5);
  });
});
