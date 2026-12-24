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
import type { PipelineSummary, Reused, Step, Workflow } from '../api/types';
import { runLink } from '../links';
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
    }));
    made.set(list, steps);
  }
  return steps;
}

export const allCredited = (p: PipelineSummary): Step[] => p.workflows.flatMap(creditedOf);

/** Its page in the run it ran in; none if that was deleted. */
export const thereLink = (repo: string, s: Step) => (s.ran_in && s.there ? runLink(repo, s.ran_in, s.id) : undefined);

/** "in #4668", "in #4668 and #4673": the runs that the steps ran in. */
export function ranIn(steps: readonly Step[]): string {
  const of = [...new Set(steps.flatMap((s) => s.ran_in ?? []))].sort((a, b) => a - b);
  return of.length > 2 ? `in ${of.length} runs before` : 'in ' + of.map((n) => '#' + n).join(' and ');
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

/** The workflows taken over that need nothing more, by how they ended and in which run. */
export function takenOver(p: Pick<PipelineSummary, 'reused'>) {
  const out = new Map<string, { n: number; status: Reused['status']; run: number }>();
  for (const r of p.reused ?? []) {
    if (notPassed(r) || !r.pipeline_number) continue;
    const key = `${r.status} ${r.pipeline_number}`;
    const has = out.get(key);
    if (has) has.n++;
    else out.set(key, { n: 1, status: r.status, run: r.pipeline_number });
  }
  return [...out.values()];
}
