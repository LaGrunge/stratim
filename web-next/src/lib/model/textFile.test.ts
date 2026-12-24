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
import { HttpError } from '../api/client';
import type { OutputText } from '../api/types';
import { mayBeText, parseFile, parseLine } from './outputFiles';
import { fileParam } from './outputs';
import { num } from './words';
import { again, askAfter, askBefore, endOf, firstAsk, foundText, linesOf, type Place } from './textFile';

const w = (from: number, to: number, more: Partial<OutputText> = {}): OutputText => ({
  step_id: 1,
  size: 1,
  kind: 'text',
  eof: false,
  lines: Array.from({ length: to - from + 1 }, (_, i) => ({ n: from + i, text: `line ${from + i}` })),
  ...more,
});
const START: Place = { from: 1 };
const FIND: Place = { find: { kind: 'text', text: 'x' } };

describe('a text file in windows', () => {
  it('asks for the windows before and after', () => {
    expect(firstAsk({ around: -7 })).toEqual({ around: 'line:-7', lines: 200 });
    expect(askAfter(w(1, 200, { next_from: 201 }), START)).toEqual({ from: 201, lines: 200 });
    expect(askAfter(w(1, 200), START)).toBeUndefined();
    expect(askBefore(w(501, 700), START)).toEqual({ from: 301, lines: 200 });
    // no line twice
    expect(askBefore(w(51, 250), START)).toEqual({ from: 1, lines: 50 });
    expect(askBefore(w(1, 200), START)).toBeUndefined();
    expect(askBefore(w(-200, -1), { from: -200 })).toEqual({ from: -400, lines: 200 });
    expect(askBefore(w(501, 700), FIND)).toBeUndefined();
  });

  it('numbers all lines from the start once they are counted', () => {
    const counted = linesOf([w(1, 200, { line_count: 250 }), w(-200, -1)]);
    expect(counted.count).toBe(250);
    expect(counted.lines.map((l) => l.n)).toEqual(Array.from({ length: 250 }, (_, i) => i + 1));
    expect(linesOf([w(-200, -1)]).lines[0]!.n).toBe(-200);
  });

  it('tells how many lines match, and how far it is known', () => {
    expect(foundText([w(5, 7, { eof: true, line_count: 9000 })])).toBe('3 lines match');
    expect(foundText([w(5, 5, { eof: true })])).toBe('1 line matches');
    expect(foundText([w(1, 0, { eof: true, line_count: 9000 })])).toBe(`no line of ${num(9000)} matches`);
    expect(foundText([w(5, 7, { next_from: 20_001, stopped_by: 'timeout' })])).toBe(
      `3 lines match up to line ${num(20_000)}`,
    );
    expect(foundText([w(1, 0, { next_from: 20_001, stopped_by: 'timeout' })])).toBe(
      `no line matches up to line ${num(20_000)}`,
    );
    expect(foundText([w(5, 7, { stopped_by: 'damaged' })])).toBe('3 lines match in what can be read');
    expect(foundText([w(5, 7, { next_from: 9, not_searched: 1 }), w(9, 9, { eof: true, not_searched: 1 })])).toBe(
      '4 lines match · 2 long lines searched only to 1 MiB',
    );
  });

  it('tells why nothing more comes', () => {
    expect(endOf(w(1, 2, { eof: true }), START)).toBe('The end of the file');
    expect(endOf(w(1, 2, { stopped_by: 'damaged' }), START)).toContain('cut off or damaged');
    expect(endOf(w(1, 2, { stopped_by: 'unpack_limit' }), START)).toContain('Download it');
  });

  it('asks again only where that may help', () => {
    expect(again(0, new HttpError(503, 'overloaded', ''))).toBe(true);
    expect(again(0, new HttpError(429, 'rate_limited', ''))).toBe(true);
    expect(again(0, new HttpError(404, 'not_found', ''))).toBe(false);
    expect(again(3, new Error('no network'))).toBe(false);
  });

  it('knows by the name what is no text', () => {
    for (const name of ['a/server.err', 'debug.log', 'log.gz', 'Makefile', 'core/readme', 'a.sql'])
      expect(mayBeText(name), name).toBe(true);
    for (const name of ['a.tar.gz', 'a.tar', 'a.tgz', 'x.rpm', 'var/core.4711', 'lib.so.3', 'a.PNG', 'a.tar.zst'])
      expect(mayBeText(name), name).toBe(false);
  });

  it('has its attempt, output and path in one param of the address, and a line', () => {
    const file = fileParam({ attempt: 2, name: 'logs' }, 'var/a:b/server 1.log');
    expect(file).toBe('2:logs/var/a:b/server 1.log');
    expect(parseFile(file)).toEqual({ attempt: 2, name: 'logs', path: 'var/a:b/server 1.log' });
    for (const bad of [
      'logs/a.log',
      '1:logs',
      '1:logs/',
      'x:logs/a',
      '1:../a',
      '1:%2e%2e/a',
      '1:logs?x/a',
      '1:logs/../../a',
      '1:logs/a/./b',
      '1:logs/a//b',
      '1:logs//a',
      '1:logs/a/',
      '1:logs/a\nb',
      '1:logs/a\u009bb',
    ])
      expect(parseFile(bad), bad).toBeUndefined();
    expect(['7', '-120', '7-9', '0', '-0', 'x', '1e3', undefined].map((l) => parseLine(l))).toEqual([
      ...[7, -120, 7],
      ...Array(5).fill(undefined),
    ]);
  });
});
