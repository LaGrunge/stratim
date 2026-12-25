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

// What a pipeline started by hand would run, for the fixture server: the
// branches of a repository and the workflows on each.
import { REPO_ID, WORKFLOWS } from './data.ts';
import type { PipelineSummary, RunParam, RunPreview, RunRequest, RunWorkflow } from '../src/lib/api/types.ts';

/** How the forge and the server stand: POST /__fixture/run?mode=. */
export type RunMode =
  | 'whole'
  | 'slow'
  | 'down'
  | 'denied'
  | 'moved'
  | 'cancels'
  | 'refused'
  | 'broken'
  | 'empty'
  | 'no-deploys';
let mode: RunMode = 'whole';
export const setRun = (m: RunMode) => void (mode = m);
export const runMode = () => mode;

const NAMED = [
  'MCOL-6012-rollup',
  'MCOL-6003-join-pushdown',
  'drrtuy/MCOL-6041',
  '10.6-docs',
  'develop',
  'stable-23.10',
];
const MANY = Array.from({ length: 405 }, (_, i) => `MCOL-${5000 + i}`);

export function branchList(defaultBranch: string) {
  return { items: [...new Set([defaultBranch, 'main', ...NAMED, ...MANY])] };
}

type Wf = Omit<RunWorkflow, 'state'> & { when?: (v: Record<string, string>, cron?: string) => RunWorkflow['why'] };
const param = (name: string, workflows: string[], def: string, more: Partial<RunParam> = {}): RunParam => ({
  name,
  workflows,
  default: def,
  ...more,
});
const onlyOn =
  (...want: string[]) =>
  (_: Record<string, string>, cron?: string) =>
    cron !== undefined && want.includes('cron') ? undefined : { kind: 'event', want };
const full = (v: Record<string, string>) =>
  v.TIER === 'full' ? undefined : { kind: 'evaluate', want: ['TIER == "full"'] };

const TIER = param('TIER', ['mtr', 'mtr-full'], 'light', {
  description: 'How much of the tests to run',
  options: ['light', 'full'],
});
const USUAL: { wfs: Wf[]; params: RunParam[] } = {
  wfs: [
    { name: 'build', count: 6 },
    { name: 'mtr', after: ['build'] },
    { name: 'mtr-full', after: ['build'], when: full },
    { name: 'packages', after: ['build'] },
    { name: 'docs' },
    { name: 'coverity', when: onlyOn('cron') },
    { name: 'bench', when: onlyOn('cron') },
    { name: 'release', when: onlyOn('tag') },
  ],
  params: [TIER],
};
const PACKAGES: typeof USUAL = {
  wfs: [
    { name: 'build', count: 3 },
    { name: 'packages', after: ['build'] },
    { name: 'mtr', after: ['build'] },
  ],
  params: [
    param('BUILD_TYPE', ['build', 'packages'], 'RelWithDebInfo', {
      description: 'How the engine is compiled',
      options: ['RelWithDebInfo', 'Debug'],
    }),
    param('SANITIZER', ['build'], 'none', {
      description: 'Built with this sanitizer',
      options: ['none', 'asan', 'tsan'],
    }),
    param('SERVER_BRANCH', ['build', 'packages'], '11.4', { description: 'Branch of the server to build against' }),
    param('PKG_SUFFIX', ['packages'], '', { description: 'Added to the names of the packages' }),
  ],
};
const DOCS: typeof USUAL = {
  wfs: [
    {
      name: 'pages',
      when: (v) => (v.PUBLISH === 'yes' ? undefined : { kind: 'evaluate', want: ['PUBLISH == "yes"'] }),
    },
    { name: 'lint', when: onlyOn('push', 'pull_request') },
    {
      name: 'mirror',
      when: (v, cron) =>
        cron === undefined || cron === 'mirror/hourly'
          ? onlyOn('cron')(v, cron)
          : { kind: 'cron', want: ['mirror/hourly'] },
    },
  ],
  params: [param('PUBLISH', ['pages'], 'no', { description: 'Put the pages on the site', options: ['no', 'yes'] })],
};

const shaOf = (s: string) =>
  [...s]
    .reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) >>> 0, 7)
    .toString(16)
    .padStart(8, '0') + 'c0ffee';

/** The answer of the server, or undefined when there is no such branch. */
export function runPreview(
  repo: string,
  defaultBranch: string,
  req: RunRequest,
  /** the cron that starts it; none: by hand */
  cron?: string,
): RunPreview | undefined {
  const branch = req.branch || defaultBranch;
  if (!branchList(defaultBranch).items.includes(branch)) return undefined;
  const { wfs, params } = branch === '10.6-docs' ? DOCS : branch === 'develop' ? PACKAGES : USUAL;
  const v = req.variables ?? {};
  const commit = shaOf(branch + (mode === 'moved' ? '+' : ''));
  const out: RunPreview = {
    branch,
    commit,
    commit_url: `https://github.com/${repo}/commit/${commit}`,
    workflow: req.workflow,
    starts: false,
    workflows: [],
    params: [],
  };
  const needed = new Set<string>();
  const need = (name: string) => {
    needed.add(name);
    wfs.find((w) => w.name === name)?.after?.forEach(need);
  };
  if (req.workflow) need(req.workflow);
  const broken = branch === 'MCOL-6012-rollup';
  // the one a cron picks runs whatever starts it
  const picksAny = (why: RunWorkflow['why']) => (cron !== undefined ? undefined : why);
  const pickedOut = !!req.workflow && !!picksAny(wfs.find((w) => w.name === req.workflow)?.when?.(v, cron));
  for (const { when, ...w } of wfs) {
    const picked = !req.workflow || needed.has(w.name);
    const why = req.workflow === w.name ? picksAny(when?.(v, cron)) : when?.(v, cron);
    if (broken && w.name === 'mtr') out.workflows.push({ name: w.name, state: 'unread' });
    else if (why) out.workflows.push({ name: w.name, after: w.after, state: 'left_out', why });
    else out.workflows.push({ count: 1, ...w, state: picked && !pickedOut ? 'runs' : 'not_picked' });
  }
  out.params = params.filter((p) => !req.workflow || p.workflows.some((w) => needed.has(w)));
  const errors: string[] = [];
  if (req.workflow && !wfs.some((w) => w.name === req.workflow))
    errors.push(`workflow '${req.workflow}' does not exist`);
  for (const p of out.params) {
    const value = v[p.name];
    if (value && p.options && !p.options.includes(value))
      errors.push(`parameter ${p.name}: "${value}" is not one of ${p.options.join(', ')}`);
  }
  if (errors.length) out.errors = errors.map((message) => ({ type: 'compiler', message }));
  if (broken) {
    out.errors = [
      {
        type: 'compiler',
        file: '.woodpecker/mtr.yaml',
        message: 'line 41: mapping values are not allowed in this context',
      },
    ];
    out.params = [];
  }
  out.errors_total = out.errors?.length;
  out.starts = !out.errors && out.workflows.some((w) => w.state === 'runs');
  if (mode === 'cancels' && out.starts) out.cancels = [4310];
  return out;
}

const CHANNEL = param('CHANNEL', ['publish-packages'], 'testing', {
  description: 'Where the packages go',
  options: ['testing', 'stable'],
});

/** What a deployment of a pipeline would run: another set for each target. */
export function deployPreview(of: PipelineSummary, req: RunRequest): RunPreview {
  const to = req.deploy?.to ?? '';
  const only = (target: string): Pick<RunWorkflow, 'state' | 'why'> =>
    to.startsWith(target)
      ? { state: 'runs' }
      : { state: 'left_out', why: { kind: 'evaluate', want: [`CI_PIPELINE_DEPLOY_TARGET == "${target}"`] } };
  const workflows: RunWorkflow[] = [
    { name: 'publish-packages', count: 1, ...only('production') },
    { name: 'update-repo-index', count: 1, after: ['publish-packages'], ...only('production') },
    { name: 'smoke-staging', count: 1, ...only('staging') },
    ...WORKFLOWS.map(
      (name): RunWorkflow => ({
        name,
        state: 'left_out',
        why: { kind: 'event', want: ['push', 'pull_request'] },
      }),
    ),
  ];
  const at = { branch: of.branch ?? '', commit: of.commit ?? '', params: [], targets: ['production', 'staging'] };
  if (mode === 'broken')
    return {
      ...at,
      starts: false,
      workflows: workflows.map(({ name }) => ({ name, state: name === 'publish-packages' ? 'unread' : 'left_out' })),
      errors: [{ type: 'compiler', file: '.woodpecker/publish.yaml', message: 'line 3: did not find expected key' }],
      errors_total: 1,
    };
  if (mode === 'empty') return { ...at, starts: false, no_config: true, workflows: [] };
  return {
    ...at,
    cancels: mode === 'cancels' && to ? [4310] : undefined,
    starts: workflows.some((w) => w.state === 'runs'),
    workflows,
    params: to.startsWith('production') ? [CHANNEL] : [],
  };
}

/** The newest cron run was given variables: to run it again. */
export function givenVariables(pipelines: Iterable<PipelineSummary>): PipelineSummary | undefined {
  const p = [...pipelines]
    .filter((x) => x.trigger === 'cron' && x.repo_id === REPO_ID)
    .sort((a, b) => b.number - a.number)[0];
  if (!p) return;
  p.variables = { TIER: 'full', SUITE: 'long', UPLOAD_TOKEN: 'abc' };
  p.variable_names = Object.keys(p.variables).sort();
  return p;
}
