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
import type { PipelineSummary, RestartPlan, Step, Workflow } from '../api/types';
import { buildBrief, planOfBrief } from './brief';
import { allCredited, beforeText, causeBefore, creditedOf, ranIn, takenOver, tookInAll, verdict } from './credited';
import { outputRows } from './outputFiles';
import { outputsOf } from './outputs';
import { countSteps, findStep, foldOf, treeRows } from './pipeline';
import { removedBefore } from './removedLog';

const step = (id: number, name: string, status: Step['status'] = 'success', more: Partial<Step> = {}): Step => ({
  id,
  name,
  status,
  workflow_id: 7,
  workflow: 'w',
  ...more,
});
const cause = (title: string) => ({ kind: 'mtr', title, confidence: 'high', untrusted: true }) as Step['cause'];
const wf: Workflow = {
  id: 7,
  name: 'w',
  status: 'failure',
  steps: [step(101, 'clone'), step(102, 'mtr', 'failure')],
  restart: {
    credited: [
      {
        step_id: 11,
        pipeline_number: 4,
        pipeline_id: 40,
        name: 'build',
        status: 'success',
        started_at: '2026-12-24T10:00:00Z',
        finished_at: '2026-12-24T10:40:12Z',
      },
      { step_id: 12, pipeline_number: 3, name: 'smoke', status: 'success', log_gone: true },
    ],
  },
};
const p = {
  id: 50,
  number: 5,
  repo: 'a/b',
  trigger: 'pull_request',
  commit: 'abc1234567',
  status: 'failure',
  rights: {},
  workflows: [wf],
  restart: {
    tries_total: 2,
    from_steps: ['mtr'],
    tries: [
      {
        id: 40,
        number: 4,
        status: 'failure',
        failed_steps: [step(13, 'mtr', 'failure', { cause: cause('mismatch') })],
      },
      { id: 50, number: 5, status: 'failure' },
    ],
  },
} as unknown as PipelineSummary;
const [build, smoke] = allCredited(p) as [Step, Step];

describe('the steps that passed in a run before', () => {
  it('have their run and their time, and are the same objects at each call', () => {
    expect(build).toMatchObject({ id: 11, ran_in: 4, there: true, duration_s: 2412 });
    expect(creditedOf(wf)).toBe(creditedOf(wf));
    expect(creditedOf({ ...wf, restart: undefined })).toEqual([]);
  });

  it('are not counted with what ran here', () => {
    expect(countSteps(p).total).toBe(2);
  });

  it('are found by their id, to be read on the page of the restart', () => {
    expect(findStep(p, 11)?.name).toBe('build');
  });

  it('tell whether their run was deleted; not so when the server could not read them now', () => {
    expect(smoke).toMatchObject({ there: false, log_gone: true });
    const list = [{ step_id: 13, pipeline_number: 3, name: 'x', status: 'success' as const }];
    expect(creditedOf({ ...wf, restart: { credited: list } })[0]).toMatchObject({ there: true });
  });

  it('tell why there is no log', () => {
    expect(removedBefore(build)).toBeUndefined();
    expect(removedBefore(smoke)).toMatchObject({
      full: '#3 was deleted, and its logs with it.',
      why: 'The step still counts as passed.',
    });
    const log = { line_count: 0, deleted: true, expired_at: '2026-12-01T00:00:00Z', kept_days: 30 } as never;
    expect(removedBefore({ ...build, ignored: true }, log)).toMatchObject({
      full: 'The log of #4 was removed: logs are kept 30 days.',
      why: 'The result of the step stays.',
    });
    const by = { line_count: 0, deleted: true, deleted_by: 'anna', deleted_at: '2026-12-24T14:32:10Z' } as never;
    expect(removedBefore(build, by)).toMatchObject({ full: 'anna deleted the log of #4 on 24 Dec, 14:32.' });
  });

  it('have their files on the page of the restart', () => {
    const all = outputsOf(
      { outputs: [{ step_id: 11, attempt: 1, name: 'packages', state: 'kept', file_count: 1, size: 5 }] },
      p,
    );
    expect(outputRows(all, p).map((r) => [r.s.name, r.o.name])).toEqual([['build', 'packages']]);
    // the run of the other was deleted, its files with it
    const gone = outputsOf(
      { outputs: [{ step_id: 12, attempt: 1, name: 'x', state: 'kept', file_count: 1, size: 5 }] },
      p,
    );
    expect(outputRows(gone, p)).toEqual([]);
  });

  it('are not all told as passed: a failure that the config ignores is one', () => {
    const list = (['success', 'failure', 'timeout'] as const).map((status, i) => ({
      step_id: 20 + i,
      pipeline_number: 4,
      name: status,
      status,
    }));
    const steps = creditedOf({ ...wf, restart: { credited: list } });
    expect(beforeText(steps)).toBe('1 passed in #4 · 2 failed in #4, ignored');
    expect(beforeText(steps.slice(0, 1))).toBe('1 passed in #4');
    expect(beforeText(steps.slice(1))).toBe('2 failed in #4, ignored');
    expect(beforeText([])).toBe('');
  });

  it('are told with their runs', () => {
    expect(ranIn([build])).toBe('in #4');
    expect(ranIn([build, smoke, build])).toBe('in #3 and #4');
    expect(ranIn([build, smoke, { ...build, ran_in: 2 }])).toBe('in #2, #3 and #4');
    expect(ranIn([1, 2, 3, 4, 5].map((n) => ({ ...build, ran_in: n })))).toBe('in #1, #2, #3 and 2 more');
  });

  it('are one row of the tree after the others, until it is pressed', () => {
    const keys = (collapsed: number[], filter: 'all' | 'failed' = 'all', name = '') =>
      treeRows(p, new Set(collapsed), filter, name).map((r) => r.key);
    expect(keys([])).toEqual(['w7', 's101', 's102', 'c7']);
    expect(keys([foldOf(7)])).toEqual(['w7', 's101', 's102', 'c7', 's11', 's12']);
    expect(keys([7])).toEqual(['w7']);
    expect(keys([], 'failed')).toEqual(['w7', 's102']);
    // looked for by name they are told at once
    expect(keys([], 'all', 'build')).toEqual(['w7', 's11']);
  });
});

describe('the workflows taken over', () => {
  it('are told by how they ended and by run, but for those that did not pass', () => {
    const r = (status: Step['status'], run: number | undefined, more = {}) => ({
      name: 'w',
      status,
      pipeline_number: run,
      ...more,
    });
    const reused = [
      r('success', 4),
      r('success', 3),
      r('success', 4),
      r('skipped', 4),
      r('failure', 4),
      r('running', 4),
      r('success', 4, { awaits_rerun: true }),
      r('success', 4, { other_variables: ['A', 'B'] }),
      r('success', 4, { other_variables: ['A', 'B'] }),
    ];
    expect(takenOver({ reused }).map((t) => [t.of.length, t.of[0]!.status, t.run, t.others])).toEqual([
      [2, 'success', 4, []],
      [1, 'success', 3, []],
      [1, 'skipped', 4, []],
      [2, 'success', 4, ['A', 'B']],
    ]);
    expect(takenOver({})).toEqual([]);
  });
});

describe('the cause in the run before', () => {
  const [clone, mtr] = wf.steps as [Step, Step];
  it('is that of the same step of the same workflow', () => {
    expect(causeBefore(p, mtr)?.title).toBe('mismatch');
    expect(causeBefore(p, clone)).toBeUndefined();
    expect(causeBefore(p, step(1, 'mtr', 'failure', { workflow: 'another' }))).toBeUndefined();
    expect(causeBefore({ ...p, restart: undefined }, mtr)).toBeUndefined();
  });

  /** The titles of the failures of the step in the runs before, the oldest first; undefined: it did not fail. */
  const after = (kind: string, ...titles: (string | undefined)[]) =>
    ({
      ...p,
      restart: {
        tries_total: titles.length + 1,
        tries: [
          ...titles.map((title, i) => ({
            id: i,
            number: 5 - titles.length + i,
            status: 'failure',
            failed_steps: title && [step(9, 'mtr', 'failure', { cause: { ...cause(title)!, kind } })],
          })),
          { id: 50, number: 5, status: 'failure' },
        ],
      },
    }) as unknown as PipelineSummary;
  const now = (kind: string, title: string) => ({ kind, title });

  it('tells whether it is the same failure', () => {
    const lost = now('mtr', 'MTR: main.a1 failed: lost');
    const verdictAfter = (...titles: string[]) => verdict(after('mtr', ...titles), mtr, lost);
    expect(verdictAfter(lost.title)).toEqual({ text: 'The same failure as in #4' });
    expect(verdictAfter(lost.title, lost.title + ' (+2 more)')?.text).toBe('The same failure in all 3 attempts');
    expect(verdictAfter('MTR: main.b failed', lost.title)?.text).toBe('The same failure as in #4');
    expect(verdictAfter('MTR: main.a2 failed: lost')).toEqual({
      text: 'A different failure than in #4',
      was: 'In #4 it was: MTR: main.a2 failed: lost',
    });
  });

  it('tells nothing where that is not known', () => {
    expect(verdict(after('mtr', undefined), mtr, now('mtr', 'x'))).toBeUndefined();
    expect(verdict(after('mtr', 'x'), mtr, undefined)).toBeUndefined();
    expect(verdict(after('exit', 'exit code 1'), mtr, now('exit', 'exit code 1'))).toBeUndefined();
    // it is not known of all of them
    const more = after('mtr', 'x', 'x');
    const cut = { ...more, restart: { ...more.restart!, earlier_deleted: true } };
    expect(verdict(cut, mtr, now('mtr', 'x'))?.text).toBe('The same failure as in #4');
  });

  it('tells nothing where another variant of the workflow has its name', () => {
    const runs = after('mtr', 'x');
    const two = { ...runs, workflows: [...runs.workflows, { ...wf, id: 8 }] };
    const taken = { ...runs, reused: [{ name: wf.name, status: 'success' as const }] };
    expect(causeBefore(runs, mtr)?.title).toBe('x');
    for (const p of [two, taken]) {
      expect(causeBefore(p, mtr)).toBeUndefined();
      expect(verdict(p, mtr, now('mtr', 'x'))).toBeUndefined();
    }
  });
});

it('how long all attempts took, if all are known', () => {
  const t = (from: number, to?: number) => ({
    id: from,
    number: from,
    status: 'failure',
    started_at: new Date(from * 1000).toISOString(),
    finished_at: to && new Date(to * 1000).toISOString(),
  });
  const of = (tries: unknown[], total = tries.length) =>
    tookInAll({ ...p, restart: { tries, tries_total: total } } as unknown as PipelineSummary);
  expect(of([t(0, 60), t(100, 130)])).toBe(90);
  expect(of([t(0, 60), t(100)])).toBeUndefined();
  expect(of([t(0, 60)], 2)).toBeUndefined();
  const gone = { tries: [t(0, 60), t(100, 130)], tries_total: 2, earlier_deleted: true };
  expect(tookInAll({ ...p, restart: gone } as unknown as PipelineSummary)).toBeUndefined();
  // it ended since the page was read
  const own = { ...t(100), number: p.number };
  const ended = { started_at: t(100).started_at, finished_at: t(130, 130).finished_at };
  const now = { ...p, ...ended, restart: { tries: [t(0, 60), own], tries_total: 2 } } as unknown as PipelineSummary;
  expect(tookInAll(now)).toBe(90);
  // two at once, and one within another
  expect(of([t(0, 120), t(30, 150)])).toBe(150);
  expect(of([t(30, 60), t(0, 120)])).toBe(120);
});

describe('the brief of a restart', () => {
  it('tells the runs before and what is not run again', () => {
    const text = buildBrief(p, [], new Map(), 'https://ci/p/5');
    expect(text).toMatch(/Restart of: .*#4.* \(pipeline id 40, .*failure.*\); went on from .*mtr/);
    expect(text).toMatch(/2 passed in .*#3 and #4.*, not run again/);
    expect(text).not.toContain('What a restart runs');
    const alone = { ...p, restart: { ...p.restart!, tries: p.restart!.tries.slice(-1) } };
    expect(buildBrief(alone, [], new Map(), '')).toContain('Restart of: a pipeline that was deleted; went on from');
  });

  it('tells the plan the page has, with its key', () => {
    const plan = {
      key: 'k1',
      from_id: 40,
      run: 2,
      credited: 1,
      workflows: [
        {
          name: 'pkg',
          from_step: 'mtr',
          run: 2,
          credited: 1,
          steps: [
            { name: 'build', action: 'credit', reason: 'passed' },
            { name: 'mtr', action: 'run', reason: 'failed' },
          ],
        },
      ],
    } as unknown as RestartPlan;
    const text = planOfBrief(50, plan).join('\n');
    expect(text).toMatch(/pkg.* from .*mtr.*; 2 steps, 1 step is not run again/);
    expect(text).toContain('ci_restart {"pipeline": 50, "plan_key": "k1"}');
    expect(planOfBrief(50, { ...plan, workflows: [] })).toEqual([]);
  });
});
