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

// Pipelines that failed and the plans of their restarts, a state each, there after
// POST /__fixture/restarts; and a plan for any other pipeline that failed.
import type { PlanStep, PlanWorkflow, RestartPlan } from '../src/lib/api/types.ts';
import type { PipelineSummary, Reused, Step, Workflow } from '../src/lib/api/types.ts';
import { logs, logSpec, ME, REPO, REPO_ID } from './data.ts';

const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
const U = 'pr-ubuntu24.04-11.8';
const R = 'pr-rockylinux9-11.8';
const D = 'pr-debian13-11.8';
const SEVEN = [U, R, D, 'pr-ubuntu22.04-11.8', 'pr-ubuntu24.04-11.4', 'pr-rockylinux8-11.8', 'pr-debian12-11.4'];

/** The steps of a workflow, in its order, with the seconds each takes. */
const STEPS: [string, number][] = [
  ['clone', 7],
  ['checkout-server', 35],
  ['submodules', 21],
  ['build', 2412],
  ['cmapi-build', 81],
  ['createrepo', 14],
  ['pkg', 26],
  ['publish-pkg', 22],
  ['smoke', 184],
  ['smokelog', 12],
  ['cmapi-test', 482],
  ['cmapilog', 11],
  ['mtr', 4008],
  ['mtrlog', 19],
  ['publish-mtrlog', 7],
];
const SECS = new Map(STEPS);
const NAMES = STEPS.map(([n]) => n);
const FRESH = ['clone', 'checkout-server'];
const FINAL = new Map([
  ['smokelog', 'smoke'],
  ['mtrlog', 'mtr'],
  ['publish-mtrlog', 'mtrlog'],
]);
const LATER = ['mtr', 'mtrlog', 'publish-mtrlog'];
const PACKED = ['createrepo', 'pkg', 'publish-pkg', 'smoke', 'smokelog'];

interface Failed {
  name: string;
  /** the step that failed, none of one that passed */
  at?: string;
  /** those that did not run */
  skipped?: string[];
}

interface State {
  number: number;
  pr: string;
  title: string;
  source: string;
  wfs: Failed[];
  /** its plan, as it is after /__fixture/plan too; none: the server does not tell it */
  plan?: (moved: boolean) => RestartPlan;
}

const run = (name: string, reason: string, why: string, more: Partial<PlanStep> = {}): PlanStep => ({
  ref: name,
  name,
  kind: 'step',
  action: 'run',
  reason,
  why,
  estimate_s: SECS.get(name),
  ...more,
});
const credit = (name: string, from: number): PlanStep =>
  run(name, 'passed', 'it passed', { action: 'credit', pipeline_number: from });

/** The plan of a workflow that goes on from a step: those in skipped did not run. */
function goesOn(
  name: string,
  n: number,
  at: string,
  skipped: string[] = [],
  more: Partial<PlanWorkflow> = {},
): PlanWorkflow {
  const steps = NAMES.map((s): PlanStep => {
    if (FRESH.includes(s)) return run(s, 'clone', 'every run starts with a checkout of its own', { kind: 'clone' });
    if (s === at) return run(s, 'failed', 'it failed');
    const of = FINAL.get(s);
    if (of && (of === at || skipped.includes(s) || LATER.includes(s)))
      return run(s, 'finalizer', 'it is a finalizer, which runs at the end', { kind: 'finalizer' });
    if (skipped.includes(s)) return run(s, 'not_run', 'it did not run, as the workflow stopped before it');
    return credit(s, n);
  });
  return planned(name, steps, { from_step: at, ...more });
}

function planned(name: string, steps: PlanStep[], more: Partial<PlanWorkflow>): PlanWorkflow {
  // cmapi goes beside the rest
  const take = (list: PlanStep[]) =>
    list.reduce((sum, s) => sum + (s.name.startsWith('cmapi') ? 0 : (s.estimate_s ?? 0)), 0);
  const runs = steps.filter((s) => s.action === 'run');
  return {
    name,
    status: 'failure',
    file: '.woodpecker.jsonnet',
    steps,
    run: runs.length,
    credited: steps.length - runs.length,
    estimate_s: take(runs),
    whole_s: take(steps),
    ...more,
  };
}

/** Steps of it name no inputs. */
function whole(name: string): PlanWorkflow {
  return planned(
    name,
    NAMES.map((s) => run(s, 'whole', 'its workflow runs whole')),
    {
      whole_reason: 'undeclared',
      whole: 'no `inputs` tell what mtr, mtrlog and publish-mtrlog would need of the steps that passed',
      whole_of: ['mtr', 'mtrlog', 'publish-mtrlog'],
      mind: [
        { code: 'add_inputs', step: 'mtr', text: 'mtr names no inputs', add: 'inputs:\n  - pkg/packages' },
        {
          code: 'add_inputs',
          step: 'mtrlog',
          text: 'mtrlog names no inputs',
          add: 'inputs: []',
          without_outputs: ['mtr'],
        },
        {
          code: 'add_inputs',
          step: 'publish-mtrlog',
          text: 'publish-mtrlog names no inputs',
          add: 'inputs: []',
          without_outputs: ['mtrlog'],
        },
      ],
    },
  );
}

/** The files of pkg expired: it runs again for mtr. */
function expired(name: string, n: number): PlanWorkflow {
  const w = goesOn(name, n, 'mtr');
  const steps = w.steps.map((s): PlanStep => {
    if (s.name === 'pkg')
      return run('pkg', 'files_gone', 'mtr needs its output packages: it expired', {
        of: 'mtr',
        gone: { name: 'packages', expired_at: iso(Date.now() - 86_400_000) },
      });
    return ['publish-pkg', 'smoke', 'smokelog'].includes(s.name)
      ? run(s.name, 'after', 'it comes after pkg, which runs', { of: 'pkg' })
      : s;
  });
  return planned(name, steps, {
    from_step: 'pkg',
    mind: [
      { code: 'optional_gone', step: 'mtr', text: 'mtr starts without the files of smoke/server-log, which expired' },
    ],
  });
}

const plan = (n: number, workflows: PlanWorkflow[], passed: string[] = []): RestartPlan => ({
  from_number: n,
  // they run at once
  estimate_s: Math.max(...workflows.map((w) => w.estimate_s ?? 0)),
  whole_s: Math.max(...workflows.map((w) => w.whole_s ?? 0)),
  whole_pipeline_s: 7020,
  next: 'a restart with this key as plan_key does what the plan tells, with the config the pipeline ran with',
  workflows,
  reused: passed.map((name): Reused => ({ name, pipeline_number: n, status: 'success' })),
});

const JOINS = { title: 'MCOL-5512: Fix join pushdown for nullable keys', source: 'fix/mcol-5512-null-join' };
const FRAMES = { title: 'MCOL-6021: Window range frames over decimals', source: 'fix/mcol-6021-window' };
const SPILL = { title: 'MCOL-5988: Spill hash joins to disk by partition', source: 'feature/spill-join' };
const one: Failed[] = [{ name: U, at: 'mtr' }, { name: R }, { name: D }];

const STATES: State[] = [
  {
    number: 4631,
    pr: '3871',
    ...JOINS,
    wfs: one,
    plan: (moved) =>
      moved
        ? plan(4631, [expired(U, 4631), goesOn(R, 4631, 'smoke', LATER)], [D])
        : plan(4631, [goesOn(U, 4631, 'mtr')], [R, D]),
  },
  { number: 4661, pr: '3890', ...JOINS, wfs: one, plan: () => plan(4661, [whole(U)], [R, D]) },
  { number: 4662, pr: '3891', ...FRAMES, wfs: one, plan: () => plan(4662, [expired(U, 4662)], [R, D]) },
  {
    number: 4663,
    pr: '3892',
    ...SPILL,
    // as TestRestartOfTwoWorkflows of the server: each failed at another step, one passed
    wfs: [
      { name: U, at: 'smoke', skipped: LATER },
      { name: R, at: 'build', skipped: [...PACKED, ...LATER] },
      { name: D },
    ],
    plan: () => plan(4663, [goesOn(U, 4663, 'smoke', LATER), goesOn(R, 4663, 'build', [...PACKED, ...LATER])], [D]),
  },
  {
    number: 4664,
    pr: '3893',
    ...FRAMES,
    wfs: [U, R, D].map((name) => ({ name, at: 'mtr' })),
    plan: () =>
      plan(
        4664,
        [U, R, D].map((name) => goesOn(name, 4664, 'mtr')),
      ),
  },
  {
    number: 4665,
    pr: '3894',
    ...FRAMES,
    wfs: SEVEN.map((name, i) => (i % 2 ? { name, at: 'smoke', skipped: LATER } : { name, at: 'mtr' })),
    plan: () =>
      plan(
        4665,
        SEVEN.map((name, i) => (i % 2 ? goesOn(name, 4665, 'smoke', LATER) : goesOn(name, 4665, 'mtr'))),
      ),
  },
  { number: 4666, pr: '3895', ...JOINS, wfs: [{ name: U }, { name: R }, { name: D }] },
  // it was restarted while others ran on: one still does, one waits for its rerun
  {
    number: 4667,
    pr: '3896',
    ...SPILL,
    wfs: one,
    plan: () => {
      const made = plan(4667, [goesOn(U, 4667, 'mtr')], ['lint']);
      made.reused!.push(
        { name: R, pipeline_number: 4660, status: 'running' },
        { name: D, pipeline_number: 4667, status: 'failure', awaits_rerun: true },
      );
      return made;
    },
  },
  // the server does not tell the plan
  { number: 4682, pr: '3900', ...JOINS, wfs: one },
];

const idOf = (number: number) => number + 5000;

function build(d: State, now: number): PipelineSummary {
  const id = idOf(d.number);
  let n = 0;
  const end = now - 480_000;
  const workflows = d.wfs.map((w, wi): Workflow => {
    const ran = STEPS.filter(([s]) => !w.skipped?.includes(s));
    const begin = end - ran.reduce((sum, [s, secs]) => sum + (s.startsWith('cmapi') ? 0 : secs), 0) * 1000;
    let t = begin;
    const steps = STEPS.map(([name, secs]): Step => {
      const s: Step = {
        id: id * 1000 + n,
        pid: ++n,
        name,
        workflow_id: id * 10 + wi,
        workflow: w.name,
        status: name === w.at ? 'failure' : w.skipped?.includes(name) ? 'skipped' : 'success',
      };
      if (s.status !== 'skipped') {
        s.started_at = iso(t);
        s.finished_at = iso(t + secs * 1000);
        s.duration_s = secs;
        s.exit_code = s.status === 'failure' ? 1 : 0;
        if (!name.startsWith('cmapi')) t += secs * 1000;
      }
      if (name === w.at && name === 'mtr')
        s.cause = { kind: 'mtr', title: MTR_CAUSE, line: 18_402, confidence: 'high', untrusted: true };
      logs.set(
        s.id,
        logSpec(
          name === 'mtr' ? 'mtr: columnstore/bugfixes' : name,
          secs,
          s.cause && { status: 'failure', cause: s.cause },
        ),
      );
      return s;
    });
    return {
      id: id * 10 + wi,
      pid: wi + 1,
      name: w.name,
      status: w.at ? 'failure' : 'success',
      started_at: iso(begin),
      finished_at: iso(end),
      steps,
    };
  });
  const all = workflows.flatMap((w) => w.steps);
  const failed = all.filter((s) => s.status === 'failure').length;
  const started = Math.min(...workflows.map((w) => Date.parse(w.started_at!)));
  const commit = (d.number * 7919).toString(16).padStart(10, 'a');
  return {
    id,
    repo_id: REPO_ID,
    repo: REPO,
    number: d.number,
    trigger: 'pull_request',
    branch: 'develop',
    source_branch: d.source,
    target_branch: 'develop',
    commit,
    pull_request: d.pr,
    title: d.title,
    author: ME,
    status: failed ? 'failure' : 'success',
    created_at: iso(started - 20_000),
    started_at: iso(started),
    finished_at: iso(end),
    steps_total: all.filter((s) => s.status !== 'skipped').length,
    steps_ok: all.filter((s) => s.status === 'success').length,
    steps_failed: failed,
    url: '',
    commit_url: `https://github.com/${REPO}/commit/${commit}`,
    pull_request_url: `https://github.com/${REPO}/pull/${d.pr}`,
    event_id: 0,
    rights: {},
    workflows,
  };
}

/** A restart of U from mtr, of one of the pipelines above or of another restart. */
function restarted(now: number, of: PipelineSummary[], number: number, status: 'running' | 'success' | 'failure') {
  const id = idOf(number);
  const [last] = of.slice(-1) as [PipelineSummary];
  const first = of[0]!;
  const ran = status === 'running' ? 684 : 4120;
  const start = now - ran * 1000 - (status === 'running' ? 0 : 300_000);
  const before = first.workflows[0]!.steps;
  let t = start;
  const here = ['clone', 'checkout-server', 'mtr', 'mtrlog', 'publish-mtrlog'];
  const steps = here.map((name, n): Step => {
    const secs = SECS.get(name)!;
    const is = name === 'mtr' ? status : status === 'running' && n > 2 ? 'pending' : 'success';
    const s: Step = {
      id: id * 1000 + n,
      pid: n + 1,
      name,
      workflow_id: id * 10,
      workflow: U,
      status: is,
    };
    if (is !== 'pending') s.started_at = iso(t);
    if (is === 'success' || is === 'failure') {
      t += secs * 1000;
      Object.assign(s, { finished_at: iso(t), duration_s: secs, exit_code: is === 'failure' ? 1 : 0 });
    }
    if (is === 'failure')
      s.cause = { kind: 'mtr', title: OTHER_CAUSE, line: 9_120, confidence: 'high', untrusted: true };
    logs.set(
      s.id,
      logSpec(
        name === 'mtr' ? 'mtr: columnstore/bugfixes' : name,
        secs,
        s.cause && { status: 'failure', cause: s.cause, log: { lost: true } },
      ),
    );
    return s;
  });
  const credited = before
    .filter((s) => !here.includes(s.name))
    .map((s) => ({
      step_id: s.id,
      // of a third run some are of the first, whose log is gone
      pipeline_number: first.number,
      pipeline_id: first.id,
      name: s.name,
      kind: 'step',
      status: 'success',
      started_at: s.started_at,
      finished_at: s.finished_at,
      log_gone: (of.length > 1 && s.name === 'smoke') || undefined,
    }));
  const p: PipelineSummary = {
    ...first,
    id,
    number,
    status,
    created_at: iso(start - 20_000),
    started_at: iso(start),
    finished_at: status === 'running' ? undefined : iso(t),
    eta_s: status === 'running' ? 3400 : undefined,
    steps_total: here.length,
    steps_ok: steps.filter((s) => s.status === 'success').length,
    steps_failed: status === 'failure' ? 1 : 0,
    steps_credited: credited.length,
    failed_steps: steps.filter((s) => s.status === 'failure'),
    workflows: [
      {
        id: id * 10,
        pid: 1,
        name: U,
        status,
        started_at: iso(start),
        finished_at: status === 'running' ? undefined : iso(t),
        steps,
        restart: {
          text: `goes on from mtr, ${credited.length} steps not run again (#${first.number})`,
          from_step: 'mtr',
          credited,
        },
      },
    ],
    reused: [
      { name: R, workflow_id: first.workflows[1]!.id, pipeline_number: first.number, status: 'success' },
      {
        name: D,
        variant: of.length > 1 ? 'ARCH=arm64' : undefined,
        workflow_id: first.workflows[2]!.id,
        pipeline_number: first.number,
        status: 'success',
        other_variables: of.length > 1 ? ['MTR_SUITE', 'SANITIZER', 'MTR_FORCE'] : undefined,
      },
      ...first.workflows.slice(3).map(
        (w): Reused => ({
          name: w.name,
          workflow_id: w.id,
          pipeline_number: first.number,
          status: 'success',
        }),
      ),
    ],
  };
  p.restart = { tries: [], tries_total: of.length + 1, from_steps: ['mtr'], saved_s: 2760 };
  p.restart.tries = [...of, p].map((x) => ({
    id: x.id,
    number: x.number,
    status: x.status,
    started_at: x.started_at,
    finished_at: x.finished_at,
    failed_steps: x.workflows.flatMap((w) => w.steps).filter((s) => s.status === 'failure'),
  }));
  for (const c of credited) if (c.log_gone) logs.delete(c.step_id);
  last.workflows[0]!.superseded_by = number;
  return p;
}
// as the server makes them
const MTR_CAUSE = 'MTR: columnstore/bugfixes.mcol-5512 failed: Result content mismatch';
const OTHER_CAUSE = 'MTR: columnstore/basic.mcol-4801 failed: At line 41: query failed: 2013: Lost connection';

/** After the failed ones their restarts: 4671 runs, 4672 passed, 4674 is the third and failed for another cause. */
export function failedPipelines(now: number): PipelineSummary[] {
  const all = STATES.map((d) => build(d, now));
  const again = (number: number, more: Partial<State> = {}) =>
    build({ ...STATES[0]!, number, pr: String(number - 800), ...more }, now - 7_200_000);
  const [a, b, c] = [again(4670), again(4669), again(4668)];
  const second = restarted(now - 4_800_000, [c], 4673, 'failure');
  const mtr = second.workflows[0]!.steps.find((s) => s.name === 'mtr')!;
  mtr.cause!.title = MTR_CAUSE;
  logs.get(mtr.id)!.lost = false;
  // ten workflows, of which one failed
  const ten = again(4675);
  const like = ten.workflows[1]!;
  for (let i = ten.workflows.length; i < 10; i++)
    ten.workflows.push({ ...like, id: ten.id * 10 + i, pid: i + 1, name: `pr-variant${i}-11.8`, steps: [] });
  return [
    ...all,
    ten,
    restarted(now, [ten], 4676, 'failure'),
    a,
    b,
    c,
    second,
    restarted(now, [a], 4671, 'running'),
    restarted(now, [b], 4672, 'success'),
    restarted(now, [c, second], 4674, 'failure'),
  ];
}

/** The pipelines whose plan changed, and the restart that passed since, if that is all: POST /__fixture/plan?number=&passed=. */
const moved = new Map<number, number>();
export const movePlan = (number: number, passed = 0) => void moved.set(number, passed);
export const resetPlans = () => moved.clear();

/** The plan of a pipeline that failed; none: it is not to be had now. */
export function planOf(p: PipelineSummary): RestartPlan | undefined {
  const state = STATES.find((d) => idOf(d.number) === p.id);
  const made = state ? state.plan?.(moved.get(p.number) === 0) : simple(p);
  return (
    made && {
      ...made,
      ...(moved.get(p.number) && {
        warnings: [`its failed workflows passed in #${moved.get(p.number)} already`],
        passed_in: { id: idOf(moved.get(p.number)!), number: moved.get(p.number) },
      }),
      from_id: p.id,
      pipeline_id: p.id,
      key: `plan-${p.id}${moved.has(p.number) ? '-moved' : ''}`,
    }
  );
}

const BAD = ['failure', 'error', 'timeout', 'killed'];

/** Each workflow that failed goes on from its first step that did. */
function simple(p: PipelineSummary): RestartPlan {
  const failed = p.workflows.filter((w) => BAD.includes(w.status) || w.steps.some((s) => BAD.includes(s.status)));
  const passed = p.workflows.filter((w) => !failed.includes(w) && w.status === 'success');
  const workflows = failed.map((w) => {
    const at = w.steps.findIndex((s) => BAD.includes(s.status));
    const steps = w.steps.map((s, i): PlanStep => {
      const took = { estimate_s: s.duration_s, ref: s.name };
      if (FRESH.includes(s.name)) return run(s.name, 'clone', 'a clean checkout', { kind: 'clone', ...took });
      if (i < at) return { ...credit(s.name, p.number), ...took };
      return run(s.name, i === at ? 'failed' : 'after', i === at ? 'it failed' : 'after ' + w.steps[at]?.name, took);
    });
    // what it did not run itself it does not run now either
    const before = (w.restart?.credited ?? []).map((c) => ({
      ...credit(c.name, c.pipeline_number),
      estimate_s: SECS.get(c.name),
      ref: c.name,
    }));
    return planned(w.name, [...before, ...steps], { from_step: w.steps[at]?.name });
  });
  return plan(
    p.number,
    workflows,
    passed.map((w) => w.name),
  );
}
