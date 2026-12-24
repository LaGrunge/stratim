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
import type { LogLine } from './api/types';
import { pageWithDiffs, withDiffs } from './diff';

const COLORS: Record<number, string> = { 2: '-', 3: '+', 7: '@' };
const log = (text: string, first = 1): LogLine[] => text.split('\n').map((text, i) => ({ n: first + i, t_s: 0, text }));
/** By line: - and + of the diff, @ the head of a hunk, . none. */
const told = (lines: LogLine[]) => lines.map((l) => (l.s ? COLORS[l.s[0]![2]] : '.')).join('');

// MTR's report of a result that is not the expected one: `diff -u`, whole. The
// comment of the test that is gone reads as the head of a file.
const REJECT = [
  'columnstore/basic.mcol-4801                      w3 [ fail ]',
  '        Test ended at 2026-12-24 23:00:56',
  '',
  'CURRENT_TEST: columnstore/basic.mcol-4801',
  '--- /mtr/suite/columnstore/basic/r/mcol-4801.result\t2026-12-24 23:00:56.951629580 +0000',
  '+++ /mtr/suite/columnstore/basic/r/mcol-4801.reject\t2026-12-24 23:00:56.952058052 +0000',
  '@@ -2,10 +2,10 @@',
  ' INSERT INTO t1 VALUES (1,NULL),(2,5);',
  ' SELECT a, b FROM t1;',
  ' a\tb',
  '-1\tNULL',
  '+1\t0',
  ' 2\t5',
  ' ',
  '--- a comment in the test',
  '+-- another',
  ' SELECT COUNT(*) FROM t1;',
  ' COUNT(*)',
  ' 2',
  '',
  'mysqltest: Result content mismatch',
  '',
  "- saving '/mtr/var/3/log/columnstore/basic.mcol-4801/' to '/mtr/var/log/columnstore/basic.mcol-4801/'",
  '-- Configuring done',
].join('\n');
const TOLD = '....-+@...-+..-+........';

describe('withDiffs', () => {
  it.each([
    ['the reject of MTR, and nothing after it', REJECT, TOLD],
    ['cmake', '-- Configuring done\n-- Generating done\n[100%] Built target x', '...'],
    ['a list of YAML', 'steps:\n- name: a\n  commands:\n  - make\n- name: b', '.....'],
    ['a list of markdown', '# Changes\n- one\n- two\n+ three\n--- \n+++ x', '......'],
    ['set -x and a command of the step', '+ cmake --build .\n++ nproc', '..'],
    ['two hunks', '--- a\n+++ b\n@@ -1,2 +1 @@\n-x\n y\n@@ -9 +8,2 @@ int f()\n-z\n+z\n+w\n- a list', '-+@-.@-++.'],
    ['a hunk that only adds', '@@ -0,0 +1,2 @@\n+a\n+b\n+c', '@++.'],
    [
      'no newline at the end',
      '@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n\\ No newline at end of file\n-c',
      '@-.+..',
    ],
    [
      'a hunk cut short by other text',
      '@@ -1,7 +1,7 @@\n-a\nmysqltest: Result content mismatch\n-- Configuring done',
      '@-..',
    ],
    ['a line there is no room for', '@@ -1,1 +1,3 @@\n-a\n-b\n+c', '@-..'],
    ['a line of context without its space', '@@ -1,3 +1,3 @@\n a\n\n-b\n+c', '@..-+'],
    ['what only looks like a head', '@@ one verbose\n- a\n@@ -x +y @@\n+ b', '....'],
  ])('%s', (_, text, want) => {
    expect(told(withDiffs(log(text)).lines)).toBe(want);
  });

  it('leaves a line as its tool colored it, and the lines of no diff as they are', () => {
    const lines = log('@@ -1,2 +1,1 @@\n-a\n-b');
    lines[1] = { ...lines[1]!, s: [[0, 2, 3]] };
    expect(told(withDiffs(lines).lines)).toBe('@+-');
    const none = log('a\nb');
    expect(withDiffs(none).lines).toBe(none);
  });

  it('ends at lines that do not follow, as those of a search', () => {
    const [a, b, c] = log('@@ -1,3 +1,1 @@\n-a\n-b');
    expect(told(withDiffs([a!, b!, { ...c!, n: 9 }]).lines)).toBe('@-.');
  });

  it('goes on in the next page, wherever the first one ends', () => {
    const all = log(REJECT, 101);
    for (let cut = 7; cut < all.length; cut++) {
      const before = pageWithDiffs(all.slice(0, cut));
      const after = pageWithDiffs(all.slice(cut), before.open);
      expect(told([...before.lines, ...after.lines]), `cut at ${cut}`).toBe(TOLD);
    }
  });

  it('tells no line of a hunk whose head is not known, and does once it is', () => {
    const all = log(REJECT);
    const page = all.slice(9);
    expect(told(pageWithDiffs(page).lines)).toBe('.'.repeat(page.length));
    const { open } = pageWithDiffs(all.slice(0, 9));
    expect(told(pageWithDiffs(page, open).lines)).toBe(TOLD.slice(9));
    // the same objects again: what is drawn is not drawn anew
    expect(pageWithDiffs(page, open).lines).toBe(pageWithDiffs(page, open).lines);
  });
});
