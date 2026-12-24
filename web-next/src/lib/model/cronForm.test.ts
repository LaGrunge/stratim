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

import { describe, expect, it } from 'vitest';
import type { CronPreview, CronView, RunPreview } from '../api/types';
import { newVariable } from './run';
import {
  blocks,
  byNight,
  formOf,
  meet,
  near,
  nextRuns,
  runRequest,
  sameClock,
  saveRequest,
  scheduleRequest,
  startsNothing,
  take,
  usualZone,
  valuesHidden,
  waited,
  waiter,
  waits,
  whenWords,
  withSchedule,
  withWords,
  wordsFault,
  type CronForm,
} from './cronForm';

const cron = (c: Partial<CronView> = {}): CronView => ({
  id: 1,
  name: 'nightly',
  managed: false,
  enabled: true,
  schedule: '30 2 * * *',
  timezone: 'UTC',
  branch: '',
  workflow: '',
  ...c,
});

describe('the form', () => {
  it('begins a copy with another name, without a slash', () => {
    const f = formOf(cron({ name: 'mtr/nightly', schedule: '0,30 * * * *', variables: { TIER: 'full' } }), true);
    expect(f).toMatchObject({ name: 'mtr-nightly-copy', said: false, schedule: '0,30 * * * *', timezone: 'UTC' });
    expect(f.vars).toMatchObject([{ name: 'TIER', value: 'full' }]);
  });

  it('has the words and the expression follow each other', () => {
    const f = withSchedule(formOf(), '0 7 * * 1,3');
    expect(f).toMatchObject({ said: true, words: { kind: 'days', days: [1, 3], time: '07:00' } });
    expect(withWords(f, { kind: 'day' }).schedule).toBe('0 7 * * *');
    const own = withSchedule(f, '0 7 * 1 *');
    expect(own).toMatchObject({ said: false, words: { kind: 'days' } });
    expect(withWords(own, { time: '08:00' })).toMatchObject({ said: true, schedule: '0 8 * * 1,3' });
  });

  it('keeps the expression while the words say nothing, and tells what they lack', () => {
    const f = withWords(formOf(), { time: '2' });
    const cut = withWords(f, { time: '2:' });
    expect(cut.schedule).toBe('0 2 * * *');
    expect(wordsFault(cut)).toBe('A time is as 02:30.');
    expect(wordsFault(withWords(f, { kind: 'days', days: [] }))).toBe('Choose a day.');
    expect(wordsFault(withSchedule(cut, 'x'))).toBeUndefined();
  });
});

describe('what is sent', () => {
  it('is all of a new one', () =>
    expect(saveRequest({ ...formOf(), name: ' nightly ' }, 'Europe/Berlin')).toEqual({
      name: 'nightly',
      schedule: '30 2 * * *',
      timezone: 'Europe/Berlin',
      branch: '',
      workflow: '',
      variables: {},
    }));

  it('is what differs of one that is there', () => {
    const was = cron({ branch: '10.6', variables: { A: '1' } });
    const f = formOf(was);
    expect(saveRequest(f, 'UTC', was)).toEqual({});
    expect(saveRequest({ ...f, branch: '', vars: [] }, 'UTC', was)).toEqual({ branch: '', variables: { A: null } });
  });

  it('is of the variables those added, changed and removed', () => {
    const was = cron({ variables: { A: '1', B: '2', C: '3' } });
    const f = {
      ...formOf(was),
      vars: [newVariable('B', '2'), newVariable('C', ''), newVariable('D', '4'), newVariable()],
    };
    const variables = { A: null, C: '', D: '4' };
    expect(saveRequest(f, 'UTC', was)).toEqual({ variables });
    expect(runRequest(f, was)).toMatchObject({ id: was.id, variables });
    expect(runRequest(formOf(was), was)).not.toHaveProperty('variables');
  });

  it('leaves variables alone whose values are not told', () => {
    const was = cron({ variable_names: ['TOKEN'] });
    expect(valuesHidden(was)).toBe(true);
    expect(saveRequest({ ...formOf(was), name: 'b' }, 'UTC', was)).toEqual({ name: 'b' });
    expect(runRequest(formOf(was), was)).not.toHaveProperty('variables');
  });

  it('asks the forge without the schedule, and for the times without the rest', () => {
    expect(runRequest(formOf())).not.toHaveProperty('schedule');
    expect(Object.keys(scheduleRequest(formOf(), 'UTC', 3)).sort()).toEqual([
      'enabled',
      'id',
      'name',
      'schedule',
      'timezone',
    ]);
  });
});

describe('what others change meanwhile', () => {
  const was = cron({ schedule: '0 3 * * *', branch: '10.6', variables: { A: '1', B: '2', C: '3', D: '4' } });
  const vars = (...v: [string, string][]) => v.map(([n, x]) => newVariable(n, x));
  // B is changed here, C removed, E added
  const f = { ...formOf(was), workflow: 'mtr', vars: vars(['A', '1'], ['B', 'mine'], ['D', '4'], ['E', '5']) };
  const values = (x: CronForm) => Object.fromEntries(x.vars.map((v) => [v.name, v.value]));

  it('is asked about only where it was changed here too, to another value', () => {
    const met = (variables: Record<string, string>) => meet(f, was, { ...was, variables }).met;
    const [B, C, E] = [
      { key: '=B', label: 'B', mine: 'mine' },
      { key: '=C', label: 'C', mine: 'removed' },
      { key: '=E', label: 'E', mine: '5' },
    ];
    expect(met(was.variables!)).toEqual([]);
    expect(met({ A: '1', B: 'mine', D: '4', E: '5' })).toEqual([]);
    expect(met({ A: '1', B: 'theirs', C: 'theirs', D: '4', E: '' })).toEqual([
      { ...B, now: 'theirs' },
      { ...C, now: 'theirs' },
      { ...E, now: '' },
    ]);
    expect(met({ A: '1', C: '3', D: '4' })).toEqual([{ ...B, now: 'removed' }]);
  });

  it('is in the form where that was not changed here, and is not sent back', () => {
    const now = cron({
      ...was,
      name: 'renamed',
      schedule: '0 4 * * *',
      workflow: 'docs',
      variables: { A: 'x', B: 'y', C: '3', F: '6' },
    });
    const { form, met } = meet(f, was, now);
    expect(met.map(({ key, now, mine }) => [key, now, mine])).toEqual([
      ['name', 'renamed', undefined],
      ['schedule', 'Every day at 04:00', undefined],
      ['workflow', 'docs', 'mtr'],
      ['=A', 'x', undefined],
      ['=B', 'y', 'mine'],
      ['=D', 'removed', undefined],
      ['=F', '6', undefined],
    ]);
    expect(values(form)).toEqual({ A: 'x', B: 'mine', E: '5', F: '6' });
    expect(form).toMatchObject({ name: 'renamed', schedule: '0 4 * * *', branch: '10.6', workflow: 'mtr' });
    expect(form.words).toMatchObject(formOf(now).words);
    expect(saveRequest(form, 'UTC', now)).toEqual({ workflow: 'mtr', variables: { B: 'mine', C: null, E: '5' } });
    // theirs is taken
    const taken = ['workflow', '=B', '=C', '=E'].reduce((f, key) => take(f, now, key), form);
    expect(saveRequest(taken, 'UTC', now)).toEqual({});
  });

  it('is nothing for a form that was saved, and of values that are not told', () => {
    const saved = cron({ ...was, workflow: 'mtr', variables: { A: '1', B: 'mine', D: '4', E: '5' } });
    expect(meet(f, was, saved)).toEqual({ form: f, met: [] });
    expect(meet(f, was, { ...was, variables: undefined, variable_names: ['A'] })).toEqual({ form: f, met: [] });
    expect(meet(formOf(), undefined, cron({ timezone: 'Europe/Berlin' })).form.timezone).toBe('Europe/Berlin');
  });
});

describe('what the server says', () => {
  const preview = (p: Partial<CronPreview>): CronPreview => ({ problems: [], next: [], cancels_last: false, ...p });
  const run = { branch: 'main', commit: 'a', starts: true, workflows: [], params: [] } as RunPreview;

  it('stops saving by the first problem of a field that blocks', () => {
    const p = preview({
      problems: [
        { field: 'repo', message: 'off', blocks: false },
        { field: 'name', message: 'a', blocks: true },
        { field: 'name', message: 'b', blocks: true },
      ],
    });
    expect([...blocks(p, undefined)].map(([f, x]) => [f, x.message])).toEqual([['name', 'a']]);
  });

  it('starts nothing by its files or its branch, not by the repository', () => {
    expect(startsNothing(undefined)).toBe(false);
    expect(startsNothing(preview({ run }))).toBe(false);
    expect(startsNothing(preview({ run: { ...run, starts: false } }))).toBe(true);
    expect(startsNothing(preview({ problems: [{ field: 'branch', message: 'gone', blocks: false }] }))).toBe(true);
    expect(startsNothing(preview({ problems: [{ field: 'repo', message: 'off', blocks: false }] }))).toBe(false);
  });
});

describe('the times', () => {
  const now = Date.parse('2026-12-24T12:00:00Z');
  it.each([
    ['2026-12-24T21:00:00Z', 'UTC', 'UTC', 'today at 21:00'],
    ['2026-12-25T01:30:00Z', 'Europe/Berlin', 'Europe/Berlin', 'tomorrow at 02:30'],
    ['2026-12-25T01:30:00Z', 'Europe/Berlin', 'UTC', 'tomorrow at 02:30 Berlin'],
    ['2026-12-25T02:30:00Z', 'UTC', 'Europe/Berlin', 'tomorrow at 02:30 UTC'],
    // the same clock by another name
    ['2027-01-01T08:00:00Z', 'Europe/Paris', 'Europe/Berlin', 'on Fri 1 Jan at 09:00'],
  ])('%s in %s, for one in %s: %s', (iso, zone, own, words) => expect(whenWords(iso, now, zone, own)).toBe(words));

  it('names the day of the reader where that is another', () =>
    expect(nextRuns(['2026-12-25T23:30:00Z'], 'UTC', 'Europe/Berlin')).toEqual([
      { day: 'Fri 25 Dec', time: '23:30', own: 'Sat 00:30' },
    ]));

  it('has the time of the schedule on both sides of a change of the clocks', () => {
    const next = ['2027-03-26T06:00:00Z', '2027-03-27T06:00:00Z', '2027-03-28T05:00:00Z', '2027-03-29T05:00:00Z'];
    const runs = nextRuns(next, 'Europe/Berlin', 'Africa/Algiers');
    expect(runs.map((r) => r.time)).toEqual(['07:00', '07:00', '07:00', '07:00']);
    expect(runs.map((r) => r.own)).toEqual(['07:00', '07:00', '06:00', '06:00']);
    // the clocks are the same only as long as all the runs are
    expect(sameClock(next.slice(0, 2), 'Europe/Berlin', 'Africa/Algiers')).toBe(true);
    expect(sameClock(next, 'Europe/Berlin', 'Africa/Algiers')).toBe(false);
  });

  it('tells the runs of a night together', () => {
    expect(byNight(undefined)).toEqual([]);
    expect(byNight(['2027-03-28 02:00', '2027-03-28 02:30'])).toEqual([
      { night: '28 March', times: '02:00 and 02:30' },
    ]);
    expect(byNight(['00', '10', '20', '30', '40'].map((m) => '2027-03-28 02:' + m))[0]!.times).toBe(
      '02:00, 02:10, 02:20 and 2 more',
    );
  });

  it('finds what starts near to it, not itself', () => {
    const at = (id: number, next_at?: string) => cron({ id, name: 'c' + id, next_at });
    const all = [at(1, '2026-12-25T02:30:00Z'), at(2, '2026-12-25T03:00:00Z'), at(3, '2026-12-25T03:01:00Z'), at(4)];
    expect(near(all, '2026-12-25T02:30:00Z', 1)).toEqual(['c2']);
    expect(near(all, undefined)).toEqual([]);
  });

  it('takes the zone most have', () => {
    expect(usualZone([])).toBeUndefined();
    expect(usualZone([cron(), cron({ timezone: 'Europe/Berlin' }), cron({ timezone: 'Europe/Berlin' })])).toBe(
      'Europe/Berlin',
    );
  });
});

describe('the names the files wait for', () => {
  const names = [
    { name: 'nightly', workflow: 'mtr', steps: ['big', 'long'] },
    { name: 'weekly', workflow: 'coverity' },
    { name: 'release-*', workflow: 'packages' },
  ];
  it('are those no cron has, patterns aside', () =>
    expect(waited(names, [cron()]).map((n) => n.name)).toEqual(['weekly']));
  it('fit a name, by a pattern as well', () => {
    expect(waits(names, 'release-11.4').map(waiter)).toEqual(['the workflow packages']);
    expect(waits(names, 'nightly').map(waiter)).toEqual(['the steps big, long of mtr']);
    expect(waits(names, '')).toEqual([]);
  });
});
