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
import { applyEvents } from './apply';
import { event, step, summary, workflow } from '../testing';

const base = () =>
  summary([workflow(1, [step(11, 'success'), step(12, 'running', { duration_s: undefined })], 'running')]);
const ofStep = (p: ReturnType<typeof base>, id: number) => p.workflows[0]!.steps.find((s) => s.id === id)!;

describe('applyEvents', () => {
  it('applies a step event and moves event_id', () => {
    const { summary: p, stale } = applyEvents(base(), [
      event(101, 'step.failed', { workflow_id: 1, step_id: 12, status: 'failure', exit_code: 1, duration_s: 31 }),
    ]);
    expect(stale).toBe(false);
    expect(p.event_id).toBe(101);
    expect(ofStep(p, 12)).toMatchObject({ status: 'failure', exit_code: 1, duration_s: 31 });
  });

  it('skips events at or before event_id, and duplicates', () => {
    const before = base();
    const ev = event(101, 'step.finished', { workflow_id: 1, step_id: 12, status: 'success' });
    const once = applyEvents(before, [
      event(100, 'step.failed', { workflow_id: 1, step_id: 11, status: 'failure' }),
      ev,
    ]);
    const twice = applyEvents(once.summary, [ev]);
    expect(ofStep(once.summary, 11).status).toBe('success');
    expect(twice.summary).toBe(once.summary);
  });

  it('applies out-of-order events in id order', () => {
    const { summary: p } = applyEvents(base(), [
      event(103, 'step.finished', { workflow_id: 1, step_id: 12, status: 'success' }),
      event(102, 'step.started', { workflow_id: 1, step_id: 12, status: 'running' }),
    ]);
    expect(ofStep(p, 12).status).toBe('success');
    expect(p.event_id).toBe(103);
  });

  it('reads anew one that passed, whether it can be deployed is told then', () => {
    const passed = [event(101, 'pipeline.finished', { status: 'success' })];
    const rights = { pull: true, push: true, admin: false, state: 'fresh' as const };
    expect(applyEvents({ ...base(), rights }, passed).stale).toBe(true);
    expect(applyEvents({ ...base(), rights, may_deploy: true }, passed).stale).toBe(false);
    expect(applyEvents({ ...base(), rights, from_fork: true }, passed).stale).toBe(false);
    expect(applyEvents({ ...base(), rights: { ...rights, push: false } }, passed).stale).toBe(false);
  });

  it('shares what did not change', () => {
    const before = base();
    const { summary: p } = applyEvents(before, [event(101, 'pipeline.finished', { status: 'success' })]);
    expect(p.workflows).toBe(before.workflows);
  });

  it('marks the summary stale on an unknown step or workflow, keeping event_id', () => {
    for (const ev of [
      event(101, 'step.finished', { workflow_id: 1, step_id: 99 }),
      event(101, 'workflow.finished', { workflow_id: 9 }),
    ]) {
      const { summary: p, stale } = applyEvents(base(), [ev]);
      expect(stale).toBe(true);
      expect(p.event_id).toBe(100);
    }
  });

  it('a cancel marks the workflows not ended stopping, until each ends', () => {
    const before = summary([workflow(1, [step(11)], 'running'), workflow(2, [step(21)], 'success')], {
      status: 'running',
    });
    const { summary: killed, stale } = applyEvents(before, [
      event(101, 'pipeline.finished', { status: 'killed', ts: 'T' }),
    ]);
    expect(stale).toBe(true); // by whom, only a new read tells
    expect(
      applyEvents({ ...before, canceled: { by: 'user' } }, [event(101, 'pipeline.finished', { status: 'killed' })])
        .stale,
    ).toBe(false);
    expect(killed.workflows[0]).toMatchObject({ status: 'running', stopping: true, stopping_since: 'T' });
    expect(killed.workflows[1]).toBe(before.workflows[1]);
    const { summary: ended } = applyEvents(killed, [
      event(102, 'workflow.finished', { workflow_id: 1, status: 'killed' }),
    ]);
    expect(ended.workflows[0]!.status).toBe('killed');
    expect(ended.workflows[0]).not.toHaveProperty('stopping');
    expect(ended.workflows[0]).not.toHaveProperty('stopping_since');
  });

  it('asks for a new read when a workflow starts on an agent not known yet', () => {
    const started = event(101, 'workflow.started', { workflow_id: 1, status: 'running' });
    expect(applyEvents(base(), [started]).stale).toBe(true);
    const known = base();
    known.workflows[0]!.agent = { id: 4 };
    expect(applyEvents(known, [started]).stale).toBe(false);
  });

  it('asks for a new read when a workflow runs again: all its steps start over', () => {
    const requeued = event(101, 'workflow.requeued', { workflow_id: 1, status: 'pending', attempt: 2 });
    expect(applyEvents(base(), [requeued]).stale).toBe(true);
  });

  it('drops the lines of the cause of a step whose log was deleted, and keeps the rest', () => {
    const p = base();
    const s = p.workflows[0]!.steps[0]!;
    const cause = { kind: 'gtest', title: 'A.B failed', confidence: 'high', untrusted: true };
    s.status = 'failure';
    s.cause = { ...cause, line: 7, excerpt: [{ n: 7, text: 'a line' }] } as never;
    const ev = event(101, 'step.log_deleted', { workflow_id: 1, step_id: s.id, status: 'failure' });
    const { summary, stale } = applyEvents(p, [ev]);
    expect(stale).toBe(false);
    expect(summary.workflows[0]!.steps[0]).toEqual({ ...s, cause });
  });

  it('asks for a new read on pipeline.started and pipeline.blocked', () => {
    expect(applyEvents(base(), [event(101, 'pipeline.started', { status: 'running' })]).stale).toBe(true);
    expect(applyEvents(base(), [event(101, 'pipeline.approved', { status: 'pending' })]).stale).toBe(true);
    expect(applyEvents(base(), [event(101, 'pipeline.finished', { status: 'declined' })]).stale).toBe(true);
    expect(applyEvents(base(), [event(101, 'pipeline.blocked', { status: 'blocked' })]).stale).toBe(true);
    expect(applyEvents(base(), [event(101, 'pipeline.finished', { status: 'error' })]).stale).toBe(true);
    expect(applyEvents(base(), [event(101, 'pipeline.finished', { status: 'failure' })]).stale).toBe(false);
  });

  it('asks for a new read as the after of a step begins, and as such a step ends', () => {
    const p = summary([workflow(1, [step(11, 'running', { after: { status: 'pending' } }), step(12, 'running')])]);
    const of = (type: string, step_id: number) =>
      applyEvents(p, [event(101, type, { workflow_id: 1, step_id, status: 'running' })]).stale;
    expect(of('step.after', 11)).toBe(true);
    expect(of('step.failed', 11)).toBe(true);
    expect(of('step.finished', 11)).toBe(true);
    expect(of('step.finished', 12)).toBe(false);
  });

  it('a step started again is a retry: the last run is cleared and attempts counted', () => {
    const p0 = summary([
      workflow(1, [
        step(11, 'failure', { exit_code: 1, finished_at: 'x', cause: { kind: 'exit', title: 't', confidence: 'low' } }),
      ]),
    ]);
    const { summary: p } = applyEvents(p0, [
      event(101, 'step.started', { workflow_id: 1, step_id: 11, status: 'running', ts: 'T' }),
    ]);
    const s = ofStep(p, 11);
    expect(s).toMatchObject({ status: 'running', started_at: 'T', attempts: 2 });
    expect(s.finished_at).toBeUndefined();
    expect(s.duration_s).toBeUndefined();
    expect(s.exit_code).toBeUndefined();
    expect(s.cause).toBeUndefined();
  });

  it('step.explained sets the cause, an unknown event type passes', () => {
    const cause = { kind: 'mtr', title: 'x', line: 3, confidence: 'high' };
    const { summary: p, stale } = applyEvents(base(), [
      event(101, 'step.explained', { workflow_id: 1, step_id: 11, status: 'failure', cause }),
      event(102, 'step.renamed', { workflow_id: 1, step_id: 11 }),
    ]);
    expect(stale).toBe(false);
    expect(ofStep(p, 11).cause).toEqual(cause);
    expect(p.event_id).toBe(102);
  });

  it('ignores events of another pipeline', () => {
    const before = base();
    const { summary: p } = applyEvents(before, [event(101, 'pipeline.finished', { pipeline_id: 8 })]);
    expect(p).toBe(before);
  });
});
