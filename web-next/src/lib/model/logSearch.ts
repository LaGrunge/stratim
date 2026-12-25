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

// Search in a step's log through the log window API: the server filters a
// window by grep (plain text) or regex (RE2) and says where it stopped; the
// client steps from match to match, down or up, never reading the whole log.
import { WINDOW_MAX_BYTES, WINDOW_MAX_LINES, WINDOW_MIN_BYTES } from '../api/logs';
import type { LogWindow } from '../api/types';
import { num } from './words';

export type LogQuery = { kind: 'text'; text: string } | { kind: 'regex'; text: string } | { kind: 'errors' };

/**
 * The "Errors" filter: lines with the words logs mark errors with. A
 * heuristic, labelled as such in the UI; RE2 for the server, and read by the
 * page's highlighter too.
 */
export const ERROR_REGEX =
  '(?i)\\b(error|errors|fatal|fail|failed|failure|panic|exception|segmentation fault|assertion|abort(ed)?|core dumped)\\b';

export type FetchWindow = (
  stepId: number,
  q: { from?: number; lines?: number; max_bytes?: number; grep?: string; regex?: string; ignore_case?: boolean },
  signal?: AbortSignal,
) => Promise<LogWindow>;

export function windowFilter(q: LogQuery): { grep?: string; regex?: string; ignore_case?: boolean } {
  switch (q.kind) {
    case 'text':
      return { grep: q.text, ignore_case: true };
    case 'regex':
      return { regex: q.text };
    case 'errors':
      return { regex: ERROR_REGEX };
  }
}

/** Asks of one search, each going on from where the server stopped the last. */
export const MAX_SEARCH_ASKS = 40;
/**
 * Lines of the log one search goes through at most; then it stops, and a
 * search again goes on from there. Down, each ask goes on where the server
 * stopped the last, so the lines are what the server reads. Up, each ask
 * reads from the start of its chunk on, and the server reads on past the
 * chunk while it has not found the lines asked for: the range is kept small.
 */
export const MAX_SEARCH_LINES = { down: 5_000_000, up: 200_000 } as const;
/** Lines a search upwards reads back at a time. */
export const UP_CHUNK = 20_000;
/** A search down asks for its next match alone, in the fewest bytes the server takes. */
const DOWN_ASK = { lines: 1, max_bytes: Math.max(WINDOW_MIN_BYTES, 4096) };
/** A search up asks for all the matches of its chunk, as many as the server gives at once. */
const UP_ASK = { lines: WINDOW_MAX_LINES, max_bytes: 65_536 };

const isMatch = (l: { match?: boolean }) => l.match !== false;

/**
 * A match's line; or none, with `gaveUp` when the asks ran out before the
 * log did, and `reached`: the line a search again goes on from.
 */
export interface Found {
  line?: number;
  gaveUp?: boolean;
  reached?: number;
}

/**
 * The first match after line `at` (dir 1) or the last before it (dir -1),
 * going through MAX_SEARCH_LINES lines of the log at most. Errors of the
 * server (an invalid regex: 400) are thrown as they come; an aborted signal
 * stops the search between asks and in the one under way.
 */
export async function findMatch(
  fetchWindow: FetchWindow,
  stepId: number,
  q: LogQuery,
  at: number,
  dir: 1 | -1,
  signal?: AbortSignal,
): Promise<Found> {
  const filter = windowFilter(q);
  let asks = 0;
  const ask = (from: number, size: typeof DOWN_ASK) => {
    signal?.throwIfAborted();
    return fetchWindow(stepId, { ...filter, from, ...size }, signal);
  };
  if (dir === 1) {
    let from = at + 1;
    const stop = at + MAX_SEARCH_LINES.down; // the last line this search goes through
    while (asks++ < MAX_SEARCH_ASKS && from <= stop) {
      const w = await ask(from, DOWN_ASK);
      const hit = w.lines.find(isMatch);
      if (hit) return { line: hit.n };
      if (w.eof || !w.next_from || w.next_from <= from) return {};
      from = w.next_from;
    }
    return { gaveUp: true, reached: from - 1 };
  }
  // up: read the chunk above, keep its last match; else the chunk above that
  let end = at - 1;
  const stop = at - MAX_SEARCH_LINES.up; // the first line this search goes through
  while (end >= 1 && end >= stop && asks < MAX_SEARCH_ASKS) {
    const start = Math.max(1, stop, end - UP_CHUNK + 1);
    let from = start;
    let last: number | undefined;
    for (;;) {
      if (asks++ >= MAX_SEARCH_ASKS) return last === undefined ? { gaveUp: true, reached: end + 1 } : { line: last };
      const w = await ask(from, UP_ASK);
      let past = false;
      for (const l of w.lines) {
        if (l.n > end) past = true;
        else if (isMatch(l)) last = l.n;
      }
      if (past || w.eof || !w.next_from || w.next_from > end || w.next_from <= from) break;
      from = w.next_from;
    }
    if (last !== undefined) return { line: last };
    end = start - 1;
  }
  return end >= 1 ? { gaveUp: true, reached: end + 1 } : {};
}

/** The lines that match, in order, as far as the log was gone through for them. */
export interface FoundLines {
  lines: number[];
  /** the last line gone through; undefined: all of them */
  to?: number;
  /** the lines the log had then */
  of: number;
}

/** Asks for the lines that folded groups are told to have. */
const MAX_FOUND_ASKS = 4;

/** All that match in a log of so many lines, going on from what was found when it had fewer: 2,000 at most at a time. */
export async function foundLines(
  fetchWindow: FetchWindow,
  stepId: number,
  q: LogQuery,
  of: number,
  was?: FoundLines,
  signal?: AbortSignal,
): Promise<FoundLines> {
  const goOn = was && !was.to && was.of <= of;
  const lines = goOn ? was.lines.slice() : [];
  let from = goOn ? Math.max(was.of, lines.at(-1) ?? 0) + 1 : 1;
  for (let asks = 0; asks < MAX_FOUND_ASKS; asks++) {
    const w = await fetchWindow(
      stepId,
      { ...windowFilter(q), from, lines: WINDOW_MAX_LINES, max_bytes: WINDOW_MAX_BYTES },
      signal,
    );
    for (const l of w.lines) if (isMatch(l)) lines.push(l.n);
    if (w.eof || !w.next_from || w.next_from <= from) return { lines, of };
    from = w.next_from;
  }
  return { lines, to: from - 1, of };
}

/** How many of them are in a range of lines. */
export function countOf({ lines }: Pick<FoundLines, 'lines'>, from: number, to: number): number {
  const before = (n: number) => {
    let [lo, hi] = [0, lines.length];
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (lines[mid]! < n) lo = mid + 1;
      else hi = mid;
    }
    return lo;
  };
  return Math.max(0, before(to + 1) - before(from));
}

/** What the last search came to. */
export interface Note {
  text: string;
  bad?: boolean;
  /** the line of the match it leads to */
  at?: number;
  /** where there is none */
  way?: 'above' | 'below';
}

/** The note with how many match in all, once that is known, and which of them it is at. */
export function withCount({ text, at, way }: Note, found: FoundLines | undefined): string {
  const count = found?.lines.length;
  if (!count) return text;
  const all = num(count) + (found.to ? '+' : '');
  if (way) return `${all} ${count === 1 ? 'match' : 'matches'}, none ${way}`;
  if (!at) return text;
  // of a log gone through in part the place is known in that part
  return `${text} · ${found.to && at > found.to ? '' : num(countOf(found, 1, at)) + ' of '}${all}`;
}

/**
 * Where the query matches a line of text, for highlighting it: [start, end)
 * or undefined. The server's RE2 is read as a JS RegExp; a leading (?i) is
 * the i flag; a pattern JS cannot read highlights nothing (the server still
 * finds its lines).
 */
export function matcher(q: LogQuery | undefined): ((text: string) => [number, number] | undefined) | undefined {
  if (!q) return undefined;
  if (q.kind === 'text') {
    const needle = q.text.toLowerCase();
    if (!needle) return undefined;
    return (text) => {
      const i = text.toLowerCase().indexOf(needle);
      return i < 0 ? undefined : [i, i + needle.length];
    };
  }
  let src = q.kind === 'errors' ? ERROR_REGEX : q.text;
  let flags = '';
  if (src.startsWith('(?i)')) {
    src = src.slice(4);
    flags = 'i';
  }
  let re: RegExp;
  try {
    re = new RegExp(src, flags);
  } catch {
    return undefined;
  }
  return (text) => {
    const m = re.exec(text);
    return m && m[0].length ? [m.index, m.index + m[0].length] : undefined;
  };
}
