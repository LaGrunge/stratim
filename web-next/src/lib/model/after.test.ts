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
import type { Step } from '../api/types';
import { clockTime } from '../time';
import { afterOf } from './after';

const step = (status: string, after?: Step['after']) => ({ id: 1, name: 'test', workflow: 'w', status, after }) as Step;
const passed = { commands_status: 'success', commands_exit_code: 0, log_from: 41 };
const told = (after: Step['after']) => {
  const t = afterOf(step('failure', after))!;
  return `${t.commands} · after: ${t.after}`;
};

describe('a step with an after', () => {
  it('tells nothing before its commands ended, or without one', () => {
    expect(afterOf(step('running'))).toBeUndefined();
    expect(afterOf(step('running', { status: 'pending' }))).toBeUndefined();
  });

  it('tells how the commands ended first', () => {
    const until = '2026-12-24T14:32:00Z';
    expect(told({ ...passed, status: 'running', until })).toBe(
      `Commands passed · after: running, until ${clockTime(until)} at most`,
    );
    expect(told({ ...passed, status: 'failure', exit_code: 7, error: 'after: exit code 7' })).toBe(
      'Commands passed · after: failed, exit\u00a0code\u00a07',
    );
    expect(told({ ...passed, status: 'failure', exit_code: 0, error: 'after: it could not start: x' })).toBe(
      'Commands passed · after: failed: it could not start: x',
    );
    expect(told({ ...passed, status: 'timeout', error: 'after ran longer than 20m' })).toBe(
      'Commands passed · after: stopped: ran longer than 20m',
    );
    expect(told({ ...passed, status: 'killed', error: 'after was canceled' })).toBe(
      'Commands passed · after: stopped: canceled',
    );
    expect(told({ ...passed, status: 'killed', error: 'after was stopped' })).toBe('Commands passed · after: stopped');
    expect(
      told({ ...passed, commands_status: 'killed', commands_error: 'the commands were canceled', status: 'success' }),
    ).toBe('Commands stopped: canceled · after: passed');
    expect(
      told({ ...passed, commands_status: 'failure', commands_exit_code: 3, status: 'success', exit_code: 0 }),
    ).toBe('Commands failed, exit\u00a0code\u00a03 · after: passed');
    expect(told({ ...passed, commands_status: 'timeout', commands_exit_code: 124, status: 'success' })).toBe(
      'Commands stopped: ran too long · after: passed',
    );
  });

  it('has the look of its commands while the after runs', () => {
    expect(afterOf(step('running', { ...passed, status: 'running' }))).toMatchObject({
      kind: 'ok',
      runs: true,
      from: 41,
    });
  });
});
