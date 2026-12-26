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
import { kindOf, type Kind } from './kind';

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
    const at = latest && statusIn(latest, name) === 'fail' ? brokeAt(name, real) : undefined;
    if (at) at.brokeIt = true;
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

/** How the check stands in the column; undefined when it is not in it. */
const statusIn = (c: MatrixColumn, name: string): Kind | undefined => {
  const cell = c.cells.get(name);
  return cell && kindOf(cell.status);
};

/**
 * The column where the red run of a check began, if its commit is to blame:
 * the check passed before it, and not on that very commit, which is a flake.
 */
function brokeAt(name: string, cols: readonly MatrixColumn[]): MatrixColumn | undefined {
  const start = redStreakStart(name, cols);
  if (!start) return undefined;
  const passed = cols.slice(0, cols.indexOf(start)).filter((c) => statusIn(c, name) === 'ok');
  return passed.length && passed.every((c) => c.commit !== start.commit) ? start : undefined;
}

/** What to say of a check that is red now. */
function redVerdict(name: string, cols: readonly MatrixColumn[]): string {
  const broke = brokeAt(name, cols);
  if (broke) return `red since ${sha7(broke.commit.sha)}`;
  const ran = cols.map((c) => statusIn(c, name)).filter((k) => k === 'ok' || k === 'fail' || k === 'killed');
  if (ran.length === 1) return 'failed';
  if (ran.includes('ok')) return 'red';
  return ran.includes('killed') ? 'never passed' : `failed on all ${ran.length} runs`;
}

function verdictOf(name: string, cols: readonly MatrixColumn[], latest: MatrixColumn | undefined): Verdict {
  const cell = latest?.cells.get(name);
  if (!latest || !cell) return { text: 'not run on the head', tone: 'idle' };
  const kind: Kind = kindOf(cell.status);
  if (cell.flaky) return { text: 'flake: passed on retry', tone: 'flaky' };
  switch (kind) {
    case 'fail':
      return { text: redVerdict(name, cols), tone: 'fail' };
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
        detail: flaky ? `${flaky} passed only on retry` : '',
      };
    default:
      return { title: p.bucket, detail: '' };
  }
}
