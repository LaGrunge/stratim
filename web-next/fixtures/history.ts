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

// The pipelines list of the fixtures: the pipelines of two repositories over
// a week (running, queued, finished), lighter than the 215-step ones of
// data.ts, so that the list has days to scroll through and filters to try.
// Runs under plain Node (type stripping): erasable TypeScript only.
import type { Cause, PipelineSummary, Step, Workflow } from '../src/lib/api/types.ts';
import { hash, logs, logSpec, ME, MTR_CAUSE_TITLE, GTEST_CAUSE_TITLE, REPO, REPO_ID, RIGHTS, SHAPES } from './data.ts';

export const STR_REPO = 'LaGrunge/stratim';
export const STR_REPO_ID = 5;
export const REPOS: Record<string, number> = { [REPO]: REPO_ID, [STR_REPO]: STR_REPO_ID };
export { ME };
const SERVER = 'https://stratim.example.net';

export type Trigger = 'push' | 'pull_request' | 'cron' | 'manual';
type LightStatus = 'success' | 'failure' | 'running' | 'pending' | 'killed' | 'blocked';

export interface Light {
  id: number;
  number: number;
  repo: string;
  title: string;
  author: string;
  trigger: Trigger;
  /** the branch pushed to, or the target of a pull request */
  branch: string;
  source?: string;
  /** the source branch is one of a fork */
  fork?: boolean;
  pr?: string;
  status: LightStatus;
  /** seconds: since it finished, since it started (running) or since it was created (pending) */
  ago: number;
  /** seconds it ran */
  dur: number;
  workflows: string[];
  steps: string[];
  failed?: { wf: number; step: number; cause?: Cause }[];
  /** running: the share of steps done */
  done?: number;
  /** the commit, when it must be a given one (the attempts of a pull request) */
  commit?: string;
}

const STR_STEPS = [
  'clone',
  'deps',
  'lint',
  'vet',
  'build: server',
  'build: agent',
  'build: cli',
  'test: server',
  'test: store',
  'test: pipeline',
  'test: web',
  'test: web-next',
  'ciconfig golden',
  'swagger check',
  'docs',
  'image: server',
  'image: agent',
  'scan',
  'publish: preview',
  'notify',
];
const COL_WFS = [
  'rocky9-amd64',
  'rocky9-arm64',
  'ubuntu26.04-amd64',
  'ubuntu26.04-arm64',
  'debian12-amd64',
  'packaging',
];
const COL_STEPS = [
  'clone',
  'submodules',
  'cmake',
  'build',
  'unit-tests',
  'cmapi-build',
  'pkg',
  'smoke',
  ...['basic', 'devregression', 'autopilot', 'setup', 'bugfixes', '1pm', 'extended', 'csinternal', 'future']
    .concat(['oracle', 'joins', 'window', 'ddl', 'dml', 'vault', 'compat', 'json', 'charset', 'partition'])
    .concat(['cpimport', 'cmapi', 's3', 'multinode', 'upgrade', 'regression', 'analyze', 'collation'])
    .map((s) => 'mtr: columnstore/' + s),
];

const mtr = (suite: string, title: string, line = 9_118): Cause => ({
  kind: 'mtr',
  title: `mtr: columnstore/${suite}.${title}`,
  line,
  confidence: 'high',
  untrusted: true,
});
const gtest = (title: string): Cause => ({ kind: 'gtest', title, line: 4_410, confidence: 'high', untrusted: true });
const gotest = (title: string): Cause => ({ kind: 'go test', title, line: 812, confidence: 'high', untrusted: true });

const MIN = 60;
const HOUR = 3600;

/** The head of the list as the mockup has it: running, queued and today's first runs. */
const HEAD: Omit<Light, 'id'>[] = [
  {
    number: 184,
    repo: STR_REPO,
    title: 'fix(mcp): tell the branches of a pull request, and find the work on a branch (#45)',
    author: ME,
    trigger: 'push',
    branch: 'main',
    status: 'running',
    ago: 4 * MIN + 5,
    dur: 13 * MIN,
    workflows: ['ci'],
    steps: STR_STEPS,
    done: 0.6,
  },
  {
    number: 4523,
    repo: REPO,
    title: 'MCOL-5517 Window frame RANGE with NULLs',
    author: 'rsergeev',
    trigger: 'pull_request',
    branch: 'stable-23.10',
    source: 'feat/mcol-5517',
    pr: '3314',
    status: 'pending',
    ago: 3 * MIN,
    dur: 46 * MIN,
    workflows: COL_WFS,
    steps: COL_STEPS,
  },
  {
    number: 4522,
    repo: REPO,
    title: 'MCOL-5507 Fix cpimport progress output (#3307)',
    author: 'anna',
    trigger: 'push',
    branch: 'stable-23.10',
    status: 'pending',
    ago: 5 * MIN,
    dur: 47 * MIN,
    workflows: COL_WFS,
    steps: COL_STEPS,
  },
  {
    number: 183,
    repo: STR_REPO,
    title: 'fix(mcp): tell the branches of a pull request, and find the work on a branch',
    author: ME,
    trigger: 'pull_request',
    branch: 'main',
    source: 'fix/mcp-branches',
    pr: '45',
    status: 'success',
    ago: 19 * MIN,
    dur: 14 * MIN + 18,
    workflows: ['ci'],
    steps: STR_STEPS.concat(STR_STEPS.slice(0, 11).map((s) => s + ' (race)')),
  },
  {
    number: 4520,
    repo: REPO,
    title: 'MCOL-5498 Bump DuckDB pin',
    author: 'denis',
    trigger: 'pull_request',
    branch: 'stable-23.10',
    source: 'feat/mcol-5498',
    pr: '3309',
    status: 'success',
    ago: 65 * MIN,
    dur: 44 * MIN + 51,
    workflows: COL_WFS,
    steps: COL_STEPS,
  },
  {
    number: 182,
    repo: STR_REPO,
    title: 'feat(mcp): MCP server for agents in the server, and its stdio bridge (S0-17) (#44)',
    author: ME,
    trigger: 'push',
    branch: 'main',
    status: 'success',
    ago: 60 * MIN,
    dur: 12 * MIN + 45,
    workflows: ['ci'],
    steps: STR_STEPS,
  },
  {
    number: 181,
    repo: STR_REPO,
    title: 'feat(mcp): MCP server for agents in the server, and its stdio bridge (S0-17)',
    author: ME,
    trigger: 'pull_request',
    branch: 'main',
    source: 'feat/s0-17-mcp',
    pr: '44',
    status: 'success',
    ago: 83 * MIN,
    dur: 14 * MIN + 15,
    workflows: ['ci'],
    steps: STR_STEPS.concat(STR_STEPS.slice(0, 16).map((s) => s + ' (race)')),
  },
  {
    number: 4517,
    repo: REPO,
    title: 'MCOL-5502 Faster dictionary scans (#3308)',
    author: 'anna',
    trigger: 'push',
    branch: 'stable-23.10',
    status: 'failure',
    ago: 105 * MIN,
    dur: 46 * MIN + 30,
    workflows: COL_WFS,
    steps: COL_STEPS,
    failed: [{ wf: 0, step: 9, cause: mtr('devregression', 'mcs7224_regr_avgx [ fail ] — result mismatch') }],
  },
  {
    number: 180,
    repo: STR_REPO,
    title: 'feat(api): contract v2: one error body, open enums, /api/v2/meta, a frozen contract (S0-26) (#43)',
    author: ME,
    trigger: 'push',
    branch: 'main',
    status: 'success',
    ago: 160 * MIN,
    dur: 13 * MIN + 43,
    workflows: ['ci'],
    steps: STR_STEPS,
  },
  {
    number: 4516,
    repo: REPO,
    title: 'Nightly: stable-23.10',
    author: 'stratim',
    trigger: 'cron',
    branch: 'stable-23.10',
    status: 'success',
    ago: 9 * HOUR,
    dur: 52 * MIN + 2,
    workflows: COL_WFS,
    steps: COL_STEPS,
  },
];

const COL_TITLES = [
  'MCOL-5488 Pushdown of LIKE with escape',
  'MCOL-5491 cpimport: report rejected rows per file',
  'MCOL-5479 Extent elimination for DECIMAL(38)',
  'MCOL-5483 Fix crash in window functions over empty partitions',
  'MCOL-5470 cmapi: retry node join',
  'MCOL-5466 Faster GROUP BY on dictionary columns',
  'MCOL-5461 S3 storage: bounded prefetch',
  'MCOL-5458 Collation-aware joins',
];
const STR_TITLES = [
  'feat(api): failed steps tell their cause in the pipeline views (G2)',
  'fix(scheduler): keep the queue order when an agent drops',
  'feat(web-next): U0 spike of the pipeline page',
  'fix(events): replay from the cursor after a restart',
  'chore(deps): bump the Go toolchain',
  'feat(explain): mtr result mismatches as causes',
];
const COL_AUTHORS = ['denis', 'anna', 'rsergeev', 'drrtuy', 'mariadb-ci'];
const COL_CAUSES = [
  mtr('bugfixes', 'mcol-5401 [ fail ] — result mismatch'),
  gtest('gtest: RowGroupTest.Decimal38 failed at utils/rowgroup/rowgroup.cpp:2210'),
  mtr('window', 'mcol-4920_frames [ fail ] — timeout after 900s'),
];
const STR_CAUSES = [
  gotest('--- FAIL: TestQueueOrder (0.31s) scheduler_test.go:211'),
  gotest('--- FAIL: TestReplayAfterRestart (1.02s) events_test.go:88'),
];

/** The week before: a dozen runs or more a day, deterministic. */
function week(): Omit<Light, 'id'>[] {
  const out: Omit<Light, 'id'>[] = [];
  let col = 4515;
  let str = 179;
  const taken = new Set([4509, 4502, 4513]);
  for (let i = 0; i < 110; i++) {
    const h = hash(i + 77);
    const isCol = h % 3 !== 0;
    const ago = 3 * HOUR + i * 1.45 * HOUR + (h % 1800);
    const fail = h % 7 === 0;
    const killed = !fail && h % 23 === 0;
    const kind: Trigger = h % 11 === 0 ? 'cron' : h % 2 ? 'pull_request' : 'push';
    if (isCol) {
      while (taken.has(col)) col--;
      const t = COL_TITLES[h % COL_TITLES.length]!;
      const ticket = t.split(' ')[0]!.toLowerCase();
      out.push({
        number: col--,
        repo: REPO,
        title: kind === 'cron' ? 'Nightly: stable-23.10' : t,
        author: kind === 'cron' ? 'stratim' : COL_AUTHORS[h % COL_AUTHORS.length]!,
        trigger: kind,
        branch: 'stable-23.10',
        source: kind === 'pull_request' ? 'feat/' + ticket : undefined,
        pr: kind === 'pull_request' ? String(3290 - (i % 40)) : undefined,
        status: fail ? 'failure' : killed ? 'killed' : 'success',
        ago,
        dur: 40 * MIN + (h % (12 * MIN)),
        workflows: COL_WFS,
        steps: COL_STEPS,
        failed: fail
          ? [
              { wf: h % 5, step: 8 + (h % 20), cause: COL_CAUSES[h % COL_CAUSES.length] },
              ...(h % 2 ? [{ wf: (h + 1) % 5, step: 12, cause: COL_CAUSES[(h + 1) % COL_CAUSES.length] }] : []),
            ]
          : undefined,
      });
    } else {
      const t = STR_TITLES[h % STR_TITLES.length]!;
      out.push({
        number: str--,
        repo: STR_REPO,
        title: kind === 'cron' ? 'Nightly: main' : t,
        author: kind === 'cron' ? 'stratim' : ME,
        trigger: kind,
        branch: 'main',
        source: kind === 'pull_request' ? 'feat/' + t.split(':')[0]!.replace(/\W+/g, '-') : undefined,
        pr: kind === 'pull_request' ? String(42 - (i % 30)) : undefined,
        status: fail ? 'failure' : 'success',
        ago,
        dur: 11 * MIN + (h % (4 * MIN)),
        workflows: ['ci'],
        steps: STR_STEPS,
        failed: fail ? [{ wf: 0, step: 7 + (h % 4), cause: STR_CAUSES[h % STR_CAUSES.length] }] : undefined,
      });
    }
  }
  return out;
}

/** The first commit of the column of attempts of a pull request with many (PR #3240). */
export const MANY_PR = '3240';
export const MANY_ATTEMPTS = 30;

/** Pipelines of the open pull requests (pulls.ts) that the week does not make. */
function pulls(): Omit<Light, 'id'>[] {
  const mtrCause: Cause = { kind: 'mtr', title: MTR_CAUSE_TITLE, line: 18_402, confidence: 'high', untrusted: true };
  const pr3312 = {
    repo: REPO,
    title: 'MCOL-5512 Fix join pushdown for outer joins',
    author: ME,
    trigger: 'pull_request' as const,
    branch: 'stable-23.10',
    source: 'feat/mcol-5512',
    pr: '3312',
    workflows: COL_WFS,
    steps: COL_STEPS,
  };
  const out: Omit<Light, 'id'>[] = [
    // #3312, attempt 1 on its head 3f2a1c9: the same failures as #4518, and autopilot (a flake: it passed in #4518)
    {
      ...pr3312,
      number: 4513,
      commit: SHAPES[0]!.commit,
      status: 'failure',
      ago: 62 * MIN,
      dur: 47 * MIN + 30,
      failed: [
        {
          wf: 0,
          step: 4,
          cause: { kind: 'gtest', title: GTEST_CAUSE_TITLE, line: 6120, confidence: 'high', untrusted: true },
        },
        { wf: 1, step: 12, cause: mtrCause },
        { wf: 2, step: 10, cause: mtr('autopilot', 'mcs4049_cpimport_concurrency [ fail ] — lost connection') },
        { wf: 3, step: 12, cause: mtrCause },
      ],
    },
    // #3318 from a fork: its run waits for a maintainer's approval
    {
      number: 4524,
      repo: REPO,
      title: 'MCOL-5523 Docs for cpimport flags',
      author: 'anna',
      trigger: 'pull_request',
      branch: 'stable-23.10',
      source: 'docs/cpimport',
      fork: true,
      pr: '3318',
      status: 'blocked',
      ago: 2 * MIN,
      dur: 45 * MIN,
      workflows: COL_WFS,
      steps: COL_STEPS,
    },
    // #3301: its last run was stopped by hand; nothing says whether the head is green
    {
      number: 4400,
      repo: REPO,
      title: 'MCOL-5401 cmapi TLS reload',
      author: ME,
      trigger: 'pull_request',
      branch: 'stable-23.10',
      source: 'feat/mcol-5401',
      pr: '3301',
      status: 'killed',
      ago: 9 * 24 * HOUR,
      dur: 21 * MIN,
      workflows: COL_WFS,
      steps: COL_STEPS,
    },
  ];
  // #3240: 30 attempts over 6 commits, 10 to 12 days ago (the matrix of a long PR)
  for (let i = 0; i < MANY_ATTEMPTS; i++) {
    const commit = Math.floor(i / 5);
    const h = hash(i + 501);
    const fail = h % 3 === 0 || i === MANY_ATTEMPTS - 1;
    out.push({
      number: 4370 + i,
      repo: REPO,
      title: 'MCOL-5390 Rework the extent map locks',
      author: 'rsergeev',
      trigger: 'pull_request',
      branch: 'stable-23.10',
      source: 'feat/mcol-5390',
      pr: MANY_PR,
      commit: `5390${String(commit).padStart(3, '0')}ab${'0'.repeat(30)}`,
      status: fail ? 'failure' : 'success',
      ago: 12 * 24 * HOUR - i * 1.5 * HOUR,
      dur: 44 * MIN + (h % (6 * MIN)),
      workflows: COL_WFS,
      steps: COL_STEPS,
      failed: fail ? [{ wf: h % 6, step: 8 + (h % 20), cause: COL_CAUSES[h % COL_CAUSES.length] }] : undefined,
    });
  }
  return out;
}

export const LIGHTS: Light[] = [...HEAD, ...week(), ...pulls()].map((l, i) => ({ ...l, id: 20_000 + i }));

const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

/** A light pipeline: its workflows run their steps side by side. */
export function buildLight(l: Light, now: number): PipelineSummary {
  const repoId = REPOS[l.repo]!;
  let started: number;
  let finished: number | undefined;
  const waiting = l.status === 'pending' || l.status === 'blocked';
  if (waiting)
    started = now + l.ago * 1000; // not yet
  else if (l.status === 'running') started = now - l.ago * 1000;
  else {
    finished = now - l.ago * 1000;
    started = finished - l.dur * 1000;
  }
  const created = (waiting ? now - l.ago * 1000 : started) - 40_000;
  const per = l.dur / l.steps.length;
  let seq = 0;
  const workflows: Workflow[] = l.workflows.map((wf, wi) => {
    const wid = l.id * 10 + wi;
    const steps: Step[] = l.steps.map((name, si) => {
      const id = l.id * 1000 + seq++;
      const s: Step = { id, name, workflow_id: wid, workflow: wf, status: 'success' };
      const d = Math.max(3, Math.round(per * (0.6 + (hash(id) % 80) / 100)));
      const t0 = started + si * per * 1000;
      const failed = l.failed?.find((f) => f.wf === wi && f.step === si);
      if (waiting) {
        s.status = 'pending';
      } else if (l.status === 'running') {
        const doneUpTo = Math.floor((l.done ?? 0.5) * l.steps.length);
        if (si < doneUpTo) Object.assign(s, { status: 'success', exit_code: 0, duration_s: d });
        else if (si === doneUpTo) s.status = 'running';
        else s.status = 'pending';
        if (si <= doneUpTo) s.started_at = iso(Math.min(t0, now - 5000));
        if (si < doneUpTo) s.finished_at = iso(Math.min(t0 + d * 1000, now - 4000));
      } else {
        s.status = failed ? 'failure' : l.status === 'killed' && si === l.steps.length - 1 ? 'killed' : 'success';
        s.started_at = iso(t0);
        s.finished_at = iso(t0 + d * 1000);
        s.duration_s = d;
        s.exit_code = failed ? 1 : s.status === 'killed' ? 137 : 0;
        if (failed?.cause) s.cause = failed.cause;
      }
      logs.set(id, logSpec(name, d, failed?.cause ? { status: 'failure', cause: failed.cause } : undefined));
      return s;
    });
    const status = steps.some((s) => s.status === 'failure')
      ? 'failure'
      : steps.some((s) => s.status === 'killed')
        ? 'killed'
        : l.status === 'running' || waiting
          ? l.status
          : 'success';
    return { id: wid, name: wf, status, steps };
  });
  const all = workflows.flatMap((w) => w.steps);
  const failed = all.filter((s) => s.status === 'failure');
  const commit =
    l.commit ?? (hash(l.id) * 2654435761).toString(16).padStart(8, '0').slice(0, 8) + 'c0ffee' + String(l.number);
  return {
    id: l.id,
    repo_id: repoId,
    repo: l.repo,
    number: l.number,
    trigger: l.trigger,
    branch: l.branch,
    source_branch: l.source,
    from_fork: l.fork,
    target_branch: l.trigger === 'pull_request' ? l.branch : undefined,
    commit,
    pull_request: l.pr,
    title: l.title,
    author: l.author,
    status: l.status,
    approval:
      l.status === 'blocked'
        ? {
            required_for: 'forks',
            level: 'repo',
            set_by: l.repo,
            reason: 'It comes from a fork, and pipelines from forks wait.',
            changes_url: `https://github.com/${l.repo}/compare/${l.branch}...${commit}`,
          }
        : undefined,
    created_at: iso(created),
    started_at: waiting ? undefined : iso(started),
    finished_at: finished === undefined ? undefined : iso(finished),
    eta_s: l.status === 'running' ? Math.max(60, Math.round(l.dur - l.ago)) : undefined,
    steps_total: all.length,
    steps_ok: all.filter((s) => s.status === 'success').length,
    steps_failed: failed.length,
    url: `${SERVER}/repos/${repoId}/pipeline/${l.number}`,
    commit_url: `https://github.com/${l.repo}/commit/${l.id}`,
    pull_request_url: l.pr ? `https://github.com/${l.repo}/pull/${l.pr}` : undefined,
    event_id: 0,
    rights: RIGHTS,
    workflows,
  };
}
