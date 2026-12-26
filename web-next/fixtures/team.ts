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

// Whose move each pull request of the fixtures is, as the server judges it
// (server/pulls/classify.go), who takes part in them (GET /api/v2/people), and
// whole teams of made-up people for the screen Team: POST
// /__fixture/team?mode= has /pulls and /people answer with one until a reset.
// Runs under plain Node: erasable TypeScript only.
import type { PeopleList, Pipeline, PullList, PullReviewer, PullView } from '../src/lib/api/types.ts';
import { REPO, ticketsOf } from './data.ts';
import { ME, REPOS, STR_REPO } from './history.ts';

type Turn = Pick<PullView, 'group' | 'mover_role' | 'movers' | 'waiting_since' | 'orphan' | 'reviews' | 'unanswered'>;
const ROLE: Record<string, string> = {
  awaiting_review: 'reviewer',
  ci_blocked: 'admin',
  main_red: 'main_owner',
  in_progress: 'none',
  reviews_unread: 'none',
  ci_only: 'none',
  dnm: 'none',
};

function turn(p: PullView, group: string, since: string | undefined, owner?: string): Turn {
  const role = ROLE[group] ?? 'author';
  const owed = (p.reviewers ?? []).filter((r) => r.task).map((r) => r.login);
  const movers = { author: p.author_bot || !p.author ? [] : [p.author], reviewer: owed, main_owner: [owner!] }[role];
  const authors = role === 'author' || group === 'dnm' || group === 'ci_only';
  const orphan = authors && p.author_bot ? 'bot_author' : authors && !p.author ? 'no_author' : undefined;
  return {
    group,
    mover_role: role,
    movers: movers?.length ? movers : undefined,
    waiting_since: since,
    orphan: orphan ?? (group === 'dnm' ? 'parked' : undefined),
    reviews: p.reviews ?? 'read',
  };
}

/** A pull request of the other fixtures with whose move it is, from its CI and its review. */
export function withTurn(p: PullView): PullView {
  const asked = (r: PullReviewer) => r.requested && !r.team;
  const red = p.bucket === 'fix_ci';
  const reviewable = p.bucket === 'green' && !p.draft && !p.conflict_since;
  const said = p.reviewers?.filter((r) => r.state === 'changes_requested') ?? [];
  const reviewers = p.reviewers?.map((r) =>
    reviewable && asked(r) ? { ...r, task: r.state ? 're_review' : 'review', task_since: p.since } : r,
  );
  const group = red
    ? p.draft
      ? 'draft_red'
      : 'ready_red'
    : p.bucket === 'approve'
      ? 'ci_blocked'
      : p.bucket === 'running'
        ? 'in_progress'
        : p.bucket === 'rerun_ci'
          ? p.draft
            ? 'draft_no_ci'
            : 'no_ci'
          : p.draft
            ? 'draft_green'
            : p.conflict_since
              ? 'conflicts'
              : said.length
                ? 'awaiting_author'
                : reviewers?.some((r) => r.task)
                  ? 'awaiting_review'
                  : reviewers?.some((r) => r.state === 'approved')
                    ? 'approved_merge'
                    : 'no_reviewer';
  const q = { ...p, reviewers };
  return { ...q, ...turn(q, group, p.since) };
}

const moveOf = (p: PullView, login: string) =>
  p.reviewers?.some((r) => r.task && r.login === login) || (p.mover_role !== 'main_owner' && p.movers?.includes(login));

/** What the server tells of all in scope, whatever is asked for (server/view/pulls.go). */
export const toldOf = (pulls: readonly PullView[]) => {
  const count = (is: (p: PullView) => unknown) => pulls.filter(is).length;
  const part = (n: number) => n || undefined;
  return {
    moves: count((p) => moveOf(p, ME)),
    nobody: part(count((p) => p.orphan)),
    reviews_unread: part(count((p) => p.reviews === 'unread')),
    reviews_unsupported: part(count((p) => p.reviews === 'unsupported')),
  };
};

/** Those of an author, or that a person has to do with; all when neither is asked for. */
export const askedFor = (author: string, person: string) => (p: PullView) =>
  (!author || p.author === author) &&
  (!person ||
    p.author === person ||
    p.movers?.includes(person) ||
    moveOf(p, person) ||
    p.unanswered?.some((r) => r.login === person));

/** Who takes part in the pull requests of the other fixtures. */
const PEOPLE = ['anna', 'denis', 'drrtuy', 'kchen', ME, 'roman', 'rsergeev', 'susil'];

export type TeamMode =
  | 'base' // 14 people, every kind of move
  | 'crowd' // 25 people
  | 'dense' // 25 people, nearly each waiting for two
  | 'edge' // long names and titles, one with 15 pull requests
  | 'unread' // no review is read yet
  | 'partial' // some are not
  | 'ci' // a forge that does not tell of reviews
  | 'none' // nothing is open
  | 'alone' // one person
  | 'moves' // the user has every kind of move
  | 'calm'; // nothing is the user's to do
let mode: TeamMode | undefined;
/** After the change a test waits for: one review given, another asked for. */
let changed = false;
let history = false;
export function setTeam(q: URLSearchParams) {
  mode = (q.get('mode') as TeamMode | null) ?? undefined;
  changed = q.get('changed') === '1';
  history = q.get('history') === '1';
}
/** The pull requests the change is of. */
export const CHANGED = [5107, 5106];

const D = 24;
interface Made {
  repo: string;
  n: number;
  title: string;
  author: string;
  bot?: boolean;
  draft?: boolean;
  ci: string;
  group: string;
  /** hours */
  since: number;
  revs?: { login: string; task?: 'review' | 're_review'; state?: string }[];
  cause?: [string, string];
  owner?: string;
  /** beside its group */
  also?: string[];
  into?: string;
  branch?: string;
  /** open threads, and who asked */
  threads?: number;
  asked?: string[];
}
const review = (...logins: string[]) => logins.map((login) => ({ login, task: 'review' as const }));
const said = (login: string, state = 'approved') => ({ login, state });

const COL = REPO;
const STR = STR_REPO;
const OK = 'success';
const RED = 'failure';
const BASE: Made[] = [
  {
    repo: COL,
    n: 5102,
    title: 'MCOL-5702 Spill hash aggregates to disk by partition',
    author: 'dagny',
    ci: OK,
    group: 'reviewers_silent',
    since: 6 * D + 2,
    revs: review('oskar-lind', 'tomasz-bir'),
  },
  {
    repo: COL,
    n: 5107,
    title: 'MCOL-5688 Keep min and max of an extent through a bulk import',
    author: 'kavya-rn',
    ci: OK,
    group: 'reviewers_silent',
    since: 4 * D + 3,
    revs: review('oskar-lind'),
  },
  {
    repo: STR,
    n: 214,
    title: 'feat(queue): fair share between repositories',
    author: 'yuki-arai',
    ci: OK,
    group: 'awaiting_review',
    since: 30,
    revs: [{ login: 'oskar-lind', task: 're_review', state: 'changes_requested' }, said('astrid-vale')],
  },
  {
    repo: COL,
    n: 5098,
    title: 'MCOL-5671 Fix decimal scale in UNION ALL',
    author: 'emeka-obi',
    ci: RED,
    group: 'ready_red',
    since: 3 * D + 4,
    cause: ['gtest', 'DecimalUnion.ScaleKept failed at tests/decimal_union.cpp:141'],
  },
  {
    repo: STR,
    n: 208,
    title: "fix(web): keep the log's place on a resize",
    author: 'emeka-obi',
    ci: RED,
    group: 'ready_red',
    since: 5,
    cause: ['vitest', 'LogView keeps the line under the pointer'],
  },
  {
    repo: COL,
    n: 5110,
    title: 'MCOL-5709 Parallel read of dictionary blocks',
    author: 'emeka-obi',
    draft: true,
    ci: 'killed',
    group: 'draft_no_ci',
    since: 20,
  },
  {
    repo: STR,
    n: 221,
    title: 'feat(api): artifacts by path',
    author: ME,
    ci: OK,
    group: 'approved_merge',
    since: 3,
    revs: [said('astrid-vale')],
  },
  {
    repo: COL,
    n: 5113,
    title: 'MCOL-5713 Vectorised IN lists on short strings',
    author: ME,
    ci: OK,
    group: 'awaiting_author',
    since: 26,
    revs: [said('ines-corte', 'changes_requested')],
  },
  {
    repo: COL,
    n: 5116,
    title: 'MCOL-5715 Count the row groups a filter skipped',
    author: ME,
    ci: 'running',
    group: 'in_progress',
    since: 0.4,
  },
  {
    repo: STR,
    n: 217,
    title: 'fix(agent): stop the log upload on a lost lease',
    author: 'astrid-vale',
    ci: OK,
    group: 'awaiting_review',
    since: 4,
    revs: review(ME),
  },
  {
    repo: COL,
    n: 5104,
    title: 'MCOL-5690 Cost of a cross-engine join by sampled rows',
    author: 'jonas-wilde',
    ci: OK,
    group: 'awaiting_review',
    since: 2 * D + 6,
    revs: [{ login: ME, task: 're_review', state: 'changes_requested' }],
  },
  {
    repo: STR,
    n: 212,
    title: 'refactor(store): one place that writes a step',
    author: 'jonas-wilde',
    ci: OK,
    group: 'conflicts',
    since: 5 * D,
    revs: [said('yuki-arai')],
  },
  {
    repo: COL,
    n: 5099,
    title: 'MCOL-5660 Report the row group size in calGetStats()',
    author: 'benoit-k',
    ci: OK,
    group: 'approved_behind',
    since: 9,
    revs: [said('dagny')],
  },
  {
    repo: STR,
    n: 220,
    title: 'docs: how a cron is named',
    author: 'kavya-rn',
    ci: 'blocked',
    group: 'ci_blocked',
    since: 2,
  },
  {
    repo: COL,
    n: 5106,
    title: 'MCOL-5697 A shorter lock on the extent map',
    author: 'ines-corte',
    ci: OK,
    group: 'no_reviewer',
    since: 2 * D + 1,
  },
  {
    repo: STR,
    n: 219,
    title: 'perf(ui): draw only the rows in view',
    author: 'oskar-lind',
    ci: 'running',
    group: 'in_progress',
    since: 0.2,
    revs: [said('yuki-arai')],
  },
  {
    repo: STR,
    n: 205,
    title: 'feat(cli): follow several pipelines',
    author: 'yuki-arai',
    draft: true,
    ci: OK,
    group: 'draft_green',
    since: 4 * D,
  },
  {
    repo: COL,
    n: 5094,
    title: 'WIP MCOL-5644 Another join order',
    author: 'benoit-k',
    ci: OK,
    group: 'dnm',
    since: 80,
  },
  {
    repo: STR,
    n: 218,
    title: 'chore(deps): update vite to 8.4.1',
    author: 'renovate[bot]',
    bot: true,
    ci: OK,
    group: 'no_reviewer',
    since: 3 * D + 1,
  },
  {
    repo: COL,
    n: 5112,
    title: 'chore(deps): bump boost to 1.90',
    author: 'dependabot[bot]',
    bot: true,
    ci: RED,
    group: 'ready_red',
    since: D + 2,
    cause: ['compile', 'dbcon/joblist/tuple-bps.cpp:88: error: use of undeclared identifier'],
  },
];
const TEAM = [
  'astrid-vale',
  'benoit-k',
  'dagny',
  'emeka-obi',
  'fenna-dal',
  'ines-corte',
  'jonas-wilde',
  'kavya-rn',
  'luca-moreau',
  'oskar-lind',
  'priya-sen',
  'tomasz-bir',
  'yuki-arai',
];
const MORE = [
  'aiko-tan',
  'bruno-salt',
  'cato-ruud',
  'elin-frost',
  'goran-petk',
  'hanne-moe',
  'ilse-brandt',
  'kofi-asante',
  'noor-haddad',
  'rafe-quill',
  'sanna-ek',
];

const LONG = 'maximiliane-von-hohenfels-oberstein-dev';
const LONG2 = 'bartholomaeus-konstantinopolsky';
const EDGE: Made[] = [
  {
    repo: COL,
    n: 5120,
    title:
      'MCOL-5720 Rewrite the whole of the distributed join planner so that it keeps the order of the outer side across every node',
    author: LONG,
    ci: RED,
    group: 'ready_red',
    since: 40 * D,
    cause: [
      'nightly_columnstore_regression_every_suite',
      'columnstore/devregression.mcs7224_regr_avgx [ fail ] result mismatch in a very long line',
    ],
  },
  ...Array.from({ length: 13 }, (_, i): Made => {
    const [ci, group] = (
      [
        [OK, 'awaiting_review'],
        [RED, 'ready_red'],
        ['running', 'in_progress'],
        ['killed', 'no_ci'],
        [OK, 'conflicts'],
      ] as const
    )[i % 5]!;
    return {
      repo: i % 3 ? COL : STR,
      n: 5130 + i,
      title: `Split the planner, part ${i + 1} of 13`,
      author: LONG,
      ci,
      group,
      since: i % 5 === 2 ? 0.5 : 6 + i * 9,
      revs: i % 5 ? [] : review(LONG2, ME),
    };
  }),
  { repo: STR, n: 5148, title: 'One name for a stage', author: LONG, ci: OK, group: 'approved_merge', since: 7 },
  {
    repo: COL,
    n: 5149,
    title: 'Prune by a prefix',
    author: 'yuki-arai',
    ci: OK,
    group: 'awaiting_review',
    since: 11,
    revs: review(LONG),
  },
  { repo: COL, n: 5150, title: 'x', author: 'q', ci: 'none', group: 'no_ci', since: 0.02 },
  {
    repo: STR,
    n: 5151,
    title: 'nightly_regression_of_every_suite_with_sanitizers_and_debug_symbols',
    author: 'q',
    ci: OK,
    group: 'dnm',
    since: 80,
  },
  { repo: COL, n: 5152, title: 'Left behind by who made it', author: '', ci: RED, group: 'ready_red', since: 90 },
  {
    repo: COL,
    n: 5153,
    title: 'Read a view by its definer',
    author: 'q',
    ci: RED,
    group: 'main_red',
    since: 7,
    owner: LONG2,
    // who broke the base is asked for a review of it too
    revs: review(LONG2, 'oskar-lind'),
  },
  {
    repo: COL,
    n: 5155,
    title: 'Given up half way',
    author: 'yuki-arai',
    ci: RED,
    group: 'ready_red',
    since: 33 * D,
    also: ['dormant'],
  },
  { repo: COL, n: 5154, title: 'An old thought', author: 'yuki-arai', ci: OK, group: 'dormant', since: 30 * D },
];

const TITLES = [
  'Read a column file by ranges',
  'Name the slow stage in the profile',
  'Fewer copies on the way to the sort',
  'Retry a lost connection once',
  'Tell a full disk apart',
  'Sum of an empty group',
  'One buffer a thread',
];
const CROWD: Made[] = MORE.slice(0, 9).flatMap((author, i) => {
  const groups = [
    'awaiting_review',
    'ready_red',
    'in_progress',
    'approved_merge',
    'awaiting_review',
    'draft_green',
    'awaiting_author',
  ];
  return Array.from({ length: 1 + (i % 3) }, (_, j): Made => {
    const group = groups[(i * 2 + j * 3) % groups.length]!;
    const since = group === 'in_progress' ? 0.3 : 2 + ((i * 17 + j * 31) % 70);
    const to = MORE[(i + 4 + j) % 10]!;
    return {
      repo: (i + j) % 2 ? COL : STR,
      n: 5200 + i * 4 + j,
      title: TITLES[(i + j * 2) % 7]!,
      author,
      draft: group === 'draft_green',
      ci: group === 'ready_red' ? RED : group === 'in_progress' ? 'running' : OK,
      group: group === 'awaiting_review' && since > 48 ? 'reviewers_silent' : group,
      since,
      cause: group === 'ready_red' ? ['ctest', 'ranges_test: expected 4096, got 0'] : undefined,
      revs:
        group === 'awaiting_review'
          ? review(to)
          : group === 'awaiting_author'
            ? [said(to, 'changes_requested')]
            : group === 'approved_merge'
              ? [said(to)]
              : [],
    };
  });
});
const DENSE: Made[] = CROWD.map((p, i) => {
  const to = [...MORE, ME, ...TEAM].filter((l) => l !== p.author);
  const since = 3 + ((i * 23) % 90);
  return {
    ...p,
    draft: false,
    ci: OK,
    cause: undefined,
    since,
    group: since > 48 ? 'reviewers_silent' : 'awaiting_review',
    revs: review(...[0, 1].map((j) => to[(i * 5 + j * 9) % to.length]!)),
  };
});

/** Every kind of move of the user, whom they wait for, and others. */
const MOVES: Made[] = [
  // the user's own
  {
    repo: COL,
    n: 5121,
    title: 'MCOL-5722 Spill window frames to disk past the memory limit',
    author: ME,
    ci: RED,
    group: 'ready_red',
    since: 5,
    branch: 'window-spill',
    cause: ['mtr: columnstore/basic', 'columnstore/basic.window_frames [ fail ], result mismatch'],
    revs: review('oskar-lind').map((r) => ({ login: r.login })),
  },
  {
    repo: STR,
    n: 223,
    title: 'feat(mcp): wait for one step of a pipeline',
    author: ME,
    ci: OK,
    group: 'awaiting_author',
    since: 26,
    branch: 'mcp-wait-step',
    threads: 3,
    also: ['behind'],
    revs: [said('ines-corte', 'changes_requested'), said('astrid-vale')],
    asked: ['ines-corte'],
  },
  {
    repo: COL,
    n: 5113,
    title: 'MCOL-5713 Vectorised IN lists on short strings',
    author: ME,
    ci: OK,
    group: 'conflicts',
    since: 4 * D + 5,
    branch: 'in-lists-simd',
    revs: [said('dagny')],
  },
  {
    repo: COL,
    n: 5109,
    title: 'MCOL-5698 Push LIMIT below the exchange',
    author: ME,
    ci: OK,
    group: 'reviewers_silent',
    since: 8 * D + 2,
    branch: 'limit-pushdown',
    revs: review('oskar-lind'),
  },
  {
    repo: STR,
    n: 221,
    title: 'feat(api): artifacts by path',
    author: ME,
    ci: OK,
    group: 'approved_merge',
    since: 3,
    branch: 'artifacts-by-path',
    revs: [said('astrid-vale')],
  },
  {
    repo: COL,
    n: 5116,
    title: 'MCOL-5715 Count the row groups a filter skipped',
    author: ME,
    ci: 'running',
    group: 'in_progress',
    since: 0.4,
    branch: 'skipped-groups',
  },
  {
    repo: STR,
    n: 225,
    title: 'perf(store): one query for the open pull requests',
    author: ME,
    ci: OK,
    group: 'awaiting_review',
    since: 28,
    branch: 'pulls-one-query',
    revs: review('yuki-arai', 'tomasz-bir'),
  },
  {
    repo: COL,
    n: 5118,
    title: 'MCOL-5716 Tell a full disk apart from a lost one',
    author: ME,
    ci: OK,
    group: 'awaiting_review',
    since: 6,
    branch: 'full-disk',
    revs: review('oskar-lind'),
  },
  // reviews the user owes
  {
    repo: COL,
    n: 5104,
    title: 'MCOL-5690 Cost of a cross-engine join by sampled rows',
    author: 'jonas-wilde',
    ci: OK,
    group: 'reviewers_silent',
    since: 3 * D + 6,
    branch: 'join-cost-sample',
    revs: [{ login: ME, task: 're_review', state: 'changes_requested' }],
  },
  {
    repo: COL,
    n: 5126,
    title: 'MCOL-5725 Dictionary pages by column family',
    author: 'dagny',
    ci: OK,
    group: 'awaiting_review',
    since: 30,
    branch: 'dict-pages',
    revs: review(ME, 'kavya-rn'),
  },
  {
    repo: STR,
    n: 217,
    title: 'fix(agent): stop the log upload on a lost lease',
    author: 'astrid-vale',
    ci: OK,
    group: 'awaiting_review',
    since: 4,
    branch: 'lost-lease',
    revs: review(ME),
  },
  // the others
  {
    repo: COL,
    n: 5098,
    title: 'MCOL-5671 Fix decimal scale in UNION ALL',
    author: 'emeka-obi',
    ci: RED,
    group: 'ready_red',
    since: 3 * D + 4,
    branch: 'union-scale',
    also: ['open_threads'],
    threads: 1,
    cause: ['gtest', 'DecimalUnion.ScaleKept failed at tests/decimal_union.cpp:141'],
    revs: [said('dagny', 'commented')],
  },
  {
    repo: COL,
    n: 5125,
    title: 'MCOL-5724 Aggregate pushdown over UNION ALL',
    author: 'kavya-rn',
    ci: RED,
    group: 'main_red',
    since: 5,
    owner: ME,
    branch: 'agg-union',
    cause: ['mtr: columnstore/devregression', 'devregression.mcs7224_regr_avgx [ fail ], result mismatch'],
    revs: [],
  },
  {
    repo: COL,
    n: 5102,
    title: 'MCOL-5702 Spill hash aggregates to disk by partition',
    author: 'dagny',
    ci: OK,
    group: 'reviewers_silent',
    since: 6 * D + 2,
    branch: 'agg-spill',
    revs: review('oskar-lind', 'tomasz-bir'),
  },
  {
    repo: STR,
    n: 214,
    title: 'feat(queue): fair share between repositories',
    author: 'yuki-arai',
    ci: OK,
    group: 'awaiting_review',
    since: 30,
    branch: 'fair-share',
    revs: [{ login: 'oskar-lind', task: 're_review', state: 'changes_requested' }, said('astrid-vale')],
  },
  {
    repo: STR,
    n: 212,
    title: 'refactor(store): one place that writes a step',
    author: 'jonas-wilde',
    ci: OK,
    group: 'conflicts',
    since: 5 * D,
    branch: 'one-writer',
    revs: [said('yuki-arai')],
  },
  {
    repo: COL,
    n: 5099,
    title: 'MCOL-5660 Report the row group size in calGetStats()',
    author: 'benoit-k',
    ci: OK,
    group: 'approved_behind',
    since: 9,
    branch: 'rowgroup-stats',
    into: 'stable-23.02',
    revs: [said('dagny')],
  },
  {
    repo: COL,
    n: 5107,
    title: 'MCOL-5688 Keep min and max of an extent through a bulk import',
    author: 'kavya-rn',
    ci: 'none',
    group: 'awaiting_review',
    since: 20,
    also: ['ci_outdated'],
    branch: 'extent-minmax',
    revs: review('ines-corte'),
  },
  {
    repo: COL,
    n: 5106,
    title: 'MCOL-5697 A shorter lock on the extent map',
    author: 'ines-corte',
    ci: OK,
    group: 'no_reviewer',
    since: 2 * D + 1,
    branch: 'em-lock',
  },
  {
    repo: STR,
    n: 219,
    title: 'perf(ui): draw only the rows in view',
    author: 'oskar-lind',
    ci: 'running',
    group: 'in_progress',
    since: 0.2,
    branch: 'virtual-rows',
    revs: [said('yuki-arai')],
  },
  {
    repo: STR,
    n: 205,
    title: 'feat(cli): follow several pipelines',
    author: 'yuki-arai',
    draft: true,
    ci: OK,
    group: 'draft_green',
    since: 4 * D,
    branch: 'cli-follow',
  },
  {
    repo: COL,
    n: 5094,
    title: 'WIP MCOL-5644 Another join order',
    author: 'benoit-k',
    ci: OK,
    group: 'dnm',
    since: 80,
    branch: 'join-order',
  },
  {
    repo: STR,
    n: 218,
    title: 'chore(deps): update vite to 8.4.1',
    author: 'renovate[bot]',
    bot: true,
    ci: OK,
    group: 'no_reviewer',
    since: 3 * D + 1,
    branch: 'renovate/vite',
  },
];
/** The same, and nothing of it the user's to do. */
const CALM: Made[] = MOVES.filter((p) => ![5121, 223, 5113, 5109, 221, 5118].includes(p.n)).map((p) =>
  p.owner
    ? { ...p, group: 'ready_red', owner: undefined }
    : p.revs?.some((r) => r.login === ME)
      ? { ...p, revs: review(p.n === 217 ? 'yuki-arai' : 'ines-corte') }
      : p,
);

function made(m: TeamMode): Made[] {
  switch (m) {
    case 'moves':
      return MOVES;
    case 'calm':
      return CALM;
    case 'none':
      return [];
    case 'crowd':
      return [...BASE, ...CROWD];
    case 'dense':
      return [...BASE, ...DENSE];
    case 'edge':
      return [...EDGE, ...BASE.slice(0, 3), ...BASE.slice(18)];
    case 'alone':
      return BASE.filter((p) => p.author === ME).map((p) =>
        p.group === 'awaiting_author' ? { ...p, group: 'no_reviewer', revs: [] } : { ...p, revs: [] },
      );
    default:
      return BASE;
  }
}
/** Whose group CI alone tells, before a review is read. */
const byCI = (p: Made) => p.draft || [RED, 'killed', 'none', 'blocked', 'running'].includes(p.ci);

/** The pictures of some of them; the others have none, or one that does not load. */
export const PICTURES: Record<string, string> = {
  'astrid-vale': '#f2b8a4',
  dagny: '#f2a4c8',
  'emeka-obi': '#e8c98c',
  'ines-corte': '#c9b6f7',
  'jonas-wilde': '#9ae0c0',
  'luca-moreau': '#a4d8f2',
  'oskar-lind': '#8fdcb4',
  'yuki-arai': '#bcaef5',
};

function view(p: Made, now: number, picture: (login: string) => string | undefined): PullView {
  const at = new Date(now - p.since * 3600_000).toISOString().replace(/\.\d{3}Z$/, 'Z');
  const bucket = { [RED]: 'fix_ci', running: 'running', blocked: 'approve', [OK]: 'green' }[p.ci] ?? 'rerun_ci';
  const head: Pipeline | null =
    p.ci === 'none'
      ? null
      : {
          id: 90_000 + p.n,
          repo_id: REPOS[p.repo]!,
          repo: p.repo,
          number: 9000 + p.n,
          trigger: 'pull_request',
          commit: 'abcdef0',
          status: p.ci,
          url: '',
          created_at: at,
          steps_total: 20,
          steps_ok: 18,
          steps_failed: p.cause ? 1 : 0,
          failed_steps: p.cause && [
            {
              id: 900_000 + p.n,
              name: p.cause[0],
              workflow: 'test',
              workflow_id: 1,
              status: RED,
              cause: { kind: /^(mtr|gtest)/.exec(p.cause[0])?.[0] ?? 'test', title: p.cause[1], confidence: 'high' },
            },
          ],
        };
  const known = p.group !== 'reviews_unread' && p.group !== 'ci_only';
  const q: PullView = {
    repo: p.repo,
    repo_id: REPOS[p.repo]!,
    number: p.n,
    title: p.title,
    tickets: ticketsOf(p.title),
    author: p.author,
    author_avatar: picture(p.author),
    author_bot: p.bot,
    draft: !!p.draft,
    source_branch: p.branch ?? 'feat/' + p.n,
    target_branch: p.into ?? 'main',
    head_sha: 'abcdef0',
    url: `https://github.com/${p.repo}/pull/${p.n}`,
    created_at: at,
    updated_at: at,
    bucket,
    since: at,
    attempt: head ? 1 : 0,
    head,
    workflows: [],
    mergeable: p.group === 'approved_merge' ? 'yes' : undefined,
    threads_open: p.threads ?? (p.group === 'awaiting_author' ? 2 : 0),
    reviewers: known
      ? p.revs?.map((r) => ({
          ...r,
          avatar: picture(r.login),
          team: false,
          requested: !!r.task,
          task_since: r.task && at,
        }))
      : undefined,
  };
  return {
    ...q,
    ...turn(q, p.group, at, p.owner),
    also: p.also,
    unanswered:
      p.group === 'awaiting_author'
        ? p.revs
            ?.filter((r) => !p.asked || p.asked.includes(r.login))
            .map((r) => ({ login: r.login, avatar: picture(r.login), since: at }))
        : undefined,
  };
}

/** The answers of /pulls and /people of the team that is set; nothing when none is. */
export function teamPulls(
  repos: ReadonlySet<string>,
  author: string,
  person: string,
  numbers: readonly number[],
  now: number,
  eventId: number,
  picture: (login: string) => string | undefined,
): PullList | undefined {
  if (!mode) return undefined;
  const m = mode;
  let all = made(m);
  if (changed)
    all = all.map((p) =>
      p.n === 5107
        ? { ...p, group: 'approved_merge', since: 0.05, revs: [said('oskar-lind')] }
        : p.n === 5106
          ? { ...p, group: 'awaiting_review', since: 0.05, revs: review('dagny') }
          : p,
    );
  if (m === 'unread') all = all.map((p) => (byCI(p) ? p : { ...p, group: 'reviews_unread' }));
  if (m === 'partial')
    all = all.map((p) => ([5107, 5099, 5106, 214].includes(p.n) ? { ...p, group: 'reviews_unread' } : p));
  if (m === 'ci') all = all.map((p) => (byCI(p) ? p : { ...p, group: 'ci_only' }));
  const every = all
    .filter((p) => repos.has(p.repo))
    .map((p) => {
      const v = view(p, now, picture);
      const reviews = m === 'ci' ? 'unsupported' : m === 'unread' || p.group === 'reviews_unread' ? 'unread' : 'read';
      return { ...v, reviews };
    });
  const counts = { fix_ci: 0, rerun_ci: 0, approve: 0, running: 0, green: 0, total: every.length };
  for (const p of every) counts[p.bucket as keyof typeof counts]++;
  return {
    items: every.filter((p) => askedFor(author, person)(p) && (!numbers.length || numbers.includes(p.number))),
    counts,
    ...toldOf(every),
    event_id: eventId,
    reviewers_silent_after_s: 2 * 86_400,
  };
}

export function peopleList(
  repos: ReadonlySet<string>,
  now: number,
  picture: (login: string) => string | undefined,
): PeopleList {
  const logins = !mode
    ? PEOPLE
    : mode === 'alone'
      ? [ME]
      : mode === 'edge'
        ? [ME, LONG, LONG2, 'q', 'dagny', 'oskar-lind', 'kavya-rn', 'yuki-arai', 'astrid-vale', 'tomasz-bir']
        : [ME, ...TEAM, ...(mode === 'crowd' || mode === 'dense' ? MORE : [])];
  return {
    items: [...logins]
      .sort((a, b) => (a.toLowerCase() < b.toLowerCase() ? -1 : 1))
      .map((login) => ({ login, forge_id: 1, avatar: picture(login) })),
    since: new Date(now - 90 * 86_400_000).toISOString().replace(/\.\d{3}Z$/, 'Z'),
    errors: history ? [...repos].slice(0, 1).map((repo) => ({ repo, code: 'history_reading' })) : undefined,
  };
}
