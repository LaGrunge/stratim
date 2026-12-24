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
import { blockerLine, buildMatrix, causeGroups, groupByBucket, headLine, nextMove, runWord, stopError } from './pulls';
import { myMoves } from './moves';
import { began, shortAge, shortAgo } from '../time';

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
      label: 'Restart from failed',
      failedOnly: true,
    });
  });

  it('opens the error of a head that stopped before a step failed', () => {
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
    expect(nextMove(pull(1, 'rerun_ci', { source_branch: 'fix' })).t).toBe('run');
    expect(nextMove(pull(1, 'running')).label).toBe('CI running');
  });
});

describe('headLine', () => {
  const failed = (id: number, title?: string) => ({
    id,
    name: 's' + id,
    workflow: 'w',
    workflow_id: 1,
    status: 'failure',
    ...(title ? { cause: { kind: 'mtr', title, confidence: 'high' } } : {}),
  });
  const line = (bucket: string, status: string, extra: Partial<Pipeline> = {}) =>
    headLine(pull(1, bucket, { head: pipe(7, status, extra) }));

  it('tells an error whether any step ran, and leaves it to a failed step when there is one', () => {
    const error = 'could not load config from forge: 502';
    const none = { steps_ok: 0, steps_failed: 0 };
    expect(line('fix_ci', 'error', { error, ...none })).toEqual({ t: 'error', error, word: 'did not run' });
    expect(line('fix_ci', 'error', { error })).toEqual({ t: 'error', error, word: 'failed' });
    expect(line('fix_ci', 'error', { error, failed_steps: [failed(1)] })).toMatchObject({ t: 'failed' });
    expect(line('fix_ci', 'failure')).toEqual({ t: 'red' });
    expect(stopError(pipe(1, 'error', { error, failed_steps: [failed(1)] }))).toBeUndefined();
    expect(stopError(null)).toBeUndefined();
  });

  it('counts the other causes exactly only when every failed step is named', () => {
    const more = (steps_failed: number, ...titles: string[]) => {
      const l = line('fix_ci', 'failure', { steps_failed, failed_steps: titles.map((t, i) => failed(i, t)) });
      return l.t === 'failed' && l.more;
    };
    expect(more(1, 'a')).toBe('');
    expect(more(3, 'a', 'b', 'a')).toBe('+1 more');
    expect(more(5, 'a', 'b', 'c', 'd', 'e')).toBe('+4 more');
    expect(more(9, 'a', 'b', 'c', 'd', 'e')).toBe('+4 or more');
    expect(more(9, 'a', 'a', 'a', 'a', 'a')).toBe('9 steps failed');
  });

  it.each([
    ['killed', 'stopped', '#7 was stopped before it finished'],
    ['canceled', 'canceled', '#7 was canceled before it finished'],
    ['declined', 'declined', 'A maintainer declined to run #7'],
    ['skipped', 'skipped', '#7 was skipped: nothing in it ran'],
  ])('of a run that is %s', (status, word, text) => {
    expect(runWord(status)).toBe(word);
    expect(line('rerun_ci', status)).toEqual({ t: 'stopped', text });
  });

  it('of the others', () => {
    expect(['success', 'failure', 'pending', 'frozen'].map(runWord)).toEqual(['passed', 'failed', 'waiting', 'frozen']);
    expect(headLine(pull(1, 'rerun_ci'))).toEqual({ t: 'norun' });
    expect(line('approve', 'blocked').t).toBe('approve');
    expect(line('running', 'pending').t).toBe('queued');
    expect(line('running', 'running').t).toBe('running');
    expect(line('green', 'success').t).toBe('passed');
    expect(line('later', 'success').t).toBe('unknown');
  });

  it('groups the failed steps by cause, those found first', () => {
    const g = causeGroups([failed(1), failed(2, 'x'), failed(3, 'x'), failed(4)]);
    expect(g.map((x) => [x.cause?.title, x.steps.map((s) => s.id)])).toEqual([
      ['x', [2, 3]],
      [undefined, [1]],
      [undefined, [4]],
    ]);
  });
});

describe('began', () => {
  const at = (day: number, h: number, m: number) => new Date(2026, 11, day, h, m);
  const now = at(22, 1, 30).getTime();
  it('is the clock of today, and how long ago of before', () => {
    expect(began(at(22, 0, 5).toISOString(), now)).toBe('00:05');
    // yesterday by the calendar, though not a whole day ago
    expect(began(at(21, 23, 55).toISOString(), now)).toBe('1h');
    expect(began(at(21, 23, 55).toISOString(), at(22, 0, 15).getTime())).toBe('20m');
    expect(began(at(21, 2, 0).toISOString(), now)).toBe('23h');
    expect(began(at(19, 22, 0).toISOString(), now)).toBe('2d');
    expect(began(undefined, now)).toBe('');
  });
  it('is the clock of one ahead of ours, over midnight too', () => {
    expect(began(at(22, 1, 31).toISOString(), now)).toBe('01:31');
    expect(began(at(22, 0, 0).toISOString(), at(21, 23, 59).getTime())).toBe('00:00');
  });
});

describe('shortAge', () => {
  const now = Date.parse('2026-12-01T12:00:00Z');
  it('writes minutes, hours and days', () => {
    expect(shortAge('2026-12-01T11:52:00Z', now)).toBe('8m');
    expect(shortAge('2026-12-01T10:00:00Z', now)).toBe('2h');
    expect(shortAge('2026-11-28T12:00:00Z', now)).toBe('3d');
    expect(shortAge(undefined, now)).toBe('');
    expect(shortAgo('2026-12-01T11:52:00Z', now)).toBe('8m ago');
    expect(shortAgo('2026-12-01T11:59:50Z', now)).toBe('just now');
    expect(shortAgo(undefined, now)).toBe('');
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
