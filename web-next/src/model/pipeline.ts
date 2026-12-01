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

// What the pipeline page derives from a summary: status kinds, counts, the
// groups that need attention and the rows of the navigator tree.
import type { Cause, PipelineSummary, Status, Step, Workflow } from '../api/types';

/** The look of a status: each has its own glyph shape, not only a color. */
export type Kind = 'ok' | 'fail' | 'run' | 'pend' | 'skip' | 'killed' | 'flaky';

export function kindOf(status: Status, attempts?: number): Kind {
  switch (status) {
    case 'success':
      return attempts !== undefined && attempts > 1 ? 'flaky' : 'ok';
    case 'failure':
    case 'error':
    case 'timeout':
    case 'declined':
      return 'fail';
    case 'running':
      return 'run';
    case 'killed':
      return 'killed';
    case 'skipped':
    case 'canceled':
      return 'skip';
    default:
      return 'pend';
  }
}

export const stepKind = (s: Step): Kind =>
  s.ignored && kindOf(s.status) === 'fail' ? 'ok' : kindOf(s.status, s.attempts);

export const STATUS_WORD: Record<Kind, string> = {
  ok: 'Passed',
  fail: 'Failed',
  run: 'Running',
  pend: 'Pending',
  skip: 'Skipped',
  killed: 'Killed',
  flaky: 'Passed on retry',
};

export interface Counts {
  fail: number;
  killed: number;
  flaky: number;
  skip: number;
  ok: number;
  run: number;
  pend: number;
  total: number;
}

export function countSteps(p: PipelineSummary): Counts {
  const c: Counts = { fail: 0, killed: 0, flaky: 0, skip: 0, ok: 0, run: 0, pend: 0, total: 0 };
  for (const w of p.workflows) {
    for (const s of w.steps) {
      c[stepKind(s)]++;
      c.total++;
    }
  }
  return c;
}

export function workflowCounts(w: Workflow): { done: number; total: number } {
  let done = 0;
  for (const s of w.steps) {
    const k = stepKind(s);
    if (k === 'ok' || k === 'flaky') done++;
  }
  return { done, total: w.steps.length };
}

/** Seconds a step ran, or runs so far. */
export function stepSeconds(s: Step, now: number): number | undefined {
  if (s.duration_s !== undefined) return s.duration_s;
  if (s.started_at && s.status === 'running') return Math.max(0, Math.round((now - Date.parse(s.started_at)) / 1000));
  return undefined;
}

export function spanSeconds(from?: string, to?: string, now = Date.now()): number | undefined {
  if (!from) return undefined;
  const end = to ? Date.parse(to) : now;
  return Math.max(0, Math.round((end - Date.parse(from)) / 1000));
}

/** 6:41, 47:12, 1:02:03 */
export function clock(s: number | undefined): string {
  if (s === undefined) return '';
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  const ss = String(sec).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

/** 47m 12s */
export function human(s: number | undefined): string {
  if (s === undefined) return '';
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h) return `${h}h ${m}m`;
  if (m) return `${m}m ${sec}s`;
  return `${sec}s`;
}

export function ago(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}

/** 18402 → "18 402": thin-space groups, as the mockups write line numbers. */
export function num(n: number): string {
  // not toLocaleString: its first call loads ICU data, 30 ms on a slow CPU
  return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, '\u2009');
}

export function steps(p: PipelineSummary): Step[] {
  return p.workflows.flatMap((w) => w.steps);
}

export function findStep(p: PipelineSummary, id: number | undefined): Step | undefined {
  if (id === undefined) return undefined;
  for (const w of p.workflows) for (const s of w.steps) if (s.id === id) return s;
  return undefined;
}

/** Failed steps in run order: the one whose cause the page leads with is the first. */
export function failedSteps(p: PipelineSummary): Step[] {
  return steps(p).filter((s) => stepKind(s) === 'fail');
}

const CONFIDENCE = ['high', 'medium', 'low', 'none'];

export interface AttentionGroup {
  key: string;
  kind: Kind | 'cause';
  title: string;
  note: string;
  steps: Step[];
  cause?: Cause;
  first: boolean;
}

/**
 * The groups of "Needs attention": failed steps grouped by the title of their
 * cause (the same cause in several steps is one group), then the killed and
 * the passed-on-retry steps. causes fills in what the summary lacks (explain).
 */
export function attention(p: PipelineSummary, causes: Map<number, Cause>): AttentionGroup[] {
  const groups: AttentionGroup[] = [];
  const byTitle = new Map<string, AttentionGroup>();
  for (const s of failedSteps(p)) {
    const cause = causes.get(s.id) ?? s.cause;
    const key = cause ? 'c:' + cause.title : 's:' + s.id;
    let g = byTitle.get(key);
    if (!g) {
      g = {
        key,
        kind: 'fail',
        title: cause ? cause.title : `${s.workflow} › ${s.name}`,
        note: cause ? s.workflow : `exit ${s.exit_code ?? '?'} · cause not known yet`,
        steps: [],
        cause,
        first: false,
      };
      byTitle.set(key, g);
      groups.push(g);
    }
    g.steps.push(s);
  }
  // The page leads with the surest cause, then the one most steps share,
  // then the earliest: a stable order as more steps fail.
  const rank = (g: AttentionGroup) => CONFIDENCE.indexOf(g.cause?.confidence ?? 'none');
  const ended = (g: AttentionGroup) => Math.min(...g.steps.map((s) => Date.parse(s.finished_at ?? '') || Infinity));
  groups.sort((a, b) => rank(a) - rank(b) || b.steps.length - a.steps.length || ended(a) - ended(b));
  if (groups[0]) {
    groups[0].first = true;
    groups[0].kind = 'cause';
  }
  const killed = steps(p).filter((s) => stepKind(s) === 'killed');
  if (killed.length)
    groups.push({
      key: 'killed',
      kind: 'killed',
      title: 'Killed',
      note: killedNote(killed[0]!),
      steps: killed,
      first: false,
    });
  const flaky = steps(p).filter((s) => stepKind(s) === 'flaky');
  if (flaky.length)
    groups.push({
      key: 'flaky',
      kind: 'flaky',
      title: 'Passed on retry',
      note: 'known flake',
      steps: flaky,
      first: false,
    });
  return groups;
}

function killedNote(s: Step): string {
  return s.error ? s.error : `after ${human(s.duration_s)}`;
}

/** A row of the navigator tree, flattened for the virtual list. */
export type TreeRow =
  | { t: 'root'; key: string }
  | { t: 'wf'; key: string; wf: Workflow; open: boolean }
  | { t: 'step'; key: string; step: Step; last: boolean };

export type TreeFilter = 'all' | 'failed' | 'running';

export function treeRows(
  p: PipelineSummary,
  collapsed: ReadonlySet<number>,
  filter: TreeFilter,
  name: string,
): TreeRow[] {
  const rows: TreeRow[] = [{ t: 'root', key: 'root' }];
  const needle = name.trim().toLowerCase();
  for (const wf of p.workflows) {
    const match = (s: Step) => {
      if (needle && !s.name.toLowerCase().includes(needle) && !wf.name.toLowerCase().includes(needle)) return false;
      const k = stepKind(s);
      if (filter === 'failed') return k === 'fail' || k === 'killed';
      if (filter === 'running') return k === 'run';
      return true;
    };
    const kept = filter === 'all' && !needle ? wf.steps : wf.steps.filter(match);
    if (!kept.length && (filter !== 'all' || needle)) continue;
    const open = !collapsed.has(wf.id);
    rows.push({ t: 'wf', key: 'w' + wf.id, wf, open });
    if (open) kept.forEach((s, i) => rows.push({ t: 'step', key: 's' + s.id, step: s, last: i === kept.length - 1 }));
  }
  return rows;
}

/** The worst kind of a workflow, from its steps (its own status lags). */
export function workflowKind(w: Workflow): Kind {
  const order: Kind[] = ['fail', 'killed', 'run', 'flaky', 'pend', 'ok', 'skip'];
  let best: Kind = kindOf(w.status);
  let rank = order.indexOf(best);
  for (const s of w.steps) {
    const k = stepKind(s);
    const r = order.indexOf(k);
    if (r < rank && k !== 'pend') {
      best = k;
      rank = r;
    }
  }
  return best;
}

/** MCOL-5512 Fix join… → ["MCOL-5512", "Fix join…"] */
export function splitTicket(title: string | undefined): [string, string] {
  const t = title ?? '';
  const m = /^([A-Z][A-Z0-9]+-\d+)[:\s]+(.*)$/.exec(t);
  return m ? [m[1]!, m[2]!] : ['', t];
}

/** The short tag of a repository: col for ColumnStore, str for Stratim. */
export function repoTag(repo: string): string {
  const name = repo.slice(repo.indexOf('/') + 1).toLowerCase();
  if (name.includes('columnstore')) return 'col';
  if (name.includes('stratim')) return 'str';
  return name.slice(0, 3);
}
