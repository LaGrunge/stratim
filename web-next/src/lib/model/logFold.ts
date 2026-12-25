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
// The groups of a log folded: which rows it has then. A command and a ::group::
// have their first line for a header; the after of the step has a row more. All
// by binary search: a log has millions of lines, and groups by the thousand.
import type { LogGroup } from '../api/types';

export const keyOf = (g: LogGroup) => g.kind + g.from;

/** The line is in the group, and not its header. */
export const holds = (g: LogGroup, line: number) =>
  line <= g.to && (line > g.from || (g.kind === 'after' && line === g.from));

/**
 * The groups that have a header, with the after of the step, which `log/meta`
 * may not tell of yet. The only command of a step has none.
 */
export function headed(told: LogGroup[], afterFrom: number | undefined, lines: number): LogGroup[] {
  let groups = told;
  if (afterFrom && !told.some((g) => g.kind === 'after')) {
    const from = Math.min(afterFrom, lines + 1);
    const at = told.findIndex((g) => g.from >= from);
    groups = told.slice();
    groups.splice(at < 0 ? told.length : at, 0, { from, to: lines, title: 'after:', kind: 'after', t_s: 0 });
  }
  const top = groups.filter((g) => g.kind !== 'group');
  if (top.length === 1 && top[0]!.kind === 'command') return groups.filter((g) => g !== top[0]);
  return !top.length && groups.length === 1 ? [] : groups;
}

/** Rows one after another: a header, or lines. */
interface Run {
  row: number;
  /** the first line */
  n: number;
  /** the rows, 1 of a header */
  count: number;
  head?: LogGroup;
  /** the innermost open group it is in */
  within?: LogGroup;
  /** how many open groups it is in */
  depth: number;
}

/** A row: the line it shows, or the header that is there. */
export interface RowAt {
  n: number;
  head?: LogGroup;
  within?: LogGroup;
  depth: number;
}

export interface Fold {
  rows: number;
  at: (row: number) => RowAt;
  /** Of the line, or of the header it is folded under. */
  rowOf: (line: number) => number;
  rowOfHead: (key: string) => number | undefined;
}

export function fold(lines: number, groups: LogGroup[], isOpen: (g: LogGroup) => boolean): Fold {
  const runs: Run[] = [];
  const heads = new Map<string, number>();
  const open: LogGroup[] = [];
  let row = 0;
  let n = 1;
  const add = (count: number, head?: LogGroup) => {
    while (open.length && open.at(-1)!.to < n) open.pop();
    runs.push({ row, n: head?.from ?? n, count, head, within: open.at(-1), depth: open.length });
    row += count;
  };
  const linesTo = (end: number) => {
    while (n <= end) {
      while (open.length && open.at(-1)!.to < n) open.pop();
      const count = Math.min(end, open.at(-1)?.to ?? end) - n + 1;
      add(count);
      n += count;
    }
  };
  for (const g of groups) {
    if (g.from < n) continue; // folded, or of a table that does not fit
    linesTo(Math.min(g.from - 1, lines));
    if (g.from > lines && g.kind !== 'after') break;
    heads.set(keyOf(g), row);
    add(1, g);
    if (g.kind !== 'after') n++;
    if (isOpen(g)) open.push(g);
    else n = Math.max(n, Math.min(g.to, lines) + 1);
  }
  linesTo(lines);

  /** The last run that begins at or before. */
  const find = (by: 'row' | 'n', x: number): Run | undefined => {
    let [lo, hi] = [0, runs.length];
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (runs[mid]![by] <= x) lo = mid + 1;
      else hi = mid;
    }
    return runs[Math.max(0, lo - 1)];
  };
  return {
    rows: row,
    at: (r) => {
      const run = find('row', r);
      if (!run) return { n: r + 1, depth: 0 };
      const { head, within, depth } = run;
      return { n: run.n + (head ? 0 : r - run.row), head, within, depth };
    },
    rowOf: (line) => {
      const run = find('n', line);
      return run ? run.row + Math.max(0, Math.min(run.count - 1, line - run.n)) : 0;
    },
    rowOfHead: (key) => heads.get(key),
  };
}
