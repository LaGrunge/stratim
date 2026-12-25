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

// The pipeline that waits for an approval, let run: none of its workflows has an agent yet.
import type { PipelineSummary, Waiting } from '../src/lib/api/types.ts';

const MIN = 60_000;

/** The workflows with why each waits, the first ones for their turn. */
function reasons(since: string): [string, Waiting][] {
  const busy = (ahead: number): Waiting => ({
    reason: 'all_busy',
    title: 'All places for linux/arm64 are taken, 32 of 32.',
    message: `${ahead} workflows of other pipelines come first.`,
    since,
    places: 32,
    places_taken: 32,
    ahead,
    settings_of: 'org',
  });
  const away: Waiting = {
    reason: 'agents_offline',
    title: 'No agent with its labels is at work.',
    message:
      'bench-box is silent for 3 h, x86-spot is turned off. Agents of the server are at work, but mariadb-corporation took only its own when the run was made.',
    since,
    org_agents_only: true,
    settings_of: 'org',
  };
  const sign: Waiting = {
    reason: 'no_matching_agent',
    title: 'No agent has the label sign=yes.',
    message: 'Nothing starts until there is one. The file of the workflow asks for the label.',
    since,
    labels: ['sign=yes'],
  };
  const report: Waiting = {
    reason: 'workflow',
    title: 'It waits for packaging.',
    message: 'What it depends on has to end first.',
    workflows: ['packaging'],
  };
  return [
    ['rocky9-arm64', busy(4)],
    ['ubuntu26.04-arm64', busy(5)],
    ['rocky9-amd64', away],
    ['ubuntu26.04-amd64', away],
    ['debian12-amd64', away],
    ['packaging', sign],
    ['report', report],
  ];
}

/** Made 4 minutes ago; its page and the lists tell the same of it. */
export function queue(p: PipelineSummary, now: number): void {
  const made = new Date(now - 4 * MIN - 5000).toISOString();
  const [first] = p.workflows;
  p.status = 'pending';
  p.created_at = made;
  delete p.approval;
  p.workflows = reasons(made).map(([name, waiting], i) => ({
    ...first!,
    id: 990_000 + i,
    pid: i + 1,
    name,
    status: 'pending',
    waiting,
    steps: first!.steps.map((s) => ({ ...s, id: s.id + 10_000 * (i + 1), workflow: name, status: 'pending' })),
  }));
  p.steps_total = p.workflows.reduce((n, w) => n + w.steps.length, 0);
}

/** Nothing comes before what waits of it; no event tells of it. */
export function first(p: PipelineSummary): void {
  for (const w of p.workflows)
    if (w.waiting?.ahead) {
      const { ahead: _, ...why } = w.waiting;
      w.waiting = { ...why, message: 'No workflow of another pipeline comes first.' };
    }
}

/** An agent takes its first workflow; no event tells of it. */
export function take(p: PipelineSummary, now: number): void {
  const w = p.workflows[0]!;
  p.status = w.status = w.steps[0]!.status = 'running';
  p.started_at = w.started_at = w.steps[0]!.started_at = new Date(now).toISOString();
  delete w.waiting;
}

/** Its first workflow ended and the agent of the second was lost: nothing runs, and the pipeline is said to. */
export function lose(p: PipelineSummary, now: number): void {
  queue(p, now);
  take(p, now - 3 * MIN);
  const w = p.workflows[0]!;
  w.status = 'success';
  w.finished_at = new Date(now - 2 * MIN).toISOString();
  for (const s of w.steps) s.status = 'success';
  const since = new Date(now - 2 * MIN - 5000).toISOString();
  for (const o of p.workflows) if (o.waiting?.since) o.waiting = { ...o.waiting, since };
}
