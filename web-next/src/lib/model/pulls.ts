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

// Open pull requests as Actions v0 and the PR page show them: the buckets of
// CI (the server decides them; this orders and names them), the short ages,
// and the matrix of checks × commits with a verdict per check.
import {
  BUCKETS,
  type Bucket,
  type Cause,
  type Pipeline,
  type PullCommit,
  type PullDetail,
  type PullView,
  type Step,
  type WorkflowCell,
} from '../api/types';
import { KIND_WORD, kindOf, type Kind } from './pipeline';
import { firstCause } from './pipelines';

/** How a move is coloured (UI-DECISIONS §4): fix = fail, review = accent, merge = ok, waiting = idle. */
export type MoveTone = 'bad' | 'warn' | 'acc' | 'good' | 'run' | 'idle';

export interface BucketMeta {
  title: string;
  tone: MoveTone;
  /** the hint at the right of the bucket's head */
  hint?: string;
  /** whose move it is: the author's (counted as "yours" on Actions) */
  mine: boolean;
}

export const BUCKET_META: Record<Bucket, BucketMeta> = {
  fix_ci: { title: 'Fix CI', tone: 'bad', mine: true },
  rerun_ci: { title: 'Rerun CI', tone: 'warn', hint: 'no run on the head commit, or it was stopped', mine: true },
  approve: { title: 'Approve it', tone: 'acc', hint: 'waiting for approval to run', mine: false },
  running: { title: 'Running', tone: 'run', hint: 'nothing to do here yet', mine: false },
  green: { title: 'Green', tone: 'good', hint: 'CI passed on the head commit', mine: false },
};

export interface BucketGroup {
  bucket: Bucket | string;
  meta: BucketMeta;
  items: PullView[];
}

/** The pull requests by bucket, in the buckets' order; a bucket this client does not know goes last. */
export function groupByBucket(items: readonly PullView[]): BucketGroup[] {
  const by = new Map<string, PullView[]>();
  for (const p of items) {
    const list = by.get(p.bucket);
    if (list) list.push(p);
    else by.set(p.bucket, [p]);
  }
  const known = BUCKETS.filter((b) => by.has(b)).map((b) => ({ bucket: b, meta: BUCKET_META[b], items: by.get(b)! }));
  const other = [...by.keys()]
    .filter((b) => !(BUCKETS as readonly string[]).includes(b))
    .sort()
    .map((b) => ({ bucket: b, meta: { title: b, tone: 'idle' as const, mine: false }, items: by.get(b)! }));
  return [...known, ...other];
}

/** The moves that are the author's: fix CI and rerun CI. */
export function myMoves(items: readonly PullView[]): number {
  return items.filter((p) => BUCKET_META[p.bucket as Bucket]?.mine).length;
}

/** The next move of a row: what its button says, or the text in its place. */
export type NextMove =
  | { t: 'cause'; label: 'Open cause' }
  | { t: 'error'; label: 'Open error' }
  | { t: 'restart'; label: 'Restart failed' | 'Restart'; failedOnly: boolean }
  | { t: 'run'; label: 'Run CI' }
  | { t: 'approve'; label: 'Approve' }
  | { t: 'text'; label: string };

export function nextMove(p: PullView): NextMove {
  switch (p.bucket) {
    case 'fix_ci':
      // a cause found: read it first
      if (p.head?.failed_steps?.some((s) => s.cause)) return { t: 'cause', label: 'Open cause' };
      // it stopped before a step failed: its error tells whether to fix the config or to restart it
      if (stopError(p.head)) return { t: 'error', label: 'Open error' };
      // no workflow ran: nothing failed to restart, all of it runs again
      if (!p.workflows?.length) return { t: 'restart', label: 'Restart', failedOnly: false };
      // no cause: the run may be infra, restart what failed
      return { t: 'restart', label: 'Restart failed', failedOnly: true };
    case 'rerun_ci':
      // stopped, not failed: run it whole again
      return p.head ? { t: 'restart', label: 'Restart', failedOnly: false } : { t: 'run', label: 'Run CI' };
    case 'approve':
      return { t: 'approve', label: 'Approve' };
    case 'running':
      return { t: 'text', label: 'CI running' };
    case 'green':
      return { t: 'text', label: 'green' };
    default:
      return { t: 'text', label: p.bucket };
  }
}

/**
 * The error of a pipeline that no failed step explains: its config, the forge
 * or the server stopped it. The error itself tells which, the client does not.
 */
export function stopError(p: Pick<Pipeline, 'error' | 'failed_steps'> | null | undefined): string | undefined {
  return p?.failed_steps?.length ? undefined : p?.error || undefined;
}

/** What CI says of the head of a pull request, for the line of its row. */
export type HeadLine =
  /** no run on the head */
  | { t: 'norun' }
  /** it stopped with an error; word: whether any step of it ran */
  | { t: 'error'; error: string; word: 'did not run' | 'failed' }
  | { t: 'failed'; step: Step; cause: Cause | undefined; more: string }
  /** it failed, no failed step is known */
  | { t: 'red' }
  | { t: 'stopped'; text: string }
  | { t: 'approve' }
  | { t: 'queued' }
  | { t: 'running' }
  | { t: 'passed' }
  | { t: 'unknown' };

export function headLine(p: PullView): HeadLine {
  const head = p.head;
  if (!head) return { t: p.bucket === 'rerun_ci' ? 'norun' : 'unknown' };
  switch (p.bucket) {
    case 'fix_ci': {
      const error = stopError(head);
      if (error) return { t: 'error', error, word: head.steps_ok || head.steps_failed ? 'failed' : 'did not run' };
      const first = firstCause(head);
      return first
        ? { t: 'failed', step: first.step, cause: first.cause, more: moreCauses(head, first.more) }
        : { t: 'red' };
    }
    case 'rerun_ci':
      return { t: 'stopped', text: stoppedText(head) };
    case 'approve':
      return { t: 'approve' };
    case 'running':
      return { t: kindOf(head.status) === 'pend' ? 'queued' : 'running' };
    case 'green':
      return { t: 'passed' };
    default:
      return { t: 'unknown' };
  }
}

/** How many other causes there are; the server names a few failed steps only, so past them the least. */
function moreCauses(head: Pipeline, more: number): string {
  if (head.steps_failed <= (head.failed_steps?.length ?? 0)) return more > 0 ? `+${more} more` : '';
  return more > 0 ? `+${more} or more` : `${head.steps_failed} steps failed`;
}

/** How a run ended or stands, in a word; each of those that ended without a verdict by its own. */
export function runWord(status: string): string {
  const k = kindOf(status);
  return k === 'unknown' || k === 'skip' ? status : KIND_WORD[k];
}

/** Why a run ended without a verdict. */
function stoppedText({ number, status }: Pipeline): string {
  switch (status) {
    case 'declined':
      return `A maintainer declined to run #${number}`;
    case 'skipped':
      return `#${number} was skipped: nothing in it ran`;
    default:
      return `#${number} was ${runWord(status)} before it finished`;
  }
}

export interface CauseGroup {
  /** none: not found (yet) */
  cause: Cause | undefined;
  steps: Step[];
}

/** The failed steps by their cause, those with the same one together, the causes found first. */
export function causeGroups(failed: readonly Step[]): CauseGroup[] {
  const groups = new Map<string, CauseGroup>();
  for (const s of failed) {
    const k = s.cause?.title ?? `${s.workflow} › ${s.name}`;
    const g = groups.get(k);
    if (g) g.steps.push(s);
    else groups.set(k, { cause: s.cause, steps: [s] });
  }
  return [...groups.values()].sort((a, b) => Number(!!b.cause) - Number(!!a.cause));
}

// ---------- the matrix of the PR page ----------

export interface MatrixColumn {
  commit: PullCommit;
  /** the attempt's index in its commit, 1-based */
  attempt: number;
  /** attempts of its commit */
  of: number;
  cells: Map<string, WorkflowCell>;
  superseded: boolean;
  pipelineId: number;
  pipelineNumber: number;
  pipelineStatus: string;
  finishedAt?: string;
  createdAt?: string;
  /** the column where the current red streak of some check began */
  brokeIt: boolean;
  head: boolean;
}

export interface MatrixRow {
  name: string;
  verdict: Verdict;
}

export interface Verdict {
  text: string;
  tone: 'fail' | 'ok' | 'flaky' | 'run' | 'idle' | 'killed';
}

export interface Matrix {
  columns: MatrixColumn[];
  rows: MatrixRow[];
  /** the newest attempt of the head commit; undefined when the head has none */
  latest: MatrixColumn | undefined;
}

const sha7 = (sha: string) => sha.slice(0, 7);

/** The columns (attempts by commit, oldest left) and the verdict of each check. */
export function buildMatrix(d: PullDetail): Matrix {
  const columns: MatrixColumn[] = [];
  for (const c of d.commits) {
    for (const a of c.attempts) {
      columns.push({
        commit: c,
        attempt: a.attempt,
        of: c.attempts.length,
        cells: new Map(a.workflows.map((w) => [w.name, w])),
        superseded: a.superseded,
        pipelineId: a.pipeline.id,
        pipelineNumber: a.pipeline.number,
        pipelineStatus: a.pipeline.status,
        finishedAt: a.pipeline.finished_at,
        createdAt: a.pipeline.created_at,
        brokeIt: false,
        head: c.is_head,
      });
    }
  }
  const real = columns.filter((c) => !c.superseded);
  const headCols = real.filter((c) => c.head);
  const latest = headCols.at(-1);
  const rows = d.rows.map((name) => ({ name, verdict: verdictOf(name, real, latest) }));
  // the column where a check that is red now turned red
  for (const name of d.rows) {
    const start = redStreakStart(name, real);
    if (start && latest && kindOf(latest.cells.get(name)?.status ?? '') === 'fail') start.brokeIt = true;
  }
  return { columns, rows, latest };
}

/**
 * The first column of the red run of a check that reaches the newest column:
 * walking back from the newest, columns that did not run the check are passed over.
 */
function redStreakStart(name: string, cols: readonly MatrixColumn[]): MatrixColumn | undefined {
  let start: MatrixColumn | undefined;
  for (let i = cols.length - 1; i >= 0; i--) {
    const cell = cols[i]!.cells.get(name);
    if (!cell) continue;
    if (kindOf(cell.status) !== 'fail') break;
    start = cols[i];
  }
  return start;
}

function verdictOf(name: string, cols: readonly MatrixColumn[], latest: MatrixColumn | undefined): Verdict {
  const cell = latest?.cells.get(name);
  if (!latest || !cell) return { text: 'not run on the head', tone: 'idle' };
  const kind: Kind = kindOf(cell.status);
  if (cell.flaky) return { text: 'flake: passed on retry', tone: 'flaky' };
  switch (kind) {
    case 'fail': {
      const start = redStreakStart(name, cols);
      const everGreen = cols.some((c) => kindOf(c.cells.get(name)?.status ?? '') === 'ok');
      if (start && start !== cols[0] && everGreen) return { text: `red since ${sha7(start.commit.sha)}`, tone: 'fail' };
      return { text: everGreen ? 'red' : 'never passed', tone: 'fail' };
    }
    case 'killed': {
      const earlier = cols.filter((c) => c.head && c !== latest).map((c) => c.cells.get(name)?.status);
      return { text: earlier.length ? `killed on try ${latest.attempt} only` : 'killed', tone: 'killed' };
    }
    case 'run':
    case 'pend':
      return { text: kind === 'run' ? 'running' : 'waiting', tone: 'run' };
    case 'ok': {
      // passed now after failing on the head before: a flake on this commit
      const headFailed = cols.some((c) => c.head && c !== latest && kindOf(c.cells.get(name)?.status ?? '') === 'fail');
      return headFailed ? { text: 'flake: failed, then passed', tone: 'flaky' } : { text: 'green', tone: 'ok' };
    }
    case 'skip':
      return { text: 'skipped', tone: 'idle' };
    default:
      return { text: cell.status, tone: 'idle' };
  }
}

/** The sentence of the PR page's CI line: what CI says about the head, in one line. */
export function blockerLine(p: PullView, m: Matrix): { title: string; detail: string } {
  const failing = m.rows.filter((r) => r.verdict.tone === 'fail').length;
  const passing = m.rows.filter((r) => r.verdict.tone === 'ok' || r.verdict.tone === 'flaky').length;
  const flaky = m.rows.filter((r) => r.verdict.tone === 'flaky').length;
  const total = m.rows.length;
  const head = sha7(p.head_sha);
  const tries = m.columns.filter((c) => c.head && !c.superseded).length;
  switch (p.bucket) {
    case 'fix_ci':
      return {
        title: `${failing || 'Some'} check${failing === 1 ? '' : 's'} fail${failing === 1 ? 's' : ''} on the head ${head}${tries > 1 ? `, ${tries} attempts` : ''}`,
        detail: [`${passing} of ${total} checks pass`, flaky ? `${flaky} passed only on retry (a flake)` : '']
          .filter(Boolean)
          .join(' · '),
      };
    case 'rerun_ci':
      return {
        title: p.head ? `The run on the head ${head} was stopped` : `No run on the head ${head} yet`,
        detail: p.head ? 'restart it to know whether the head is green' : 'push again or start a run on the branch',
      };
    case 'approve':
      return { title: `The run on ${head} waits for approval`, detail: 'a maintainer of the repository approves it' };
    case 'running':
      return {
        title: `CI runs on the head ${head}`,
        detail: p.head ? `${p.head.steps_ok} of ${p.head.steps_total} steps passed so far` : '',
      };
    case 'green':
      return {
        title: `All ${total} checks pass on the head ${head}`,
        detail: flaky ? `${flaky} passed only on retry` : 'reviews and merge state arrive with the PR sync',
      };
    default:
      return { title: p.bucket, detail: '' };
  }
}
