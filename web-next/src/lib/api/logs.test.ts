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

import { expect, it } from 'vitest';
import type { LogMeta } from './types';
import { groupsOf, keepGroups, LOG_PAGE, logQ } from './logs';

const meta = { step_id: 1, step_status: 'success', line_count: 1, bytes: 1, last_line_t_s: 0 } as const;
const groups = [{ from: 1, to: 1, title: 'a', kind: 'command' as const, t_s: 0 }];

it('asks for the groups of a log at once while it waits for them, then as for one that runs', () => {
  const wait = (data: LogMeta | undefined, running = false) =>
    (logQ.meta(1, running).refetchInterval as unknown as (q: object) => number | false)({ state: { data } });
  const pending = { ...meta, groups_pending: true };
  const waits = (first: LogMeta | undefined) => {
    let data = first;
    return [1, 2, 3, 4, 5].map(() => wait((data = keepGroups(data, pending))));
  };
  expect(waits(undefined)).toEqual([80, 80, 80, 3000, 3000]);
  expect(waits({ ...meta, groups }), 'a server that finds them anew').toEqual([80, 80, 80, 3000, 3000]);
  expect(wait(keepGroups(undefined, { ...pending, groups })), 'some are told').toBe(3000);
  expect(wait(meta)).toBe(false);
  expect(wait({ ...meta, groups })).toBe(false);
  expect(wait(meta, true)).toBe(3000);
  expect(wait(undefined)).toBe(false);
});

it('keeps the groups known while the server finds them anew', () => {
  const pending = { ...meta, groups_pending: true };
  const kept = keepGroups({ ...meta, groups }, pending);
  expect(groupsOf(kept)).toBe(groups);
  expect(groupsOf(keepGroups(kept, pending)), 'and at the next ask').toBe(groups);
  expect(keepGroups(kept, meta), 'told that there are none').toBe(meta);
  expect(groupsOf(keepGroups({ ...meta, line_count: 2, groups }, pending)), 'another log').toBeUndefined();
});

const stale = (q: { staleTime?: unknown }, data?: object) =>
  (q.staleTime as (q: object) => number)({ state: { data } });

it('reads the meta again that was read while the step ran', () => {
  expect(stale(logQ.meta(1), { ...meta, step_status: 'running' })).toBe(0);
  expect(stale(logQ.meta(1), meta)).toBe(Infinity);
  expect(stale(logQ.meta(1))).toBe(Infinity);
  expect(stale(logQ.meta(1, true), meta)).toBe(0);
});

it.each([
  ['cut by the end of a log that grew', 'running', LOG_PAGE - 1, true, 0],
  ['with no line yet', 'running', 0, true, 0],
  ['with all its lines', 'running', LOG_PAGE, false, Infinity],
  ['with all its lines, the last of the log', 'running', LOG_PAGE, true, Infinity],
  ['with too many bytes for all its lines', 'running', 10, false, Infinity],
  ['the last of a step that ended', 'success', LOG_PAGE - 1, true, Infinity],
])('reads a page again only if it may have more lines: one %s', (_, step_status, count, eof, want) => {
  const lines = Array.from({ length: count }, (_, i) => ({ n: i + 1, t_s: 0, text: '' }));
  expect(stale(logQ.page(1, 0), { step_id: 1, step_status, eof, lines })).toBe(want);
});

it('knows none from not known yet', () => {
  expect(groupsOf(undefined)).toBeUndefined();
  expect(groupsOf({ ...meta, groups_pending: true })).toBeUndefined();
  expect(groupsOf(meta)).toEqual([]);
  expect(groupsOf({ ...meta, groups, groups_pending: true })).toBe(groups);
});
