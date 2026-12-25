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
// The queue of the server, for the fixture server: what waits, why, and what runs.
import type { QueueRun, QueueView, QueueWait, Waiting } from '../src/lib/api/types.ts';

/** few: one of each reason; many: a long one; none: nothing in it; down: it cannot be read. */
export type QueueMode = 'few' | 'many' | 'none' | 'down';

let mode: QueueMode = 'few';
let paused = false;
/** the pipelines put first, the last one first */
let firsts: number[] = [];
let from = Date.now();

export function setQueue(m: QueueMode | undefined, given: { paused?: string } = {}) {
  if (m) {
    mode = m;
    firsts = [];
    paused = false;
    from = Date.now();
  }
  if (given.paused) paused = given.paused === '1';
}
export const queueDown = () => mode === 'down';
export const setPausedInQueue = (to: boolean) => void (paused = to);

const ENGINE = 'mariadb-corporation/mariadb-columnstore-engine';
const OWN = 'LaGrunge/stratim';
const ARM = 'platform=linux/arm64';

const waits = (reason: string, title: string, message: string, min: number, more: Partial<Waiting> = {}): Waiting => ({
  reason,
  title,
  message,
  since: new Date(from - min * 60_000).toISOString(),
  settings_of: 'server',
  ...more,
});
const busy = (ahead: number, min: number) =>
  waits(
    'all_busy',
    'All places for linux/arm64 are taken, 32 of 32.',
    ahead === 0
      ? 'No workflow of another pipeline comes first.'
      : ahead === 1
        ? '1 workflow of another pipeline comes first.'
        : `${ahead} workflows of other pipelines come first.`,
    min,
    { places: 32, places_taken: 32, ahead },
  );
const row = (repo: string, pipeline: number, workflows: string[], waiting?: Waiting, labels?: string[]): QueueWait => ({
  repo,
  pipeline_id: 900_000 + pipeline,
  pipeline,
  workflows,
  waiting,
  labels,
});
const after = (repo: string, pipeline: number, workflows: string[], of: string) =>
  row(repo, pipeline, workflows, {
    reason: 'workflow',
    title: `It waits for ${of}.`,
    message: 'What it depends on has to end first.',
    workflows: [of],
  });

function few(): QueueWait[] {
  return [
    row(ENGINE, 4518, [...Array<string>(6).fill('mtr'), 'regression', 'cmapi', 'upgrade'], busy(0, 6), [ARM]),
    row(ENGINE, 4521, ['build'], busy(9, 4), [ARM]),
    row(
      OWN,
      962,
      ['perf-ui'],
      waits(
        'no_matching_agent',
        'No agent has the label perf=yes.',
        'Nothing starts until there is one. The file of the workflow asks for the label.',
        61,
        { labels: ['perf=yes'] },
      ),
      ['perf=yes'],
    ),
    row(
      OWN,
      963,
      ['deploy'],
      waits(
        'concurrency_limit',
        'Its limit is reached: 1 at once.',
        'The file of the workflow sets the limit; others of its group run or come first.',
        2,
        { settings_of: undefined },
      ),
    ),
  ];
}

/** As the server does: 500 rows at most. */
const many = () =>
  Array.from({ length: 500 }, (_, i) => row(i % 3 ? ENGINE : OWN, 5000 + i, ['build', 'mtr'], busy(i * 2, 90), [ARM]));

const runs = (n: number): QueueRun[] =>
  Array.from({ length: n }, (_, i) => ({
    repo: i % 4 ? ENGINE : OWN,
    pipeline_id: 904_000 + Math.floor(i / 8),
    pipeline: 4000 + Math.floor(i / 8),
    workflow: i % 8 ? `mtr-${i % 8}` : 'build',
    agent_id: 1 + (i % 2),
    agent: i % 2 ? 'arm64-metal-2' : 'arm64-metal-1',
  }));

export function queueV2(): QueueView {
  const none = mode === 'none';
  const long = mode === 'many';
  const all = none ? [] : long ? many() : few();
  const place = (w: QueueWait) => (firsts.includes(w.pipeline_id) ? firsts.indexOf(w.pipeline_id) : Infinity);
  const ordered = all
    .map((w, i) => ({ w, i }))
    .sort((a, b) => (place(a.w) === place(b.w) ? a.i - b.i : place(a.w) - place(b.w)))
    .map(({ w }) => ({
      ...w,
      first: firsts.includes(w.pipeline_id) || undefined,
      waiting:
        paused && w.waiting
          ? waits(
              'queue_paused',
              'The queue is paused.',
              'An admin of the server paused it: nothing starts until it goes on.',
              1,
            )
          : w.waiting,
    }));
  const others = none ? [] : [after(OWN, 963, ['web'], 'build'), after(ENGINE, 4518, ['packages', 'publish'], 'mtr')];
  const running = none ? [] : runs(long ? 300 : 12);
  return {
    paused,
    running: running.length,
    waiting: long ? 1800 : all.reduce((n, w) => n + w.workflows.length, 0),
    after: others.reduce((n, w) => n + w.workflows.length, 0),
    agents: 6,
    places: 41,
    places_free: [{ platform: 'linux/amd64', free: 9 }],
    waits: ordered,
    after_others: others,
    runs: running,
  };
}

/** Whether the queue has the pipeline. */
export function putFirstInQueue(pipeline: number): boolean {
  const { waits: all, after_others } = queueV2();
  if (![...all, ...after_others].some((w) => w.pipeline_id === pipeline)) return false;
  firsts = [pipeline, ...firsts.filter((id) => id !== pipeline)];
  return true;
}
