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

// The plan of a restart from what failed, in the words of the page.
import type { PlanStep, PlanWorkflow, RestartPlan, Reused } from '../api/types';
import { nameOf } from './actions';

/** ~1h 8m, ~46m */
export function about(s: number): string {
  const m = Math.max(1, Math.round(s / 60));
  return m >= 60 ? `~${Math.floor(m / 60)}h ${m % 60}m` : `~${m}m`;
}

/** ~7s, ~1h 7m: a step may take less than a minute */
export const nearly = (s: number) => (s < 60 ? `~${Math.max(1, Math.round(s))}s` : about(s));

export const count = (n: number, of: string) => `${n} ${of}${n === 1 ? '' : 's'}`;
export const isAre = (n: number) => (n === 1 ? 'is' : 'are');
/** "10 steps are not run again" */
export const notAgain = (n: number, of: string) => `${count(n, of)} ${isAre(n)} not run again`;

export const credits = (w: PlanWorkflow) => w.steps.filter((s) => s.action === 'credit');

/**
 * What a full restart takes, if the plan takes less. Of all workflows, as the choice tells it: those
 * that are not run at all are the gain too.
 */
export function insteadOf(p: RestartPlan): string | undefined {
  const [est, full] = [p.estimate_s, p.whole_pipeline_s];
  if (!est || !full || full <= est || p.workflows.every((w) => w.whole_reason)) return undefined;
  return about(full) === about(est) ? undefined : about(full);
}

/** Where a workflow goes on. */
export type Start =
  /** gone: the step runs again as its files are not there any more, for the step of */
  | { from: string; gone?: { of?: string; why: string } }
  /** steps that name no inputs, or why else */
  | { whole: string; silent?: string[] }
  /** only what runs every time */
  | { always: true };

/** "its packages expired" */
const lost = ({ gone }: PlanStep) => `its ${gone?.name ?? 'files'} ${gone?.expired_at ? 'expired' : 'are gone'}`;

/** Why a step runs, in a few words; of a reason the page does not know the server's. */
export function whyOf(s: PlanStep): string {
  const why = {
    clone: 'a clean checkout',
    not_run: 'did not run',
    after: s.of && 'after ' + s.of,
    files_gone: lost(s),
    judged: s.of && `for ${s.of}, which did not pass`,
    finalizer: 'runs at the end',
    beside: 'started anew',
    new: 'new in the config',
    clone_failed: 'its checkout did not pass',
  }[s.reason];
  if (!s.only_on_failure) return why || s.why;
  return 'only if it fails again';
}

export function startOf(w: PlanWorkflow): Start {
  if (w.whole_reason)
    return {
      whole: w.whole || 'it cannot go on from a step',
      silent: w.whole_reason === 'undeclared' && w.whole_of?.length ? w.whole_of : undefined,
    };
  if (!w.from_step) return { always: true };
  const first = w.steps.find((s) => s.action === 'run' && s.name === w.from_step);
  return first?.reason === 'files_gone'
    ? { from: w.from_step, gone: { of: first.of, why: lost(first) } }
    : { from: w.from_step };
}

/** Steps that run only as something before them does: a row for each up to this many, else one row for all. */
const FEW = 3;

/**
 * The steps that run, neighbours of one reason in one row when they are many; but one that a row or a
 * note tells of has its own.
 */
export function rowsOf(w: PlanWorkflow): PlanStep[][] {
  const runs = w.steps.filter((s) => s.action === 'run');
  const told = (s: PlanStep) =>
    runs.some((r) => r.reason !== s.reason && r.of === s.name) || !!w.mind?.some((m) => m.step === s.name);
  const groups: PlanStep[][] = [];
  for (const s of runs) {
    const last = groups.at(-1);
    if (last && last[0]!.reason === s.reason && !told(s) && !told(last[0]!)) last.push(s);
    else groups.push([s]);
  }
  return groups.flatMap((g) => (g.length > FEW ? [g] : g.map((s) => [s])));
}

/** The rows of a plan that a window has room for; with more, the workflows after the first are closed. */
const ROOM = 14;
export const isLong = (p: RestartPlan) =>
  p.workflows.reduce((n, w) => n + 2 + (w.whole_reason ? 1 : rowsOf(w).length), 0) > ROOM;

/**
 * Lines of YAML the server tells to add to a step, for a config in jsonnet; undefined of what
 * they do not look like (inputs.Suggest).
 */
export function asJsonnet(yaml: string): string | undefined {
  const word = (s: string) => (/^[\w./-]+$/.test(s) ? `'${s}'` : /^"([^"\\]|\\.)*"$/.test(s) ? s : undefined);
  const out: string[] = [];
  let list: string[] | undefined;
  const close = () => {
    if (list)
      out[out.length - 1] += list.length > 1 ? `[\n${list.map((l) => `  ${l},\n`).join('')}],` : `[${list[0]}],`;
    list = undefined;
  };
  for (const line of yaml.split('\n')) {
    const item = /^ +- (.+)$/.exec(line)?.[1];
    if (item && list) {
      const map = /^\{step: ("(?:[^"\\]|\\.)*"|[^",]+), output: ([^,}]+)(, optional: true)?\}$/.exec(item);
      const [step, output] = map ? [word(map[1]!), word(map[2]!)] : [word(item), "''"];
      if (!step || !output) return undefined;
      list.push(map ? `{ step: ${step}, output: ${output}${map[3] ?? ''} }` : step);
      continue;
    }
    if (list && !list.length) return undefined;
    close();
    const [, key, value] = /^(\w+):(?: (\S+))?$/.exec(line) ?? [];
    const said = value === '[]' ? value : value && word(value);
    if (!key || (value && !said)) return undefined;
    out.push(`${key}: ` + (said ? said + ',' : ''));
    if (!said) list = [];
  }
  if (list && !list.length) return undefined;
  close();
  return out.join('\n');
}

/** "from smoke", "from the start"; of one that runs only its last steps nothing. */
const from = (s: Start) => ('from' in s ? `from ${s.from}` : 'whole' in s ? 'from the start' : undefined);

/** Lines of YAML for a step without its inputs, which are told in another place: a key stands in a step once. */
export const withoutInputs = (yaml: string) => yaml.replace(/^inputs:.*(\n .*)*\n?/m, '').trim();

/** Why each workflow that a restart leaves as it is does not run: they need not have passed, as others may run on. */
export function leftAs(plan: RestartPlan): { why: 'passed' | 'runs' | 'waits'; of: Reused[] }[] {
  const why = (r: Reused) => (r.awaits_rerun ? 'waits' : r.status === 'success' ? 'passed' : 'runs');
  return (['passed', 'runs', 'waits'] as const)
    .map((w) => ({ why: w, of: (plan.reused ?? []).filter((r) => why(r) === w) }))
    .filter((g) => g.of.length);
}

/** What made it another: known of files that are gone, of a step that failed and of a whole workflow. */
function cause(w: PlanWorkflow, isNew: boolean): string {
  const s = startOf(w);
  if ('whole' in s) return `: ${s.whole}`;
  if ('from' in s && s.gone) return `: ${s.gone.why}`;
  const why = isNew && w.steps.find((x) => x.reason === 'failed')?.why;
  return why ? `: ${why} meanwhile` : '';
}

const news = (was: RestartPlan | undefined, now: RestartPlan) =>
  (now.warnings ?? []).filter((w) => !was?.warnings?.includes(w));

/** The restart in which what failed passed since the plan was looked at: somebody else made it. */
export const passedSince = (was: RestartPlan | undefined, now: RestartPlan): number | undefined =>
  now.passed_in?.number === was?.passed_in?.number ? undefined : now.passed_in?.number;

/** What the plan of now does otherwise than the one that was looked at, a phrase each, and why; what it warns of first. */
export function changes(was: RestartPlan | undefined, now: RestartPlan): string[] {
  const out = news(was, now);
  if (!was) return out;
  const before = new Map(was.workflows.map((w) => [nameOf(w), w]));
  for (const w of now.workflows) {
    const name = nameOf(w);
    const old = before.get(name);
    before.delete(name);
    const [is, did] = [from(startOf(w)), old && from(startOf(old))];
    if (!old) out.push(`${name} runs too${is ? ', ' + is : ''}${cause(w, true)}`);
    else if (is !== did)
      out.push(`${name} runs ${is ?? 'its last steps'}${did ? ', not ' + did : ''}${cause(w, false)}`);
    else if (w.run !== old.run) out.push(`${name} runs ${count(w.run, 'step')}, not ${old.run}`);
  }
  for (const name of before.keys()) out.push(`${name} does not run`);
  return out;
}
