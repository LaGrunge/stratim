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
import { expect, test } from 'vitest';
import type { QueueView, QueueWait, Waiting } from '../api/types';
import { freeWord, inOrder, isOf, keyed, leftOut, namesOf, sinceWord, whereWord } from './queue';
import { queueMark, queueSum } from './queueMark';

const NOW = Date.parse('2026-12-25T12:00:00Z');
const at = (min: number) => new Date(NOW - min * 60_000).toISOString();
const why = (reason: string, min = 10): Waiting => ({ reason, title: reason, message: '', since: at(min) });
const named = (...names: string[]) => names.map((name, i) => ({ pid: i + 1, name }));
const row = (pipeline_id: number, waiting?: Waiting): QueueWait => ({
  repo: 'acme/engine',
  pipeline_id,
  pipeline: pipeline_id,
  workflows: named('mtr'),
  waiting,
});

test('those no agent takes come first, the others stay in their order', () => {
  const rows = [
    row(1, why('all_busy')),
    row(2, why('no_matching_agent')),
    row(3),
    // one may be on its way still
    row(4, why('agents_offline', 1)),
    row(5, why('org_agents_only', 0)),
  ];
  expect(inOrder(rows, NOW).map((w) => w.pipeline_id)).toEqual([2, 5, 1, 3, 4]);
});

test('rows of one pipeline have keys of their own', () => {
  expect(keyed([row(1), row(2), row(1)]).map(([key]) => key)).toEqual(['1/0', '2/0', '1/1']);
});

test('those of a matrix are told once', () => {
  expect(namesOf(named('mtr', 'build', 'mtr', 'mtr'))).toEqual([
    { pid: 1, text: 'mtr ×3' },
    { pid: 2, text: 'build' },
  ]);
});

test('where the workflows of a pipeline run', () => {
  const on = (...agents: [number, string?][]) =>
    whereWord({ workflows: agents.map(([agent_id, agent], i) => ({ pid: i, name: 'mtr', agent_id, agent })) });
  expect(on([1, 'box'], [1, 'box'])).toBe('on box');
  expect(on([1, 'box'], [2, 'big'], [1, 'box'])).toBe('on 2 agents');
  expect(on([1])).toBe('on an agent that is deleted');
});

test('how long it waits', () => {
  expect(sinceWord(at(6), NOW)).toBe('waits 6 min');
  expect(sinceWord(at(130), NOW)).toBe('waits 2h');
  expect(sinceWord(at(0), NOW)).toBe('since just now');
  expect(sinceWord(undefined, NOW)).toBe('');
});

test('the free places and their platforms', () => {
  const of = (...free: [string, number][]) =>
    freeWord({ places: 8, places_free: free.map(([platform, n]) => ({ platform, free: n })) });
  expect(of()).toEqual({ n: 0, text: 'of 8 places free' });
  expect(freeWord({ places: 1, places_free: [] }).text).toBe('of 1 place free');
  expect(freeWord({ places: 0, places_free: [] })).toEqual({ n: 0, text: 'places' });
  expect(of(['linux/amd64', 1])).toEqual({ n: 1, text: 'place free, linux/amd64' });
  expect(of(['linux/amd64', 3])).toEqual({ n: 3, text: 'places free, all linux/amd64' });
  expect(of(['', 1], ['linux/arm64', 2])).toEqual({
    n: 3,
    text: 'places free: 1 platform not told, 2 linux/arm64',
  });
});

test('what is typed is looked for in all words of a row', () => {
  expect(isOf(' #45', 'mtr', '#4518')).toBe(true);
  expect(isOf('ENGINE', 'acme/engine', undefined)).toBe(true);
  expect(isOf('web', 'mtr', undefined)).toBe(false);
  expect(isOf('', 'mtr')).toBe(true);
});

test('those without a row are counted', () => {
  expect(leftOut(5, [{ workflows: named('a', 'b') }, { workflows: named('c') }])).toBe(2);
  expect(leftOut(1, [{ workflows: named('a', 'b') }])).toBe(0);
});

test('what the queue tells of itself elsewhere', () => {
  const q = { paused: false, waiting: 0, running: 1, agents: 2 } as QueueView;
  expect(queueMark(undefined)).toBeUndefined();
  expect(queueMark(q)).toBeUndefined();
  expect(queueMark({ ...q, waiting: 1 })).toEqual({ text: '1 waits', plain: true });
  expect(queueMark({ ...q, waiting: 7 })).toEqual({ text: '7 wait', plain: true });
  expect(queueMark({ ...q, waiting: 7, paused: true })).toEqual({ text: 'paused', bad: true });
  expect(queueSum(undefined)).toBeUndefined();
  expect(queueSum(q)!.join(' ')).toBe(
    'The queue runs. 2 agents at work, 1 workflow runs, nothing waits. Only admins of the server see this page.',
  );
  expect(queueSum({ ...q, agents: 0, running: 2, waiting: 1, paused: true })!.join(' ')).toMatch(
    /^The queue is paused\. No agent at work, 2 workflows run, 1 workflow waits\./,
  );
});
