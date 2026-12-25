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

// Synthetic data shaped like ColumnStore CI (docs-private/ui/mock-data/SPEC.md):
// a pipeline of 6 workflows × ~36 steps (215 steps), 3 failed with causes,
// 1 killed, 1 passed on retry, 4 skipped, and logs made up line by line on
// request, the longest "300 MB" (4.2M lines) without storing any of it.
// Runs under plain Node (type stripping): erasable TypeScript only.
import type {
  Cause,
  ExplainResult,
  LogGroup,
  LogLine,
  PipelineSummary,
  Step,
  Ticket,
  Workflow,
} from '../src/lib/api/types.ts';

export const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
export const REPO_ID = 2;
/** What the user may do in each repository. */
export const RIGHTS: PipelineSummary['rights'] = { pull: true, push: true, admin: true, state: 'fresh' };
/** The signed-in user's forge login (leonid in the mockups). */
export const ME = 'LaGrunge';

/** As the server, which has a tracker of one prefix here: a title names its tickets in capitals, a branch in any case. */
export function ticketsOf(title = '', branch = ''): Ticket[] | undefined {
  const keys = new Set(title.match(/\bMCOL-\d+\b/g));
  for (const key of branch.match(/\bmcol-\d+\b/gi) ?? []) keys.add(key.toUpperCase());
  return keys.size ? [...keys].map((key) => ({ key, url: 'https://jira.example.com/browse/' + key })) : undefined;
}

const SERVER = 'https://stratim.example.net';

const SUITES = [
  'basic',
  'devregression',
  'autopilot',
  'setup',
  'bugfixes',
  '1pm',
  'extended',
  'csinternal',
  'future',
  'oracle',
  'joins',
  'window',
  'ddl',
  'dml',
  'vault',
  'compat',
  'json',
  'charset',
  'partition',
  'cpimport',
  'cmapi',
  's3',
  'multinode',
  'upgrade',
  'regression',
  'analyze',
  'collation',
];
export const PLATFORM_STEPS = [
  'clone',
  'submodules',
  'cmake',
  'build',
  'unit-tests',
  'cmapi-build',
  'pkg',
  'smoke',
  ...SUITES.map((s) => 'mtr: columnstore/' + s),
  'publish-logs',
];
const PACKAGING_STEPS = [
  'clone',
  'submodules',
  'source-tarball',
  ...['rocky8', 'rocky9', 'debian11', 'debian12', 'ubuntu22.04', 'ubuntu24.04', 'ubuntu26.04', 'sles15'].flatMap(
    (d) => [`deb/rpm: ${d}`, `sign: ${d}`, `verify: ${d}`],
  ),
  'repo-metadata',
  'checksums',
  'sbom',
  'upload: staging',
  'smoke: staging',
  'publish: testing',
  'publish: stable',
  'announce',
];
export const WORKFLOWS = [
  'rocky9-amd64',
  'rocky9-arm64',
  'ubuntu26.04-amd64',
  'ubuntu26.04-arm64',
  'debian12-amd64',
  'packaging',
];

const BASE: Record<string, number> = {
  clone: 8,
  submodules: 23,
  cmake: 51,
  build: 904,
  'unit-tests': 112,
  'cmapi-build': 131,
  pkg: 201,
  smoke: 57,
  'publish-logs': 9,
};

/** A small deterministic hash: the same input gives the same "random" number. */
export function hash(n: number): number {
  let x = (n ^ 0x9e3779b9) >>> 0;
  x = Math.imul(x ^ (x >>> 16), 0x85ebca6b) >>> 0;
  x = Math.imul(x ^ (x >>> 13), 0xc2b2ae35) >>> 0;
  return (x ^ (x >>> 16)) >>> 0;
}

function duration(name: string, seed: number): number {
  return BASE[name] ?? 25 + (hash(seed) % 150);
}

export const MTR_CAUSE_TITLE = 'mtr: columnstore/bugfixes.mcol-5512 [ fail ] — result mismatch';
export const GTEST_CAUSE_TITLE = 'gtest: JoinPushdown.OuterNullable failed at joblist/jlf_execplantojoblist.cpp:1184';

/** How a step's log is made up. */
export interface LogSpec {
  lines: number;
  causeLine?: number;
  /** the test at the cause lost its server */
  lost?: boolean;
  cause?: Cause;
  /** further causes explain finds: the minimap's ticks */
  others?: number[];
  kind: 'mtr' | 'build' | 'gtest' | 'gotest' | 'plain';
  suite: string;
  seconds: number;
  /** its lines, of one that is not made up here (groups.ts) */
  at?: (n: number) => LogLine;
  groups?: LogGroup[];
  /** how many asks yet are told that the groups are being found */
  pending?: number;
}

export const GOTEST_CAUSE_TITLE =
  'go test: datastore.TestPipelineCheckoutBaseline/a_push:_the_push_before_with_a_checkout failed (+1 more): pipeline_test.go:438: no such column';

export const logs = new Map<number, LogSpec>();

interface Special {
  status: string;
  exit?: number;
  attempts?: number;
  error?: string;
  duration?: number;
  cause?: Cause;
  log?: Partial<LogSpec>;
}

export interface Shape {
  id: number;
  number: number;
  title: string;
  author: string;
  commit: string;
  source: string;
  target: string;
  pr: string;
  /** seconds before now it finished, or undefined when it runs */
  finishedAgo?: number;
  specials: Record<string, Special>;
  skipTail?: number;
}

const mtrCause = (line: number): Cause => ({
  kind: 'mtr',
  title: MTR_CAUSE_TITLE,
  line,
  confidence: 'high',
  untrusted: true,
});

export const SHAPES: Shape[] = [
  {
    id: 9118,
    number: 4518,
    title: 'MCOL-5512 Fix join pushdown for outer joins',
    author: ME,
    commit: '3f2a1c9e4b7d80a1c2f3e4d5b6a7980123456789',
    source: 'feat/mcol-5512',
    target: 'stable-23.10',
    pr: '3312',
    finishedAgo: 8 * 60,
    skipTail: 4,
    specials: {
      'rocky9-amd64/unit-tests': {
        status: 'failure',
        exit: 2,
        duration: 115,
        cause: { kind: 'gtest', title: GTEST_CAUSE_TITLE, line: 6120, confidence: 'high', untrusted: true },
        log: { lines: 6301, kind: 'gtest' },
      },
      'rocky9-arm64/mtr: columnstore/bugfixes': {
        status: 'failure',
        exit: 1,
        duration: 401,
        cause: mtrCause(4_196_452),
        log: { lines: 4_200_000, others: [612_004, 1_480_330, 1_480_331, 2_930_118, 3_377_801, 4_102_660] },
      },
      'ubuntu26.04-arm64/mtr: columnstore/bugfixes': {
        status: 'failure',
        exit: 1,
        duration: 422,
        cause: mtrCause(18_402),
        log: { lines: 21_950 },
      },
      'ubuntu26.04-amd64/mtr: columnstore/autopilot': { status: 'success', attempts: 2, duration: 494 },
      'debian12-amd64/mtr: columnstore/setup': {
        status: 'killed',
        exit: 137,
        duration: 1800,
        error: 'stalled 30m, no output',
      },
    },
  },
  {
    id: 9119,
    number: 4519,
    title: 'MCOL-5520 Parallel hash join spill',
    author: ME,
    commit: 'c04d9aa1b2c3d4e5f60718293a4b5c6d7e8f9012',
    source: 'feat/mcol-5520',
    target: 'stable-23.10',
    pr: '3315',
    specials: {},
  },
  {
    id: 9109,
    number: 4509,
    title: 'MCOL-5512 Fix join pushdown for outer joins',
    author: ME,
    commit: 'a91c0de2b3c4d5e6f708192a3b4c5d6e7f801234',
    source: 'feat/mcol-5512',
    target: 'stable-23.10',
    pr: '3312',
    finishedAgo: 26 * 3600,
    specials: {
      'rocky9-arm64/build': { status: 'failure', exit: 1, duration: 655, log: { lines: 48_000, kind: 'build' } },
      // go test without -v: two subtests failed, and in another workflow none
      'debian12-amd64/cmapi-build': {
        status: 'failure',
        exit: 2,
        duration: 131,
        cause: { kind: 'gotest', title: GOTEST_CAUSE_TITLE, line: 15, confidence: 'high', untrusted: true },
        log: { lines: 40, kind: 'gotest' },
      },
      'ubuntu26.04-amd64/cmapi-build': { status: 'success', log: { lines: 12, kind: 'gotest' } },
    },
  },
  {
    id: 9102,
    number: 4502,
    title: 'MCOL-5512 Fix join pushdown for outer joins',
    author: ME,
    commit: '7be44f0a1b2c3d4e5f60718293a4b5c6d7e8f901',
    source: 'feat/mcol-5512',
    target: 'stable-23.10',
    pr: '3312',
    finishedAgo: 50 * 3600,
    specials: {},
  },
];

const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

/** A finished pipeline: every workflow runs its steps one after another. */
export function buildPipeline(shape: Shape, now: number): PipelineSummary {
  const stepBase = shape.id * 1000;
  let seq = 0;
  const wfs: Workflow[] = [];
  let pipeEnd = 0;
  const durations: number[][] = WORKFLOWS.map((wf, wi) =>
    (wf === 'packaging' ? PACKAGING_STEPS : PLATFORM_STEPS).map((name, si) => {
      const sp = shape.specials[`${wf}/${name}`];
      return sp?.duration ?? duration(name, shape.id * 7 + wi * 100 + si);
    }),
  );
  const longest = Math.max(...durations.map((d) => d.reduce((a, b) => a + b, 0) + 70));
  const finished = now - (shape.finishedAgo ?? 0) * 1000;
  const started = finished - longest * 1000;
  WORKFLOWS.forEach((wfName, wi) => {
    const names = wfName === 'packaging' ? PACKAGING_STEPS : PLATFORM_STEPS;
    const wid = shape.id * 10 + wi;
    let t = started + (10 + wi * 7) * 1000;
    const wfStart = t;
    const steps: Step[] = names.map((name, si) => {
      const id = stepBase + seq++;
      const sp = shape.specials[`${wfName}/${name}`];
      const skipped = shape.skipTail !== undefined && wfName === 'packaging' && si >= names.length - shape.skipTail;
      const d = durations[wi]![si]!;
      const s: Step = {
        id,
        // as the server numbers them: the workflows 1…6, then their steps
        pid: WORKFLOWS.length + seq,
        name,
        workflow_id: wid,
        workflow: wfName,
        status: skipped ? 'skipped' : (sp?.status ?? 'success'),
      };
      if (!skipped) {
        s.started_at = iso(t);
        s.finished_at = iso(t + d * 1000);
        s.duration_s = d;
        s.exit_code = sp?.exit ?? 0;
        t += d * 1000 + 1000;
      }
      if (sp?.attempts) s.attempts = sp.attempts;
      if (sp?.error) s.error = sp.error;
      if (sp?.cause) s.cause = sp.cause;
      logs.set(id, logSpec(name, d, sp));
      return s;
    });
    pipeEnd = Math.max(pipeEnd, t);
    const worst = steps.some((s) => s.status === 'failure')
      ? 'failure'
      : steps.some((s) => s.status === 'killed')
        ? 'killed'
        : 'success';
    wfs.push({
      id: wid,
      pid: wi + 1,
      name: wfName,
      status: worst,
      started_at: iso(wfStart),
      finished_at: iso(t),
      steps,
    });
  });
  const all = wfs.flatMap((w) => w.steps);
  const failed = all.filter((s) => s.status === 'failure');
  return {
    id: shape.id,
    repo_id: REPO_ID,
    repo: REPO,
    number: shape.number,
    trigger: 'pull_request',
    branch: shape.target,
    source_branch: shape.source,
    target_branch: shape.target,
    commit: shape.commit,
    pull_request: shape.pr,
    title: shape.title,
    author: shape.author,
    status: failed.length ? 'failure' : all.some((s) => s.status === 'killed') ? 'killed' : 'success',
    created_at: iso(started - 70_000),
    started_at: iso(started),
    finished_at: iso(pipeEnd),
    steps_total: all.filter((s) => s.status !== 'skipped').length,
    steps_ok: all.filter((s) => s.status === 'success').length,
    steps_failed: failed.length,
    failed_steps: failed.slice(0, 5).map(({ cause: _c, ...s }) => s),
    url: `${SERVER}/repos/${REPO_ID}/pipeline/${shape.number}`,
    commit_url: `https://github.com/${REPO}/commit/${shape.commit}`,
    pull_request_url: `https://github.com/${REPO}/pull/${shape.pr}`,
    event_id: 0,
    rights: RIGHTS,
    workflows: wfs,
  };
}

export function logSpec(name: string, seconds: number, sp?: Special): LogSpec {
  const mtr = name.startsWith('mtr: ');
  const base: LogSpec = {
    lines: mtr ? 21_950 : name === 'build' ? 48_000 : 300 + ((seconds * 13) % 2700),
    kind: mtr ? 'mtr' : name === 'build' ? 'build' : name === 'unit-tests' ? 'gtest' : 'plain',
    suite: mtr ? name.slice('mtr: columnstore/'.length) : name,
    seconds: Math.max(1, seconds),
  };
  if (sp?.cause?.line) {
    base.causeLine = sp.cause.line;
    base.cause = sp.cause;
  }
  return { ...base, ...sp?.log };
}

// The lines around the MTR cause, as the mockups have them (offsets from it).
const MTR_AROUND: [number, string][] = [
  [-16, 'columnstore/bugfixes.mcol-4471_union_charset      w1 [ pass ]    451'],
  [-15, 'columnstore/bugfixes.mcol-4480                   w2 [ pass ]    623'],
  [-14, 'worker[2] mysqld restarted with --columnstore-diskjoin-smallsidelimit=0'],
  [-13, 'columnstore/bugfixes.mcol-4498_diskjoin_spill    w2 [ pass ]   4312'],
  [-12, 'columnstore/bugfixes.mcol-4502                   w1 [ pass ]    205'],
  [-11, 'columnstore/bugfixes.mcol-4517_cte_recursive     w1 [ skipped ]  Needs debug build'],
  [-10, 'columnstore/bugfixes.mcol-4525                   w1 [ pass ]    388'],
  [-9, 'columnstore/bugfixes.mcol-4531_having_alias      w2 [ pass ]    176'],
  [-8, 'columnstore/bugfixes.mcol-4544                   w1 [ pass ]    934'],
  [-7, 'columnstore/bugfixes.mcol-4552_json_value        w2 [ pass ]    261'],
  [-6, 'columnstore/bugfixes.mcol-4561                   w1 [ pass ]    402'],
  [-5, 'columnstore/bugfixes.mcol-4573_window_range      w2 [ pass ]   1118'],
  [-4, 'columnstore/bugfixes.mcol-4580                   w1 [ pass ]    812'],
  [-3, 'columnstore/bugfixes.mcol-5512                   w1 [ fail ]'],
  [-2, '        Test ended at 2026-12-01 11:42:07'],
  [-1, 'CURRENT_TEST: columnstore/bugfixes.mcol-5512'],
  [0, '--- /mtr/suite/columnstore/bugfixes/r/mcol-5512.result'],
  [1, '+++ /mtr/var/log/mcol-5512.reject'],
  [2, '@@ -14,3 +14,3 @@'],
  [3, '-a\tb\tNULL'],
  [4, '+a\tb\t0'],
  [5, ' c\td\t1'],
  [6, ''],
  [7, 'mysqltest: Result content mismatch'],
];
const AROUND = new Map(MTR_AROUND);
/** Of a test that a lost server ended. */
const LOST = new Map<number, string>([
  [-1, 'columnstore/basic.mcol-4801                      w3 [ fail ]'],
  [0, 'mysqltest: At line 41: query failed: 2013: Lost connection to server during query'],
  [1, 'The server of worker[3] ended by signal 11'],
]);

const GTEST_AROUND: [number, string][] = [
  [-3, '[ RUN      ] JoinPushdown.OuterNullable'],
  [-2, '/src/dbcon/joblist/jlf_execplantojoblist.cpp:1184: Failure'],
  [-1, 'Expected equality of these values:'],
  [0, '[  FAILED  ] JoinPushdown.OuterNullable (12 ms)'],
  [1, '  rows.size()  Which is: 3'],
  [2, '  expected     Which is: 2'],
];
const GTEST = new Map(GTEST_AROUND);

const GO_PKG = 'go.woodpecker-ci.org/woodpecker/v3/server/store/datastore';
const goSubtest = (name: string): string[] => [
  `    --- FAIL: ${name} (0.00s)`,
  '        pipeline_test.go:438: ',
  '            \tError Trace:\t/src/server/store/datastore/pipeline_test.go:438',
  '            \tError:      \tReceived unexpected error:',
  '            \t            \tPipelineCheckoutBaseline: no such column',
  `            \tTest:       \t${name}`,
];
/** The names of the subtests the log of go test tells failed, at lines 15 and 21, and its package's last. */
export const GO_FAILED: [string, number][] = [
  ['TestPipelineCheckoutBaseline/a_push:_the_push_before_with_a_checkout', 15],
  ['TestPipelineCheckoutBaseline/v1.2_a.b', 21],
];
export const GO_PACKAGE = GO_PKG;
const GOTEST_FROM_14 = ['--- FAIL: TestPipelineCheckoutBaseline (0.16s)', ...GO_FAILED.flatMap(([n]) => goSubtest(n))];

const pad = (s: string, n: number) => (s.length >= n ? s : s + ' '.repeat(n - s.length));

/** Line n of a log, from 1. */
export function lineOf(spec: LogSpec, n: number): LogLine {
  if (spec.at) {
    const { s: _, ...line } = spec.at(n);
    return line;
  }
  const t_s = Math.floor(((n - 1) / spec.lines) * spec.seconds);
  if (spec.causeLine !== undefined && spec.kind !== 'gotest') {
    const around = (spec.kind === 'gtest' ? GTEST : spec.lost ? LOST : AROUND).get(n - spec.causeLine);
    if (around !== undefined) return { n, t_s, text: around };
  }
  if (spec.others?.includes(n))
    return { n, t_s, text: `ERROR 2013 (HY000): Lost connection to server during query (worker[${n % 4}])` };
  const h = hash(n * 31 + spec.lines);
  switch (spec.kind) {
    case 'mtr': {
      if (n % 997 === 0)
        return { n, t_s, text: `worker[${h % 4}] mysqld restarted with --columnstore-cache-size=${h % 64}M` };
      const test = `columnstore/${spec.suite}.mcol-${1000 + (h % 4600)}${h % 3 === 0 ? '_' + WORDS[h % WORDS.length] : ''}`;
      return { n, t_s, text: `${pad(test, 48)} w${1 + (h % 4)} [ pass ]  ${pad(String(h % 5000), 6)}` };
    }
    case 'build': {
      const total = spec.lines;
      return {
        n,
        t_s,
        text: `[${n}/${total}] Building CXX object ${DIRS[h % DIRS.length]}/CMakeFiles/${WORDS[h % WORDS.length]}.dir/${WORDS[(h >> 4) % WORDS.length]}.cpp.o`,
      };
    }
    case 'gotest': {
      const failing = spec.causeLine !== undefined ? GOTEST_FROM_14[n - 14] : undefined;
      if (failing !== undefined) return { n, t_s, text: failing };
      if (spec.causeLine !== undefined && n === spec.lines) return { n, t_s, text: `FAIL\t${GO_PKG}\t54.039s` };
      return {
        n,
        t_s,
        text:
          n % 3 ? `ok  \texample.com/ci/p${n}\t0.${100 + (h % 900)}s` : '{"level":"info","message":"a day is done"}',
      };
    }
    case 'gtest':
      return {
        n,
        t_s,
        text: `[       OK ] ${pad(CLASSES[h % CLASSES.length]!, 22)}.${WORDS[(h >> 3) % WORDS.length]} (${h % 40} ms)`,
      };
    default:
      return { n, t_s, text: `+ ${CMDS[h % CMDS.length]} ${WORDS[(h >> 5) % WORDS.length]}` };
  }
}

/** The colors of a line, as its tool gave it: cmake's green, gtest's green and red, and a warning with a pill. */
export function stylesOf(spec: LogSpec, { n, text }: LogLine): LogLine['s'] {
  if (spec.at) return spec.at(n).s;
  const end = text.indexOf(']') + 1;
  switch (spec.kind) {
    case 'build':
      if (n % 1000 === 7)
        return [
          [0, end, 512 + 4],
          [end + 1, end + 9, (4 << 5) + 512],
          [end + 10, text.length, 2048 + 5],
        ];
      return [[end + 1, text.length, 3]];
    case 'gtest':
      return text.startsWith('[') ? [[0, end, text.includes('FAILED') ? 2 : 3]] : undefined;
    default:
      return undefined;
  }
}

const WORDS = [
  'rowgroup',
  'joblist',
  'diskjoin',
  'pushdown',
  'window',
  'cte',
  'charset',
  'having',
  'json_value',
  'union',
  'subquery',
  'groupby',
  'orderby',
  'bulk_insert',
  'cpimport',
  'extentmap',
  'compress',
  'primproc',
  'dictionary',
  'decimal',
];
const DIRS = [
  'dbcon/joblist',
  'dbcon/mysql',
  'primitives/primproc',
  'utils/rowgroup',
  'writeengine/bulk',
  'versioning/BRM',
];
const CLASSES = ['ColumnstoreRowgroup', 'JoinPushdown', 'CompressionTest', 'ExtentMapTest', 'DecimalTest', 'BRMTest'];
const CMDS = ['cmake --build', 'ctest -R', 'install -m 0644', 'tar -xzf', 'cp -a', 'dnf install -y'];

export function explainOf(step: Step): ExplainResult {
  const spec = logs.get(step.id);
  const failed = ['failure', 'error', 'timeout'].includes(step.status);
  const causes: Cause[] = [];
  if (failed && spec) {
    if (spec.cause && spec.causeLine) {
      const ex: LogLine[] = [];
      const keep = spec.kind === 'gtest' ? [-3, -2, -1, 0, 1, 2] : [-3, -2, -1, 0, 1, 2, 3, 4, 5, 7];
      for (const d of keep) {
        const n = spec.causeLine + d;
        if (n >= 1 && n <= spec.lines) ex.push(lineOf(spec, n));
      }
      causes.push({ ...spec.cause, excerpt: ex.map((l) => ({ n: l.n, text: l.text })) });
    } else {
      causes.push({
        kind: 'exit',
        title: `exit code ${step.exit_code ?? 1}`,
        confidence: 'low',
        excerpt: [],
        untrusted: true,
      });
    }
    for (const n of spec.others ?? [])
      causes.push({
        kind: 'error',
        title: lineOf(spec, n).text,
        line: n,
        confidence: 'low',
        excerpt: [{ n, text: lineOf(spec, n).text }],
        untrusted: true,
      });
  }
  return {
    step_id: step.id,
    step_status: step.status,
    exit_code: step.exit_code,
    causes,
    line_count: spec?.lines ?? 0,
    whole: (spec?.lines ?? 0) <= 4000,
    untrusted: true,
  };
}

/**
 * #3999: a push the server would not run, as prod's LaGrunge/mariadb-columnstore-engine #5:
 * no workflow, the pipeline's own error, and a warning of its config.
 */
export const ERRORED_ID = 9001;
export const ERRORED_NUMBER = 3999;
export const ERRORED_MESSAGE = 'secret "aws_access_key_id" is not allowed to be used with pipeline event "push"';
export const ERRORED_WARNING = 'steps.publish: "secrets" is deprecated, use "from_secret" in "environment"';
/** #4509 failed in its steps and has an error of its own as well. */
export const STEPS_AND_ERROR_ID = 9109;
export const STEPS_AND_ERROR_MESSAGE =
  'workflow ubuntu26.04-arm64 could not start: no agent of platform linux/arm64 in 2h';
/** #4502 passed, its config with a warning. */
export const WARNED_ID = 9102;
export const WARNED_MESSAGE = 'steps.build: "privileged" is not needed for this image';

export function buildErrored(now: number): PipelineSummary {
  const at = now - 200 * 3600_000;
  const commit = 'e7707ed0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6';
  return {
    id: ERRORED_ID,
    repo_id: REPO_ID,
    repo: REPO,
    number: ERRORED_NUMBER,
    trigger: 'push',
    branch: 'feat/broken-config',
    commit,
    title: 'Try a new matrix',
    author: ME,
    status: 'error',
    created_at: iso(at - 2000),
    started_at: iso(at - 1000),
    finished_at: iso(at),
    steps_total: 0,
    steps_ok: 0,
    steps_failed: 0,
    url: `${SERVER}/repos/${REPO_ID}/pipeline/${ERRORED_NUMBER}`,
    commit_url: `https://github.com/${REPO}/commit/${commit}`,
    event_id: 0,
    rights: RIGHTS,
    error: ERRORED_MESSAGE,
    warnings: 1,
    errors_total: 1,
    errors: [
      { type: 'generic', message: ERRORED_MESSAGE },
      {
        type: 'deprecation',
        message: ERRORED_WARNING,
        is_warning: true,
        file: '.woodpecker/package.yaml',
        field: 'steps.publish.secrets',
        docs: 'https://woodpecker-ci.org/docs/usage/secrets',
      },
    ],
    workflows: [],
  };
}
