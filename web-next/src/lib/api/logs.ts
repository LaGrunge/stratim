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

// The log of a step, read by its lines. Its keys are in client.ts, as those of
// all that is kept.
import { queryOptions } from '@tanstack/react-query';
import { get, keys, qs } from './client';
import type { LogMeta, LogWindow } from './types';

/** The lines of a log told around its cause. */
const AROUND_CAUSE = 12;

const readMeta = (stepId: number, signal?: AbortSignal) => get<LogMeta>(`api/v2/steps/${stepId}/log/meta`, signal);

/** A window of its lines. */
export const readLog = (
  stepId: number,
  q: {
    from?: number;
    lines?: number;
    max_bytes?: number;
    grep?: string;
    regex?: string;
    ignore_case?: boolean;
    around?: string;
    /** the colors of the lines too */
    styles?: 1;
  },
  signal?: AbortSignal,
) => get<LogWindow>(`api/v2/steps/${stepId}/log` + qs(q), signal);

/**
 * The server's bounds of a log window (server/explain/window.go): at most
 * 500 lines, and max_bytes from 256 to 1 MiB. Larger asks are cut to them.
 */
export const WINDOW_MAX_LINES = 500;
export const WINDOW_MIN_BYTES = 256;
export const WINDOW_MAX_BYTES = 1 << 20;

export const LOG_PAGE = 200;
const PAGE_BYTES = 262_144;
/** A page cut short by max_bytes or the server's time limit is completed in at most this many asks. */
const MAX_PAGE_ASKS = 8;

/**
 * A page of LOG_PAGE lines from its first line. The server may stop a window
 * early (max_bytes, timeout); the page then goes on from next_from until it
 * has its lines or the log ends.
 */
export async function fetchLogPage(
  stepId: number,
  page: number,
  signal?: AbortSignal,
  fetchWindow: typeof readLog = readLog,
): Promise<LogWindow> {
  const first = page * LOG_PAGE + 1;
  let w = await fetchWindow(stepId, { from: first, lines: LOG_PAGE, max_bytes: PAGE_BYTES, styles: 1 }, signal);
  const lines = w.lines.slice();
  for (let ask = 1; ask < MAX_PAGE_ASKS && !w.eof && w.next_from && lines.length < LOG_PAGE; ask++) {
    if (w.stopped_by === 'lines') break;
    w = await fetchWindow(
      stepId,
      { from: w.next_from, lines: LOG_PAGE - lines.length, max_bytes: PAGE_BYTES, styles: 1 },
      signal,
    );
    lines.push(...w.lines);
  }
  return { ...w, lines };
}

export const logQ = {
  /** The meta of a running step's log is asked again every few seconds. */
  meta: (stepId: number, running = false) =>
    queryOptions({
      queryKey: keys.logMeta(stepId),
      queryFn: ({ signal }) => readMeta(stepId, signal),
      staleTime: running ? 0 : Infinity,
      refetchInterval: running ? 3000 : false,
    }),
  /** The lines around the first cause of a step that ended; the end of its log when there is none. */
  around: (stepId: number) =>
    queryOptions({
      queryKey: keys.logAround(stepId),
      queryFn: ({ signal }) => readLog(stepId, { around: 'cause', lines: AROUND_CAUSE }, signal),
      staleTime: Infinity,
      retry: false,
    }),
  /** A page of the log: final once the step ended; a running step's last page still grows. */
  page: (stepId: number, page: number, running = false) =>
    queryOptions({
      queryKey: keys.logPage(stepId, page),
      queryFn: ({ signal }) => fetchLogPage(stepId, page, signal),
      staleTime: running ? 0 : Infinity,
      gcTime: 60_000,
    }),
};
