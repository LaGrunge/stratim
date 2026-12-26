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
import type { PullAttempt, PullCommit, PullDetail, WorkflowCell } from '../api/types';
import { pipe, pull } from '../testing';
import { blockerLine, buildMatrix } from './matrix';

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

  // the runs of one check: the statuses per commit, the head last; none: the
  // check is not in that run, "superseded": a newer push stopped it
  const of = (...commits: string[][]) => {
    let id = 0;
    const made = buildMatrix({
      ...detail,
      rows: ['x'],
      commits: commits.map((runs, i) =>
        commit(
          'commit' + i,
          runs.map((s) =>
            s === 'superseded'
              ? attempt(++id, 'killed', [cell('x', 'killed')], { superseded: true })
              : attempt(++id, s, s === 'none' ? [] : [cell('x', s)]),
          ),
          i === commits.length - 1,
        ),
      ),
    });
    return [made.rows[0]!.verdict.text, made.columns.filter((c) => c.brokeIt).map((c) => c.pipelineId)];
  };

  const ok = ['success'];
  const red = ['failure'];
  it('says in the CI line that the run goes on when some of it failed', () => {
    const at = (...failed: string[]) => {
      const cells = [...failed.map((name) => cell(name, 'failure')), cell('test', 'running')];
      const head = pipe(9, 'running', { steps_ok: 57, steps_total: 68 });
      const p = pull(1, 'fix_ci', { head_sha: 'd19463e0', head });
      return blockerLine(
        p,
        buildMatrix({
          pull: { ...p, state: 'open' },
          event_id: 1,
          commits: [commit('d19463e0', [attempt(9, 'running', cells)], true)],
          rows: cells.map((c) => c.name),
        }),
      );
    };
    expect(at('a', 'b', 'c').title).toBe('3 checks fail already on the head d19463e, CI still runs');
    expect(at('a').title).toBe('1 check fails already on the head d19463e, CI still runs');
    expect(at().title).toBe('Some checks fail already on the head d19463e, CI still runs');
    expect(at('a').detail).toBe('57 of 68 steps passed so far · restart what failed now, or wait for the rest');
  });

  it('keeps the verdict of what a restart did not run again', () => {
    const first = attempt(1, 'failure', [
      cell('binaries', 'failure'),
      cell('docs', 'success'),
      cell('test', 'running'),
      cell('web', 'failure'),
      cell('auto', 'success', { flaky: true }),
    ]);
    const again = attempt(2, 'success', [cell('binaries', 'success', { flaky: true })]);
    const pushed = attempt(3, 'killed', [cell('docs', 'killed')], { superseded: true });
    const m = buildMatrix({
      pull: pull(1, 'running', { head_sha: 'head' }),
      event_id: 1,
      commits: [
        commit('first00', [attempt(9, 'success', [cell('web', 'success'), cell('old', 'success')])]),
        commit('head', [first, again, pushed], true),
      ],
      rows: ['binaries', 'docs', 'test', 'web', 'auto', 'old'],
    });
    expect(m.rows.map((r) => r.verdict.text)).toEqual([
      'flake: passed on retry',
      'green',
      'running',
      'red since head',
      'flake: passed on retry',
      'not run on the head',
    ]);
    expect(m.columns.filter((c) => c.brokeIt).map((c) => c.pipelineId)).toEqual([1]);
  });

  it('tells a check as failed as soon as a step of it did, while the others run', () => {
    const failed_step = { id: 7, name: 'build-tarball' };
    const cells = [cell('binaries', 'running', { failed_step }), cell('test', 'running'), cell('docs', 'success')];
    const of = (...before: PullCommit[]) => {
      const head = pipe(9, 'running', { steps_ok: 41, steps_total: 71 });
      const p = pull(1, 'fix_ci', { head_sha: 'd19463e0', head });
      const commits = [...before, commit('d19463e0', [attempt(9, 'running', cells)], true)];
      const m = buildMatrix({
        pull: { ...p, state: 'open' },
        event_id: 1,
        commits,
        rows: ['binaries', 'test', 'docs'],
      });
      return { m, line: blockerLine(p, m).title };
    };
    const { m, line } = of();
    expect(m.rows.map((r) => [r.verdict.text, r.verdict.tone])).toEqual([
      ['failed, still runs', 'fail'],
      ['running', 'run'],
      ['green', 'ok'],
    ]);
    expect(line).toBe('1 check fails already on the head d19463e, CI still runs');
    const green = commit('first000', [attempt(8, 'success', [cell('binaries', 'success')])]);
    expect(of(green).m.rows[0]!.verdict.text).toBe('red since d19463e, still runs');
  });

  it.each([
    ['one run', [red], 'failed', []],
    ['red from the start', [red, ['failure', 'failure']], 'failed on all 3 runs', []],
    ['red on both', [red, red], 'failed on both runs', []],
    ['stopped, then red: one result', [['killed'], red], 'failed', []],
    ['red, stopped, red, never green', [red, ['killed'], red], 'never passed', []],
    ['green, then red', [ok, red, red], 'red since commit1', [2]],
    ['stopped within the red run', [ok, red, ['killed'], red], 'red since commit1', [2]],
    ['skipped within it', [ok, red, ['skipped'], red], 'red since commit1', [2]],
    ['not run within it', [ok, red, ['none'], red], 'red since commit1', [2]],
    ['running within it', [ok, red, ['running'], red], 'red since commit1', [2]],
    ['a commit stopped before it', [ok, ['killed'], red], 'red, last green commit0', []],
    ['a commit skipped before it', [ok, ['skipped'], red], 'red, last green commit0', []],
    ['a commit without the check before it', [ok, ['none'], red], 'red, last green commit0', []],
    ['a commit superseded before it', [ok, ['superseded'], red], 'red, last green commit0', []],
    ['stopped on the red commit itself', [ok, ['killed', 'failure']], 'red since commit1', [3]],
    ['green again between', [red, ok, red], 'red since commit2', [3]],
    ['passed and failed on one commit', [['success', 'failure']], 'red', []],
    ['stopped twice', [['killed', 'killed']], 'killed', []],
    ['superseded, then stopped', [['superseded', 'killed']], 'killed', []],
    ['failed, then stopped', [['failure', 'killed']], 'killed on try 2 only', []],
  ])('blames a commit only when it is known: %s', (_, commits, verdict, broke) => {
    expect(of(...commits)).toEqual([verdict, broke]);
  });
});
