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

// The steps a restart does not run again, as they ended in a run before: the page has them
// beside those that run here, which alone are counted.
import type { PipelineSummary, RestartTry, Reused, Step, Workflow } from '../api/types';
import { isSame, type Told } from './sameFailure';
import { spanSeconds } from './words';

const made = new WeakMap<object, Step[]>();
const NONE: Step[] = [];

/** Of a workflow, in its order; the same objects as long as the summary has the same. */
export function creditedOf(w: Workflow): Step[] {
  const list = w.restart?.credited;
  if (!list?.length) return NONE;
  let steps = made.get(list);
  if (!steps) {
    steps = list.map((c) => ({
      id: c.step_id,
      name: c.name,
      workflow_id: w.id,
      workflow: w.name,
      status: c.status,
      started_at: c.started_at,
      finished_at: c.finished_at,
      duration_s: spanSeconds(c.started_at, c.finished_at, 0),
      ran_in: c.pipeline_number,
      // one that did not pass is left out only if the config ignores that
      ignored: c.status !== 'success',
      // deleted with its run, its log is told gone too; without that the server could not read it now
      there: !!c.pipeline_id || !c.log_gone,
      log_gone: c.log_gone,
    }));
    made.set(list, steps);
  }
  return steps;
}

export const allCredited = (p: PipelineSummary): Step[] => p.workflows.flatMap(creditedOf);

/** So many runs are told by their numbers. */
const NAMED = 3;

/** "in #4668", "in #4668 and #4673", "in #1, #2, #3 and 2 more": the runs that the steps ran in. */
export function ranIn(steps: readonly Step[]): string {
  const of = [...new Set(steps.flatMap((s) => s.ran_in ?? []))].sort((a, b) => a - b);
  const told = of.slice(0, NAMED).map((n) => '#' + n);
  const last = of.length > NAMED ? `${of.length - NAMED} more` : told.pop();
  return 'in ' + (told.length ? `${told.join(', ')} and ${last}` : last);
}

/** How they ended, and where: those that passed, then those whose failure the config ignores. */
export function endedBefore(steps: readonly Step[]): { n: number; words: string }[] {
  const passed = steps.filter((s) => !s.ignored);
  const ignored = steps.filter((s) => s.ignored);
  return [
    { n: passed.length, words: `passed ${ranIn(passed)}` },
    { n: ignored.length, words: `failed ${ranIn(ignored)}, ignored` },
  ].filter((e) => e.n);
}

/** "9 passed in #4668 · 1 failed in #4668, ignored" */
export const beforeText = (steps: readonly Step[]) =>
  endedBefore(steps)
    .map((e) => `${e.n} ${e.words}`)
    .join(' · ');

/** Taken over and not passed yet: what the pipeline waits for, or failed on. */
export const notPassed = (r: Reused) => r.awaits_rerun || (r.status !== 'success' && r.status !== 'skipped');

/** The workflows taken over that need nothing more, by how they ended, in which run and with which other variables. */
export function takenOver(p: Pick<PipelineSummary, 'reused'>) {
  const out = new Map<string, { key: string; run: number; others: string[]; of: Reused[] }>();
  for (const r of p.reused ?? []) {
    if (notPassed(r) || !r.pipeline_number) continue;
    const others = r.status === 'success' ? (r.other_variables ?? []) : [];
    const key = [r.status, r.pipeline_number, ...others].join(' ');
    const has = out.get(key);
    if (has) has.of.push(r);
    else out.set(key, { key, run: r.pipeline_number, others, of: [r] });
  }
  return [...out.values()];
}

/** The attempts up to this one, itself as it is now: the events tell of the pipeline, not of its attempt. */
export const triesOf = (p: PipelineSummary): RestartTry[] =>
  p.restart!.tries.map((t) =>
    t.number === p.number ? { ...t, status: p.status, started_at: p.started_at, finished_at: p.finished_at } : t,
  );

/** The runs that a restart goes on from; the last of the tries is itself. */
const before = (p: PipelineSummary): RestartTry[] => p.restart?.tries.filter((t) => t.number !== p.number) ?? [];
/** Whether its name tells the workflow apart: the variants of a matrix share theirs. */
const isOne = (p: PipelineSummary, name: string) =>
  [...p.workflows, ...(p.reused ?? [])].filter((w) => w.name === name).length === 1;
/** Why the step of the pipeline failed in that run before, if it did. */
const causeIn = (p: PipelineSummary, t: RestartTry | undefined, s: Step) =>
  isOne(p, s.workflow)
    ? t?.failed_steps?.find((f) => f.name === s.name && f.workflow === s.workflow)?.cause
    : undefined;

/** The cause of the step in the run right before, if it failed there too. */
export const causeBefore = (p: PipelineSummary, s: Step) => causeIn(p, before(p).at(-1), s);

/** Whether the step fails as it did before; nothing where that cannot be told. */
export function verdict(p: PipelineSummary, s: Step | undefined, cause: Told | undefined) {
  const runs = before(p);
  const last = runs.at(-1);
  const was = s && causeIn(p, last, s);
  const same = was && cause && isSame(cause, was);
  if (!was || !last || same === undefined) return undefined;
  if (!same)
    return { text: `A different failure than in #${last.number}`, was: `In #${last.number} it was: ${was.title}` };
  const always =
    runs.length > 1 &&
    p.restart!.tries_total === runs.length + 1 &&
    !p.restart!.earlier_deleted &&
    runs.every((t) => {
      const then = causeIn(p, t, s);
      return then && isSame(cause!, then);
    });
  return {
    text: always ? `The same failure in all ${runs.length + 1} attempts` : `The same failure as in #${last.number}`,
  };
}

/** How long the attempts ran, once where they overlap; undefined if one is not known. */
export function tookInAll(p: PipelineSummary): number | undefined {
  const { tries, tries_total, earlier_deleted } = p.restart!;
  if (earlier_deleted || tries_total > tries.length) return undefined;
  let sum = 0;
  let until: string | undefined;
  // times of the server are of one form, their order is that of the texts
  for (const t of triesOf(p).sort((a, b) => ((a.started_at ?? '') < (b.started_at ?? '') ? -1 : 1))) {
    if (!t.started_at || !t.finished_at) return undefined;
    const from = until && until > t.started_at ? until : t.started_at;
    if (t.finished_at <= from) continue;
    sum += spanSeconds(from, t.finished_at, 0) ?? 0;
    until = t.finished_at;
  }
  return sum;
}
