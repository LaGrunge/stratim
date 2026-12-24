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

// A text file of an output, read in windows (components/pipeline/TextFile.tsx).
import { get, HttpError, qs } from '../api/client';
import type { OutputText, TextLine } from '../api/types';
import { outputUrlPath, type OutputRef } from './outputs';
import { windowFilter, type LogQuery } from './logSearch';
import { num } from './words';

/** The lines of a window: so few that they are never cut by max_bytes, but for a search. */
export const LINES = 200;
const FOUND = 500;
const MAX_BYTES = 1 << 20;

/** Where a file is read from: a line, from its end if negative, the lines around one, or those that match. */
export type Place = { from: number } | { around: number } | { find: LogQuery };

interface Ask {
  from?: number;
  lines: number;
  around?: string;
}

export const firstAsk = (at: Place): Ask =>
  'around' in at
    ? { around: `line:${at.around}`, lines: LINES }
    : 'find' in at
      ? { from: 1, lines: FOUND }
      : { from: at.from, lines: LINES };

/** The window after one, none at the end. */
export const askAfter = (w: OutputText, at: Place): Ask | undefined =>
  w.next_from ? { from: w.next_from, lines: 'find' in at ? FOUND : LINES } : undefined;

/** The window before one: the lines right before its first. */
export function askBefore(w: OutputText, at: Place): Ask | undefined {
  const n = w.lines[0]?.n;
  if (n === undefined || n === 1 || 'find' in at) return undefined;
  if (n < 0) return { from: n - LINES, lines: LINES };
  const from = Math.max(1, n - LINES);
  return { from, lines: n - from };
}

export const readText = (o: OutputRef, path: string, at: Place, ask: Ask, signal?: AbortSignal) =>
  get<OutputText>(
    outputUrlPath(o, 'text', path) +
      qs({ ...ask, max_bytes: MAX_BYTES, ...('find' in at ? windowFilter(at.find) : {}) }).replace('?', '&'),
    signal,
  );

/** Whether to ask again: the server is busy, or did not come as far in time and goes on from there. */
export const again = (failures: number, e: Error) =>
  failures < 3 && !(e instanceof HttpError && e.status < 500 && e.status !== 429);

export interface Lines {
  lines: TextLine[];
  /** all lines of the file, once they are counted */
  count?: number;
}

/**
 * The lines of windows that follow each other. Those numbered from the end get
 * their numbers once some window tells how many there are; a window from before
 * the start of the file has lines of the next one too.
 */
export function linesOf(windows: readonly OutputText[]): Lines {
  const count = windows.find((w) => w.line_count !== undefined)?.line_count;
  const lines: TextLine[] = [];
  for (const w of windows)
    for (const l of w.lines) {
      const n = numberOf(l.n, count);
      const last = lines.at(-1);
      if (!last || n > last.n) lines.push(n === l.n ? l : { ...l, n });
    }
  return { lines, count };
}

/** The number of a line from the start, if all are counted. */
export const numberOf = (n: number, count?: number) => (n < 0 && count !== undefined ? count + n + 1 : n);

/** Why nothing more comes after a window, or undefined if more does. */
export function endOf(w: OutputText, at: Place): string | undefined {
  switch (w.stopped_by) {
    case undefined:
      return 'find' in at ? '' : 'The end of the file';
    case 'unpack_limit':
      return 'It unpacks to more than is read here. Download it for the rest.';
    case 'damaged':
      return 'The gzip is cut off or damaged here.';
  }
  return undefined;
}

/** What a search found so far: 3 lines match, or how far it came. */
export function foundText(windows: readonly OutputText[]): string {
  const { lines, count } = linesOf(windows);
  const w = windows.at(-1);
  if (!w) return '';
  const n = lines.length;
  const lineWord = n === 1 ? 'line matches' : 'lines match';
  const long = windows.reduce((sum, { not_searched = 0 }) => sum + not_searched, 0);
  const rest = long ? ` · ${num(long)} long ${long === 1 ? 'line' : 'lines'} searched only to 1 MiB` : '';
  if (w.eof) return (n ? `${num(n)} ${lineWord}` : `no line${count ? ` of ${num(count)}` : ''} matches`) + rest;
  const upTo = w.next_from ? ` up to line ${num(w.next_from - 1)}` : ' in what can be read';
  return `${n ? num(n) : 'no'} ${n ? lineWord : 'line matches'}${upTo}${rest}`;
}
