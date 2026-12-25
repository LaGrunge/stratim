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
import { queryOptions, replaceEqualDeep } from '@tanstack/react-query';
import { kindOf, TERMINAL } from '../model/kind';
import { get, keys, qs } from './client';
import type { LogGroup, LogMeta, LogWindow, Status } from './types';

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

/** Those of a log, and none before the server has them. */
export const groupsOf = (meta: LogMeta | undefined): LogGroup[] | undefined =>
  meta && (meta.groups ?? (meta.groups_pending ? undefined : []));

/** Read once the step had ended: its log does not change any more. */
export const isFinal = (of: { step_status?: Status } | undefined) =>
  !!of && (!of.step_status || TERMINAL.has(kindOf(of.step_status)));

/**
 * The page ended with the log of a step that ran: it may have more lines now.
 * One with all its lines is final, as is one that has too many bytes to have them all.
 */
export const pageGrows = (page: LogWindow) => page.eof && page.lines.length < LOG_PAGE && !isFinal(page);

type Meta = LogMeta & {
  /** how many answers one after another told that the groups are being found */
  groups_asks?: number;
};

/** A server that finds the groups anew tells none meanwhile: those known stay, unless the log is another. */
export function keepGroups(was: Meta | undefined, now: Meta): Meta {
  if (!now.groups_pending || now.groups) return now;
  const groups = was?.groups && was.line_count <= now.line_count ? was.groups : undefined;
  return { ...now, ...(groups && { groups }), groups_asks: (was?.groups_asks ?? 0) + 1 };
}

export const logQ = {
  /**
   * The meta of a running step's log is asked again every few seconds. The
   * groups of one read for the first time take the server some ms: they are
   * asked for at once, as a log is drawn folded only if they come in time.
   */
  meta: (stepId: number, running = false) =>
    queryOptions({
      queryKey: keys.logMeta(stepId),
      queryFn: ({ signal }): Promise<Meta> => readMeta(stepId, signal),
      // what was read while the step ran is read again
      staleTime: ({ state: { data } }) => (running || (data && !isFinal(data)) ? 0 : Infinity),
      structuralSharing: (was, now) => replaceEqualDeep(was, keepGroups(was as Meta | undefined, now as Meta)),
      refetchInterval: ({ state: { data } }) =>
        data?.groups_asks && data.groups_asks < 4 ? 80 : running || data?.groups_pending ? 3000 : false,
    }),
  /** The lines around the first cause of a step that ended; the end of its log when there is none. */
  around: (stepId: number) =>
    queryOptions({
      queryKey: keys.logAround(stepId),
      queryFn: ({ signal }) => readLog(stepId, { around: 'cause', lines: AROUND_CAUSE }, signal),
      staleTime: Infinity,
      retry: false,
    }),
  /** A page of the log. */
  page: (stepId: number, page: number) =>
    queryOptions({
      queryKey: keys.logPage(stepId, page),
      queryFn: ({ signal }) => fetchLogPage(stepId, page, signal),
      staleTime: ({ state: { data } }) => (data && pageGrows(data) ? 0 : Infinity),
      gcTime: 60_000,
    }),
};
