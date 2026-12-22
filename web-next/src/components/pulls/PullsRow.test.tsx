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

function html(p: PullView, { open = false, detail }: { open?: boolean; detail?: PullDetail } = {}): string {
  const qc = new QueryClient();
  if (detail) qc.setQueryData(keys.pull(p.repo, p.number), detail);
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <RouterContextProvider router={router as never}>
        <PullsRow
          it={pullItems([p])[0]!}
          me="me"
          now={NOW}
          sort="ci"
          selected={false}
          open={open}
          onToggle={() => undefined}
        />
      </RouterContextProvider>
    </QueryClientProvider>,
  );
}
const text = (h: string) => h.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ');

describe('what a row says', () => {
  it('the first cause of a red one, and how many more', () => {
    const failed_steps = [step(1, 'arm'), step(2, 'amd', 'mismatch'), step(3, 'deb', 'mismatch')];
    const h = html(pull('fix_ci', run(7, 'failure', { steps_failed: 3, failed_steps })));
    expect(text(h)).toContain('mtr amd › mtr mismatch +1 more');
    expect(text(h)).toContain('abcdef0');
    expect(text(h)).toContain(' 2h ');
    expect(h).toContain('href="/r/o/r/pull/12"');
  });

  it('the exit code while the cause is not found', () => {
    const h = html(pull('fix_ci', run(7, 'failure', { steps_failed: 1, failed_steps: [step(1, 'arm')] })));
    expect(text(h)).toContain('exit 137 arm › mtr cause not found yet');
  });

  it('a config error when no step ran, not when some did', () => {
    const error = 'steps[3]: no such step';
    expect(text(html(pull('fix_ci', run(7, 'error', { error, steps_ok: 0 }))))).toContain('Config error ' + error);
    const ran = text(html(pull('fix_ci', run(7, 'error', { error }))));
    expect(ran).toContain('Failed ' + error);
    expect(ran).not.toContain('Config error');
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

  it('keeps the checks of the list while the details are of an older run', () => {
    const newer = pull('running', run(8, 'running'), { workflows: [{ name: 'arm', status: 'running' }] });
    expect(text(html(newer, { open: true, detail }))).toContain('Checks 1 running arm running');
  });

  it('why it did not run, for a config error', () => {
    const bad = pull('fix_ci', run(7, 'error', { error: 'no such step', steps_ok: 0 }));
    const t = text(html(bad, { open: true }));
    expect(t).toContain('Why it did not run no such step');
    expect(t).toContain('None: the config stopped the run.');
    expect(t).toContain('Open the error');
  });
});
