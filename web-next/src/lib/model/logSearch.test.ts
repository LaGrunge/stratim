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
import type { LogWindow } from '../api/types';
import {
  countOf,
  ERROR_REGEX,
  findMatch,
  foundLines,
  matcher,
  MAX_SEARCH_LINES,
  UP_CHUNK,
  windowFilter,
  withCount,
  type FetchWindow,
} from './logSearch';
import { WINDOW_MAX_BYTES, WINDOW_MAX_LINES, WINDOW_MIN_BYTES } from '../api/logs';

/** A log of `count` lines; `hits` match. The server scans at most `scan` lines an ask (then: timeout). */
function fakeLog(count: number, hits: number[], scan = 1_000_000) {
  const asks: { from: number; lines: number; max_bytes?: number }[] = [];
  const fetch: FetchWindow = async (_id, q) => {
    const from = q.from ?? 1;
    const want = q.lines ?? 100;
    asks.push({ from, lines: want, max_bytes: q.max_bytes });
    const out: LogWindow = { step_id: 1, step_status: 'success', lines: [], eof: false, untrusted: true };
    let n = from;
    for (let scanned = 0; n <= count && out.lines.length < want; n++, scanned++) {
      if (scanned >= scan) {
        out.stopped_by = 'timeout';
        out.next_from = n;
        return out;
      }
      if (hits.includes(n)) out.lines.push({ n, t_s: 0, text: 'error ' + n, match: true });
    }
    if (n > count) out.eof = true;
    else out.next_from = n;
    return out;
  };
  return { fetch, asks };
}

const q = { kind: 'text', text: 'error' } as const;

describe('foundLines', () => {
  it('counts what matches in a range', async () => {
    const log = fakeLog(100_000, [10, 11, 70_000], 60_000);
    const found = await foundLines(log.fetch, 1, q, 100_000);
    expect(found).toEqual({ lines: [10, 11, 70_000], of: 100_000 });
    expect([countOf(found, 1, 9), countOf(found, 10, 10), countOf(found, 11, 70_000), countOf(found, 5, 4)]).toEqual([
      0, 1, 2, 0,
    ]);
  });

  it('stops after some asks and tells where', async () => {
    const many = fakeLog(
      9000,
      Array.from({ length: 9000 }, (_, i) => i + 1),
    );
    const found = await foundLines(many.fetch, 1, q, 9000);
    expect(found.lines).toHaveLength(2000);
    expect(found.to).toBe(2000);
    expect(many.asks).toHaveLength(4);
  });

  it('goes on in the lines that came since', async () => {
    // a line came between the size told and the search
    const was = await foundLines(fakeLog(101, [10, 101]).fetch, 1, q, 100);
    const grown = fakeLog(300, [10, 101, 250]);
    const found = await foundLines(grown.fetch, 1, q, 300, was);
    expect(found).toEqual({ lines: [10, 101, 250], of: 300 });
    expect(grown.asks.map((a) => a.from)).toEqual([102]);
    expect(await foundLines(fakeLog(50, [10]).fetch, 1, q, 50, was), 'another log').toEqual({ lines: [10], of: 50 });
  });
});

it.each([
  [
    'the place and the count',
    { text: 'match at line 11', at: 11 },
    [10, 11, 12],
    undefined,
    'match at line 11 · 2 of 3',
  ],
  ['one beyond what was counted', { text: 'at 90', at: 90 }, [10, 11], 80, 'at 90 · 2+'],
  ['one within it', { text: 'at 11', at: 11 }, [10, 11], 80, 'at 11 · 2 of 2+'],
  [
    'none that way',
    { text: 'no match above', way: 'above' as const },
    [10, 11, 12],
    undefined,
    '3 matches, none above',
  ],
  ['the only one is not that way', { text: 'x', way: 'below' as const }, [10], undefined, '1 match, none below'],
  ['none at all', { text: 'no match below', way: 'below' as const }, [], undefined, 'no match below'],
  ['another thing', { text: 'searching…' }, [10], undefined, 'searching…'],
])('the note tells %s', (_, note, lines, to, want) => {
  expect(withCount(note, { lines, to, of: 100 })).toBe(want);
  expect(withCount(note, undefined)).toBe(note.text);
});

describe('findMatch', () => {
  it('finds the next match below, going on where the server stopped', async () => {
    const log = fakeLog(100_000, [10, 70_000], 25_000);
    expect(await findMatch(log.fetch, 1, q, 10, 1)).toEqual({ line: 70_000 });
    expect(log.asks.map((a) => a.from)).toEqual([11, 25_011, 50_011]);
  });

  it('is undefined with no match below', async () => {
    expect(await findMatch(fakeLog(500, [3]).fetch, 1, q, 3, 1)).toEqual({});
  });

  it('finds the nearest match above, in the chunk above', async () => {
    const log = fakeLog(100_000, [5, 900, 905, 50_000, 60_000]);
    expect(await findMatch(log.fetch, 1, q, 60_000, -1)).toEqual({ line: 50_000 });
    expect(await findMatch(log.fetch, 1, q, 905, -1)).toEqual({ line: 900 });
  });

  it('reads chunks further up until a match', async () => {
    const log = fakeLog(100_000, [7]);
    expect(await findMatch(log.fetch, 1, q, 3 * UP_CHUNK + 50, -1)).toEqual({ line: 7 });
    expect(await findMatch(log.fetch, 1, q, 7, -1)).toEqual({});
  });

  it('says when it gave up before the log ended', async () => {
    const down = fakeLog(10_000_000, [9_999_999], 1000);
    expect(await findMatch(down.fetch, 1, q, 1, 1)).toEqual({ gaveUp: true, reached: 40_001 });
    const up = fakeLog(10_000_000, [1]);
    expect(await findMatch(up.fetch, 1, q, 9_000_000, -1)).toEqual({
      gaveUp: true,
      reached: 9_000_000 - MAX_SEARCH_LINES.up,
    });
  });

  it('goes through MAX_SEARCH_LINES lines at most, down or up, then goes on from there', async () => {
    // the server reads 250 000 lines an ask: 20 asks reach the cap down
    const down = fakeLog(10_000_000, [9_000_000], 250_000);
    const first = await findMatch(down.fetch, 1, q, 100, 1);
    expect(first).toEqual({ gaveUp: true, reached: 100 + MAX_SEARCH_LINES.down });
    expect(down.asks).toHaveLength(MAX_SEARCH_LINES.down / 250_000);
    // a search again goes on from where it stopped, and finds it
    expect(await findMatch(down.fetch, 1, q, first.reached!, 1)).toEqual({ line: 9_000_000 });
    expect(down.asks[20]!.from).toBe(first.reached! + 1);

    const up = fakeLog(10_000_000, [1]);
    expect(await findMatch(up.fetch, 1, q, 5_000_000, -1)).toEqual({
      gaveUp: true,
      reached: 5_000_000 - MAX_SEARCH_LINES.up,
    });
    expect(up.asks).toHaveLength(MAX_SEARCH_LINES.up / UP_CHUNK);
    expect(Math.min(...up.asks.map((a) => a.from))).toBe(5_000_000 - MAX_SEARCH_LINES.up);
  });

  it('asks within the bounds of the server', async () => {
    const log = fakeLog(1_000_000, [3, 999_000], 30_000);
    await findMatch(log.fetch, 1, q, 10, 1);
    await findMatch(log.fetch, 1, q, 900_000, -1);
    expect(log.asks.length).toBeGreaterThan(0);
    for (const a of log.asks) {
      expect(a.lines).toBeLessThanOrEqual(WINDOW_MAX_LINES);
      expect(a.max_bytes).toBeGreaterThanOrEqual(WINDOW_MIN_BYTES);
      expect(a.max_bytes).toBeLessThanOrEqual(WINDOW_MAX_BYTES);
    }
  });

  it('stops when its signal is aborted: no ask after it, and the one under way is told', async () => {
    const ctl = new AbortController();
    const signals: (AbortSignal | undefined)[] = [];
    let asks = 0;
    const slow: FetchWindow = async (_id, q, signal) => {
      asks++;
      signals.push(signal);
      if (asks === 2) ctl.abort();
      return { step_id: 1, step_status: 'success', lines: [], eof: false, untrusted: true, next_from: q.from! + 1000 };
    };
    await expect(findMatch(slow, 1, q, 1, 1, ctl.signal)).rejects.toThrow();
    expect(asks).toBe(2);
    expect(signals.every((s) => s === ctl.signal)).toBe(true);

    asks = 0;
    const gone = new AbortController();
    gone.abort();
    await expect(findMatch(slow, 1, q, 5_000, -1, gone.signal)).rejects.toThrow();
    expect(asks).toBe(0);
  });

  it('passes the server errors on (an invalid regex is a 400)', async () => {
    const fail: FetchWindow = async () => {
      throw new Error('regex: error parsing regexp: missing closing )');
    };
    await expect(findMatch(fail, 1, { kind: 'regex', text: '(a' }, 1, 1)).rejects.toThrow(/missing closing/);
  });
});

describe('windowFilter and matcher', () => {
  it('asks grep for text (any case), regex as written, and the errors regex', () => {
    expect(windowFilter(q)).toEqual({ grep: 'error', ignore_case: true });
    expect(windowFilter({ kind: 'regex', text: 'a.c' })).toEqual({ regex: 'a.c' });
    expect(windowFilter({ kind: 'errors' })).toEqual({ regex: ERROR_REGEX });
  });

  it('highlights text, regexes and errors; a leading (?i) is the i flag', () => {
    expect(matcher(q)!('An ERROR here')).toEqual([3, 8]);
    expect(matcher({ kind: 'regex', text: 'mcol-\\d+' })!('x mcol-5512 y')).toEqual([2, 11]);
    expect(matcher({ kind: 'regex', text: '(?i)FAIL' })!('[ fail ]')).toEqual([2, 6]);
    const err = matcher({ kind: 'errors' })!;
    expect(err('mysqltest: Result content mismatch')).toBeUndefined();
    expect(err('ERROR 2013 (HY000): Lost connection')).toEqual([0, 5]);
    expect(err('cc1plus: -Werror=unused')).toBeUndefined();
    expect(err('Segmentation fault (core dumped)')).toEqual([0, 18]);
    expect(err('columnstore/x  w1 [ fail ]')).toBeDefined();
  });

  it('a pattern JS cannot read highlights nothing', () => {
    expect(matcher({ kind: 'regex', text: '(a' })).toBeUndefined();
    expect(matcher({ kind: 'text', text: '' })).toBeUndefined();
  });
});
