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

// The tests of a step as its Tests tab tells them: the counts, the tests
// that did not pass in the order to read them (failed, flaky, then skipped
// and disabled, each in the order of the log), a filter by name, and
// whether the log is still being read.
import type { TestCounts, TestResult, TestRun, TestsPage, TestStatus } from '../api/types';
import { human, num } from './pipeline';

/** The statuses the tab lists, in the order it lists them. */
export const LISTED: readonly TestStatus[] = ['failed', 'flaky', 'skipped', 'disabled'];

/** A filter of the tab: the failed and flaky ones by default. */
export type TestFilter = 'problems' | 'failed' | 'flaky' | 'skipped' | 'disabled' | 'all';

/** The status query of a filter. */
export function statusQuery(f: TestFilter): string {
  switch (f) {
    case 'problems':
      return 'failed,flaky';
    case 'all':
      return 'all';
    default:
      return f;
  }
}

/** The results of the page in the order the tab lists them, by name if any is asked for. */
export function listed(results: readonly TestResult[], search = ''): TestResult[] {
  const needle = search.trim().toLowerCase();
  const rank = (s: TestStatus) => {
    const i = LISTED.indexOf(s);
    return i < 0 ? LISTED.length : i;
  };
  return results
    .filter((r) => !needle || r.name.toLowerCase().includes(needle))
    .map((r, i) => ({ r, i }))
    .sort((a, b) => rank(a.r.status) - rank(b.r.status) || a.i - b.i)
    .map(({ r }) => r);
}

/**
 * The name of a test in two: its suite, or the package of a Go test, and
 * the test. A Go package has dots and slashes, and so do names of subtests;
 * a package that failed itself has no test.
 */
export function splitName(r: Pick<TestResult, 'name' | 'framework'>): [string, string] {
  const go = r.framework === 'gotest';
  const i = go ? r.name.search(/\.(Test|Example|Fuzz|Benchmark)/) : r.name.lastIndexOf('.');
  return i > 0 ? [r.name.slice(0, i + 1), r.name.slice(i + 1)] : ['', r.name];
}

/** "467 tests · 455 passed · 1 failed · 1 flaky · 9 skipped · 1 disabled · 6m 12s": the counts not 0; of a log that does not list all that passed, no total. */
export function countsText(c: TestCounts): string {
  const parts = [`${num(c.total)} ${c.total === 1 ? 'test' : 'tests'}`, `${num(c.passed)} passed`];
  if (c.passed_unlisted) parts.splice(0, 2, ...(c.passed ? [`${num(c.passed)} listed as passed`] : []));
  if (c.passed_unlisted && !c.failed) parts.push('none failed');
  for (const [n, word] of [
    [c.failed, 'failed'],
    [c.flaky, 'flaky'],
    [c.skipped, 'skipped'],
    [c.disabled, 'disabled'],
  ] as const) {
    if (n > 0) parts.push(`${num(n)} ${word}`);
  }
  if (c.duration_ms > 0) parts.push(human(Math.round(c.duration_ms / 1000)));
  return parts.join(' · ');
}

/** The short summary of a pipeline's tests: "Tests 467 · 1 failed · 1 flaky", or all passed. */
export function shortCounts(c: TestCounts): string {
  const parts = [`${num(c.total)}`];
  if (c.failed > 0) parts.push(`${num(c.failed)} failed`);
  if (c.flaky > 0) parts.push(`${num(c.flaky)} flaky`);
  if (parts.length === 1) parts.push('all passed');
  return parts.join(' · ');
}

/** How long after a step's end its log is surely read: the server reads it within seconds. */
export const READ_WITHIN_S = 60;

/**
 * Where the tests of a step stand: still being read for a while after it
 * ends (or while it runs), none when it ran none, else read.
 */
export function testsState(
  page: TestsPage | undefined,
  step: { status: string; finished_at?: string },
  nowMs: number,
  terminal: (status: string) => boolean,
): 'running' | 'reading' | 'none' | 'read' {
  if (page && page.steps.length > 0) return 'read';
  if (!terminal(step.status)) return 'running';
  // an end not told: read by now, or never to be
  const ended = step.finished_at ? Date.parse(step.finished_at) : NaN;
  if (Number.isFinite(ended) && nowMs - ended < READ_WITHIN_S * 1000) return 'reading';
  return 'none';
}

/** The runs of a history, the oldest first, as dots read left to right. */
export function historyDots(runs: readonly TestRun[]): TestRun[] {
  return runs.slice().reverse();
}

/** "failed 3 of the last 20": how often the test did not pass in its history. */
export function historyText(runs: readonly TestRun[]): string {
  if (runs.length === 0) return 'no runs read before';
  const bad = runs.filter((r) => r.status === 'failed' || r.status === 'flaky').length;
  const passed = runs.filter((r) => r.status === 'passed').length;
  if (bad > 0) return `failed or flaky in ${num(bad)} of the last ${num(runs.length)}`;
  if (passed === runs.length) return `passed the last ${num(runs.length)}`;
  const unknown = runs.filter((r) => r.status === 'unknown').length;
  if (unknown === runs.length) return `not known to have run in the last ${num(runs.length)}`;
  if (unknown > 0) return `passed ${num(passed)} of the last ${num(runs.length)}, not known to have run in the others`;
  // skipped or disabled in some: did not run there
  return `passed ${num(passed)} of the last ${num(runs.length)}, not run in the others`;
}
