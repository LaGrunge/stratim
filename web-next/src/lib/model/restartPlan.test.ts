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
import type { PlanStep, PlanWorkflow, RestartPlan } from '../api/types';
import {
  asJsonnet,
  changes,
  passedSince,
  count,
  insteadOf,
  isLong,
  notAgain,
  rowsOf,
  startOf,
  whyOf,
  leftAs,
  withoutInputs,
} from './restartPlan';
import { planKey } from '../api/restartPlan';
import { about, nearly } from './about';

const step = (name: string, reason: string, more: Partial<PlanStep> = {}): PlanStep => ({
  ref: name,
  name,
  kind: 'step',
  action: 'run',
  reason,
  why: reason,
  ...more,
});
const wf = (name: string, more: Partial<PlanWorkflow> = {}): PlanWorkflow => ({
  name,
  run: 1,
  credited: 0,
  steps: [],
  from_step: 'mtr',
  ...more,
});
const plan = (...workflows: PlanWorkflow[]): RestartPlan => ({ workflows });

it('about how long', () => {
  expect([5, 100, 3600, 4080].map(about)).toEqual(['~1m', '~2m', '~1h 0m', '~1h 8m']);
  expect([0, 7, 4008].map(nearly)).toEqual(['~1s', '~7s', '~1h 7m']);
  expect([1, 2].map((n) => count(n, 'step'))).toEqual(['1 step', '2 steps']);
  expect([1, 2].map((n) => notAgain(n, 'step'))).toEqual(['1 step is not run again', '2 steps are not run again']);
});

describe('startOf', () => {
  it('the failed step, or the one whose files are gone, and for which', () => {
    expect(startOf(wf('a', { steps: [step('mtr', 'failed')] }))).toEqual({ from: 'mtr' });
    const gone = step('pkg', 'files_gone', { of: 'mtr', gone: { name: 'packages', expired_at: 'x' } });
    expect(startOf(wf('a', { from_step: 'pkg', steps: [gone, step('mtr', 'failed')] }))).toEqual({
      from: 'pkg',
      gone: { of: 'mtr', why: 'its packages expired' },
    });
  });
  it('the start, for steps that name no inputs or for another reason, also one the page does not know', () => {
    const whole = { from_step: undefined, whole: 'steps mtr name no inputs' };
    expect(startOf(wf('a', { ...whole, whole_reason: 'undeclared', whole_of: ['mtr'] }))).toMatchObject({
      silent: ['mtr'],
    });
    expect(startOf(wf('a', { whole_reason: 'moon', whole: 'the moon is full' }))).toEqual({
      whole: 'the moon is full',
      silent: undefined,
    });
  });
  it('nothing but what runs every time', () => {
    expect(startOf(wf('a', { from_step: undefined }))).toEqual({ always: true });
  });
});

it('what a full restart takes instead, only where that is more', () => {
  const of = (estimate_s?: number, whole_pipeline_s?: number, w = wf('a')) =>
    insteadOf({ ...plan(w), estimate_s, whole_pipeline_s });
  expect(of(4080, 7020)).toBe('~1h 57m');
  expect(of(7010, 7020), 'the same in words').toBeUndefined();
  expect(of(7020, 7000)).toBeUndefined();
  expect(of(undefined, 7020)).toBeUndefined();
  expect(of(60)).toBeUndefined();
  expect(of(4080, 7020, wf('a', { whole_reason: 'undeclared' })), 'from the start').toBeUndefined();
});

it('why a step runs: in few words, of a reason not known those of the server', () => {
  expect(whyOf(step('a', 'after', { of: 'b' }))).toBe('after b');
  expect(whyOf(step('a', 'after'))).toBe('after');
  expect(whyOf(step('a', 'judged', { of: 'logs' }))).toBe('for logs, which did not pass');
  expect(whyOf(step('a', 'files_gone', { gone: { name: 'pkgs' } }))).toBe('its pkgs are gone');
  expect(whyOf(step('a', 'failed', { why: 'it timed out' }))).toBe('it timed out');
  expect(whyOf(step('a', 'finalizer', { only_on_failure: true }))).toBe('only if it fails again');
});

describe('rowsOf', () => {
  const names = (steps: PlanStep[], more: Partial<PlanWorkflow> = {}) =>
    rowsOf(wf('w', { steps, ...more })).map((r) => r.map((s) => s.name).join());
  const four = ['a', 'b', 'c', 'd'].map((n) => step(n, 'not_run'));
  it('more than three neighbours of one reason are one row, the credited none', () => {
    const more = ['x', 'y', 'z'].map((n) => step(n, 'finalizer'));
    expect(names([step('clone', 'clone'), step('build', 'passed', { action: 'credit' }), ...four, ...more])).toEqual([
      'clone',
      'a,b,c,d',
      'x',
      'y',
      'z',
    ]);
  });
  it('one that another row or a note names is not hidden', () => {
    const five = [...four, step('e', 'not_run')];
    expect(names([...five, step('log', 'after', { of: 'e' })])).toEqual(['a,b,c,d', 'e', 'log']);
    expect(names(five, { mind: [{ code: 'x', step: 'a', text: 'a' }] })).toEqual(['a', 'b,c,d,e']);
  });
});

it('isLong: a plan that a window has no room for', () => {
  const w = wf('a', { steps: Array.from({ length: 6 }, (_, i) => step('s' + i, 'r' + i)) });
  expect([plan(w), plan(w, w)].map(isLong)).toEqual([false, true]);
});

describe('asJsonnet', () => {
  it('has what the server tells to add', () => {
    expect(asJsonnet('inputs: []')).toBe('inputs: [],');
    expect(asJsonnet('inputs:\n  - pkg/packages')).toBe("inputs: ['pkg/packages'],");
    expect(asJsonnet('inputs: []\non_restart: run')).toBe("inputs: [],\non_restart: 'run',");
    expect(
      asJsonnet('inputs:\n  - a/b\n  - {step: smoke, output: log, optional: true}\n  - {step: "my step", output: x}'),
    ).toBe(
      "inputs: [\n  'a/b',\n  { step: 'smoke', output: 'log', optional: true },\n  { step: \"my step\", output: 'x' },\n],",
    );
  });
  it('gives up on what it does not know', () => {
    for (const s of ['', 'inputs:', 'inputs:\n  - a b', '  - a', 'when:\n  event: push', 'inputs:\n  - {step: a}'])
      expect(asJsonnet(s), s).toBeUndefined();
  });
});

describe('changes', () => {
  const was = plan(wf('a'), wf('b', { variant: 'x' }), wf('c'));
  it('tells each workflow that does otherwise', () => {
    const now = plan(
      wf('a', {
        from_step: 'pkg',
        steps: [step('pkg', 'files_gone', { gone: { name: 'packages', expired_at: 'x' } })],
      }),
      wf('b', { variant: 'x', from_step: undefined, whole_reason: 'after', whole: 'after a' }),
      wf('d', { steps: [step('mtr', 'failed', { why: 'it was killed' })] }),
      wf('e', { steps: [step('mtr', 'failed', { why: '' })] }),
    );
    expect(changes(was, now)).toEqual([
      'a runs from pkg, not from mtr: its packages expired',
      'b x runs from the start, not from mtr: after a',
      'd runs too, from mtr: it was killed meanwhile',
      'e runs too, from mtr',
      'c does not run',
    ]);
  });
  it('tells more steps of the same start, and nothing of what is the same', () => {
    expect(changes(was, plan(wf('a', { run: 2 }), wf('b', { variant: 'x' }), wf('c')))).toEqual([
      'a runs 2 steps, not 1',
    ]);
    expect(changes(was, was)).toEqual([]);
    // what it warns of now, and did not then
    const told = 'its failed workflows passed in #27 already';
    const warned = { ...was, warnings: ['old', told], passed_in: { id: 90, number: 27 } };
    expect(changes({ ...was, warnings: ['old'] }, warned)).toEqual([told]);
    expect(changes(undefined, warned)).toEqual(['old', told]);
    expect(passedSince(was, warned)).toBe(27);
    expect(passedSince(undefined, warned)).toBe(27);
    expect(passedSince(warned, warned)).toBeUndefined();
    // by its field alone, not by the words
    expect(passedSince(was, { ...was, warnings: [told] })).toBeUndefined();
    expect(changes(undefined, was)).toEqual([]);
  });
});

describe('the workflows a restart leaves as they are', () => {
  it('passed, run on, or wait for their rerun', () => {
    const left = leftAs({
      ...plan(),
      reused: [
        { name: 'a', status: 'success' },
        { name: 'b', status: 'running' },
        { name: 'c', status: 'failure', awaits_rerun: true },
        { name: 'd', status: 'pending' },
      ],
    });
    expect(left.map((g) => [g.why, g.of.map((r) => r.name).join()])).toEqual([
      ['passed', 'a'],
      ['runs', 'b,d'],
      ['waits', 'c'],
    ]);
    expect(leftAs(plan())).toEqual([]);
  });
});

describe('the plan read before', () => {
  const p = (...statuses: string[]) => ({
    id: 1,
    workflows: statuses.map((status, i) => ({ id: i + 1, name: 'w', status, steps: [] })),
  });
  it('is another one as soon as one more workflow does not pass, however it ends', () => {
    for (const s of ['failure', 'error', 'timeout', 'killed', 'skipped', 'canceled'])
      expect(planKey(p('failure', s)), s).not.toEqual(planKey(p('failure', 'running')));
    expect(planKey(p('failure', 'success'))).toEqual(planKey(p('failure', 'running')));
  });
  it('is another one too if that is a workflow it took over', () => {
    const took = (status: string) => ({
      ...p('failure'),
      reused: [{ workflow_id: 9, name: 'b', status, pipeline_number: 1 }],
    });
    expect(planKey(took('timeout'))).not.toEqual(planKey(took('running')));
    expect(planKey(took('success'))).toEqual(planKey(took('running')));
  });
});

describe('lines of a step without its inputs', () => {
  it('are those that are left', () => {
    expect(withoutInputs('inputs:\n  - pkg/packages\n  - {step: a, output: b}\non_restart: alone')).toBe(
      'on_restart: alone',
    );
    expect(withoutInputs('on_restart: alone\ninputs: []')).toBe('on_restart: alone');
    expect(withoutInputs('on_restart: alone')).toBe('on_restart: alone');
  });
});
