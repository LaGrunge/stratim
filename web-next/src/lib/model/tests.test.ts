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

import { describe, expect, it } from 'vitest';
import type { TestCounts, TestResult, TestRun, TestsPage } from '../api/types';
import { countsText, historyDots, historyText, listed, shortCounts, splitName, statusQuery, testsState } from './tests';

const r = (name: string, status: string, line: number): TestResult => ({ step_id: 1, name, status, runs: 1, line });
const counts = (c: Partial<TestCounts>): TestCounts => ({
  total: 0,
  passed: 0,
  failed: 0,
  flaky: 0,
  skipped: 0,
  disabled: 0,
  duration_ms: 0,
  ...c,
});

describe('tests', () => {
  it('lists failed, flaky, skipped, disabled, each in the order of the log', () => {
    const got = listed([
      r('main.skip', 'skipped', 1),
      r('main.flaky', 'flaky', 2),
      r('main.b', 'failed', 9),
      r('main.off', 'disabled', 3),
      r('main.a', 'failed', 4),
    ]);
    expect(got.map((t) => t.name)).toEqual(['main.b', 'main.a', 'main.flaky', 'main.skip', 'main.off']);
  });

  it('finds tests by a part of the name, any case', () => {
    const got = listed([r("main.xa 'innodb'", 'failed', 1), r('main.flush_logs', 'flaky', 2)], ' XA ');
    expect(got.map((t) => t.name)).toEqual(["main.xa 'innodb'"]);
  });

  it('tells the counts that are not 0', () => {
    expect(
      countsText(
        counts({ total: 467, passed: 455, failed: 1, flaky: 1, skipped: 9, disabled: 1, duration_ms: 372_000 }),
      ),
    ).toBe('467 tests · 455 passed · 1 failed · 1 flaky · 9 skipped · 1 disabled · 6m 12s');
    expect(countsText(counts({ total: 1, passed: 1 }))).toBe('1 test · 1 passed');
    expect(shortCounts(counts({ total: 467, failed: 1, flaky: 2 }))).toBe('467 · 1 failed · 2 flaky');
    expect(shortCounts(counts({ total: 3, passed: 3 }))).toBe('3 · all passed');
  });

  it('tells no total of a log that does not list the tests that passed', () => {
    expect(countsText(counts({ total: 6, failed: 6, passed_unlisted: true }))).toBe('6 failed');
    expect(countsText(counts({ passed_unlisted: true }))).toBe('none failed');
    expect(countsText(counts({ total: 4, passed: 3, failed: 1, passed_unlisted: true }))).toBe(
      '3 listed as passed · 1 failed',
    );
  });

  it('splits the name of a test from its suite or package', () => {
    const go = (name: string) => splitName({ name, framework: 'gotest' });
    expect(go('example.com/ci/v3/store.TestOpen/v1.2/a.b')).toEqual(['example.com/ci/v3/store.', 'TestOpen/v1.2/a.b']);
    expect(go('example.com/ci/store')).toEqual(['', 'example.com/ci/store']);
    expect(go('TestOpen')).toEqual(['', 'TestOpen']);
    expect(splitName({ name: "main.xa 'innodb'", framework: 'mtr' })).toEqual(['main.', "xa 'innodb'"]);
  });

  it('asks for the statuses of a filter', () => {
    expect(statusQuery('problems')).toBe('failed,flaky');
    expect(statusQuery('all')).toBe('all');
    expect(statusQuery('skipped')).toBe('skipped');
  });

  it('tells whether the log is read yet', () => {
    const terminal = (s: string) => s !== 'running';
    const page = (steps: number): TestsPage => ({
      pipeline_id: 1,
      repo_id: 1,
      steps: Array.from({ length: steps }, () => ({ step_id: 1, framework: 'mtr', ...counts({ total: 1 }) })),
      results: [],
      total: counts({}),
    });
    const now = Date.parse('2026-12-15T10:00:30Z');
    expect(testsState(page(1), { status: 'failure' }, now, terminal)).toBe('read');
    expect(testsState(undefined, { status: 'running' }, now, terminal)).toBe('running');
    expect(testsState(page(0), { status: 'failure', finished_at: '2026-12-15T10:00:00Z' }, now, terminal)).toBe(
      'reading',
    );
    expect(testsState(page(0), { status: 'success', finished_at: '2026-12-15T09:00:00Z' }, now, terminal)).toBe('none');
    // an end not told, or not a time: not asked again for ever
    expect(testsState(page(0), { status: 'success' }, now, terminal)).toBe('none');
    expect(testsState(page(0), { status: 'success', finished_at: 'soon' }, now, terminal)).toBe('none');
  });

  it('tells a history oldest first, and how often it did not pass', () => {
    const run = (number: number, status: string): TestRun => ({
      step_id: number,
      pipeline_id: number,
      number,
      status,
      created_at: '',
    });
    const runs = [run(3, 'failed'), run(2, 'passed'), run(1, 'flaky')];
    expect(historyDots(runs).map((x) => x.number)).toEqual([1, 2, 3]);
    expect(historyText(runs)).toBe('failed or flaky in 2 of the last 3');
    expect(historyText([run(1, 'passed')])).toBe('passed the last 1');
    expect(historyText([run(2, 'passed'), run(1, 'skipped'), run(0, 'disabled')])).toBe(
      'passed 1 of the last 3, not run in the others',
    );
    expect(historyText([run(2, 'passed'), run(1, 'unknown')])).toBe(
      'passed 1 of the last 2, not known to have run in the others',
    );
    expect(historyText([run(1, 'unknown')])).toBe('not known to have run in the last 1');
    expect(historyText([run(2, 'failed'), run(1, 'unknown')])).toBe('failed or flaky in 1 of the last 2');
    expect(historyText([])).toBe('no runs read before');
  });
});
