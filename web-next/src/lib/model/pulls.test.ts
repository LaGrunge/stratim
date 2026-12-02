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
import type { Pipeline, PullAttempt, PullCommit, PullDetail, PullView, WorkflowCell } from '../api/types';
import { blockerLine, buildMatrix, groupByBucket, myMoves, nextMove } from './pulls';
import { shortAge } from '../time';

function pipe(id: number, status: string, extra: Partial<Pipeline> = {}): Pipeline {
  return {
    id,
    repo_id: 2,
    repo: 'o/r',
    number: id,
    trigger: 'pull_request',
    commit: 'c' + id,
    url: '',
    status,
    steps_total: 10,
    steps_ok: 10,
    steps_failed: 0,
    ...extra,
  };
}

function pull(number: number, bucket: string, extra: Partial<PullView> = {}): PullView {
  return {
    repo: 'o/r',
    repo_id: 2,
    number,
    title: 'PR ' + number,
    draft: false,
    head_sha: 'aaaaaaa1',
    bucket,
    attempt: 1,
    head: null,
    workflows: [],
    ...extra,
  };
}

const cell = (name: string, status: string, extra: Partial<WorkflowCell> = {}): WorkflowCell => ({
  name,
  pid: 1,
  status,
  failed_step: null,
  flaky: false,
  ...extra,
});

function attempt(id: number, status: string, cells: WorkflowCell[], extra: Partial<PullAttempt> = {}): PullAttempt {
  return { pipeline: pipe(id, status), attempt: 1, superseded: false, workflows: cells, ...extra };
}

const commit = (sha: string, attempts: PullAttempt[], head = false): PullCommit => ({
  sha,
  is_head: head,
  attempts: attempts.map((a, i) => ({ ...a, attempt: i + 1 })),
});

describe('groupByBucket', () => {
  it('puts the buckets in their order and an unknown one last', () => {
    const groups = groupByBucket([
      pull(1, 'green'),
      pull(2, 'mystery'),
      pull(3, 'fix_ci'),
      pull(4, 'running'),
      pull(5, 'fix_ci'),
    ]);
    expect(groups.map((g) => g.bucket)).toEqual(['fix_ci', 'running', 'green', 'mystery']);
    expect(groups[0]!.items.map((p) => p.number)).toEqual([3, 5]);
    expect(groups[3]!.meta.title).toBe('mystery');
  });

  it('counts fix CI and rerun CI as the author’s moves', () => {
    expect(myMoves([pull(1, 'fix_ci'), pull(2, 'rerun_ci'), pull(3, 'running'), pull(4, 'green')])).toBe(2);
  });
});

describe('nextMove', () => {
  const step = (cause = true) => ({
    id: 7,
    name: 's',
    workflow: 'w',
    workflow_id: 1,
    status: 'failure',
    ...(cause ? { cause: { kind: 'mtr', title: 't', confidence: 'high' } } : {}),
  });
  const ran = [{ name: 'w', status: 'failure' }];

  it('opens a cause when one is known, else restarts the failed workflows', () => {
    const withCause = pipe(1, 'failure', { failed_steps: [step()] });
    expect(nextMove(pull(1, 'fix_ci', { head: withCause, workflows: ran }))).toEqual({
      t: 'cause',
      label: 'Open cause',
    });
    expect(
      nextMove(pull(1, 'fix_ci', { head: pipe(1, 'failure', { failed_steps: [step(false)] }), workflows: ran })),
    ).toEqual({
      t: 'restart',
      label: 'Restart failed',
      failedOnly: true,
    });
  });

  it('opens the error of a head its config stopped: a restart would stop the same way', () => {
    const error = 'secret "x" is not allowed to be used with pipeline event "pull_request"';
    expect(nextMove(pull(1, 'fix_ci', { head: pipe(1, 'error', { error }) }))).toEqual({
      t: 'error',
      label: 'Open error',
    });
    // an error and a failed step with its cause: the cause comes first
    const both = pipe(1, 'failure', { error, failed_steps: [step()] });
    expect(nextMove(pull(1, 'fix_ci', { head: both, workflows: ran }))).toEqual({ t: 'cause', label: 'Open cause' });
  });

  it('restarts all of a head in which no workflow ran', () => {
    expect(nextMove(pull(1, 'fix_ci', { head: pipe(1, 'failure'), workflows: [] }))).toEqual({
      t: 'restart',
      label: 'Restart',
      failedOnly: false,
    });
  });

  it('restarts a stopped run and asks for a run without one', () => {
    expect(nextMove(pull(1, 'rerun_ci', { head: pipe(1, 'killed') }))).toEqual({
      t: 'restart',
      label: 'Restart',
      failedOnly: false,
    });
    expect(nextMove(pull(1, 'rerun_ci')).t).toBe('run');
    expect(nextMove(pull(1, 'running')).label).toBe('CI running');
  });
});

describe('shortAge', () => {
  const now = Date.parse('2026-12-01T12:00:00Z');
  it('writes minutes, hours and days', () => {
    expect(shortAge('2026-12-01T11:52:00Z', now)).toBe('8m');
    expect(shortAge('2026-12-01T10:00:00Z', now)).toBe('2h');
    expect(shortAge('2026-11-28T12:00:00Z', now)).toBe('3d');
    expect(shortAge(undefined, now)).toBe('');
  });
});

describe('buildMatrix', () => {
  // the mockup's #3312: green on the first commit, arm64 broken by the second,
  // two checks broken by the head; autopilot failed then passed on the head
  const detail: PullDetail = {
    pull: pull(3312, 'fix_ci', { head_sha: 'head' }),
    rows: ['amd64', 'arm64', 'autopilot', 'debian', 'pkg'],
    event_id: 1,
    commits: [
      commit('first00', [
        attempt(1, 'success', [
          cell('amd64', 'success'),
          cell('arm64', 'success'),
          cell('autopilot', 'success'),
          cell('debian', 'success'),
          cell('pkg', 'success'),
        ]),
      ]),
      commit('second0', [
        attempt(2, 'failure', [
          cell('amd64', 'success'),
          cell('arm64', 'failure'),
          cell('autopilot', 'success'),
          cell('debian', 'success'),
        ]),
      ]),
      commit(
        'head',
        [
          attempt(3, 'killed', [cell('amd64', 'killed')], { superseded: true }),
          attempt(4, 'failure', [
            cell('amd64', 'failure'),
            cell('arm64', 'failure'),
            cell('autopilot', 'failure'),
            cell('debian', 'success'),
            cell('pkg', 'success'),
          ]),
          attempt(5, 'failure', [
            cell('amd64', 'failure'),
            cell('arm64', 'failure'),
            cell('autopilot', 'success', { flaky: true }),
            cell('debian', 'killed'),
            cell('pkg', 'success'),
          ]),
        ],
        true,
      ),
    ],
  };
  const m = buildMatrix(detail);
  const verdict = (name: string) => m.rows.find((r) => r.name === name)!.verdict.text;

  it('makes a column per attempt, oldest left, and knows the newest of the head', () => {
    expect(m.columns.map((c) => c.pipelineId)).toEqual([1, 2, 3, 4, 5]);
    expect(m.latest?.pipelineId).toBe(5);
    expect(m.columns[3]!.of).toBe(3);
  });

  it('says since which commit a check is red', () => {
    expect(verdict('amd64')).toBe('red since head');
    expect(verdict('arm64')).toBe('red since second0');
  });

  it('marks the commits that broke a check, not a superseded one', () => {
    expect(m.columns.filter((c) => c.brokeIt).map((c) => c.pipelineId)).toEqual([2, 4]);
  });

  it('tells a flake and a check killed on the last try only', () => {
    expect(verdict('autopilot')).toBe('flake: passed on retry');
    expect(verdict('debian')).toBe('killed on try 3 only');
    expect(verdict('pkg')).toBe('green');
  });

  it('says which checks fail in the CI line', () => {
    const line = blockerLine(detail.pull, m);
    expect(line.title).toBe('2 checks fail on the head head, 2 attempts');
    expect(line.detail).toContain('2 of 5 checks pass');
    expect(line.detail).toContain('1 passed only on retry');
  });

  it('says never passed when a check was red from the start', () => {
    const d: PullDetail = {
      ...detail,
      rows: ['x'],
      commits: [commit('head', [attempt(9, 'failure', [cell('x', 'failure')])], true)],
    };
    expect(buildMatrix(d).rows[0]!.verdict.text).toBe('never passed');
  });
});
