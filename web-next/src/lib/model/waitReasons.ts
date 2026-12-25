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

// Why the workflows of a pipeline that did not start wait, those with the same reason together.
import type { PipelineSummary, Waiting, Workflow } from '../api/types';
import { noAgent } from './noAgent';
import { queuedAt, waitsWhy } from './pipeline';

export interface WaitGroup {
  why: Waiting;
  /** no agent there is now will take them */
  none: boolean;
  /** the workflows: the variant tells those of a matrix apart */
  names: string[];
}

const nameOf = (w: Workflow) => [w.name, w.variant].filter(Boolean).join(' ');

/** The reasons, those that wait for more than their turn first; not those that wait for others of the pipeline. */
export function waitGroups(p: Pick<PipelineSummary, 'workflows'>, now: number): WaitGroup[] {
  const groups = new Map<string, WaitGroup>();
  for (const w of p.workflows) {
    const why = waitsWhy(w);
    if (!why) continue;
    // how many are before it differs within the pipeline: told is that of the first
    const key = [why.reason, why.title, why.reason === 'all_busy' ? '' : why.message].join('\n');
    const g = groups.get(key) ?? { why, none: noAgent(w, now), names: [] };
    groups.set(key, g);
    g.names.push(nameOf(w));
  }
  return [...groups.values()].sort((a, b) => Number(b.none) - Number(a.none));
}

/** Since when it waits: the pipeline, or of one that ran already the first of these workflows. */
export function waitsSince(p: PipelineSummary, groups: WaitGroup[]): string | undefined {
  if (!p.started_at) return queuedAt(p);
  return groups
    .flatMap((g) => g.why.queued_at ?? g.why.since ?? [])
    .sort()
    .at(0);
}

/** Those that only wait for others of the pipeline to end, in a sentence: '' when there are none. */
export function waitForOthers(p: Pick<PipelineSummary, 'workflows'>): { n: number; text: string } {
  const all = p.workflows.filter((w) => w.status === 'pending' && w.waiting?.reason === 'workflow');
  const [one] = all;
  if (!one) return { n: 0, text: '' };
  if (all.length > 1) return { n: all.length, text: `${all.length} more wait for these or others to end.` };
  const names = one.waiting?.workflows ?? [];
  const last = names.length > 3 ? `${names.length} others` : names.join(', ') || 'others';
  return { n: 1, text: `${nameOf(one)} waits for ${last} to end.` };
}
