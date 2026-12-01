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
import type { LogWindow } from '../api/types';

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
/** Lines a search upwards reads back at a time. */
export const UP_CHUNK = 20_000;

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
 * The first match after line `at` (dir 1) or the last before it (dir -1).
 * Errors of the server (an invalid regex: 400) are thrown as they come.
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
  if (dir === 1) {
    let from = at + 1;
    while (asks++ < MAX_SEARCH_ASKS) {
      const w = await fetchWindow(stepId, { ...filter, from, lines: 1, max_bytes: 4096 }, signal);
      const hit = w.lines.find(isMatch);
      if (hit) return { line: hit.n };
      if (w.eof || !w.next_from || w.next_from <= from) return {};
      from = w.next_from;
    }
    return { gaveUp: true, reached: from - 1 };
  }
  // up: read the chunk above, keep its last match; else the chunk above that
  let end = at - 1;
  while (end >= 1 && asks < MAX_SEARCH_ASKS) {
    const start = Math.max(1, end - UP_CHUNK + 1);
    let from = start;
    let last: number | undefined;
    for (;;) {
      if (asks++ >= MAX_SEARCH_ASKS) return last === undefined ? { gaveUp: true, reached: end + 1 } : { line: last };
      const w = await fetchWindow(stepId, { ...filter, from, lines: 500, max_bytes: 65_536 }, signal);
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
