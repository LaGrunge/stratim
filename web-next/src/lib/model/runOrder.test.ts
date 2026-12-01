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

// Step ordering, ?workflow= deep links and the runs list's phrases.
import { describe, expect, it } from 'vitest';
import type { Cause, Pipeline } from '../api/types';
import { deepLink, inRunOrder, inRunOrderPipeline, lastPassed, runPhrase, workflowPid } from './pipeline';
import { step, summary, workflow } from '../testing';

const ids = (xs: readonly { id: number }[]) => xs.map((x) => x.id);
const at = (min: number) => `2026-12-01T10:${String(min).padStart(2, '0')}:00Z`;

describe('inRunOrder', () => {
  it('orders by pid, not by when a step started', () => {
    // b and c run side by side: c started first, b keeps its place before it
    const steps = [
      step(3, 'success', { pid: 4, started_at: at(1) }),
      step(1, 'success', { pid: 2, started_at: at(5) }),
      step(2, 'running', { pid: 3, started_at: at(3) }),
    ];
    expect(ids(inRunOrder(steps))).toEqual([1, 2, 3]);
  });

  it('is stable from run to run: the same pid values give the same order whatever the statuses', () => {
    const run1 = [step(10, 'success', { pid: 2 }), step(11, 'failure', { pid: 3 }), step(12, 'skipped', { pid: 4 })];
    const run2 = [step(22, 'pending', { pid: 4 }), step(20, 'running', { pid: 2 }), step(21, 'success', { pid: 3 })];
    expect(inRunOrder(run1).map((s) => s.pid)).toEqual(inRunOrder(run2).map((s) => s.pid));
  });

  it('keeps steps not started yet and skipped ones in their place', () => {
    const steps = [
      step(5, 'pending', { pid: 6 }),
      step(4, 'skipped', { pid: 5 }),
      step(1, 'success', { pid: 2, started_at: at(0) }),
    ];
    expect(ids(inRunOrder(steps))).toEqual([1, 4, 5]);
  });

  it('keeps the server order on equal pid values', () => {
    const steps = [step(2, 'success', { pid: 3 }), step(1, 'success', { pid: 3 }), step(0, 'success', { pid: 1 })];
    expect(ids(inRunOrder(steps))).toEqual([0, 2, 1]);
  });

  it('keeps a retried step (passed on its second try) where it was', () => {
    const steps = [
      step(1, 'success', { pid: 2 }),
      step(2, 'success', { pid: 3, attempts: 2 }),
      step(3, 'success', { pid: 4 }),
    ];
    expect(inRunOrder(steps)).toBe(steps);
  });

  it('without a pid on every step, keeps the order the server sent (it reads them by pid)', () => {
    const steps = [step(9, 'success', { pid: 9 }), step(1), step(5, 'success', { pid: 2 })];
    expect(inRunOrder(steps)).toBe(steps);
    const none = [step(3), step(1), step(2)];
    expect(inRunOrder(none)).toBe(none);
  });

  it('gives the same array, and the same summary, when nothing moves', () => {
    const p = summary([workflow(1, [step(1, 'success', { pid: 2 }), step(2, 'success', { pid: 3 })])]);
    expect(inRunOrderPipeline(p)).toBe(p);
  });

  it('orders workflows and their steps, new objects only where something moved', () => {
    const w1 = { ...workflow(1, [step(1, 'success', { pid: 3 }), step(2, 'success', { pid: 4 })]), pid: 1 };
    const w2 = { ...workflow(2, [step(4, 'success', { pid: 7 }), step(3, 'success', { pid: 6 })]), pid: 5 };
    const p = summary([w2, w1]);
    const o = inRunOrderPipeline(p);
    expect(ids(o.workflows)).toEqual([1, 2]);
    expect(o.workflows[0]).toBe(w1);
    expect(ids(o.workflows[1]!.steps)).toEqual([3, 4]);
  });
});

describe('deepLink (?workflow=)', () => {
  const mtr: Cause = { kind: 'mtr', title: 'result mismatch', confidence: 'high', line: 120 };
  const build = (withPid: boolean) => {
    const w1 = workflow(1, [
      step(1),
      step(2, 'failure', { cause: { kind: 'exit', title: 'exit 1', confidence: 'low' } }),
      step(3, 'failure', { cause: mtr }),
    ]);
    const w2 = workflow(2, [step(4), step(5, 'killed')]);
    const w3 = workflow(3, [step(6), step(7, 'success', { attempts: 2 })]);
    return withPid
      ? summary([
          { ...w1, pid: 1 },
          { ...w2, pid: 4 },
          { ...w3, pid: 7 },
        ])
      : summary([w1, w2, w3]);
  };

  it('opens the leading failed step of the workflow at its cause line: the surest cause leads', () => {
    expect(deepLink(build(false), 1, new Map())).toMatchObject({ step: { id: 3 }, line: 120 });
  });

  it('a cause from explain counts too', () => {
    const exp = new Map<number, Cause>([[2, { kind: 'gtest', title: 'boom', confidence: 'high', line: 9 }]]);
    // same confidence: the earliest ended leads; here both are unknown, so the first failed in run order
    expect(deepLink(build(false), 1, exp)?.step?.id).toBe(2);
  });

  it('a workflow with only a killed step opens it, without a line', () => {
    expect(deepLink(build(false), 2, new Map())).toMatchObject({ step: { id: 5 }, line: undefined });
  });

  it('a workflow without failures is shown, not opened', () => {
    const d = deepLink(build(false), 3, new Map());
    expect(d?.workflow.id).toBe(3);
    expect(d?.step).toBeUndefined();
  });

  it('reads the server pid when there is one, else the place from 1', () => {
    expect(deepLink(build(true), 4, new Map())?.workflow.id).toBe(2);
    expect(deepLink(build(true), 2, new Map())).toBeUndefined();
    const p = build(false);
    expect(workflowPid(p, p.workflows[2]!)).toBe(3);
    expect(deepLink(p, 9, new Map())).toBeUndefined();
  });

  it('goes by the pid, not the place, when they differ (pid 1 and pid 3: a workflow between them was left out)', () => {
    const p = summary([
      { ...workflow(1, [step(1)]), pid: 1 },
      { ...workflow(2, [step(2), step(3, 'failure', { cause: mtr })]), pid: 3 },
    ]);
    expect(p.workflows.map((w) => workflowPid(p, w))).toEqual([1, 3]);
    expect(deepLink(p, 3, new Map())).toMatchObject({ workflow: { id: 2 }, step: { id: 3 }, line: 120 });
    // 2 is the second workflow's place, not its pid
    expect(deepLink(p, 2, new Map())).toBeUndefined();
    expect(deepLink(p, 1, new Map())?.workflow.id).toBe(1);
    expect(deepLink(p, 1, new Map())?.step).toBeUndefined();
  });
});

describe('runPhrase and lastPassed', () => {
  const run = (number: number, status: string, extra: Partial<Pipeline> = {}): Pipeline => ({
    id: number,
    repo_id: 1,
    repo: 'o/r',
    number,
    trigger: 'pull_request',
    commit: 'abc',
    url: '',
    status,
    steps_total: 10,
    steps_ok: 7,
    steps_failed: 0,
    ...extra,
  });
  const now = Date.parse(at(59));

  it('says what a run came to', () => {
    expect(runPhrase(run(1, 'success', { started_at: at(0), finished_at: at(44) }), now)).toBe('passed in 44m 0s');
    expect(
      runPhrase(
        run(2, 'failure', {
          steps_failed: 3,
          failed_steps: [step(1, 'failure', { cause: { kind: 'mtr', title: 't', confidence: 'high' } })],
        }),
        now,
      ),
    ).toBe('3 steps failed · mtr');
    expect(runPhrase(run(3, 'failure', { steps_failed: 1 }), now)).toBe('1 step failed');
    expect(runPhrase(run(4, 'running', { steps_failed: 1 }), now)).toBe('running · 7 of 10 passed · 1 failed already');
    expect(runPhrase(run(5, 'pending'), now)).toBe('queued');
    expect(runPhrase(run(6, 'killed'), now)).toBe('killed');
  });

  it('finds the newest passing run before this one', () => {
    const runs = [run(9, 'failure'), run(8, 'success'), run(7, 'success'), run(10, 'success')];
    expect(lastPassed(runs, run(9, 'failure'))?.number).toBe(8);
    expect(lastPassed([run(9, 'failure')], run(9, 'failure'))).toBeUndefined();
  });
});
