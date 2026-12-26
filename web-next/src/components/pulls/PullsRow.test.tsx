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

import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRootRoute, createRouter, RouterContextProvider } from '@tanstack/react-router';
import { describe, expect, it } from 'vitest';
import { keys } from '../../lib/api/client';
import type { Pipeline, PullDetail, PullView, Step, WorkflowCell } from '../../lib/api/types';
import { pullItems } from '../../lib/model/pullList';
import { TeamContext } from '../Names';
import { PullsRow } from './PullsRow';

const NOW = Date.parse('2026-12-01T12:00:00Z');

const step = (id: number, workflow: string, title?: string): Step => ({
  id,
  name: 'mtr',
  workflow,
  workflow_id: id,
  status: 'failure',
  exit_code: 137,
  cause: title ? { kind: 'mtr', title, confidence: 'high' } : undefined,
});

const run = (id: number, status: string, extra: Partial<Pipeline> = {}): Pipeline => ({
  id,
  repo_id: 2,
  repo: 'o/r',
  number: id,
  trigger: 'pull_request',
  commit: 'abc',
  url: '',
  status,
  steps_total: 10,
  steps_ok: 5,
  steps_failed: 0,
  ...extra,
});

const pull = (bucket: string, head: Pipeline | null, extra: Partial<PullView> = {}): PullView => ({
  repo: 'o/r',
  repo_id: 2,
  number: 12,
  title: 'MCOL-1 A title',
  author: 'anna',
  source_branch: 'feat/x',
  target_branch: 'main',
  draft: false,
  head_sha: 'abcdef0123',
  url: 'https://github.com/o/r/pull/12',
  bucket,
  attempt: 1,
  since: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T11:55:00Z',
  created_at: '2026-11-29T12:00:00Z',
  head,
  workflows: [],
  ...extra,
});

function html(
  p: PullView,
  {
    open = false,
    detail,
    lost = false,
    readAt = NOW,
  }: { open?: boolean; detail?: PullDetail; lost?: boolean; readAt?: number } = {},
): string {
  const qc = new QueryClient();
  if (detail) qc.setQueryData(keys.pull(p.repo, p.number), detail);
  if (lost)
    qc.getQueryCache()
      .find({ queryKey: keys.pull(p.repo, p.number) })!
      .setState({ status: 'error', error: new Error('it broke') });
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <RouterContextProvider router={router as never}>
        <TeamContext value={{ me: 'me', now: NOW, person: () => undefined }}>
          <PullsRow
            it={pullItems([p])[0]!}
            me="me"
            names={new Map()}
            now={NOW}
            readAt={readAt}
            sort="ci"
            mayApprove={false}
            base="main"
            selected={false}
            open={open}
            onToggle={() => undefined}
          />
        </TeamContext>
      </RouterContextProvider>
    </QueryClientProvider>,
  );
}
const text = (h: string) => h.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ');

describe('the marks of a row', () => {
  it('nothing where the forge tells nothing', () => {
    const h = html(pull('green', run(7, 'success')));
    expect(h).not.toMatch(/class="(also|th|rv)/);
  });

  it('a conflict before being behind, both also while it is computed anew', () => {
    const conflict = html(
      pull('green', null, {
        conflict_since: '2026-12-01T10:00:00Z',
        mergeable: 'unknown',
        behind_since: '2026-12-01T09:00:00Z',
      }),
    );
    expect(text(conflict)).toContain('also conflict');
    expect(text(conflict)).not.toContain('behind');
    const behind = pull('green', null, { behind_since: '2026-12-01T09:00:00Z', merge_state: 'unknown' });
    expect(text(html(behind))).toContain('also behind');
    expect(html(pull('green', null, { merge_state: 'blocked' }))).not.toContain('class="also');
  });

  it('the open threads', () => {
    expect(html(pull('green', null, { threads_open: 1 }))).toContain('1 open thread waits for the author');
    expect(html(pull('green', null, { threads_open: 12 }))).toContain('12 open threads wait for the author');
  });

  it('the reviewers with their verdicts, and how many more', () => {
    const h = html(
      pull('green', null, {
        reviewers: [
          { login: 'carl', state: 'changes_requested', team: false, requested: true },
          { login: 'roman', state: 'approved', team: false, requested: false },
          { login: 'denis', team: false, requested: true },
          { login: 'o/team', team: true, requested: true },
        ],
      }),
    );
    expect(h).toContain('carl: requests changes, asked again');
    expect(h).toContain('roman: approved');
    expect(text(h)).toContain('+2');
    expect(h).toContain('denis: asked to review\no/team (team): asked to review');
  });

  it('an approval asked for again does not stand', () => {
    const h = html(
      pull('green', null, { reviewers: [{ login: 'roman', state: 'approved', team: false, requested: true }] }),
    );
    expect(h).toContain('class="r1 wait"');
    expect(h).toContain('roman: approved, asked again');
  });
});

describe('what it waits for', () => {
  const waits = (extra: Partial<PullView>) =>
    html(pull('green', run(7, 'success'), { waiting_since: '2026-11-23T10:00:00Z', ...extra }));

  it('the move, whose it is and for how long, also to who does not see it', () => {
    const h = waits({ group: 'conflicts', mover_role: 'author', movers: ['anna'], also: ['behind'] });
    expect(text(h)).toContain('Rebase 8d its author');
    expect(h).toContain('role="group" aria-label="Waits for"');
    expect(h).toMatch(/class="age over" role="img" aria-label="waits 8 days, since 23 Nov"/);
    expect(text(h)).toContain('also behind');
    expect(text(waits({ group: 'conflicts', mover_role: 'author', movers: ['me'] }))).toContain('Rebase 8d ME you');
  });

  it('the first reviewer, and in a word how many more', () => {
    const asked = (login: string, task_since: string) =>
      ({ login, team: false, requested: true, task: 'review', task_since }) as const;
    const h = waits({
      group: 'awaiting_review',
      mover_role: 'reviewer',
      reviewers: [asked('carl', '2026-11-30T12:00:00Z'), asked('dora', '2026-11-27T12:00:00Z')],
    });
    expect(text(h)).toContain('Review 4d DO dora +1');
    expect(h).toContain('aria-label="and carl 1d"');
  });

  it('that no run is of its commit, and a base that is not the default one', () => {
    const h = html(pull('rerun_ci', null, { also: ['ci_outdated'], target_branch: 'stable' }));
    expect(text(h)).toContain('no build of this commit also Run CI');
    expect(text(h)).toContain('→ stable');
  });
});

it('a failing run ends with what it says: no dot after it when nothing else stands in the way', () => {
  const failing = (extra: Partial<PullView>) =>
    text(
      html(
        pull('fix_ci', run(7, 'running', { eta_s: 48, steps_failed: 1, failed_steps: [step(1, 'failure')] }), extra),
      ),
    );
  expect(failing({})).toMatch(/still running, \d+ of \d+ ok · ETA 48s (?!·)/);
  expect(failing({ also: ['behind'] })).toMatch(/ETA 48s · also behind /);
});

describe('what a row says', () => {
  it('the first cause of a red one, and how many more', () => {
    const failed_steps = [step(1, 'arm'), step(2, 'amd', 'mismatch'), step(3, 'deb', 'mismatch')];
    const h = html(pull('fix_ci', run(7, 'failure', { steps_failed: 3, failed_steps })));
    expect(text(h)).toContain('mtr amd › mtr mismatch +1 more');
    expect(text(h)).toContain('abcdef0');
    expect(h).toContain('href="/r/o/r/pull/12"');
  });

  it('the exit code while the cause is not found', () => {
    const h = html(pull('fix_ci', run(7, 'failure', { steps_failed: 1, failed_steps: [step(1, 'arm')] })));
    expect(text(h)).toContain('exit 137 arm › mtr cause not found yet');
  });

  it('what failed of a run that goes on, and how far it is', () => {
    const failed_steps = [step(1, 'arm'), step(2, 'amd', 'mismatch')];
    const head = run(7, 'running', { eta_s: 48, steps_total: 68, steps_ok: 57, steps_failed: 2, failed_steps });
    const h = html(pull('fix_ci', head));
    expect(text(h)).toContain('Failing · amd › mtr : mismatch +1 more · still running, 57 of 68 ok · ETA 48s');
    expect(text(h)).not.toContain('failed already');
    expect(h).toContain('title="amd › mtr: mismatch"');
    const none = text(html(pull('fix_ci', run(7, 'running', { steps_failed: 1, failed_steps: [step(1, 'arm')] }))));
    expect(none).toContain('Failing · arm › mtr : cause not found yet still running, 5 of 10 ok');
    expect(none).not.toContain('ETA');
  });

  it('the error of a run, whether a step of it ran or not', () => {
    const error = 'steps[3]: no such step';
    expect(text(html(pull('fix_ci', run(7, 'error', { error, steps_ok: 0 }))))).toContain('Did not run ' + error);
    const ran = text(html(pull('fix_ci', run(7, 'error', { error }))));
    expect(ran).toContain('Failed ' + error);
    expect(ran).not.toContain('Did not run');
  });

  it.each([
    ['running', run(7, 'running', { eta_s: 545, steps_failed: 1 }), '5 of 10 steps passed ETA 9m 1 failed already'],
    ['running', run(7, 'pending'), '#7 waits for an agent'],
    ['approve', run(7, 'blocked'), '#7 waits for a maintainer to approve it'],
    ['rerun_ci', run(7, 'killed'), '#7 was stopped before it finished'],
    ['rerun_ci', null, 'No run on the head commit yet'],
    ['green', run(7, 'success'), 'Passed in #7'],
  ])('%s: %#', (bucket, head, says) => {
    expect(text(html(pull(bucket, head))).replaceAll('# 7', '#7')).toContain(says);
  });

  it('the worst checks, the others in a title', () => {
    const workflows = Array.from({ length: 9 }, (_, i) => ({ name: 'w' + i, status: i ? 'success' : 'failure' }));
    const h = html(pull('fix_ci', run(7, 'failure'), { workflows }));
    expect(h.match(/title="w\d: [a-z]+"/g)).toHaveLength(6);
    expect(h).toContain('title="w6: passed\nw7: passed\nw8: passed"');
  });
});

it('counts the ETA down from when the list was read', () => {
  const p = pull('running', run(7, 'running', { eta_s: 545 }));
  expect(text(html(p, { readAt: NOW - 240_000 }))).toContain('ETA 5m');
  expect(text(html(p, { readAt: NOW - 600_000 }))).not.toContain('ETA');
});

describe('what a row opens into', () => {
  const cell = (name: string, status: string, extra: Partial<WorkflowCell> = {}): WorkflowCell => ({
    name,
    pid: 1,
    status,
    flaky: false,
    duration_s: 125,
    ...extra,
  });
  const head = run(7, 'failure', {
    steps_failed: 9,
    failed_steps: [step(1, 'arm', 'mismatch'), step(2, 'amd', 'mismatch')],
    finished_at: '2026-12-01T10:00:00Z',
  });
  const p = pull('fix_ci', head, { workflows: [{ name: 'arm', status: 'failure' }] });
  const detail: PullDetail = {
    pull: p,
    rows: ['arm', 'amd', 'pkg'],
    event_id: 1,
    commits: [
      {
        sha: '1111111aaa',
        is_head: false,
        attempts: [{ attempt: 1, superseded: true, pipeline: run(5, 'killed'), workflows: [cell('arm', 'killed')] }],
      },
      {
        sha: 'abcdef0123',
        is_head: true,
        attempts: [
          { attempt: 1, superseded: false, pipeline: run(6, 'failure'), workflows: [cell('pkg', 'failure')] },
          {
            attempt: 2,
            superseded: false,
            pipeline: head,
            workflows: [
              cell('pkg', 'success', { flaky: true }),
              cell('arm', 'failure', { failed_step: { id: 1, name: 'mtr' } }),
            ],
          },
        ],
      },
    ],
  };

  it('the causes and the checks of the list at once, the runs once read', () => {
    const h = text(html(p, { open: true }));
    expect(h).toContain('Why it is red 1 cause in the first 2 of 9 steps');
    expect(h).toContain('arm › mtr amd › mtr');
    expect(h).toContain('Checks 1 failed');
    expect(h).toContain('Runs Loading…');
  });

  it('then the checks with their durations, and the runs, the newest first', () => {
    const h = html(p, { open: true, detail });
    const t = text(h);
    expect(t).toContain('Checks 1 failed · 1 passed arm mtr 2:05 pkg passed on retry 2:05');
    expect(t).toMatch(/Runs 3 on 2 commits # ?7 abcdef0 · try 2 1 failed 2h # ?6 abcdef0 · try 1 1 failed/);
    expect(t).toContain('superseded');
    expect(h).toContain('class="ln rn old"');
    expect(t).toContain('Opened 2d ago · updated 5m ago');
    expect(h).toContain('href="/r/o/r/p/7?step=1"');
  });

  it('counts the other failed steps of a check, and names them to a screen reader', () => {
    const more = structuredClone(detail);
    more.commits[1]!.attempts[1]!.workflows[1]!.failed_step_names = ['mtr', 'unit', 'size'];
    const h = html(p, { open: true, detail: more });
    expect(text(h)).toMatch(/arm mtr \+2 ?, unit, size failed/);
    expect(h).toContain('title="mtr\nunit\nsize"');
  });

  it('tells a check as failed as soon as a step of it did, though it still runs', () => {
    const now = structuredClone(detail);
    const attempt = now.commits[1]!.attempts[1]!;
    attempt.workflows = [cell('arm', 'running', { failed_step: { id: 1, name: 'mtr' } }), cell('pkg', 'running')];
    const h = html(p, { open: true, detail: now });
    expect(text(h)).toContain('Checks 1 failed · 1 running arm mtr 2:05 pkg running 2:05');
    const checks = h.slice(h.indexOf('pull-checks'));
    expect(checks.match(/aria-label="(failed|running)"/g)?.slice(0, 2)).toEqual([
      'aria-label="failed"',
      'aria-label="running"',
    ]);
  });

  it('keeps the checks of the list while the details are of an older run', () => {
    const newer = pull('running', run(8, 'running'), { workflows: [{ name: 'arm', status: 'running' }] });
    expect(text(html(newer, { open: true, detail }))).toContain('Checks 1 running arm running');
  });

  it('why it did not run, for one that stopped with an error', () => {
    const bad = pull('fix_ci', run(7, 'error', { error: 'no such step', steps_ok: 0 }));
    const t = text(html(bad, { open: true }));
    expect(t).toContain('Why it did not run no such step');
    expect(t).toContain('None: it did not run.');
    expect(t).toContain('Open error');
    // the error may be of the forge: whether a restart helps is not told
    expect(t).not.toContain('restart');
  });

  it('the error of a run some of whose steps ran', () => {
    const t = text(html(pull('fix_ci', run(7, 'error', { error: 'the agent is gone' })), { open: true }));
    expect(t).toContain('Why it failed the agent is gone');
  });

  it('what failed so far of one that runs: it is not red yet', () => {
    const t = text(html(pull('running', { ...head, status: 'running' }), { open: true }));
    expect(t).toContain('Failed so far 1 cause');
    expect(t).not.toContain('Why it is red');
  });

  it('times of a moment ago as just now', () => {
    const at = '2026-12-01T11:59:50Z';
    expect(text(html({ ...p, created_at: at, updated_at: at }, { open: true }))).toContain(
      'Opened just now · updated just now',
    );
  });

  const twelve = Array.from({ length: 12 }, (_, i) => ({ name: 'w' + i, status: i ? 'success' : 'failure' }));

  it('no more of the checks than the list tells, until the details are read', () => {
    const many = pull('fix_ci', head, { workflows: twelve });
    const h = html(many, { open: true });
    expect(text(h)).toContain('Checks first 12: 1 failed · 11 passed');
    expect(h).toContain('These are the first 12, the worst.');
    const eleven = html({ ...many, workflows: twelve.slice(1) }, { open: true });
    expect(eleven).not.toContain('first 1');
    // the details tell all: 14
    const cells = Array.from({ length: 14 }, (_, i) => cell('w' + i, 'success', { pid: i + 1 }));
    const all: PullDetail = {
      ...detail,
      commits: [
        { sha: 'a', is_head: true, attempts: [{ attempt: 1, superseded: false, pipeline: head, workflows: cells }] },
      ],
    };
    const read = text(html(many, { open: true, detail: all }));
    expect(read).toContain('Checks 14 passed');
    expect(read).toMatch(/2 more in # ?7/);
  });

  it('counts every check, also those skipped or of a status it does not know', () => {
    const workflows = ['success', 'skipped', 'declined', 'frozen'].map((status, i) => ({ name: 'w' + i, status }));
    expect(text(html(pull('green', run(7, 'success'), { workflows }), { open: true }))).toContain(
      'Checks 1 passed · 2 skipped · 1 unknown',
    );
  });

  const twice: PullDetail = {
    ...detail,
    rows: ['test'],
    commits: [
      {
        sha: 'a',
        is_head: true,
        attempts: [
          {
            attempt: 1,
            superseded: false,
            pipeline: head,
            workflows: [cell('test', 'failure', { pid: 1 }), cell('test', 'success', { pid: 2 })],
          },
        ],
      },
    ],
  };

  it('tells the checks of a matrix apart', () => {
    const t = text(html(p, { open: true, detail: twice }));
    expect(t).toContain('test (1)');
    expect(t).toContain('test (2)');
  });

  it('the runs by their pipelines, the newest first, whatever the order of the commits', () => {
    const at = (sha: string, ...ids: number[]) => ({
      sha,
      is_head: sha === 'bbb',
      attempts: ids.map((id, i) => ({
        attempt: i + 1,
        superseded: false,
        pipeline: run(id, 'success'),
        workflows: [],
      })),
    });
    const h = html(p, { open: true, detail: { ...detail, commits: [at('aaa', 1, 9), at('bbb', 2, 7)] } });
    expect([...h.matchAll(/mono nm"[^>]*>#(?:<!-- -->)?(\d+)/g)].map((m) => m[1])).toEqual(['9', '7', '2', '1']);
  });

  it('the runs that were declined or canceled as that, not as skipped', () => {
    const attempts = ['declined', 'canceled'].map((status, i) => ({
      attempt: i + 1,
      superseded: false,
      pipeline: run(i + 1, status),
      workflows: [],
    }));
    const t = text(html(p, { open: true, detail: { ...detail, commits: [{ sha: 'a', is_head: true, attempts }] } }));
    expect(t).toMatch(/try 2 canceled .*try 1 declined/);
  });

  it('says that the details could not be read again; the states are then the list’s', () => {
    const now = pull(
      'running',
      { ...head, status: 'running' },
      {
        workflows: [
          { name: 'arm', status: 'failure' },
          { name: 'pkg', status: 'running' },
        ],
      },
    );
    const t = text(html(now, { open: true, detail, lost: true }));
    expect(t).toContain('these are as last read. It broke. Try again');
    expect(t).toContain('Checks 1 failed · 1 running arm mtr 2:05 pkg running');
    expect(t).toMatch(/# ?6/);
  });
});
