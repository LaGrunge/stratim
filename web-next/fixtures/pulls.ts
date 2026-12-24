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

// The U3 views of the fixtures, computed from the fixture pipelines as the
// server computes them (docs-private/ui/U3-CONTRACT.md): the open pull
// requests of a made-up forge with the pipelines of their heads
// (GET /api/v2/pulls), one pull request's commits and attempts
// (GET /api/v2/pulls/{owner}/{name}/{number}), and the default branches and
// crons (GET /api/v2/heads). Runs under plain Node: erasable TypeScript only.
import type {
  HeadView,
  Pipeline,
  PipelineSummary,
  PullCommit,
  PullDetail,
  PullList,
  PullView,
  RunCell,
  Step,
  WorkflowCell,
} from '../src/lib/api/types.ts';
import { REPO, ticketsOf } from './data.ts';
import { STR_REPO } from './history.ts';
import { withTurn } from './team.ts';

/** What the forge says of an open pull request; the rest comes from its newest pipeline. */
interface ForgePull {
  repo: string;
  number: number;
  /** none: the newest pipeline's commit */
  head?: string;
  title?: string;
  author?: string;
  source?: string;
  target?: string;
  draft?: boolean;
  /** seconds ago it was opened */
  opened: number;
  review?: Review;
}

/** What the forge says of its review and its base. */
type Review = Pick<
  PullView,
  'reviewers' | 'threads_open' | 'mergeable' | 'merge_state' | 'conflict_since' | 'behind_since'
>;
type Verdict = 'approved' | 'changes_requested' | 'commented';
const by = (login: string, state?: Verdict, requested = !state) => ({ login, state, requested, team: false });
const askedTeam = { login: 'mariadb-corporation/columnstore-storage', requested: true, team: true };

const DAY = 86_400;
/** The open pull requests of the forge. */
export const OPEN: ForgePull[] = [
  {
    repo: REPO,
    number: 3312,
    opened: 2 * DAY,
    review: { reviewers: [by('denis', 'changes_requested'), by('kchen', 'approved'), by('roman')], threads_open: 3 },
  },
  {
    repo: REPO,
    number: 3315,
    opened: DAY,
    review: { reviewers: [by('anna')], merge_state: 'behind', behind_since: '2026-12-01T09:00:00Z' },
  },
  { repo: REPO, number: 3314, opened: 5 * 3600 },
  {
    repo: REPO,
    number: 3309,
    opened: 3 * DAY,
    review: {
      reviewers: [
        by('kchen', 'approved'),
        by('denis', 'approved', true),
        by('roman', 'commented'),
        by('anna'),
        askedTeam,
      ],
      conflict_since: '2026-12-01T09:00:00Z',
      mergeable: 'no',
      merge_state: 'conflicts',
    },
  },
  { repo: REPO, number: 3318, opened: 600 },
  { repo: REPO, number: 3301, opened: 14 * DAY, draft: true },
  {
    repo: REPO,
    number: 3316,
    opened: 1800,
    head: 'e7d1c0a2b3c4d5e6f7081920a1b2c3d4e5f60718',
    title: 'MCOL-5521 Faster cpimport of wide rows',
    author: 'drrtuy',
    source: 'feat/mcol-5521',
    target: 'stable-23.10',
  },
  { repo: REPO, number: 3240, opened: 13 * DAY },
  { repo: STR_REPO, number: 42, opened: 3 * DAY },
  { repo: STR_REPO, number: 33, opened: 4 * DAY },
];

export const DEFAULT_BRANCHES: Record<string, string> = { [STR_REPO]: 'main', [REPO]: 'stable-23.10' };

/** The crons of the fixture repositories: their runs are the cron pipelines with this title. */
const CRONS = [
  { repo: STR_REPO, name: 'nightly', title: 'Nightly: main', branch: 'main', hour: 3 },
  { repo: REPO, name: 'nightly', title: 'Nightly: stable-23.10', branch: 'stable-23.10', hour: 2 },
];

type View = (p: PipelineSummary) => Pipeline;

const FAILED = new Set(['failure', 'error']);
/** Worst first, as the server orders a head's checks. */
const WORST = ['failure', 'error', 'killed', 'running', 'pending', 'blocked', 'success', 'skipped'];
const rank = (s: string) => (WORST.indexOf(s) < 0 ? WORST.length : WORST.indexOf(s));
const time = (iso: string | undefined) => (iso ? Date.parse(iso) : 0);
const iso = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');

function ofPull(all: readonly PipelineSummary[], repo: string, number: number): PipelineSummary[] {
  return [...all]
    .filter((p) => p.repo === repo && p.pull_request === String(number))
    .sort((a, b) => time(a.created_at) - time(b.created_at) || a.id - b.id);
}

function bucketOf(head: PipelineSummary | undefined): PullView['bucket'] {
  // as the server: timeout is a failure, created is on its way, canceled and skipped did not run
  if (!head) return 'rerun_ci';
  if (FAILED.has(head.status) || head.status === 'timeout') return 'fix_ci';
  if (head.status === 'blocked') return 'approve';
  if (head.status === 'pending' || head.status === 'running' || head.status === 'created') return 'running';
  if (['killed', 'declined', 'canceled', 'skipped'].includes(head.status)) return 'rerun_ci';
  return 'green';
}

function pullView(all: readonly PipelineSummary[], f: ForgePull, view: View): PullView {
  const runs = ofPull(all, f.repo, f.number);
  const newest = runs.at(-1);
  const headSha = f.head ?? newest?.commit ?? '';
  const onHead = runs.filter((p) => p.commit === headSha);
  const head = onHead.at(-1);
  const bucket = bucketOf(head);
  return {
    tickets: ticketsOf(f.title ?? newest?.title, f.source ?? newest?.source_branch),
    repo: f.repo,
    repo_id: newest?.repo_id ?? 2,
    number: f.number,
    title: f.title ?? newest?.title ?? '',
    author: f.author ?? newest?.author,
    draft: !!f.draft,
    source_branch: f.source ?? newest?.source_branch,
    target_branch: f.target ?? newest?.target_branch,
    head_sha: headSha,
    url: `https://github.com/${f.repo}/pull/${f.number}`,
    created_at: iso(born - f.opened * 1000),
    updated_at: iso(Math.max(born - f.opened * 1000, time(newest?.created_at))),
    bucket,
    since: head ? (head.finished_at ?? head.created_at) : iso(born - f.opened * 1000),
    attempt: onHead.length,
    head: head ? view(head) : null,
    workflows: head
      ? head.workflows
          .map((w) => ({ name: w.name, status: w.status }))
          .sort((a, b) => rank(a.status) - rank(b.status))
          .slice(0, 12)
      : [],
    ...reviewOf(f.review),
  };
}

const reviewOf = (r: Review | undefined): Review & Pick<PullView, 'reviews_read_at'> => ({
  mergeable: 'yes',
  merge_state: 'blocked',
  threads_open: 0,
  ...r,
  reviews_read_at: iso(born),
});

/** The reviews of the crowd, one after another. */
const REVIEWS: (Review | undefined)[] = [
  undefined,
  { reviewers: [by('kchen', 'approved')], merge_state: 'ready' },
  { reviewers: [by('roman', 'changes_requested'), by('anna')], threads_open: 12 },
  { reviewers: [by('denis')], mergeable: 'no', merge_state: 'conflicts', conflict_since: '2026-12-01T09:00:00Z' },
  {
    reviewers: [by('anna', 'approved'), by('denis', 'approved'), by('kchen', 'commented')],
    merge_state: 'behind',
    behind_since: '2026-12-01T09:00:00Z',
  },
  { reviewers: [askedTeam] },
  undefined,
];

/** When the fixtures began: what was opened before then stays opened at one time. */
let born = Date.now();

/** The crowd: how many more open pull requests the forge has, of made-up people (POST /__fixture/pulls?crowd=). */
let crowd = 0;
export function setCrowd(n: number) {
  crowd = n;
}
/** The pull requests that ended since the reset. */
const ended = new Set<number>();
export function endPull(n: number) {
  ended.add(n);
}
export function reopenPulls() {
  born = Date.now();
  ended.clear();
}
const CROWD_FIRST = 5001;
const PEOPLE = ['anna', 'denis', 'kchen', 'roman', 'rsergeev', 'drrtuy'];
const TITLES = [
  'MCOL-5476 Keep the extent map lock across a cpimport rollback',
  'MCOL-5489 Vectorised LIKE on short dictionary strings',
  'Drop the unused snapshot thread',
  'MCOL-5510 Aggregate pushdown over UNION ALL',
  'Fix a typo in the usage text of cpimport',
  'MCOL-5524 Report the row group size in calGetStats()',
];
const CHECKS = [
  'rocky9-amd64',
  'rocky9-arm64',
  'ubuntu26.04-amd64',
  'ubuntu26.04-arm64',
  'debian12-amd64',
  'packaging',
];
/** The states of the crowd, one after another; config is a run its config stopped, none a head without a run. */
const CROWD = ['failure', 'success', 'running', 'config', 'success', 'killed', 'none', 'blocked', 'pending', 'success'];

/** One of the crowd: made up whole, no pipeline of the fixtures is behind it. */
function crowdPull(i: number, now: number): PullView {
  const kind = CROWD[i % CROWD.length]!;
  const number = CROWD_FIRST + i;
  const status = kind === 'config' ? 'error' : kind;
  const ago = (min: number) => iso(now - min * 60_000);
  const since = ago(5 + ((i * 37) % 9000));
  const title = TITLES[i % TITLES.length]!;
  const author = PEOPLE[i % PEOPLE.length]!;
  const source = 'feat/crowd-' + number;
  const target = i % 4 ? 'stable-23.10' : 'main';
  const sha = (number * 7919).toString(16).padStart(7, '0').repeat(6).slice(0, 40);
  const ran = kind !== 'config' && kind !== 'none';
  const failed: Step[] =
    kind === 'failure'
      ? CHECKS.slice(0, 2).map((workflow, w) => ({
          id: 8_000_000 + i * 10 + w,
          name: 'build',
          workflow_id: 800_000 + i * 10 + w,
          workflow,
          status: 'failure',
          exit_code: 2,
          cause: {
            kind: 'compile',
            title: `dbcon/joblist/crowd_${number}.cpp:88: error: use of undeclared identifier`,
            confidence: 'high',
          },
        }))
      : [];
  const head: Pipeline | null =
    kind === 'none'
      ? null
      : {
          id: 70_000 + i,
          repo_id: 2,
          repo: REPO,
          number: 7000 + i,
          trigger: 'pull_request',
          commit: sha,
          title,
          author,
          status,
          url: '',
          created_at: since,
          finished_at: ['running', 'pending', 'blocked'].includes(kind) ? undefined : since,
          steps_total: ran ? 212 : 0,
          steps_ok: kind === 'success' ? 212 : kind === 'blocked' || kind === 'pending' || !ran ? 0 : 140,
          steps_failed: failed.length,
          eta_s: kind === 'running' ? 540 : undefined,
          failed_steps: failed,
          error: kind === 'config' ? 'workflow "images": steps[3].depends_on: step "buildx" is not in it' : undefined,
        };
  const statuses = CHECKS.map((name, c) => ({
    name,
    status: kind === 'failure' ? (c < 2 ? 'failure' : 'success') : kind,
  }));
  return {
    repo: REPO,
    repo_id: 2,
    number,
    title,
    tickets: ticketsOf(title, source),
    author,
    draft: i % 9 === 0,
    source_branch: source,
    target_branch: target,
    head_sha: sha,
    url: `https://github.com/${REPO}/pull/${number}`,
    created_at: ago(9000 + ((i * 53) % 9000)),
    updated_at: since,
    bucket: bucketOf(head ? ({ status } as PipelineSummary) : undefined),
    since,
    attempt: head ? 1 : 0,
    head,
    workflows: ran ? statuses : [],
    ...reviewOf(REVIEWS[i % REVIEWS.length]),
  };
}

function crowdDetail(number: number, now: number, eventId: number): PullDetail | undefined {
  const i = number - CROWD_FIRST;
  if (i < 0 || i >= crowd) return undefined;
  const pull = crowdPull(i, now);
  const workflows = pull.workflows.map((w, pid) => ({
    name: w.name,
    pid: pid + 1,
    status: w.status,
    duration_s: 1800 + pid * 60,
    failed_step: w.status === 'failure' ? { id: pull.head!.failed_steps![pid]!.id, name: 'build' } : null,
    flaky: false,
  }));
  return {
    pull: { ...pull, state: 'open' },
    commits: [
      {
        sha: pull.head_sha,
        is_head: true,
        attempts: pull.head ? [{ attempt: 1, superseded: false, pipeline: pull.head, workflows }] : [],
      },
    ],
    rows: workflows.map((w) => w.name),
    event_id: eventId,
  };
}

const ORDER = ['fix_ci', 'rerun_ci', 'approve', 'running', 'green'];

export function pullList(
  all: readonly PipelineSummary[],
  repos: Set<string>,
  author: string,
  view: View,
  now: number,
  eventId: number,
  numbers: readonly number[] = [],
): PullList {
  const every = OPEN.filter((f) => repos.has(f.repo) && !ended.has(f.number)).map((f) =>
    withTurn(pullView(all, f, view)),
  );
  if (repos.has(REPO)) for (let i = 0; i < crowd; i++) every.push(withTurn(crowdPull(i, now)));
  const counts = { fix_ci: 0, rerun_ci: 0, approve: 0, running: 0, green: 0, total: every.length };
  for (const p of every) counts[p.bucket as keyof typeof counts]++;
  const items = every
    .filter((p) => (!author || p.author === author) && (!numbers.length || numbers.includes(p.number)))
    .sort((a, b) => ORDER.indexOf(a.bucket) - ORDER.indexOf(b.bucket) || time(a.since) - time(b.since));
  return { items, counts, event_id: eventId };
}

function seconds(from: string | undefined, to: string | undefined): number | undefined {
  if (!from || !to) return undefined;
  return Math.max(0, Math.round((Date.parse(to) - Date.parse(from)) / 1000));
}

function workflowSpan(w: PipelineSummary['workflows'][number]): number | undefined {
  if (w.status === 'running' || w.status === 'pending' || w.status === 'blocked') return undefined;
  const starts = w.steps.map((s) => s.started_at).filter(Boolean) as string[];
  const ends = w.steps.map((s) => s.finished_at).filter(Boolean) as string[];
  if (!starts.length || !ends.length) return undefined;
  return seconds(starts.sort()[0], ends.sort().at(-1));
}

const firstFailed = (steps: Step[]) => steps.find((s) => FAILED.has(s.status) && !s.ignored);

export function pullDetail(
  all: readonly PipelineSummary[],
  repo: string,
  number: number,
  view: View,
  now: number,
  eventId: number,
): PullDetail | undefined {
  const runs = ofPull(all, repo, number).slice(-60);
  const forge = OPEN.find((f) => f.repo === repo && f.number === number);
  if (!forge && !runs.length) return repo === REPO ? crowdDetail(number, now, eventId) : undefined;
  const pull: PullView = forge
    ? { ...pullView(all, forge, view), state: 'open' }
    : { ...pullView(all, { repo, number, opened: 0 }, view), state: 'unknown' };
  const shas: string[] = [];
  for (const p of runs) if (!shas.includes(p.commit)) shas.push(p.commit);
  // the head last, also without runs
  const head = pull.head_sha;
  const order = shas.filter((s) => s !== head).concat(head);
  const newestOfPull = runs.at(-1);
  const commits: PullCommit[] = order.map((sha) => {
    const mine = runs.filter((p) => p.commit === sha);
    const seen = new Map<string, boolean>(); // workflow → failed in an earlier attempt
    return {
      sha,
      title: mine.at(-1)?.title ?? pull.title,
      is_head: sha === head,
      attempts: mine.map((p, i) => {
        const workflows: WorkflowCell[] = p.workflows.map((w, wi) => {
          const failed = firstFailed(w.steps);
          const cell: WorkflowCell = {
            name: w.name,
            pid: wi + 1,
            status: w.status,
            duration_s: workflowSpan(w),
            failed_step: failed ? { id: failed.id, name: failed.name, cause_title: failed.cause?.title } : null,
            flaky: w.status === 'success' && seen.get(w.name) === true,
          };
          if (FAILED.has(w.status)) seen.set(w.name, true);
          return cell;
        });
        return {
          pipeline: view(p),
          attempt: i + 1,
          superseded: (p.status === 'killed' || p.status === 'canceled') && newestOfPull !== p,
          workflows,
        };
      }),
    };
  });
  // the checks that fail on the head first, then by first appearance
  const names: string[] = [];
  for (const c of commits)
    for (const a of c.attempts) for (const w of a.workflows) if (!names.includes(w.name)) names.push(w.name);
  const latest = commits.at(-1)?.attempts.at(-1);
  const redNow = new Set(latest?.workflows.filter((w) => FAILED.has(w.status)).map((w) => w.name));
  const rows = [...names.filter((n) => redNow.has(n)), ...names.filter((n) => !redNow.has(n))];
  return { pull, commits, rows, event_id: eventId };
}

function runCell(p: PipelineSummary): RunCell {
  const failed = p.workflows.flatMap((w) => w.steps).find((s) => FAILED.has(s.status));
  return {
    id: p.id,
    number: p.number,
    status: p.status,
    duration_s: seconds(p.started_at, p.finished_at),
    started_at: p.started_at,
    title: p.title,
    cause_title: failed?.cause?.title,
  };
}

function head(
  runs: PipelineSummary[],
  base: Pick<HeadView, 'repo' | 'repo_id' | 'kind' | 'name' | 'branch' | 'schedule' | 'next_at'>,
  view: View,
): HeadView {
  const last = runs.slice(-30);
  const newest = last.at(-1);
  // killed runs set no state (a newer push or a hand stopped them): they stay in the strip only
  const done = last.filter((p) => !['running', 'pending', 'blocked', 'created', 'killed'].includes(p.status));
  const finished = done.at(-1);
  const red = !!finished && finished.status !== 'success';
  let redSince: PipelineSummary | undefined;
  if (red) for (let i = done.length - 1; i >= 0 && done[i]!.status !== 'success'; i--) redSince = done[i];
  const lastGreen = [...done].reverse().find((p) => p.status === 'success');
  const ref = (p: PipelineSummary | undefined) =>
    p ? { id: p.id, number: p.number, finished_at: p.finished_at } : null;
  return {
    ...base,
    state: newest?.status === 'running' ? 'running' : !finished ? 'none' : red ? 'red' : 'green',
    red_since: red ? ref(redSince) : null,
    last_green: red ? ref(lastGreen) : null,
    runs: last.map(runCell),
    failed_steps: red && finished ? (view(finished).failed_steps ?? []).slice(0, 3) : undefined,
  };
}

/** The next time of a daily cron at the hour (UTC). */
function nextDaily(hour: number, now: number): string {
  const d = new Date(now);
  d.setUTCHours(hour, 0, 0, 0);
  if (d.getTime() <= now) d.setUTCDate(d.getUTCDate() + 1);
  return iso(d.getTime());
}

export function headList(
  all: readonly PipelineSummary[],
  repos: Set<string>,
  repoIds: Record<string, number>,
  view: View,
  now: number,
  eventId: number,
): { items: HeadView[]; event_id: number } {
  const pipes = [...all].sort((a, b) => time(a.created_at) - time(b.created_at) || a.id - b.id);
  const items: HeadView[] = [];
  for (const repo of [...repos].sort()) {
    const branch = DEFAULT_BRANCHES[repo] ?? 'main';
    const pushes = pipes.filter((p) => p.repo === repo && p.trigger === 'push' && p.branch === branch);
    items.push(head(pushes, { repo, repo_id: repoIds[repo]!, kind: 'branch', name: branch, branch }, view));
    for (const c of CRONS.filter((c) => c.repo === repo)) {
      const runs = pipes.filter((p) => p.repo === repo && p.trigger === 'cron' && p.title === c.title);
      items.push(
        head(
          runs,
          {
            repo,
            repo_id: repoIds[repo]!,
            kind: 'cron',
            name: c.name,
            branch: c.branch,
            schedule: `every day ${String(c.hour).padStart(2, '0')}:00 UTC`,
            next_at: nextDaily(c.hour, now),
          },
          view,
        ),
      );
    }
  }
  const rank = (h: HeadView) => (h.state === 'red' ? 0 : h.state === 'running' ? 1 : 2);
  items.sort(
    (a, b) =>
      rank(a) - rank(b) || a.repo.localeCompare(b.repo) || (a.kind === b.kind ? 0 : a.kind === 'branch' ? -1 : 1),
  );
  return { items, event_id: eventId };
}
