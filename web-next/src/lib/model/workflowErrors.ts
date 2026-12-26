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

// The errors of workflows themselves: the agent was lost, the workspace could not be made.
import type { PipelineSummary } from '../api/types';
import { nameOf } from './actions';
import { stepKind } from './pipeline';

export interface WorkflowError {
  text: string;
  /** the workflows that failed so, in their order */
  of: string[];
}

/** Enough to tell a text again by: the server cuts long ones. */
const start = (text: string) => text.trim().replace(/…$/, '').slice(0, 200);

/** Once each: neither what a failed step of the workflow tells already, nor what the pipeline does. */
export function workflowErrors(p: Pick<PipelineSummary, 'workflows' | 'errors'>): WorkflowError[] {
  const byText = new Map<string, WorkflowError>();
  for (const w of p.workflows) {
    const text = w.error?.trim();
    if (!text) continue;
    const told = [
      ...w.steps.filter((s) => ['fail', 'killed'].includes(stepKind(s))).map((s) => s.error),
      ...(p.errors ?? []).map((e) => e.message),
    ];
    if (told.some((t) => t && start(t) && text.includes(start(t)))) continue;
    const same = byText.get(text);
    if (same) same.of.push(nameOf(w));
    else byText.set(text, { text, of: [nameOf(w)] });
  }
  return [...byText.values()];
}

/** a, b and 3 more */
export function someOf(names: readonly string[], most = 3): string {
  if (names.length <= most) return names.join(', ');
  return `${names.slice(0, most - 1).join(', ')} and ${names.length - most + 1} more`;
}
