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
import type { Cause } from '../api/types';
import {
  agentNote,
  attention,
  confidenceRank,
  countSteps,
  killedNote,
  moveCursor,
  stepKind,
  stepToOpen,
  treeRows,
  workflowCounts,
  workflowKind,
} from './pipeline';
import { kindOf, sameTagged } from './kind';
import { step, summary, workflow } from '../testing';

const cause = (title: string, confidence = 'high'): Cause => ({ kind: 'mtr', title, confidence });

describe('kindOf and stepKind', () => {
  it('maps the statuses', () => {
    expect(kindOf('success')).toBe('ok');
    expect(kindOf('success', 2)).toBe('flaky');
    expect(kindOf('failure')).toBe('fail');
    expect(kindOf('timeout')).toBe('fail');
    expect(kindOf('error')).toBe('fail');
    expect(kindOf('killed')).toBe('killed');
    expect(kindOf('skipped')).toBe('skip');
    expect(kindOf('declined')).toBe('skip');
    expect(kindOf('blocked')).toBe('pend');
    expect(kindOf('running')).toBe('run');
  });
  it('an unknown status is its own kind', () => {
    expect(kindOf('frozen')).toBe('unknown');
  });
  it('an ignored failure passes; an ignored kill is still a kill', () => {
    expect(stepKind(step(1, 'failure', { ignored: true }))).toBe('ok');
    expect(stepKind(step(1, 'killed', { ignored: true }))).toBe('killed');
  });
});

it('opens the step that works, not the service beside it', () => {
  const db = step(1, 'running', { background: true });
  expect(stepToOpen(workflow(1, [db, step(2, 'success'), step(3, 'running')]))?.id).toBe(3);
  expect(stepToOpen(workflow(1, [db, step(2, 'success')]))?.id).toBe(1);
  expect(stepToOpen(workflow(1, [db, step(2, 'failure'), step(3, 'running')]))?.id).toBe(2);
});

describe('countSteps', () => {
  it('counts 0, 1 and 200 steps', () => {
    expect(countSteps(summary([])).total).toBe(0);
    expect(countSteps(summary([workflow(1, [])])).total).toBe(0);
    expect(countSteps(summary([workflow(1, [step(1, 'failure')])]))).toMatchObject({ fail: 1, total: 1 });
    const many = Array.from({ length: 200 }, (_, i) => step(i, i < 3 ? 'failure' : i < 7 ? 'skipped' : 'success'));
    expect(countSteps(summary([workflow(1, many)]))).toMatchObject({ fail: 3, skip: 4, ok: 193, total: 200 });
  });
  it('counts unknown statuses apart', () => {
    expect(countSteps(summary([workflow(1, [step(1, 'frozen')])]))).toMatchObject({ unknown: 1, pend: 0 });
  });
});

describe('workflowCounts', () => {
  it('counts passed of the steps that are not skipped', () => {
    const w = workflow(1, [
      step(1),
      step(2, 'success', { attempts: 2 }),
      step(3, 'failure'),
      step(4, 'skipped'),
      step(5, 'skipped'),
    ]);
    expect(workflowCounts(w)).toEqual({ done: 2, total: 3 });
    expect(workflowCounts(workflow(1, []))).toEqual({ done: 0, total: 0 });
  });
});

describe('agentNote', () => {
  it('tells the agent, by its id once it is gone, and that it is stopping', () => {
    expect(agentNote({ status: 'pending' })).toBe('');
    expect(agentNote({ status: 'running', agent: { id: 4, name: 'amd64-1' } })).toBe('Agent amd64-1');
    expect(agentNote({ status: 'running', agent: { id: 4 } })).toBe('Agent #4');
    expect(agentNote({ status: 'running', agent: { id: 4 }, stopping: true })).toBe(
      'Canceled: agent #4 is stopping it',
    );
    expect(agentNote({ status: 'pending', stopping: true })).toBe('Canceled: waiting for it to stop');
    const waiting = { reason: 'agents_offline', title: 'No agent is at work.', message: 'box is silent.' };
    expect(agentNote({ status: 'pending', waiting })).toBe('No agent is at work.');
    expect(agentNote({ status: 'running', waiting }), 'it started since').toBe('');
  });
});

describe('workflowKind', () => {
  it('of ended steps, the worst of them, whatever the workflow says', () => {
    expect(workflowKind(workflow(1, [step(1), step(2, 'failure')], 'running'))).toBe('fail');
    expect(workflowKind(workflow(1, [step(1), step(2, 'killed')], 'success'))).toBe('killed');
    expect(workflowKind(workflow(1, [step(1), step(2, 'success', { attempts: 2 })], 'running'))).toBe('flaky');
    expect(workflowKind(workflow(1, [step(1, 'skipped'), step(2, 'skipped')], 'success'))).toBe('skip');
    expect(workflowKind(workflow(1, [step(1), step(2, 'skipped')], 'running'))).toBe('ok');
  });
  it('while steps run: running, or failed once one failed', () => {
    expect(workflowKind(workflow(1, [step(1), step(2, 'running'), step(3, 'pending')], 'running'))).toBe('run');
    expect(workflowKind(workflow(1, [step(1, 'failure'), step(2, 'running')], 'running'))).toBe('fail');
    expect(workflowKind(workflow(1, [step(1, 'pending')], 'pending'))).toBe('pend');
  });
  it('without steps, its own status', () => {
    expect(workflowKind(workflow(1, [], 'failure'))).toBe('fail');
  });
});

describe('attention', () => {
  it('groups failures by cause and leads with the surest, most shared one', () => {
    const p = summary([
      workflow(1, [step(1, 'failure', { cause: cause('gtest X') }), step(2, 'failure', { cause: cause('mtr Y') })]),
      workflow(2, [
        step(3, 'failure', { cause: cause('mtr Y') }),
        step(4, 'killed'),
        step(5, 'success', { attempts: 2 }),
      ]),
    ]);
    const g = attention(p, new Map());
    expect(g.map((x) => x.key)).toEqual(['c:mtr Y', 'c:gtest X', 'killed', 'flaky']);
    expect(g[0]).toMatchObject({ first: true, kind: 'cause' });
    expect(g[0]!.steps.map((s) => s.id)).toEqual([2, 3]);
  });
  it('ranks an unknown confidence below low, and no cause last', () => {
    expect(confidenceRank(cause('a', 'low'))).toBeLessThan(confidenceRank(cause('a', 'certain')));
    expect(confidenceRank(cause('a', 'certain'))).toBeLessThan(confidenceRank(undefined));
    const p = summary([
      workflow(1, [
        step(1, 'failure'),
        step(2, 'failure', { cause: cause('odd', 'certain') }),
        step(3, 'failure', { cause: cause('low', 'low') }),
      ]),
    ]);
    expect(attention(p, new Map()).map((g) => g.key)).toEqual(['c:low', 'c:odd', 's:1']);
  });
  it('takes causes from explain over the summary, and is empty with no failures', () => {
    const p = summary([workflow(1, [step(1, 'failure')])]);
    expect(attention(p, new Map([[1, cause('found')]]))[0]!.title).toBe('found');
    expect(attention(summary([workflow(1, [step(1)])]), new Map())).toEqual([]);
  });
  it('tells why a step was killed', () => {
    expect(killedNote(step(1, 'killed', { error: 'stalled 30m' }))).toBe('stalled 30m');
    expect(killedNote(step(1, 'killed', { duration_s: 90 }))).toBe('after 1m 30s');
    expect(killedNote(step(1, 'killed', { duration_s: undefined }))).toBe('stopped');
  });
});

describe('the navigator cursor', () => {
  const p = summary([workflow(1, [step(1), step(2)]), workflow(2, [step(3)])]);
  const rows = treeRows(p, new Set(), 'all', '');

  it('moves by key and clamps at both ends', () => {
    expect(rows.map((r) => r.key)).toEqual(['w1', 's1', 's2', 'w2', 's3']);
    expect(moveCursor(rows, 's2', 1)).toBe('w2');
    expect(moveCursor(rows, 's3', 1)).toBe('s3');
    expect(moveCursor(rows, 'w1', -1)).toBe('w1');
    expect(moveCursor(rows, undefined, 1)).toBe('w1');
    expect(moveCursor([], 's1', 1)).toBeUndefined();
  });
  it('stays on its row when rows above it go', () => {
    const fewer = treeRows(p, new Set([1]), 'all', '');
    expect(moveCursor(fewer, 's3', 0)).toBe('s3');
    expect(moveCursor(fewer, 's3', -1)).toBe('w2');
  });
  it('filters by name and status', () => {
    expect(treeRows(p, new Set(), 'failed', '').map((r) => r.key)).toEqual([]);
    expect(treeRows(p, new Set(), 'all', 'step-3').map((r) => r.key)).toEqual(['w2', 's3']);
  });
});

describe('sameTagged', () => {
  it('names the repositories of one tag, whole where the names are alike too', () => {
    const [col, tests, fork] = ['m/columnstore', 'm/columnstore-tests', 'x/y/columnstore'];
    expect(sameTagged([col, 'm/stratim', col])).toEqual(new Map());
    expect(sameTagged([col, tests, 'm/stratim'])).toEqual(
      new Map([
        [col, 'columnstore'],
        [tests, 'columnstore-tests'],
      ]),
    );
    expect(sameTagged([col, tests, fork])).toEqual(
      new Map([
        [col, col],
        [tests, 'columnstore-tests'],
        [fork, fork],
      ]),
    );
  });
});
