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

// The checks of a pull request × its commits, with a verdict per check, and
// what they come to in one line.
import type { PullCommit, PullDetail, PullView, WorkflowCell } from '../api/types';
import { kindOf, runsStill, type Kind } from './kind';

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

/** What a check is by now: failed as soon as a step of it did, though the others still run. */
export function kindOfCell(cell: WorkflowCell): Kind {
  const kind = kindOf(cell.status);
  return kind === 'run' && cell.failed_step ? 'fail' : kind;
}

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
  const latest = columns.filter((c) => c.head && !c.superseded).at(-1);
  const rows = d.rows.map((name) => ({ name, verdict: verdictOf(name, columns) }));
  // the column where a check that is red now turned red
  for (const name of d.rows) {
    const last = lastOnHead(name, columns);
    const at = last && resultIn(last, name) === 'fail' ? brokeAt(name, columns) : undefined;
    if (at) at.brokeIt = true;
  }
  return { columns, rows, latest };
}

/** The newest attempt of the head that ran the check: a restart runs only those that failed, the others keep their result. */
const lastOnHead = (name: string, cols: readonly MatrixColumn[]): MatrixColumn | undefined =>
  cols.filter((c) => c.head && !c.superseded && c.cells.has(name)).at(-1);

/** What the check came to in the column; undefined where it came to nothing: stopped, skipped, not run, superseded. */
function resultIn(c: MatrixColumn, name: string): 'ok' | 'fail' | undefined {
  const cell = c.superseded ? undefined : c.cells.get(name);
  const kind = cell && kindOfCell(cell);
  return kind === 'ok' || kind === 'fail' ? kind : undefined;
}

/**
 * The red run of a check that reaches the newest column: the column of its
 * first failure, and of the last pass before it, if any. Columns without a
 * result neither end the run nor count as a pass.
 */
function redRun(name: string, cols: readonly MatrixColumn[]): { start?: MatrixColumn; passed?: MatrixColumn } {
  let start: MatrixColumn | undefined;
  for (const c of [...cols].reverse()) {
    const result = resultIn(c, name);
    if (result === 'ok') return { start, passed: c };
    if (result === 'fail') start = c;
  }
  return { start };
}

/**
 * The column where a check turned red, if its commit is to blame: the check
 * passed on the commit before it. Not one that passed on that very commit,
 * a flake, nor one with a commit between that the check has no result of.
 */
function brokeAt(name: string, cols: readonly MatrixColumn[]): MatrixColumn | undefined {
  const { start, passed } = redRun(name, cols);
  if (!start || !passed || start.commit === passed.commit) return undefined;
  const between = cols.slice(cols.indexOf(passed), cols.indexOf(start));
  return between.every((c) => c.commit === passed.commit || c.commit === start.commit) ? start : undefined;
}

/** What to say of a check that is red now. */
function redVerdict(name: string, cols: readonly MatrixColumn[]): string {
  const broke = brokeAt(name, cols);
  if (broke) return `red since ${sha7(broke.commit.sha)}`;
  const { start, passed } = redRun(name, cols);
  if (passed) return passed.commit === start?.commit ? 'red' : `red, last green ${sha7(passed.commit.sha)}`;
  const failed = cols.filter((c) => resultIn(c, name) === 'fail').length;
  if (failed === 1) return 'failed';
  const stopped = cols.some((c) => !c.superseded && kindOf(c.cells.get(name)?.status ?? '') === 'killed');
  if (stopped) return 'never passed';
  return failed === 2 ? 'failed on both runs' : `failed on all ${failed} runs`;
}

function verdictOf(name: string, cols: readonly MatrixColumn[]): Verdict {
  const latest = lastOnHead(name, cols);
  const cell = latest?.cells.get(name);
  if (!latest || !cell) return { text: 'not run on the head', tone: 'idle' };
  const kind = kindOfCell(cell);
  if (cell.flaky) return { text: 'flake: passed on retry', tone: 'flaky' };
  switch (kind) {
    case 'fail':
      return { text: redVerdict(name, cols) + (cell.status === 'running' ? ', still runs' : ''), tone: 'fail' };
    case 'killed': {
      const earlier = cols.filter((c) => c.head && c !== latest);
      const only =
        earlier.some((c) => resultIn(c, name)) &&
        !earlier.some((c) => kindOf(c.cells.get(name)?.status ?? '') === 'killed');
      return { text: only ? `killed on try ${latest.attempt} only` : 'killed', tone: 'killed' };
    }
    case 'run':
    case 'pend':
      return { text: kind === 'run' ? 'running' : 'waiting', tone: 'run' };
    case 'ok': {
      // passed now after failing on the head before: a flake on this commit
      const headFailed = cols.some((c) => c.head && c !== latest && resultIn(c, name) === 'fail');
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
      if (p.head && runsStill(p.head.status))
        return {
          title: `${failing || 'Some'} check${failing === 1 ? ' fails' : 's fail'} already on the head ${head}, CI still runs`,
          detail: `${p.head.steps_ok} of ${p.head.steps_total} steps passed so far · restart what failed now, or wait for the rest`,
        };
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
        detail: flaky ? `${flaky} passed only on retry` : '',
      };
    default:
      return { title: p.bucket, detail: '' };
  }
}
