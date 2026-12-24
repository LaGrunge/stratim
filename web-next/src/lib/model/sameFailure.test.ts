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

// The titles are of the forms of server/explain: rules.go and generic.go.
import { describe, expect, it } from 'vitest';
import { isSame } from './sameFailure';

const cases: [what: string, kind: string, a: string, b: string, same: boolean | undefined][] = [
  // the test tells
  ['mtr, one test', 'mtr', 'MTR: main.a1 failed: query failed: 2013', 'MTR: main.a1 failed: query failed: 2013', true],
  ['mtr, more failed', 'mtr', 'MTR: main.a failed: lost (+3 more)', 'MTR: main.a failed: lost (+2 more)', true],
  [
    'mtr, as of a real server',
    'mtr',
    'MTR: columnstore/basic.a1 failed: At line 12: query failed: 1815 (+1 more)',
    'MTR: columnstore/basic.a1 failed: At line 12: query failed: 1815',
    true,
  ],
  ['mtr, one more', 'mtr', 'MTR: main.a failed', 'MTR: main.a failed (+1 more)', true],
  ['mtr, another test', 'mtr', 'MTR: main.a1 failed: lost', 'MTR: main.a2 failed: lost', false],
  ['mtr, one test of another reason', 'mtr', 'MTR: main.a failed: lost', 'MTR: main.a failed: mismatch', undefined],
  ['mtr, no test', 'mtr', 'MTR: Could not start', 'MTR: main.a failed', undefined],
  ['mtr, one of those before', 'mtr', 'MTR: main.a failed: lost (+2 more)', 'MTR: main.b failed: lost', undefined],
  ['go, in another order', 'gotest', 'go test: a.A failed (+1 more)', 'go test: a.B failed (+1 more)', undefined],
  ['go, another test', 'gotest', 'go test: api.TestA/x failed', 'go test: api.TestB failed: no', false],
  ['go, more failed', 'gotest', 'go test: api.TestA failed (+3 more): no', 'go test: api.TestA failed: no', true],
  ['go, a port', 'gotest', 'go test: a.T failed: dial :16020', 'go test: a.T failed: dial :19001', undefined],
  ['go, a path', 'gotest', 'go test: a.T failed: /tmp/T1234/x', 'go test: a.T failed: /tmp/T9876/x', undefined],
  ['gtest, another test', 'gtest', 'gtest: A.b failed at a.cpp:12', 'gtest: A.c failed at a.cpp:12', false],
  ['gtest, a line', 'gtest', 'gtest: A.b failed at a.cpp:12', 'gtest: A.b failed at a.cpp:14', undefined],
  ['ctest, another test', 'ctest', 'ctest: a b failed (Failed)', 'ctest: a c failed (SEGFAULT)', false],
  ['ctest, one test', 'ctest', 'ctest: a failed (Failed) (+2 more)', 'ctest: a failed (Failed)', true],
  // no test: the same text, or nothing
  ['a compile error', 'compile', 'compile error: a.cpp:12: no x', 'compile error: a.cpp:12: no x', true],
  ['a line of code', 'compile', 'compile error: a.cpp:12: no x', 'compile error: a.cpp:14: no x', undefined],
  [
    'a container',
    'error',
    'the step could not run: 3f2ab1c9 is gone',
    'the step could not run: 91cd07ee is gone',
    undefined,
  ],
  ['a timeout', 'timeout', 'the step ran into its timeout of 1h', 'the step ran into its timeout of 1h', true],
  ['an error found', 'exit', 'exit code 1: cp: no x', 'exit code 1: cp: no x', true],
  ['a random path', 'exit', 'exit code 1: rm /tmp/tmp.Xa9bQ', 'exit code 1: rm /tmp/tmp.LkP2z', undefined],
];
/** Told of two runs, they do not tell that it was one failure. */
const nothing: [kind: string, title: string][] = [
  ['exit', 'exit code 1'],
  ['exit', 'exit code 1, the log is empty'],
  ['exit', 'the step ended with status killed'],
  ['exit', 'exit code 1: [ELIFECYCLE] Command failed with exit code 1.'],
  ['exit', 'exit code 1: Error: Process completed with exit code 1.'],
  ['exit', 'exit code 2: make: *** [Makefile:3: all] Error 1'],
  ['oom', 'the step was killed by SIGKILL (exit code 137), most likely for running out of memory'],
  ['ctest', 'ctest: tests failed'],
];

describe('whether two causes are one failure', () => {
  it.each(cases)('%s', (_, kind, a, b, same) => {
    expect(isSame({ kind, title: a }, { kind, title: b })).toBe(same);
    expect(isSame({ kind, title: b }, { kind, title: a })).toBe(same);
  });

  it.each(nothing)('nothing by %s: %s', (kind, title) => {
    expect(isSame({ kind, title }, { kind, title })).toBeUndefined();
    expect(isSame({ kind, title }, { kind: 'mtr', title: 'MTR: main.a failed' })).toBeUndefined();
  });

  it('is another one by its kind, unless that is a guess', () => {
    const mtr = { kind: 'mtr', title: 'MTR: main.a failed' };
    expect(isSame(mtr, { kind: 'crash', title: 'crash: SIGSEGV' })).toBe(false);
    expect(isSame(mtr, { kind: 'exit', title: 'exit code 1: cp: no x' })).toBeUndefined();
  });
});
