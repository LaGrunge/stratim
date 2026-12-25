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
import type { LogGroup } from '../api/types';
import { fold, headed, holds, keyOf } from './logFold';

const g = (from: number, to: number, kind: LogGroup['kind'] = 'command'): LogGroup => ({
  from,
  to,
  kind,
  title: `${kind} ${from}`,
  t_s: 0,
});

/** The rows as they are read: a number is a line, a header has a + folded or a - open. */
function rows(lines: number, groups: LogGroup[], open: number[] = []): string {
  const isOpen = (x: LogGroup) => open.includes(x.from);
  const f = fold(lines, groups, isOpen);
  const out: string[] = [];
  for (let r = 0; r < f.rows; r++) {
    const { n, head } = f.at(r);
    out.push(head ? `${isOpen(head) ? '-' : '+'}${head.kind[0]}${n}` : String(n));
  }
  return out.join(' ');
}

const NESTED = [g(2, 9), g(3, 5, 'group'), g(6, 7, 'group'), g(10, 14, 'after'), g(10, 12), g(13, 14)];

describe('the rows of a log with groups', () => {
  it.each([
    ['none', 3, [], [], '1 2 3'],
    ['no lines', 0, [], [], ''],
    ['all folded', 15, NESTED, [], '1 +c2 +a10 15'],
    ['one open, those in it are not', 15, NESTED, [2], '1 -c2 +g3 +g6 8 9 +a10 15'],
    ['the after and its first command at one line', 15, NESTED, [10], '1 +c2 -a10 -c10 11 12 +c13 15'],
    ['all open', 15, NESTED, [2, 3, 6, 10, 13], '1 -c2 -g3 4 5 -g6 7 8 9 -a10 -c10 11 12 -c13 14 15'],
    ['an after without lines', 3, [g(1, 3), g(4, 3, 'after')], [], '+c1 +a4'],
    ['a table with more than the log has yet', 3, [g(1, 5), g(6, 9)], [1], '-c1 2 3'],
  ])('%s', (_, lines, groups, open, want) => expect(rows(lines, groups, open)).toBe(want));

  it('finds the row of a line, or of what it is folded under, and back', () => {
    const f = fold(15, NESTED, (x) => x.from === 2);
    expect([1, 2, 4, 7, 9, 10, 14, 15].map((n) => f.rowOf(n))).toEqual([0, 1, 2, 3, 5, 6, 6, 7]);
    expect(f.rowOfHead(keyOf(NESTED[1]!))).toBe(2);
    expect(f.rowOfHead(keyOf(NESTED[5]!))).toBeUndefined();
    const all = fold(15, NESTED, () => true);
    for (let r = 0; r < all.rows; r++) if (!all.at(r).head) expect(all.rowOf(all.at(r).n)).toBe(r);
  });

  it('tells the innermost open group of a row', () => {
    const f = fold(15, NESTED, () => true);
    const of = (line: number) => f.at(f.rowOf(line)).within?.from;
    expect([1, 4, 8, 11, 15].map(of)).toEqual([undefined, 3, 2, 10, undefined]);
  });

  it('of 300,000 lines with 2,000 groups takes no time', () => {
    const many = Array.from({ length: 2000 }, (_, i) => g(i * 150 + 1, i * 150 + 150));
    const start = performance.now();
    const f = fold(300_000, many, (x) => x.from % 300 === 1);
    for (let r = 0; r < f.rows; r += 7) f.at(r);
    for (let n = 1; n <= 300_000; n += 7) f.rowOf(n);
    expect(f.rows).toBe(1000 * 151);
    expect(performance.now() - start).toBeLessThan(500);
  });
});

describe('the headers of a log', () => {
  it.each([
    ['one command has none', [g(1, 9)], undefined, []],
    ['but the groups in it do', [g(1, 9), g(2, 4, 'group')], undefined, ['group2']],
    ['nor has a group alone', [g(2, 4, 'group')], undefined, []],
    ['one command and an after have', [g(1, 5)], 6, ['command1', 'after6']],
    ['an after told already is not told twice', [g(1, 5), g(6, 9, 'after')], 6, ['command1', 'after6']],
    ['an after goes before its commands', [g(1, 5), g(6, 9)], 6, ['command1', 'after6', 'command6']],
    ['an after whose lines did not come yet', [], 30, ['after10']],
  ])('%s', (_, groups, after, want) => expect(headed(groups, after, 9).map(keyOf)).toEqual(want));

  it('a line is in a group, or its header', () => {
    expect([1, 2, 5, 6].map((n) => holds(g(1, 5), n))).toEqual([false, true, true, false]);
    expect([5, 6, 9].map((n) => holds(g(6, 9, 'after'), n))).toEqual([false, true, true]);
  });
});
