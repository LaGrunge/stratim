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

import { expect, it } from 'vitest';
import type { Agent } from '../api/types';
import {
  addedWord,
  apart,
  draftOf,
  faultsOf,
  fieldsOf,
  labelsWord,
  matches,
  nowWord,
  poolWord,
  runsWord,
  standOf,
  stateMore,
  stateWord,
  sumWord,
  typedOf,
} from './agents';
import { agentsMark } from './agentsMark';

const NOW = Date.parse('2026-12-25T12:00:00Z');
const at = (s: number) => new Date(NOW - s * 1000).toISOString();
const of = (more: Partial<Agent> = {}): Agent => ({
  id: 1,
  name: 'build-01',
  state: 'here',
  turned_off: false,
  last_contact_at: at(4),
  created_at: at(86_400),
  capacity: 4,
  labels: {},
  filters: {},
  running: 0,
  runs: [],
  ...more,
});

it.each<[Partial<Agent>, string, string, string, string]>([
  [{}, 'ok', 'Free', '', ''],
  [{ running: 3 }, 'ok', 'At work', '', '3 of 4 places taken'],
  [{ running: 1, capacity: 1 }, 'ok', 'At work', '', '1 of 1 place taken'],
  [{ state: 'silent', last_contact_at: at(3 * 3600) }, 'bad', 'Silent for 3h', '', ''],
  [{ state: 'silent', last_contact_at: at(120), running: 1 }, 'bad', 'Silent for 2 min', '', '1 workflow not ended'],
  // the clock of the browser is behind
  [{ state: 'silent', last_contact_at: at(-90) }, 'bad', 'Silent', '', ''],
  [{ state: 'outdated' }, 'bad', 'Outdated', 'update it to the release of the server', ''],
  [{ state: 'never', capacity: 0 }, 'bad', 'Never connected', 'added 1d ago', ''],
  [{ state: 'new', created_at: at(120) }, 'wait', 'Not connected yet', 'added 2 min ago', ''],
  [{ turned_off: true, running: 2 }, 'off', 'Turned off', '', '2 workflows not ended'],
  [{ turned_off: true, state: 'silent', last_contact_at: at(7200) }, 'off', 'Turned off, silent for 2h', '', ''],
  [{ turned_off: true, pool: '1' }, 'off', 'Being removed', '', ''],
])('%j is told as it is', (more, stand, state, besides, runs) => {
  const a = of(more);
  expect([standOf(a), stateWord(a, NOW), stateMore(a, NOW), runsWord(a)]).toEqual([stand, state, besides, runs]);
});

it('marks the section with those that should be at work and are not', () => {
  expect(agentsMark(undefined)).toBeUndefined();
  expect(agentsMark([])).toBeUndefined();
  expect(agentsMark([of(), of({ turned_off: true, state: 'silent' }), of({ state: 'new' })])).toEqual({
    text: '3',
    plain: true,
  });
  expect(agentsMark([of(), of({ state: 'silent' })])).toEqual({ text: '1 silent', bad: true });
  expect(agentsMark([of({ state: 'never' }), of({ state: 'silent' })])).toEqual({ text: '2 not at work', bad: true });
});

it('sums what those at work have room for', () => {
  const all = [of({ running: 3 }), of({ running: 9, capacity: 2 }), of({ state: 'silent', running: 1 })];
  expect(sumWord(all)).toBe('3 agents, 5 of 6 places taken');
  expect(sumWord([of({ state: 'new', capacity: 0 })])).toBe('1 agent');
});

it('tells the pools of the autoscaler apart, each with what its agents do', () => {
  const pool = (id: number, more: Partial<Agent> = {}) => of({ id, name: `pool-1-agent-${id}`, pool: '1', ...more });
  const all = [
    of({ id: 9, name: 'build-10' }),
    pool(3, { running: 1 }),
    of({ id: 8, name: 'build-9' }),
    of({ id: 7, name: '' }),
    pool(4),
    pool(5, { state: 'new' }),
    pool(6, { turned_off: true }),
    of({ id: 2, name: 'x', pool: '0' }),
  ];
  const { own, pools } = apart(all);
  expect(own.map((a) => a.id)).toEqual([7, 8, 9]);
  expect(pools.map((p) => [p.name, p.agents.map((a) => a.id)])).toEqual([
    ['0', [2]],
    ['1', [3, 4, 5, 6]],
  ]);
  expect(poolWord(pools[1]!.agents)).toBe('1 at work, 1 free, 1 starting, 1 being removed');
});

it('goes by the labels of the server over its own, and is found by them', () => {
  const a = of({ labels: { zone: 'a', disk: 'fast' }, filters: { zone: 'b', '!sign': 'yes' } });
  expect(labelsWord(a)).toBe('takes only sign=yes, disk=fast, zone=b');
  expect(matches(a, ' ZONE=b ')).toBe(true);
  expect(matches(a, 'zone=a')).toBe(false);
  expect(matches(a, '')).toBe(true);
});

it('takes what is typed as it is meant, and tells what is wrong with it', () => {
  const a = of({ filters: { zone: 'b', disk: 'fast' } });
  expect(typedOf(draftOf(a))).toEqual(fieldsOf(a));
  expect(JSON.stringify(typedOf(draftOf(a)))).toBe(JSON.stringify(fieldsOf(a)));
  const d = draftOf(a);
  expect(d.filters.at(-1)).toEqual({ key: '', value: '' });
  expect(faultsOf(d)).toEqual({});
  expect(faultsOf({ ...d, name: ' ' })).toEqual({ name: 'It needs a name.' });
  const row = (key: string, value: string) =>
    faultsOf({
      ...d,
      filters: [
        { key: 'zone', value: 'b' },
        { key, value },
      ],
    });
  expect(row(' zone', 'c').filters).toEqual({ at: 1, text: '“zone” is there twice.' });
  expect(row('', 'c').filters?.text).toBe('“c” needs the name of its label.');
  expect(row('!', 'c').filters?.at).toBe(1);
  expect(row('disk', '').filters).toEqual({ at: 1, value: true, text: '“disk” needs a value; * is any.' });
  expect(row('org-id', '3').filters?.text).toBe('The server sets “org-id” itself.');
  expect(row(' ', '')).toEqual({});
});

it('tells what somebody else made of it', () => {
  const f = { name: 'b', no_schedule: true, filters: {} };
  expect(nowWord(['name', 'no_schedule', 'filters'], f)).toBe(
    'its name is “b” now; it is turned off now; its labels are none now',
  );
});

it('tells of one just added whether it is there, and to start it only when that is of use', () => {
  const start = /^Start an agent/;
  expect(addedWord(of({ state: 'new' }), false)).toMatch(start);
  expect(addedWord(of({ state: 'never' }), false)).toMatch(start);
  expect(addedWord(undefined, true)).toMatch(start);
  expect(addedWord(undefined, false)).toMatch(/^It was deleted meanwhile/);
  expect(addedWord(of(), false)).toBe('It has connected.');
  expect(addedWord(of({ state: 'outdated' }), false)).toMatch(/refuses it: update it/);
  expect(addedWord(of({ state: 'silent' }), false)).toMatch(/is silent now/);
});
