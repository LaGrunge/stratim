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

import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { LogLine } from './api/types';
import { paint, type Matcher } from './paint';

describe('paint', () => {
  const drawn = (text: string, s?: LogLine['s'], match?: Matcher) =>
    renderToStaticMarkup(paint({ text, s }, match))
      .replace(/<span class="([^"]*)">/g, '<$1>')
      .replaceAll('</span>', '</>');
  const on =
    (from: number, to: number): Matcher =>
    () => [from, to];

  it.each<[string, string, LogLine['s'], Matcher | undefined, string]>([
    ['a line as it is', 'plain', undefined, undefined, 'plain'],
    ['our colors, of a line with none', 'a [ pass ] b', undefined, undefined, 'a <p>[ pass ]</> b'],
    ['a result that failed', 'mcol-1 w1 [ fail ]', undefined, undefined, 'mcol-1 w1 <f>[ fail ]</>'],
    ['of gtest', '[  FAILED  ] A.B (1 ms)', undefined, undefined, '<f>[  FAILED  ]</> A.B (1 ms)'],
    ['of ninja and pytest', 'FAILED: a.cpp.o', undefined, undefined, '<f>FAILED</>: a.cpp.o'],
    ['an error at a place', 'a.cpp:3:7: fatal error: x.h', undefined, undefined, 'a.cpp:3:7: <f>fatal error:</> x.h'],
    [
      'a result of MTR',
      'mysqltest: Result content mismatch',
      undefined,
      undefined,
      '<f>mysqltest: Result content mismatch</>',
    ],
    ['an error alone', 'ERROR: disk full', undefined, undefined, '<f>ERROR:</> disk full'],
    ['only those of the tool', 'a [ pass ] b', [[0, 1, 2]], undefined, '<c2 b0>a</> [ pass ] b'],
    ['a line of a tool with one color, whatever it says', 'error: x', [[7, 8, 3]], undefined, 'error: <c3 b0>x</>'],
    ['a diff the tool colored', '-old', [[0, 4, 2]], undefined, '<c2 b0>-old</>'],
    ['all of a style', 'abc', [[1, 2, 16 + (8 << 5) + 512 + 1024 + 2048]], undefined, 'a<c16 b8 bo di un>b</>c'],
    ['offsets as the strings have them', '🚀 тест!', [[3, 7, 3]], undefined, '🚀 <c3 b0>тест</>!'],
    ['a match over a color', 'abcdef', [[0, 6, 2]], on(2, 4), '<c2 b0>ab</><mark>cd</mark><c2 b0>ef</>'],
    [
      'a match over several',
      'abcdef',
      [
        [0, 2, 2],
        [2, 3, 3],
        [4, 6, 4],
      ],
      on(1, 5),
      '<c2 b0>a</><mark>bcde</mark><c4 b0>f</>',
    ],
    ['a match beside one', 'abcdef', [[4, 6, 2]], on(0, 2), '<mark>ab</mark>cd<c2 b0>ef</>'],
    ['a match in a line with none', 'abc', undefined, on(1, 2), 'a<mark>b</mark>c'],
    ['text, never markup', '<b>', [[0, 3, 2]], undefined, '<c2 b0>&lt;b&gt;</>'],
  ])('%s', (_, text, s, match, want) => {
    expect(drawn(text, s, match)).toBe(want);
  });

  it.each([
    '-- Configuring done',
    '-- Generating done',
    '-- Performing Test HAVE_ERROR_H - Success',
    '-- Looking for error.h - found',
    '[100%] Built target error_test',
    '+ cmake --build .',
    '0 errors, 0 FAILED',
    'no error: all is well',
  ])('says nothing of %s', (text) => {
    expect(drawn(text)).toBe(text);
  });

  describe('the addresses', () => {
    /** [address] for a link */
    const links = (text: string, s?: LogLine['s'], match?: Matcher) =>
      drawn(text, s, match).replace(/<a href="([^"]*)"[^>]*>(.*?)<\/a>/g, (_, to: string, shown: string) => {
        expect(shown.replace(/<[^>]*>/g, '')).toBe(to);
        return `[${shown}]`;
      });

    it('are links to a new tab that is told nothing of this one', () => {
      expect(drawn('https://ci.dev/1')).toBe(
        '<a href="https://ci.dev/1" target="_blank" rel="noopener noreferrer">https://ci.dev/1</a>',
      );
    });

    it.each([
      ['see https://ci.dev/a?b=c&d#e.', 'see [https://ci.dev/a?b=c&amp;d#e].'],
      ['(https://ci.dev/a), then', '([https://ci.dev/a]), then'],
      ['<https://ci.dev/a>', '&lt;[https://ci.dev/a]&gt;'],
      ['"url":"http://ci.dev:80/a","n":1', '&quot;url&quot;:&quot;[http://ci.dev:80/a]&quot;,&quot;n&quot;:1'],
      ['https://en.wiki/A_(b)).', '[https://en.wiki/A_(b)]).'],
      ['http://[::1]:80/ and HTTPS://A.B', '[http://[::1]:80/] and [HTTPS://A.B]'],
      ['ftp://a.b javascript://a.b xhttp://a.b', 'ftp://a.b javascript://a.b xhttp://a.b'],
      ['https:// http://$HOST https://...', 'https:// http://$HOST https://...'],
      ['error: https://ci.dev/a', '<f>error:</> [https://ci.dev/a]'],
      ['«https://ci.dev/a» “https://ci.dev/b”', '«[https://ci.dev/a]» “[https://ci.dev/b]”'],
      ['https://a.b/x,https://c.d/y;http://e.f', '[https://a.b/x],[https://c.d/y];[http://e.f]'],
      ['[https://a.b/x](https://a.b/x)', '[[https://a.b/x]]([https://a.b/x])'],
      ['http://a.b http://ci.dev/lo…', '[http://a.b] http://ci.dev/lo…'],
    ])('%s', (text, want) => {
      expect(links(text)).toBe(want);
    });

    it('keep the colors and the match, also those that go over an edge', () => {
      expect(links('at http://a.b/c ok', [[0, 11, 2]])).toBe('<c2 b0>at </>[<c2 b0>http://a</>.b/c] ok');
      expect(links('at http://a.b/c ok', undefined, on(10, 13))).toBe('at [http://<mark>a.b</mark>/c] ok');
      expect(links('at http://a.b/c ok', [[0, 18, 2]], on(1, 5))).toBe(
        '<c2 b0>a</><mark>t </mark>[<mark>ht</mark><c2 b0>tp://a.b/c</>]<c2 b0> ok</>',
      );
    });

    it('are none inside of a button', () => {
      expect(renderToStaticMarkup(paint({ text: 'http://a.b' }, undefined, false))).toBe('http://a.b');
    });
  });
});
