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
import type { HeadMissed, HeadView, RunCell } from '../api/types';
import { clockOrDay, headCounts, inPlace, sinceGreen } from './headList';
import { headWord, notStarted, standOf, streak, until } from './heads';
import { MIN_BAR, stripBars } from './strip';
import { isTrouble } from './kind';

const NOW = Date.parse('2026-12-01T12:00:00Z');

const run = (number: number, status: string, duration_s?: number): RunCell => ({
  id: number,
  number,
  status,
  duration_s,
});

function head(state: HeadView['state'], runs: RunCell[], extra: Partial<HeadView> = {}): HeadView {
  return {
    repo: 'o/r',
    repo_id: 1,
    kind: 'branch',
    name: 'main',
    branch: 'main',
    state,
    red_since: null,
    last_green: null,
    break: null,
    commit: null,
    failed_steps: [],
    failed_steps_total: 0,
    runs,
    ...extra,
  };
}

describe('stripBars', () => {
  it('scales heights to the longest run, with a floor', () => {
    const bars = stripBars([run(1, 'success', 600), run(2, 'failure', 300), run(3, 'success', 0)]);
    expect(bars.map((b) => b.h)).toEqual([1, MIN_BAR + (1 - MIN_BAR) / 2, MIN_BAR]);
    expect(bars.map((b) => b.kind)).toEqual(['ok', 'fail', 'ok']);
  });

  it('draws a run without a duration at full height', () => {
    expect(stripBars([run(1, 'success', 100), run(2, 'running')])[1]!.h).toBe(1);
  });

  it('keeps the newest runs when asked for fewer', () => {
    expect(stripBars([run(1, 'success'), run(2, 'success'), run(3, 'failure')], 2).map((b) => b.run.number)).toEqual([
      2, 3,
    ]);
  });
});

describe('streak and headWord', () => {
  it('counts the newest finished runs of one colour, passing over a running one', () => {
    expect(streak([run(1, 'failure'), run(2, 'success'), run(3, 'success'), run(4, 'running')])).toBe(2);
    expect(streak([run(1, 'success'), run(2, 'failure'), run(3, 'killed')])).toBe(1);
    expect(streak([])).toBe(0);
  });

  const ago = (min: number) => new Date(NOW - min * 60_000).toISOString();
  const broken = (confirmed: boolean): Partial<HeadView> => ({
    red_since: { id: 2, number: 2, finished_at: ago(6 * 60) },
    break: {
      owner: 'anna',
      confirmed,
      red_since: { id: 2, number: 2, commit: 'b', finished_at: ago(6 * 60) },
      last_green: { id: 1, number: 1, commit: 'a' },
      suspects: [],
      suspects_total: 1,
    },
  });
  const failed = [run(1, 'success'), run(2, 'failure'), run(3, 'failure')];

  it('names a red branch by the run it turned red at, and since when', () => {
    const h = head('red', failed, broken(true));
    expect(standOf(h, NOW)).toBe('red');
    expect(headWord(h, NOW)).toEqual({ text: 'Red since #2', sub: '6h ago · 2 runs', tone: 'fail' });
  });

  it('tells one red run apart, which may be a flake', () => {
    const h = head('red', failed.slice(0, 2), broken(false));
    expect(standOf(h, NOW)).toBe('once');
    expect(headWord(h, NOW)).toMatchObject({ text: 'Red once, #2', sub: 'not confirmed, may be a flake' });
    const unread = head('red', failed.slice(0, 2), { ...broken(false), break: null });
    expect(standOf(unread, NOW)).toBe('once');
    // it failed as a run before it
    expect(standOf(head('red', failed.slice(0, 2), broken(true)), NOW)).toBe('red');
  });

  it('is red once several runs failed, each in another way too', () => {
    const h = head('red', failed, broken(false));
    expect(standOf(h, NOW)).toBe('red');
    expect(headWord(h, NOW)).toMatchObject({ text: 'Red since #2', sub: '6h ago · 2 runs · not the same failure' });
    const unread = head('red', failed, { ...broken(false), break: null });
    expect(headWord(unread, NOW)).toMatchObject({ text: 'Red since #2', sub: '6h ago · 2 runs' });
  });

  it('a run canceled or declined before it started says nothing of the row', () => {
    for (const status of ['canceled', 'declined', 'skipped', 'killed']) {
      const green = head('green', [run(1, 'failure'), run(2, 'success'), run(3, 'success'), run(4, status)]);
      expect(headWord(green, NOW).sub).toBe('2 runs in a row');
      const once = head('red', [...failed.slice(0, 2), run(3, status)], broken(false));
      expect(headWord(once, NOW).text).toBe('Red once, #2');
      expect(notStarted(status)).toBe(status);
    }
    expect(['pending', 'blocked', 'created'].map(notStarted)).toEqual(['queued', 'queued', 'queued']);
  });

  it('tells a streak that fills the strip as longer, unless its first run is known', () => {
    const all = (status: string) => Array.from({ length: 30 }, (_, i) => run(i + 1, status));
    expect(headWord(head('green', all('success')), NOW).sub).toBe('30+ runs in a row');
    expect(headWord(head('green', all('success').slice(1)), NOW).sub).toBe('29 runs in a row');
    const since = (id: number) => ({ ...broken(true), red_since: { id, number: id, finished_at: ago(60) } });
    expect(headWord(head('red', all('failure'), since(-5)), NOW).sub).toBe('1h ago · 30+ runs');
    expect(headWord(head('red', all('failure'), since(1)), NOW).sub).toBe('1h ago · 30 runs');
  });

  it('a cron that did not start is told so, also when it is red', () => {
    const missed: HeadMissed = { at: ago(1), code: 'forge', text: '' };
    expect(standOf(head('red', failed, { ...broken(true), kind: 'cron', missed }), NOW)).toBe('missed');
  });

  it('the rail counts a red row while its next run runs', () => {
    expect(isTrouble(head('running', [...failed, run(4, 'running')], broken(true)))).toBe(true);
    expect(isTrouble(head('running', [run(1, 'success'), run(2, 'running')]))).toBe(false);
  });

  it('stays red while a newer run runs, is queued or waits', () => {
    const next = (status: string, extra = {}) =>
      headWord(head('running', [...failed, run(4, status)], { ...broken(true), ...extra }), NOW);
    expect(next('running')).toMatchObject({ text: 'Red since #2', sub: '6h ago · 2 runs · #4 runs' });
    expect(next('pending', { waiting_since: ago(1) }).sub).toBe('6h ago · 2 runs · #4 is queued');
    expect(next('pending', { waiting_since: ago(11) }).sub).toBe('6h ago · 2 runs · #4 waits for an agent, 11 min');
  });

  it('counts nights for a cron of once a day, else runs, and names a running run', () => {
    const cron = (schedule?: string) =>
      headWord(head('green', [run(1, 'success')], { kind: 'cron', schedule }), NOW).sub;
    for (const s of ['0 2 * * *', '0 30 2 * * *', '@daily', 'every day 02:00 UTC']) expect(cron(s)).toMatch(/^1 night/);
    for (const s of ['0 * * * *', '*/5 2 * * *', '30 0 * * 6', '@weekly', undefined]) expect(cron(s)).toMatch(/^1 run/);
    expect(headWord(head('running', [run(1, 'success'), run(2, 'running')]), NOW).text).toBe('Running #2');
    const queued = head('running', [run(2, 'pending')], { waiting_since: ago(1) });
    expect(headWord(queued, NOW)).toMatchObject({ text: 'Queued #2', sub: '' });
    expect(headWord(head('none', []), NOW).text).toBe('No runs yet');
  });

  it('tells of an agent waited for after ten minutes only', () => {
    const wait = (min: number) =>
      headWord(head('running', [run(1, 'success'), run(2, 'pending')], { waiting_since: ago(min) }), NOW);
    expect(wait(10).text).toBe('Queued #2');
    expect(wait(38)).toMatchObject({ text: 'Waits for an agent', tone: 'warn' });
    expect(wait(38).sub).toMatch(/^since \d\d:\d\d, 38 min · green before it$/);
    expect(wait(125).sub).toContain(', 2h 5m ·');
  });

  it('tells a run that no agent would help from one that waits for an agent', () => {
    const held = (status: string, h: Partial<HeadView> = {}) =>
      headWord(head('running', [run(1, 'success'), run(2, status)], h), NOW);
    expect(held('pending')).toMatchObject({
      text: 'Waiting to start',
      sub: 'green before it · 1 run',
      tone: 'run',
    });
    expect(held('blocked').text).toBe('Waiting for approval');
    const red = headWord(head('running', [...failed, run(9, 'pending')], broken(true)), NOW);
    expect(red.sub).toMatch(/· #9 waits to start$/);
  });

  it('tells why a cron did not start, and whether it is tried again', () => {
    const missed = (m: Partial<HeadMissed>) =>
      headWord(
        head('green', [run(1, 'success')], {
          kind: 'cron',
          missed: { at: ago(1), code: 'forge', text: 'the forge did not answer as it should', ...m },
        }),
        NOW,
      );
    expect(missed({ at: ago(19 * 60) }).text).toMatch(/^Did not start at \d\d:\d\d$/);
    expect(missed({ at: ago(3 * 24 * 60) }).text).toBe('Did not start 3d ago');
    expect(missed({}).sub).toBe('the forge did not answer · not tried again');
    expect(missed({ retry_at: ago(-9) }).sub).toMatch(/· next try at \d\d:\d\d$/);
    expect(missed({ code: 'late' }).sub).toBe('the server has not tried yet');
  });

  it('a cron that is off is off, whatever its last runs were', () => {
    const h = head('none', failed, { kind: 'cron', disabled: true });
    expect([standOf(h, NOW), isTrouble(h)]).toEqual(['off', false]);
  });

  it('counts the heads by how they stand, the worst first', () => {
    const heads = [
      head('green', []),
      head('green', []),
      head('running', []),
      head('red', failed, broken(true)),
      head('red', failed.slice(0, 2), broken(false)),
      head('none', [], { disabled: true }),
    ];
    expect(headCounts(heads, NOW).map((c) => c.text)).toEqual(['1 red', '1 red once', '2 green', '1 running', '1 off']);
    expect(headCounts([], NOW)).toEqual([{ text: '0 green', trouble: false }]);
  });

  it('tells what was pushed up to the first red run', () => {
    const b = broken(true).break!;
    expect(sinceGreen(b)).toBe('1 push may have broken it, after #1');
    expect(sinceGreen({ ...b, suspects_total: 0 })).toBe('no push is known between #1 and #2');
    expect(sinceGreen({ ...b, suspects_total: 4 })).toBe('4 pushes may have broken it, after #1');
    expect(sinceGreen({ ...b, red_since: { ...b.red_since, commit: 'a' } })).toBe('the same commit was green in #1');
    expect(sinceGreen({ ...b, last_green: null })).toBe('no green run is known');
  });
});

it('inPlace keeps the rows where they were while one is open, new ones after them', () => {
  const rows = (held: boolean) => inPlace(['c', 'a', 'n', 'b'], ['a', 'b', 'c'], (x) => x, held).join('');
  expect(rows(true)).toBe('abcn');
  expect(rows(false)).toBe('canb');
});

it('clockOrDay names the day of a time that is not of the next hours', () => {
  expect(clockOrDay('2026-12-02T07:00:00Z', NOW)).toMatch(/^\d\d:\d\d$/);
  expect(clockOrDay('2026-12-06T12:00:00Z', NOW)).toMatch(/^Dec \d, \d\d:\d\d$/);
});

describe('until', () => {
  const now = Date.parse('2026-12-01T12:00:00Z');
  it('says how long until a time', () => {
    expect(until('2026-12-01T12:30:00Z', now)).toBe('in 30m');
    expect(until('2026-12-01T20:50:00Z', now)).toBe('in 8h 50m');
    expect(until('2026-12-01T11:00:00Z', now)).toBe('now');
  });
});
