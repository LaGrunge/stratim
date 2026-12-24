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
import type { PipelineSummary, Step, Workflow } from '../api/types';
import { allCredited, beforeText, creditedOf, ranIn, takenOver, thereLink } from './credited';
import { countSteps, foldOf, treeRows } from './pipeline';

const step = (id: number, name: string, status: Step['status'] = 'success', more: Partial<Step> = {}): Step => ({
  id,
  name,
  status,
  workflow_id: 7,
  workflow: 'w',
  ...more,
});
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
const p = { id: 50, number: 5, repo: 'a/b', status: 'failure', workflows: [wf] } as unknown as PipelineSummary;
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

  it('lead to the step where it ran, unless that run was deleted', () => {
    expect(thereLink('a/b', build)).toMatchObject({
      params: { owner: 'a', repo: 'b', number: '4' },
      search: { step: 11 },
    });
    expect(thereLink('a/b', smoke)).toBeUndefined();
  });

  it('lead there too when the server could not read them now: nothing tells that they were deleted', () => {
    const list = [{ step_id: 13, pipeline_number: 3, name: 'x', status: 'success' as const }];
    const [s] = creditedOf({ ...wf, restart: { credited: list } }) as [Step];
    expect(thereLink('a/b', s)).toMatchObject({ params: { number: '3' }, search: { step: 13 } });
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
    expect(ranIn([build, smoke, { ...build, ran_in: 2 }])).toBe('in 3 runs before');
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
    ];
    expect(takenOver({ reused })).toEqual([
      { n: 2, status: 'success', run: 4 },
      { n: 1, status: 'success', run: 3 },
      { n: 1, status: 'skipped', run: 4 },
    ]);
    expect(takenOver({})).toEqual([]);
  });
});
