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
import type { Cron } from '../api/crons';
import type { HeadBreak, HeadView, MissedCode, RunCell } from '../api/types';
import {
  cronRow,
  cronsApart,
  dayTime,
  hold,
  inPlace,
  inWords,
  isOf,
  lastDone,
  matches,
  overNow,
  resultOf,
  sortCrons,
  took,
  weekTime,
  zoneName,
} from './crons';
import { validateCronsSearch } from './cronsSearch';

const NOW = Date.parse('2026-12-24T19:48:00Z');

/** The runs of a word: r red, k killed, c canceled, d declined, s skipped, u running, p waiting, . green; the oldest first. */
const runs = (word: string): RunCell[] =>
  [...word].map((c, i) => ({
    id: i + 1,
    number: 100 + i,
    status:
      ({ r: 'failure', k: 'killed', c: 'canceled', d: 'declined', s: 'skipped', u: 'running', p: 'pending' } as const)[
        c
      ] ?? 'success',
    started_at: c === 'p' ? undefined : c === 'u' ? '2026-12-24T19:36:00Z' : `2026-12-${10 + (i % 10)}T02:30:00Z`,
    duration_s: c === 'u' || c === 'p' ? undefined : 600 + i,
  }));

const head = (name: string, word: string, more: Partial<HeadView> = {}): HeadView => {
  const last = [...word].filter((c) => !'kcds'.includes(c)).at(-1);
  return {
    repo: 'o/r',
    repo_id: 2,
    kind: 'cron',
    name,
    branch: 'main',
    schedule: '30 2 * * *',
    next_at: '2026-12-25T02:30:00Z',
    state: !last ? 'none' : last === 'r' ? 'red' : last === '.' ? 'green' : 'running',
    runs: runs(word),
    failed_steps: [],
    failed_steps_total: 0,
    red_since: null,
    last_green: null,
    break: null,
    commit: null,
    ...more,
  };
};
const cron = (more: Partial<Cron> = {}): Cron => ({
  id: 1,
  name: 'x',
  schedule: '30 2 * * *',
  timezone: 'UTC',
  enabled: true,
  managed: false,
  ...more,
});
const row = (h: HeadView, c?: Cron) => cronRow(h, c, NOW, 'main');

describe('times', () => {
  it('are of the zone of the cron', () => {
    expect(weekTime('2026-12-25T01:00:00Z')).toBe('Fri 01:00');
    expect(weekTime('2026-12-24T23:30:00Z', 'Europe/Berlin')).toBe('Fri 00:30');
    expect(weekTime('2026-07-24T08:00:00Z', 'Europe/Berlin')).toBe('Fri 10:00');
    expect(weekTime('2026-12-25T01:00:00Z', 'Nowhere/Known')).toBe('Fri 01:00');
    expect([undefined, 'UTC', 'Europe/Berlin', 'America/New_York'].map(zoneName)).toEqual([
      '',
      '',
      'Berlin',
      'New York',
    ]);
  });

  it('tell the day by its distance', () => {
    expect(dayTime('2026-12-24T07:00:00Z', NOW)).toBe('today at 07:00');
    expect(dayTime('2026-12-23T21:00:00Z', NOW)).toBe('yesterday at 21:00');
    expect(dayTime('2026-12-21T07:00:00Z', NOW)).toBe('on Mon 21 Dec at 07:00');
    // it is Friday there already
    expect(dayTime('2026-12-24T14:00:00Z', NOW, 'Asia/Tokyo')).toBe('yesterday at 23:00 Tokyo');
  });

  it('count down and up', () => {
    const at = (min: number) => inWords(new Date(NOW + min * 60_000).toISOString(), NOW);
    expect([-5, 0, 1, 59, 60, 23 * 60, 24 * 60, 48 * 60].map(at)).toEqual([
      'now',
      'now',
      'in 1 min',
      'in 59 min',
      'in 1 h',
      'in 23 h',
      'in 1 day',
      'in 2 days',
    ]);
    expect([0, 48, 59.6, 60, 3570, 5760, 7200].map(took)).toEqual([
      '0 s',
      '48 s',
      '1 min',
      '1 min',
      '1 h 00',
      '1 h 36',
      '2 h 00',
    ]);
  });
});

describe('a row', () => {
  it('is broken by the rule of Main: red more than once, or once as before; one red run may be a flake', () => {
    const since = { red_since: { id: 3, number: 102, finished_at: '2026-12-19T04:00:00Z' } };
    const broke = (confirmed: boolean) => ({ ...since, break: { confirmed } as HeadBreak });
    expect(row(head('a', '..r', broke(false)))).toMatchObject({ stand: 'once', trouble: undefined });
    expect(row(head('a', '..rk', broke(true))).trouble).toMatchObject({ word: 'Red', what: 'Red, since 19 Dec.' });
    expect(row(head('a', '..rr', broke(false))).trouble).toMatchObject({
      word: 'Red 2 times',
      what: 'Red 2 times in a row, since 19 Dec, not the same failure.',
    });
    // whatever runs now, it is red until a run is green
    expect(row(head('a', '..rru', broke(true))).trouble).toMatchObject({ word: 'Red 2 times' });
  });

  it('tells since when it is red and why, the killed left out', () => {
    const h = head('a', '..rrkr', {
      red_since: { id: 3, number: 102, finished_at: '2026-12-19T04:00:00Z' },
      last_green: { id: 2, number: 101 },
      failed_steps: [
        { id: 1, name: 'rocky9', workflow: 'mtr', workflow_id: 1, status: 'failure', cause: { title: 'a race' } },
      ] as HeadView['failed_steps'],
    });
    expect(row(h).trouble).toEqual({
      kind: 'red',
      word: 'Red 3 times',
      what: 'Red 3 times in a row, since 19 Dec.',
      why: 'The last: mtr › rocky9: a race. Green last in #101.',
    });
  });

  it('says so when there may be more red runs than are told', () => {
    expect(row(head('a', 'r'.repeat(30))).trouble).toMatchObject({
      word: 'Red 30+ times',
      why: 'No green run is known.',
    });
    expect(row(head('a', 'rrrr')).trouble?.word).toBe('Red 4 times');
    // a green one is among them: there are no more
    expect(row(head('a', '.' + 'r'.repeat(29))).trouble?.word).toBe('Red 29 times');
  });

  it('tells why it did not start, whatever its last run was', () => {
    const missed = (code: MissedCode, more = {}) => ({
      at: '2026-12-23T21:00:00Z',
      code,
      text: 'the forge is down',
      ...more,
    });
    expect(row(head('a', 'rrr', { branch: '10.11', missed: missed('branch') })).trouble).toEqual({
      kind: 'branch',
      word: 'Did not start',
      what: 'Did not start yesterday at 21:00.',
      why: 'The forge has no branch 10.11, or the access token may not read it. It is not tried again. It ran last on 12 Dec.',
    });
    expect(row(head('a', '', { missed: missed('forge', { retry_at: '2026-12-24T19:52:00Z' }) })).trouble?.why).toBe(
      'The forge is down. It is tried again in 4 min.',
    );
    expect(row(head('a', '', { missed: missed('filtered') })).trouble).toMatchObject({
      word: 'Did not start',
      what: 'No workflow runs on it.',
    });
    expect(row(head('a', '', { missed: missed('late') })).trouble).toMatchObject({
      word: 'Did not start',
      why: 'The forge is down.',
    });
    // it is being tried
    expect(row(head('a', '', { missed: missed('forge', { retry_at: '2026-12-24T19:47:00Z' }) })).trouble?.why).toBe(
      'The forge is down. It is tried again now.',
    );
    // a reason of a server newer than the page, without words
    expect(row(head('a', '', { missed: missed('new' as MissedCode, { text: '' }) })).trouble?.why).toBe(
      'It could not start. It is not tried again.',
    );
    expect(row(head('a', 'rrr', { disabled: true, missed: missed('forge') })).trouble).toBeUndefined();
  });

  it('knows those of files by the settings, or by the slash for who is not told them', () => {
    expect(row(head('mtr/asan', '')).file).toBe(true);
    expect(row(head('asan', '')).file).toBe(false);
    expect(row(head('old/name', ''), cron({ managed: false })).file).toBe(false);
    expect(row(head('a', '', { schedule: undefined }))).toMatchObject({ expression: undefined, words: undefined });
    expect(row(head('a', '')).branch).toBeUndefined();
    expect(row(head('a', '', { branch: '11.4' })).branch).toBe('11.4');
  });

  it('is told apart from its settings when one of them is of before', () => {
    const [h, c] = [head('x', '.'), cron()];
    expect(cronsApart([h], [c])).toBe('');
    expect(cronsApart([], [])).toBe('');
    expect(cronsApart([{ ...h, disabled: true }], [cron({ enabled: false })])).toBe('');
    expect(cronsApart([h], [])).not.toBe('');
    expect(cronsApart([], [c])).not.toBe('');
    expect(cronsApart([h], [cron({ enabled: false })])).not.toBe('');
    expect(cronsApart([h], [cron({ schedule: '0 3 * * *' })])).not.toBe('');
  });

  it('says how it went, or how it goes', () => {
    const say = (h: HeadView) => {
      const r = resultOf(row(h), NOW, true);
      return [r.text, r.sub, r.tone];
    };
    expect(say(head('a', '..'))).toEqual(['Green', '10 min', 'calm']);
    expect(say(head('a', '.r'))).toEqual(['Red once', 'not confirmed', 'red']);
    expect(say(head('a', '.rr'))).toEqual(['Red 2 times', '10 min', 'red']);
    const red_since = { id: 2, number: 101 };
    expect(say(head('a', '.ru', { red_since }))).toEqual(['Red once', '#102 runs', 'red']);
    expect(say(head('a', '.rrp', { red_since }))).toEqual(['Waiting', 'to start', 'run']);
    expect(say(head('a', ''))).toEqual(['', '', 'calm']);
    expect(say(head('a', '..u'))).toEqual(['Runs, 12 min', 'usually 10 min', 'run']);
    expect(say(head('a', 'u'))).toEqual(['Runs, 12 min', '', 'run']);
    expect(say(head('a', '.p'))).toEqual(['Waiting', 'to start', 'run']);
    expect(say(head('a', '.p', { waiting_since: '2026-12-24T19:40:00Z' }))).toEqual(['Queued', '', 'run']);
    expect(say(head('a', '.p', { waiting_since: '2026-12-24T19:30:00Z' }))).toEqual(['Waits', 'for an agent', 'run']);
    const blocked = head('a', '.p');
    blocked.runs[1]!.status = 'blocked';
    expect(say(blocked)).toEqual(['Waiting', 'for approval', 'run']);
    // off, it is told as it was
    expect(say(head('a', '.r', { disabled: true, state: 'none' }))).toEqual(['Red', '10 min', 'red']);
  });

  it('counts only runs that passed or failed: not one canceled, declined or skipped', () => {
    const r = row(head('a', '.rrcds', { state: 'red' }));
    expect(r.trouble).toMatchObject({ word: 'Red 2 times' });
    expect(resultOf(r, NOW, true).sub).toBe('10 min');
    expect(lastDone(r.h)?.number).toBe(102);
    expect(lastDone(head('a', '.k'))?.number).toBe(100);
    expect(overNow(row(head('a', '.rc')))).toBe('Red once, #101, not confirmed: it may be a flake.');
  });

  it('is broken for as long as nothing is green, and tells the run that is on', () => {
    const red_since = { id: 2, number: 101 };
    const r = row(head('a', '.rrrrru', { red_since }));
    expect(r.trouble).toMatchObject({ what: 'Red 5 times in a row.' });
    expect(resultOf(r, NOW, true)).toMatchObject({ text: 'Runs, 12 min', tone: 'run' });
    // without a box that tells it, the red comes first
    const again = (last: string) => resultOf(row(head('a', '.rrrrr' + last, { red_since })), NOW, false);
    expect(again('u')).toEqual({ text: 'Red 5 times', sub: '#106 runs', tone: 'red', run: 106 });
    expect(again('p')).toMatchObject({ text: 'Red 5 times', sub: '#106 is queued' });
    expect(again('')).toMatchObject({ text: 'Red 5 times', sub: '10 min' });
  });

  it('tells the run that is on of one that is off too', () => {
    const r = row(head('a', '..u', { disabled: true, state: 'none' }));
    expect(resultOf(r, NOW, true)).toMatchObject({ text: 'Runs, 12 min', tone: 'run' });
    expect(hold([r]).open).toContain('a');
    expect(sortCrons([r, row(head('b', '.'))]).map((x) => x.name)).toEqual(['b', 'a']);
  });

  it('says what is now where the trouble was', () => {
    expect(overNow(row(head('a', 'rrr.')))).toBe('Green again in #103.');
    expect(overNow(row(head('a', '...u')))).toBe('It runs again.');
    expect(overNow(row(head('a', '.r')))).toBe('Red once, #101, not confirmed: it may be a flake.');
    expect(overNow(row(head('a', 'rrr', { disabled: true })))).toBe('It is off now.');
  });
});

describe('the list', () => {
  const at = (h: number) => new Date(NOW + h * 3_600_000).toISOString();
  const rows = [
    row(head('late', '.', { next_at: at(9) })),
    row(head('off', '.', { disabled: true, state: 'none', next_at: undefined })),
    row(head('soon', '.', { next_at: at(1) })),
    row(head('runs', '.u', { next_at: at(20) })),
    row(head('z-broken', 'rrr', { next_at: at(30) })),
    row(head('b-broken', 'rrr', { next_at: at(40) })),
    row(head('red', '.r', { next_at: at(5) })),
  ];
  const names = (of: typeof rows) => of.map((r) => r.name);

  it('has the broken first, then those that run, then by the next start, the off last', () => {
    expect(names(sortCrons(rows))).toEqual(['b-broken', 'z-broken', 'runs', 'soon', 'red', 'late', 'off']);
  });

  it('keeps its rows in place as they change', () => {
    const held = hold(rows);
    expect([...held.boxed].sort()).toEqual(['b-broken', 'z-broken']);
    expect([...held.open].sort()).toEqual(['b-broken', 'red', 'runs', 'z-broken']);
    const later = rows
      .filter((r) => r.name !== 'soon')
      .map((r) =>
        r.name === 'late' ? row(head('late', 'rrr')) : r.name === 'z-broken' ? row(head('z-broken', '.')) : r,
      );
    later.push(row(head('a-new', 'rrr')));
    expect(names(inPlace(later, held))).toEqual(['b-broken', 'z-broken', 'runs', 'red', 'late', 'off', 'a-new']);
    // the one repaired stays where the broken are read; those broken since come to them
    expect(names(inPlace(later, held).filter((r) => isOf('broken', r, held)))).toEqual([
      'b-broken',
      'z-broken',
      'late',
      'a-new',
    ]);
    expect(names(later.filter((r) => isOf('broken', r))).sort()).toEqual(['a-new', 'b-broken', 'late']);
  });

  it('is looked through by name, time and branch', () => {
    const r = row(head('mtr/asan', '', { branch: '11.4' }));
    for (const text of [undefined, 'ASAN', 'mtr 11.4', 'every day', '02:30', '30 2'])
      expect(matches(r, text)).toBe(true);
    expect(matches(r, 'mtr tsan')).toBe(false);
  });

  it('takes its address, what it does not know left out', () => {
    expect(validateCronsSearch({ show: 'broken', q: ' a ', cron: 'mtr/asan', x: '1' })).toEqual({
      show: 'broken',
      q: 'a',
      cron: 'mtr/asan',
    });
    expect(validateCronsSearch({ show: 'all', q: '' })).toEqual({});
    expect(validateCronsSearch({ show: ['files', 'here'] })).toEqual({ show: 'files' });
  });
});
