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

// The default branches and the crons of the fixture: from its pipelines, or,
// after POST /__fixture/heads?mode=, each state a row of Main may be in.
import type {
  HeadBreak,
  HeadList,
  HeadView,
  PipelineSummary,
  PullView,
  RepoState,
  RunCell,
  Step,
} from '../src/lib/api/types.ts';
import { REPO } from './data.ts';
import { ME, STR_REPO } from './history.ts';
import { DEFAULT_BRANCHES, FAILED, iso, seconds, time, type View } from './pulls.ts';

/** What the heads tell: how each row stands is told by its name. */
export type HeadsMode = 'whole' | 'green' | 'red' | 'cron' | 'missed' | 'spent' | 'once' | 'waits' | 'held' | 'both';
let headsMode: HeadsMode = 'whole';
let brokenBy: string | undefined;
export function setHeads(mode: HeadsMode, owner?: string) {
  headsMode = mode;
  brokenBy = owner;
}

/** The crons of the fixture repositories: their runs are the cron pipelines with this title. */
const CRONS = [
  { repo: STR_REPO, name: 'nightly', title: 'Nightly: main', branch: 'main', hour: 3 },
  { repo: REPO, name: 'nightly', title: 'Nightly: stable-23.10', branch: 'stable-23.10', hour: 2 },
];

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

const breakRun = (p: PipelineSummary) => ({
  id: p.id,
  number: p.number,
  commit: p.commit!,
  commit_url: p.commit_url,
  finished_at: p.finished_at,
});

/** The pushes after the last green run up to the first red one, the newest first; the last red run failed as one before it. */
function breakOf(
  done: PipelineSummary[],
  kind: string,
  green: PipelineSummary | undefined,
  red: PipelineSummary,
): HeadBreak {
  const pushes = kind === 'cron' ? [] : done.slice(green ? done.indexOf(green) + 1 : 0, done.indexOf(red) + 1);
  return {
    owner: done.at(-1)!.author ?? '',
    confirmed: done.indexOf(red) < done.length - 1,
    red_since: breakRun(red),
    last_green: green ? breakRun(green) : null,
    compare_url: green && `https://github.com/${red.repo}/compare/${green.commit}...${red.commit}`,
    suspects_total: pushes.length,
    suspects: pushes.reverse().map((p) => ({
      pipeline_id: p.id,
      number: p.number,
      commit: p.commit!,
      commit_url: p.commit_url,
      author: p.author,
      title: p.title,
      created_at: p.created_at,
    })),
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
    failed_steps: red && finished ? (view(finished).failed_steps ?? []).slice(0, 20) : [],
    failed_steps_total: red && finished ? (view(finished).failed_steps ?? []).length : 0,
    break: red ? breakOf(done, base.kind, lastGreen, redSince!) : null,
    commit: newest ? { sha: newest.commit!, url: newest.commit_url, author: newest.author, title: newest.title } : null,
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
  return { items: headsMode === 'whole' ? items : inMode(items, headsMode, now), event_id: eventId };
}

/** With how many are the user's to repair. */
export function withMoves(list: Omit<HeadList, 'moves'>): HeadList {
  const items = !brokenBy
    ? list.items
    : list.items.map((h) => (h.break ? { ...h, break: { ...h.break, owner: brokenBy! } } : h));
  return { ...list, items, moves: items.filter((h) => h.break?.owner === ME).length };
}

/** GET /api/v2/repos/state, of the heads and the pull requests of the fixture. */
export function repoStates(heads: HeadView[], pulls: PullView[]): { items: RepoState[] } {
  const items = [...new Set(heads.map((h) => h.repo))].map((repo): RepoState => {
    const of = heads.filter((h) => h.repo === repo && !h.disabled);
    const branch = of.find((h) => h.kind === 'branch');
    const main = branch?.red_since ? 'red' : (branch?.runs.length ?? 0) > 0 ? 'green' : 'none';
    const red = of.filter((h) => h.kind === 'cron' && h.red_since).length;
    const missed = of.filter((h) => h.missed).length;
    const open = pulls.filter((p) => p.repo === repo);
    return {
      repo,
      repo_id: of[0]?.repo_id ?? 0,
      state: red || missed ? 'red' : main,
      main,
      main_running: branch?.state === 'running',
      crons_red: red,
      crons_missed: missed,
      pulls_open: open.length,
      pulls_red: open.filter((p) => p.bucket === 'fix_ci').length,
    };
  });
  return { items };
}

const HOUR = 3600_000;
const sha = (n: number) => (n * 2654435761).toString(16).padStart(12, '0').repeat(4).slice(0, 40);
const STATUS: Record<string, string> = { g: 'success', r: 'failure', p: 'pending' };

/** Runs by letters, oldest first: green, red, waiting; the newest is that long ago, the others a gap apart each. */
function cells(letters: string, newest: number, ago: number, gap: number, now: number): RunCell[] {
  return [...letters].map((c, i) => {
    const back = letters.length - 1 - i;
    return {
      id: 50_000 + newest - back,
      number: newest - back,
      status: STATUS[c]!,
      duration_s: c === 'p' ? undefined : 2400 + ((i * 37) % 13) * 60,
      started_at: c === 'p' ? undefined : iso(now - ago - back * gap),
    };
  });
}

const step = (id: number, workflow: string, name: string, kind: string, title: string): Step => ({
  id,
  workflow_id: 1,
  workflow,
  name,
  status: 'failure',
  exit_code: 1,
  cause: { kind, title, confidence: 'high' },
});
const AVGX = 'columnstore/devregression.mcs7224_regr_avgx [ fail ], result mismatch';
const STEPS = [
  step(91, 'rocky9-amd64', 'mtr: columnstore/devregression', 'mtr', AVGX),
  step(92, 'rocky9-arm64', 'mtr: columnstore/devregression', 'mtr', AVGX),
  step(
    93,
    'debian12-amd64',
    'unit-tests',
    'gtest',
    'LikeKernel.ShortDictionary failed at utils/dataconvert/like.cpp:318',
  ),
  step(94, 'debian12-amd64', 'mtr: columnstore/devregression', 'mtr', AVGX),
  step(95, 'ubuntu26.04-amd64', 'mtr: columnstore/devregression', 'mtr', AVGX),
  step(
    96,
    'ubuntu26.04-amd64',
    'unit-tests',
    'gtest',
    'LikeKernel.ShortDictionary failed at utils/dataconvert/like.cpp:318',
  ),
  step(97, 'ubuntu26.04-amd64', 'regression: queries', 'exit', 'exit 1: working_tpch1/qa_fe_cnxFunctions'),
];
const PUSHES = [
  ['astrid-vale', 'Faster LIKE on short dictionary strings', 4517, 3309, 6],
  ['ines-corte', 'Report the row group size in calGetStats()', 4515, 3302, 8],
  ['kavya-rn', 'Aggregate pushdown over UNION ALL', 4512, 3298, 11],
  ['oskar-lind', 'Extent elimination for DECIMAL(38)', 4508, 3287, 14],
] as const;

/** The rows, all green but for what the mode is of, and a cron that is off. */
function inMode(items: HeadView[], mode: HeadsMode, now: number): HeadView[] {
  const url = (n: number) => `https://github.com/${REPO}/commit/${sha(n)}`;
  const at = (number: number, hours: number) => ({
    id: 50_000 + number,
    number,
    commit: sha(number),
    commit_url: url(number),
    finished_at: iso(now - hours * HOUR),
  });
  const commit = (n: number, author: string, title: string) => ({ sha: sha(n), url: url(n), author, title });
  const broken = (red: number, ago: number, green: number, greenAgo: number, owner: string): Partial<HeadView> => ({
    state: 'red',
    red_since: at(red, ago),
    last_green: at(green, greenAgo),
    break: {
      owner,
      confirmed: true,
      red_since: at(red, ago),
      last_green: at(green, greenAgo),
      compare_url: `https://github.com/${REPO}/compare/${sha(green)}...${sha(red)}`,
      suspects: [],
      suspects_total: 0,
    },
  });
  const rows = items.map((h): HeadView => {
    const branch = h.kind === 'branch';
    const col = h.repo === REPO;
    const green: HeadView = {
      ...h,
      state: 'green',
      red_since: null,
      last_green: null,
      break: null,
      failed_steps: [],
      failed_steps_total: 0,
      runs: branch
        ? cells('ggggrggggggrgggggggggggggggggg', col ? 4522 : 184, col ? 41 * 60_000 : 2 * HOUR, HOUR, now)
        : cells(col ? 'gggrgggggggggggggggggrgggggg' : 'grgggggrggg', col ? 4516 : 175, 9 * HOUR, 24 * HOUR, now),
      commit: col
        ? commit(4522, 'ines-corte', 'Keep the extent map lock across a cpimport rollback (#3307)')
        : commit(184, 'oskar-lind', 'fix(events): replay from the cursor after a restart (#42)'),
    };
    if (branch && col && (mode === 'red' || mode === 'once' || mode === 'both')) {
      const once = mode === 'once';
      const b = broken(once ? 4522 : 4517, once ? 1 : 6, once ? 4521 : 4505, once ? 2 : 17, 'astrid-vale');
      b.break!.confirmed = !once;
      b.break!.suspects = PUSHES.slice(0, once ? 1 : 4).map(([author, title, number, pull, hours]) => ({
        pipeline_id: 50_000 + number,
        number,
        commit: sha(number),
        commit_url: url(number),
        author,
        title,
        pull_request: pull,
        created_at: iso(now - hours * HOUR),
      }));
      b.break!.suspects_total = b.break!.suspects.length;
      const letters = once ? 'ggggrggggggrgggggggggggggggggr' : 'ggggrggggggrgggggggggggggggrrr';
      return {
        ...green,
        ...b,
        runs: cells(letters, 4522, 41 * 60_000, HOUR, now),
        failed_steps: once ? STEPS.slice(0, 1) : STEPS,
        failed_steps_total: once ? 1 : STEPS.length,
        commit: commit(4522, 'astrid-vale', 'Drop the unused snapshot thread (#3311)'),
      };
    }
    if (branch && col && (mode === 'waits' || mode === 'held'))
      return {
        ...green,
        state: 'running',
        // held: by a limit, so no agent is waited for
        waiting_since: mode === 'waits' ? iso(now - 38 * 60_000) : undefined,
        runs: cells('gggrggggggrggggggggggggggggggp', 4523, 0, HOUR, now),
        commit: commit(4523, 'astrid-vale', 'Drop the unused snapshot thread (#3311)'),
      };
    if (!branch && col && (mode === 'cron' || mode === 'both')) {
      const b = broken(4498, 57, 4480, 81, 'ines-corte');
      b.break!.suspects_total = 2;
      b.break!.suspects = PUSHES.slice(1, 3).map(([author, title, number, pull, hours]) => ({
        pipeline_id: 50_000 + number - 30,
        number: number - 30,
        commit: sha(number),
        commit_url: url(number),
        author,
        title,
        pull_request: pull,
        created_at: iso(now - (hours + 60) * HOUR),
      }));
      return {
        ...green,
        ...b,
        runs: cells('gggrgggggggggggggggggrgggrrr', 4516, 9 * HOUR, 24 * HOUR, now),
        failed_steps: [
          step(81, 'asan-amd64', 'mtr: vault', 'sanitizer', 'heap-use-after-free in WriteEngine::flushRows'),
        ],
        failed_steps_total: 1,
      };
    }
    if (!branch && col && (mode === 'missed' || mode === 'spent'))
      return {
        ...green,
        missed:
          mode === 'missed'
            ? {
                at: iso(now - 25 * 60_000),
                code: 'forge',
                text: 'the forge did not answer as it should',
                retry_at: iso(now + 15 * 60_000),
              }
            : {
                at: iso(now - 9 * HOUR),
                code: 'token',
                text: 'the forge refused the access token of the user the repository was enabled by: that user has to log in again',
              },
      };
    return green;
  });
  const cron = rows.find((h) => h.kind === 'cron' && h.repo === REPO)!;
  const off: HeadView = {
    ...cron,
    name: 'pr-ubuntu26.04-11.8/weekly',
    schedule: '30 0 * * 6',
    state: 'none',
    disabled: true,
    next_at: undefined,
    red_since: null,
    last_green: null,
    break: null,
    missed: undefined,
    failed_steps: [],
    runs: cells('ggrrg', 4388, 12 * 24 * HOUR, 7 * 24 * HOUR, now),
    commit: commit(4388, '', 'Bump the pin of the storage library (#3281)'),
  };
  const rank = (h: HeadView) => (h.red_since ? 0 : h.missed ? 1 : h.state === 'running' ? 2 : 3);
  return [...rows.sort((a, b) => rank(a) - rank(b)), off];
}
