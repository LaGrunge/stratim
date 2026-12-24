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

// The lines of a unified diff in a log, as MTR prints for a result that is not
// the one expected (`diff -u`). A line is one of a diff only within a hunk: after
// its head, as many lines as the head counts. A "-- Configuring done" or an item
// of a list looks like one, and is none.
import type { LogLine } from './api/types';

/** A hunk not at its end: the line that goes on with it, and the lines it still has of the old file and the new. */
export type Hunk = readonly [next: number, old: number, now: number];

const HEAD = /^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@/;
/** Styles of the API (LogWindowLine): red, green and cyan. */
const GONE = 2;
const COME = 3;
const AT = 7;

type Line = Pick<LogLine, 'n' | 'text' | 's'>;

/**
 * The lines, with those of a diff in its colors: a line its tool colored stays
 * as it is. A hunk may have begun before the first line: it goes on with `from`,
 * what the lines before left open. Of one whose head is not known no line is told.
 */
export function withDiffs<L extends Line>(lines: L[], from?: Hunk): { lines: L[]; open?: Hunk } {
  let [next, old, now] = from ?? [0, 0, 0];
  let out = lines;
  const put = (i: number, color: number) => {
    const l = lines[i]!;
    if (l.s) return;
    if (out === lines) out = lines.slice();
    out[i] = { ...l, s: [[0, l.text.length, color]] };
  };
  lines.forEach(({ n, text }, i) => {
    if (old + now > 0 && n === next) {
      const c = text[0] ?? ' ';
      const [a, b] = [c === '-' || c === ' ' ? 1 : 0, c === '+' || c === ' ' ? 1 : 0];
      // "\ No newline at end of file"
      if (c === '\\') return void next++;
      // any other text ends the hunk, and what its counts have no room for
      if (a + b > 0 && a <= old && b <= now) {
        if (!b) put(i, GONE);
        if (!a) put(i, COME);
        [next, old, now] = [n + 1, old - a, now - b];
        return;
      }
    }
    const head = HEAD.exec(text);
    [next, old, now] = head ? [n + 1, +(head[1] ?? 1), +(head[2] ?? 1)] : [0, 0, 0];
    if (!head) return;
    put(i, AT);
    if (lines[i - 2]?.text.startsWith('--- ') && lines[i - 1]!.text.startsWith('+++ ')) {
      put(i - 2, GONE);
      put(i - 1, COME);
    }
  });
  return { lines: out, open: old + now > 0 ? [next, old, now] : undefined };
}

/** By the lines of a page, as they were read: what they were drawn with, and from which hunk. */
const known = new WeakMap<LogLine[], ReturnType<typeof withDiffs<LogLine>> & { from?: Hunk }>();

/** The same of a page of the log, once for as long as it is kept and the page before leaves the same. */
export function pageWithDiffs(lines: LogLine[], from?: Hunk) {
  let page = known.get(lines);
  if (!page || String(page.from) !== String(from)) known.set(lines, (page = { ...withDiffs(lines, from), from }));
  return page;
}
