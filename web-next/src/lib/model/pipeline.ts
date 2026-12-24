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
import type { Cause, Pipeline, PipelineSummary, Step, Workflow, Waiting } from '../api/types';
import { kindOf, TERMINAL, type Kind } from './kind';
import { creditedOf } from './credited';
import { human, spanSeconds } from './words';

export const stepKind = (s: Step): Kind =>
  s.ignored && kindOf(s.status) === 'fail' ? 'ok' : kindOf(s.status, s.attempts);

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

/** The step to open first of a workflow: one that failed, else one that runs. */
export const stepToOpen = (w: Workflow): Step | undefined =>
  w.steps.find((s) => stepKind(s) === 'fail') ?? w.steps.find((s) => stepKind(s) === 'run') ?? w.steps[0];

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
  // one that is not run again: its log and its files are to be read here too
  for (const w of p.workflows) for (const s of creditedOf(w)) if (s.id === id) return s;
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
  | { t: 'step'; key: string; step: Step; last: boolean }
  /** the steps of the workflow that are not run again, folded until it is pressed */
  | { t: 'credit'; key: string; wf: Workflow; n: number; open: boolean };

/** What the fold of the steps of a workflow that are not run again is opened by. */
export const foldOf = (workflow: number) => -workflow;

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
    const all = filter === 'all' && !needle;
    const kept = all ? wf.steps : wf.steps.filter(match);
    const credited = filter === 'all' ? creditedOf(wf).filter((s) => all || match(s)) : [];
    if (!kept.length && !credited.length && (filter !== 'all' || needle)) continue;
    const open = !collapsed.has(wf.id);
    rows.push({ t: 'wf', key: 'w' + wf.id, wf, open });
    if (!open) continue;
    const put = (s: Step, last: boolean) => rows.push({ t: 'step', key: 's' + s.id, step: s, last });
    kept.forEach((s, i) => put(s, i === kept.length - 1 && !credited.length));
    // what ran now comes first
    if (!credited.length) continue;
    const shown = !all || collapsed.has(foldOf(wf.id));
    if (all) rows.push({ t: 'credit', key: 'c' + wf.id, wf, n: credited.length, open: shown });
    if (shown) credited.forEach((s, i) => put(s, i === credited.length - 1));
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

/** Since when a pipeline may start: from its approval, if it had to wait for one. */
export const queuedAt = (p: Pick<PipelineSummary, 'created_at' | 'approval' | 'status'>): string | undefined =>
  (p.status !== 'blocked' && p.approval?.at) || p.created_at;

const NO_AGENT = ['no_matching_agent', 'org_agents_only', 'agents_offline', 'no_capable_agent'];
/** An agent that is brought up when one is needed may not be known yet so long after it is. */
const COMING = ['no_matching_agent', 'agents_offline'];
const COMES_WITHIN_MS = 3 * 60_000;

/** No agent there is now will take the workflow, and none seems to be coming: it does not only wait for its turn. */
export function noAgent(w: Pick<Workflow, 'waiting' | 'status'>, now: number): boolean {
  const { reason = '', since } = w.waiting ?? {};
  if (w.status !== 'pending' || !NO_AGENT.includes(reason)) return false;
  return !COMING.includes(reason) || !since || now - Date.parse(since) >= COMES_WITHIN_MS;
}

/** Why the workflow does not start, but for others of the pipeline it depends on: that is as its files have it. */
export const waitsWhy = (w?: Pick<Workflow, 'waiting' | 'status'>): Waiting | undefined =>
  w?.status === 'pending' && w.waiting?.reason !== 'workflow' ? w.waiting : undefined;

/** Whether a workflow waits for no other of the pipeline to end, whether it is told why or not. */
export const mayStart = (p: Pick<PipelineSummary, 'status' | 'workflows'>): boolean =>
  p.status !== 'blocked' &&
  p.workflows.some(
    (w) =>
      w.status === 'pending' &&
      !p.workflows.some(
        (o) => w.waiting?.workflows?.includes(o.name) && (o.status === 'pending' || o.status === 'running'),
      ),
  );

/** Nothing of the pipeline runs, also between two workflows or after one lost its agent, and one tells why it waits. */
export const waitsAlone = (p: Pick<PipelineSummary, 'workflows'>): boolean =>
  !p.workflows.some((w) => w.status === 'running') && p.workflows.some(waitsWhy);

/** Where a workflow runs or ran, whether its agent is still stopping it, or why none takes it: '' when there is nothing to tell. */
export function agentNote(w: Pick<Workflow, 'agent' | 'stopping' | 'waiting' | 'status'>): string {
  const agent = w.agent && (w.agent.name || `#${w.agent.id}`);
  if (w.stopping) return agent ? `Canceled: agent ${agent} is stopping it` : 'Canceled: waiting for it to stop';
  return agent ? `Agent ${agent}` : w.waiting && w.status === 'pending' ? w.waiting.title : '';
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
