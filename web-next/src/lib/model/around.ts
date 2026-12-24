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

// The lines of a log around a cause, as the first cause card shows them: a
// window of lines read from the pages the log view reads too.

import { withDiffs } from '../diff';

/** Lines of the log the card shows around the cause: a few before it, more after. */
export const AROUND_BEFORE = 4;
export const AROUND_AFTER = 9;

export interface Around {
  /** the first and the last line of the window, both shown; 1-based */
  from: number;
  to: number;
  /** the log pages (of pageSize lines, the first page 0) that hold it */
  pages: number[];
}

/** The window around a cause's line and the pages to read for it; none without a line. */
export function aroundWindow(line: number | undefined, pageSize: number): Around | undefined {
  if (!line || line < 1) return undefined;
  const from = Math.max(1, line - AROUND_BEFORE);
  const to = line + AROUND_AFTER;
  const pages: number[] = [];
  for (let pg = Math.floor((from - 1) / pageSize); pg <= Math.floor((to - 1) / pageSize); pg++) pages.push(pg);
  return { from, to, pages };
}

interface Line {
  n: number;
  text: string;
  s?: [number, number, number][];
}

/**
 * The lines to show: the window's, once every page of it is read and it
 * holds the cause's line (a log may end before the window does); else the
 * excerpt the cause came with: while the pages are read, when one could not
 * be, or when the log does not have the line.
 */
export function aroundLines(
  w: Around | undefined,
  line: number | undefined,
  pages: readonly ({ lines: readonly Line[] } | undefined)[],
  excerpt: readonly Line[],
): Line[] {
  if (!w || pages.length !== w.pages.length || pages.some((p) => !p)) return [...excerpt];
  const lines = withDiffs(pages.flatMap((p) => p!.lines)).lines.filter((l) => l.n >= w.from && l.n <= w.to);
  if (!lines.some((l) => l.n === line)) return [...excerpt];
  return lines.map((l) => ({ n: l.n, text: l.text, ...(l.s && { s: l.s }) }));
}
