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
import type { Cause, Pipeline, PipelineSummary, Status, Step, Workflow } from '../api/types';

/** The look of a status: each has its own glyph shape, not only a color. */
export type Kind = 'ok' | 'fail' | 'run' | 'pend' | 'skip' | 'killed' | 'flaky' | 'unknown';

/** Kinds of steps that ended: their status no longer changes but by a retry. */
export const TERMINAL: ReadonlySet<Kind> = new Set<Kind>(['ok', 'fail', 'skip', 'killed', 'flaky']);

export function kindOf(status: Status, attempts?: number): Kind {
  switch (status) {
    case 'success':
      return attempts !== undefined && attempts > 1 ? 'flaky' : 'ok';
    case 'failure':
    case 'error':
    case 'timeout':
      return 'fail';
    case 'running':
      return 'run';
    case 'killed':
      return 'killed';
    case 'skipped':
    case 'canceled':
    case 'declined':
      return 'skip';
    case 'pending':
    case 'created':
    case 'blocked':
      return 'pend';
    default:
      // a status added after this client: shown as the server names it
      return 'unknown';
  }
}

export const stepKind = (s: Step): Kind =>
  s.ignored && kindOf(s.status) === 'fail' ? 'ok' : kindOf(s.status, s.attempts);

/** The words of the kinds: alone, as a label, and inside a sentence or a count. */
const WORDS: Record<Kind, { label: string; said: string }> = {
  ok: { label: 'Passed', said: 'passed' },
  fail: { label: 'Failed', said: 'failed' },
  run: { label: 'Running', said: 'running' },
  pend: { label: 'Pending', said: 'waiting' },
  skip: { label: 'Skipped', said: 'skipped' },
  killed: { label: 'Killed', said: 'stopped' },
  flaky: { label: 'Passed on retry', said: 'passed on retry' },
  unknown: { label: 'Unknown', said: 'unknown' },
};
const wordsOf = (w: 'label' | 'said') =>
  Object.fromEntries(Object.entries(WORDS).map(([k, v]) => [k, v[w]])) as Record<Kind, string>;

export const STATUS_WORD = wordsOf('label');
export const KIND_WORD = wordsOf('said');

/** The word for a status: an unknown one is shown as the server names it. */
export function statusWord(status: Status, kind: Kind): string {
  return kind === 'unknown' ? status : STATUS_WORD[kind];
}

export interface Counts {
  fail: number;
  killed: number;
  flaky: number;
  skip: number;
  ok: number;
  run: number;
  pend: number;
  unknown: number;
  total: number;
}

export function countSteps(p: PipelineSummary): Counts {
  const c: Counts = { fail: 0, killed: 0, flaky: 0, skip: 0, ok: 0, run: 0, pend: 0, unknown: 0, total: 0 };
  for (const w of p.workflows) {
    for (const s of w.steps) {
      c[stepKind(s)]++;
      c.total++;
    }
  }
  return c;
}

/**
 * "done of total" of a workflow: the steps that passed of those that are not
 * skipped, as the API counts steps_ok of steps_total.
 */
export function workflowCounts(w: Workflow): { done: number; total: number } {
  let done = 0;
  let total = 0;
  for (const s of w.steps) {
    const k = stepKind(s);
    if (k === 'skip') continue;
    total++;
    if (k === 'ok' || k === 'flaky') done++;
  }
  return { done, total };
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
export function clock(seconds: number | undefined): string {
  if (seconds === undefined || !Number.isFinite(seconds)) return '';
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  const ss = String(sec).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

/** 47m 12s */
export function human(seconds: number | undefined): string {
  if (seconds === undefined || !Number.isFinite(seconds)) return '';
  const s = Math.max(0, Math.round(seconds));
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

// ---------- run order ----------

/**
 * Items in run order: by pid, the place the config gives each, which is the
 * same from run to run (not by start time: steps of a workflow that run side
 * by side would swap places between runs). Steps not started yet, skipped or
 * retried keep their place. Without a pid on every item, the order the server
 * sent, which it reads by pid; equal pid values keep it too. The same array when it
 * is already in order, so that memoised rows keep their props.
 */
export function inRunOrder<T extends { pid?: number }>(items: readonly T[]): readonly T[] {
  if (items.length < 2 || !items.every((x) => x.pid !== undefined)) return items;
  let sorted = true;
  for (let i = 1; i < items.length && sorted; i++) if (items[i - 1]!.pid! > items[i]!.pid!) sorted = false;
  if (sorted) return items;
  return items
    .map((x, i) => [x, i] as const)
    .sort(([a, i], [b, j]) => a.pid! - b.pid! || i - j)
    .map(([x]) => x);
}

/** The summary with its workflows and their steps in run order: the same objects where nothing moved. */
export function inRunOrderPipeline(p: PipelineSummary): PipelineSummary {
  let changed = false;
  const wfs = inRunOrder(p.workflows).map((w) => {
    const ordered = inRunOrder(w.steps);
    if (ordered === w.steps) return w;
    changed = true;
    return { ...w, steps: ordered as Step[] };
  });
  if (!changed && wfs.every((w, i) => w === p.workflows[i])) return p;
  return { ...p, workflows: wfs };
}

/**
 * The pid of a workflow, as the forge's status links name it: the
 * server's, else its place from 1 (workflows are numbered first, from 1).
 */
export function workflowPid(p: PipelineSummary, w: Workflow): number {
  return w.pid ?? p.workflows.indexOf(w) + 1;
}

export interface DeepLink {
  workflow: Workflow;
  /** its leading failed (else killed) step, opened at its cause line */
  step?: Step;
  line?: number;
}

/**
 * Where ?workflow=PID leads: the workflow's leading failed step, by the rule
 * the page leads with (attention), else its first killed step; none when the
 * pid names no workflow. A workflow with neither is shown, not opened.
 */
export function deepLink(p: PipelineSummary, pid: number, causes: Map<number, Cause>): DeepLink | undefined {
  const workflow = p.workflows.find((w) => workflowPid(p, w) === pid);
  if (!workflow) return undefined;
  const g = attention({ ...p, workflows: [workflow] }, causes).find(
    (x) => x.kind === 'cause' || x.kind === 'fail' || x.kind === 'killed',
  );
  const step = g?.steps[0];
  if (!step) return { workflow };
  return { workflow, step, line: (causes.get(step.id) ?? step.cause)?.line };
}

/** What a run in a list of runs came to, in a phrase its data supports. */
export function runPhrase(p: Pipeline, now: number): string {
  const kind = kindOf(p.status);
  const failed = p.steps_failed;
  const steps = (n: number) => `${n} step${n === 1 ? '' : 's'}`;
  switch (kind) {
    case 'run':
      return `running · ${p.steps_ok} of ${p.steps_total} passed${failed ? ` · ${failed} failed already` : ''}`;
    case 'pend':
      return p.status === 'blocked' ? 'waiting for approval' : 'queued';
    case 'ok':
      return `passed in ${human(spanSeconds(p.started_at, p.finished_at, now))}`;
    case 'fail': {
      if (!failed) return p.status === 'error' ? 'errored' : 'failed';
      const cause = p.failed_steps?.find((s) => s.cause)?.cause;
      return `${steps(failed)} failed${cause ? ` · ${cause.kind}` : ''}`;
    }
    case 'killed':
      return 'killed';
    case 'skip':
      return p.status === 'declined' ? 'declined' : 'canceled';
    default:
      return p.status;
  }
}

/** The newest run before this one that passed: "Last passed in #N". */
export function lastPassed(runs: readonly Pipeline[], current: Pipeline): Pipeline | undefined {
  let best: Pipeline | undefined;
  for (const r of runs)
    if (r.number < current.number && kindOf(r.status) === 'ok' && (!best || r.number > best.number)) best = r;
  return best;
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

const CONFIDENCE = ['high', 'medium', 'low'];
/** high 0, medium 1, low 2, a confidence this client does not know 3, no cause 4 */
export function confidenceRank(c: Cause | undefined): number {
  if (!c) return 4;
  const i = CONFIDENCE.indexOf(c.confidence);
  return i < 0 ? 3 : i;
}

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
  const rank = (g: AttentionGroup) => confidenceRank(g.cause);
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

export function killedNote(s: Step): string {
  if (s.error) return s.error;
  return s.duration_s !== undefined ? `after ${human(s.duration_s)}` : 'stopped';
}

/** A row of the navigator tree, flattened for the virtual list: workflows on top, no root. */
export type TreeRow =
  | { t: 'wf'; key: string; wf: Workflow; open: boolean }
  | { t: 'step'; key: string; step: Step; last: boolean };

export type TreeFilter = 'all' | 'failed' | 'running';

export function treeRows(
  p: PipelineSummary,
  collapsed: ReadonlySet<number>,
  filter: TreeFilter,
  name: string,
): TreeRow[] {
  const rows: TreeRow[] = [];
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

const WORST: Kind[] = ['fail', 'killed', 'unknown', 'run', 'flaky', 'ok', 'pend', 'skip'];

/**
 * The kind of a workflow. Once all its steps ended it is the worst of them
 * (its own status may lag the step events); while they run it is running,
 * or failed as soon as a step failed. A workflow without steps has its own.
 */
export function workflowKind(w: Workflow): Kind {
  if (!w.steps.length) return kindOf(w.status);
  const kinds = w.steps.map(stepKind);
  const worst = kinds.reduce((a, k) => (WORST.indexOf(k) < WORST.indexOf(a) ? k : a), kinds[0]!);
  if (kinds.every((k) => TERMINAL.has(k))) return worst;
  if (worst === 'fail' || worst === 'killed') return worst;
  if (kinds.includes('run')) return 'run';
  return kindOf(w.status) === 'run' ? 'run' : 'pend';
}

/** Where a workflow runs or ran, and whether its agent is still stopping it: '' when no agent took it. */
export function agentNote(w: Pick<Workflow, 'agent' | 'stopping'>): string {
  const agent = w.agent && (w.agent.name || `#${w.agent.id}`);
  if (w.stopping) return agent ? `Canceled: agent ${agent} is stopping it` : 'Canceled: waiting for it to stop';
  return agent ? `Agent ${agent}` : '';
}

/**
 * The tree's cursor moved by delta rows, kept as a row key so that it stays
 * on its row when rows above it come or go. An unknown key starts at the top.
 */
export function moveCursor(rows: readonly TreeRow[], key: string | undefined, delta: number): string | undefined {
  if (!rows.length) return undefined;
  const at = key === undefined ? -1 : rows.findIndex((r) => r.key === key);
  const from = at < 0 ? (delta > 0 ? -1 : 0) : at;
  const to = Math.min(rows.length - 1, Math.max(0, from + delta));
  return rows[to]!.key;
}

/** MCOL-5512 Fix join… → ["MCOL-5512", "Fix join…"] */
export function splitTicket(title: string | undefined): [string, string] {
  const t = title ?? '';
  const m = /^([A-Z][A-Z0-9]+-\d+)[:\s]+(.*)$/.exec(t);
  return m ? [m[1]!, m[2]!] : ['', t];
}

/** The short tag of a repository: col for ColumnStore, str for Stratim. */
export function repoTag(repo: string): string {
  const name = repo.slice(repo.lastIndexOf('/') + 1).toLowerCase();
  if (name.includes('columnstore')) return 'col';
  if (name.includes('stratim')) return 'str';
  return name.slice(0, 3);
}

/** What tells apart the repositories of a list that have one tag between them: their names, whole where those are alike too. */
export function sameTagged(repos: readonly string[]): Map<string, string> {
  const all = [...new Set(repos)];
  const short = (r: string) => r.slice(r.lastIndexOf('/') + 1);
  const twin = (r: string, of: (r: string) => string) => all.some((x) => x !== r && of(x) === of(r));
  return new Map(all.filter((r) => twin(r, repoTag)).map((r) => [r, twin(r, short) ? r : short(r)]));
}
