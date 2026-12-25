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

// Logs with groups. The small ones are as the script of a step prints them
// (logs/*.log, each line after its second and a tab), and their groups as the
// server found them: logs/groups.json, which server/loggroup/fixtures_test.go
// writes and checks. The large ones repeat a command of these.
import { readFileSync } from 'node:fs';
import type { Cause, LogGroup, LogLine, Step } from '../src/lib/api/types.ts';
import { logs, type LogSpec } from './data.ts';

const read = (name: string) => readFileSync(new URL(`logs/${name}`, import.meta.url), 'utf8');

export type GroupsMode =
  | 'passed'
  | 'failed'
  | 'single'
  | 'nested'
  | 'running'
  /** and some lines and commands later */
  | 'running-on'
  /** 300,000 lines in 2,000 commands, one of which failed */
  | 'big'
  /** the same without groups */
  | 'big-flat'
  /** one command with 2,000 groups that never end, each in the one before */
  | 'endless';

/** The styles of a line that its tool colored whole, as the server tells them. */
function lineFrom(row: string, i: number): LogLine {
  const tab = row.indexOf('\t');
  const raw = row.slice(tab + 1);
  const text = raw.replace(/\x1b\[\d*m/g, '');
  const line: LogLine = { n: i + 1, t_s: Number(row.slice(0, tab)), text };
  if (raw !== text) line.s = [[0, text.length, 3]];
  return line;
}

const TITLE = 'cmake --build build --parallel 4';
const BIG = 300_000;
const EACH = 150;
export const BIG_CAUSE = 200_100;

function big(mode: 'big' | 'big-flat' | 'endless'): Partial<LogSpec> {
  const groups = Array.from({ length: BIG / EACH }, (_, i): LogGroup => {
    const from = i * EACH + 1;
    const group = {
      from,
      to: from + EACH - 1,
      title: `${TITLE} --target t${i}`,
      kind: 'command' as const,
      t_s: i,
      duration_s: 1,
    };
    return mode === 'endless' ? { ...group, to: BIG, kind: 'group', duration_s: 2000 - i } : group;
  });
  const at = (n: number): LogLine => {
    const t_s = Math.floor((n - 1) / EACH);
    if (n === BIG_CAUSE) return { n, t_s, text: 'unit.cpp:12:3: error: no such column' };
    if (n % EACH === 1 && mode !== 'big-flat')
      return { n, t_s, text: `${mode === 'big' ? '▶  ' : '::group::'}${TITLE} --target t${t_s}` };
    const text = `[ 50%] Building CXX object dbcon/mysql/CMakeFiles/ha_columnstore.dir/unit_${n}.cpp.o`;
    return { n, t_s, text, s: [[0, text.length, 3]] };
  };
  return {
    lines: BIG,
    seconds: BIG / EACH,
    at,
    groups: mode === 'big-flat' ? [] : groups,
    ...causeAt(BIG_CAUSE, 'no such column'),
  };
}

const causeAt = (line: number, title: string): Partial<LogSpec> => {
  const cause: Cause = { kind: 'gtest', title, line, confidence: 'high', untrusted: true };
  return { causeLine: line, cause };
};

/**
 * Gives the step such a log, and the status it has with it. The table is told as
 * pending so many times, as that of a log read for the first time is.
 */
export function setGroups(
  step: Step,
  mode: GroupsMode,
  pending: number,
  /** the exit code of the after of `nested`; another line of the cause; the cause is not known, or `late`: told by explain alone */
  { exit = 0, cause, line }: { exit?: number; cause?: string | null; line?: number } = {},
) {
  const spec: LogSpec = { lines: 0, kind: 'plain', suite: step.name, seconds: 2436, pending };
  if (mode === 'big' || mode === 'big-flat' || mode === 'endless') Object.assign(spec, big(mode));
  else {
    const running = mode.startsWith('running');
    const lines = read(`${running ? 'passed' : mode}.log`)
      .trimEnd()
      .split('\n')
      .map(lineFrom);
    const all = JSON.parse(read('groups.json')) as Record<string, { groups: LogGroup[] }>;
    spec.lines = running ? all[mode]!.groups.at(-1)!.to : lines.length;
    spec.at = (n) => lines[n - 1]!;
    spec.groups = all[mode]!.groups;
    if (mode === 'failed') Object.assign(spec, causeAt(505, 'PoolAllocatorTest.DeallocateOOBBlock failed'));
    if (mode === 'nested') Object.assign(spec, causeAt(144, 'FAILED: the server did not start'));
  }
  if (line) Object.assign(spec, causeAt(line, spec.cause!.title));
  if (cause === 'none') spec.cause = spec.causeLine = undefined;
  logs.set(step.id, spec);

  const failed = mode !== 'passed' && mode !== 'single' && !mode.startsWith('running');
  const start = Date.now() - 2436_000;
  const at = (s: number) => new Date(start + s * 1000).toISOString();
  Object.assign(step, {
    status: mode.startsWith('running') ? 'running' : failed ? 'failure' : 'success',
    started_at: at(0),
    finished_at: mode.startsWith('running') ? undefined : at(2436),
    duration_s: mode.startsWith('running') ? undefined : 2436,
    exit_code: mode.startsWith('running') ? undefined : failed ? 1 : 0,
    cause: failed && !cause ? spec.cause : undefined,
    after:
      mode === 'nested'
        ? {
            status: exit ? 'failure' : 'success',
            exit_code: exit,
            commands_status: 'failure',
            commands_exit_code: 1,
            commands_finished_at: at(2415),
            started_at: at(2415),
            finished_at: at(2436),
            log_from: 145,
          }
        : undefined,
  });
}
