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
import { flakesReport, flakyStep, type FlakesMode } from '../../../fixtures/flakes';
import { REPO } from '../../../fixtures/data';
import { STR_REPO } from '../../../fixtures/history';
import type { FlakesReport, FlakesWeek } from '../api/generated';
import {
  dayGap,
  failureOf,
  failuresStamp,
  noFailure,
  noFlake,
  briefLines,
  cellOf,
  chance,
  failuresSaid,
  gapSaid,
  lead,
  listed,
  lost,
  nothing,
  percent,
  rangeSaid,
  reachSaid,
  readFlakes,
  readStep,
  weekFact,
  when,
} from './flakes';

const NOW = Date.parse('2026-12-22T09:00:00Z');
const answer = (mode: FlakesMode = 'whole', days = 28) =>
  flakesReport(new Set([REPO, STR_REPO]), '', days, false, mode, NOW);
const read = (mode?: FlakesMode, days?: number) => readFlakes(answer(mode, days));
/** The answer with other numbers of the last week. */
const weekOf = (week: FlakesWeek, before: FlakesWeek = {}) => {
  const r: FlakesReport = answer();
  r.weeks!.splice(-2, 2, before, week);
  return readFlakes(r);
};

/** Ten days counted: the three before the last week with other pipelines. */
const partly = (ran: { all?: number; known: number }) => {
  const r = answer('week');
  for (const d of [18, 19, 20]) {
    if (ran.all !== undefined) r.total!.pipelines_day![d] = ran.all;
    r.total!.pipelines_known_day![d] = ran.known;
  }
  return r;
};

describe('readFlakes', () => {
  it('names a step by the values of its matrix too', () => {
    const [s] = readFlakes({ steps: [{ workflow: 'test', matrix: { OS: 'arm', DB: 'maria' }, name: 'lint' }] }).steps;
    expect(s!.workflow).toBe('test (DB=maria, OS=arm)');
  });
  it('an empty answer reads as nothing counted, not as no flakes', () => {
    const f = readFlakes({ from: '2026-11-25', to: '2026-12-22' });
    expect(f.counted).toBe(28);
    expect(lead(f).value).toBe('–');
  });
});

describe('lead', () => {
  it('compares two whole weeks', () => {
    expect(lead(weekOf({ flakes: 11 }, { flakes: 17 }))).toEqual({
      value: '11',
      title: 'flakes in 7 days',
      before: '17 the week before',
      change: { text: '−35%', tone: 'ok' },
    });
    expect(lead(weekOf({ flakes: 3 }, { flakes: 2 })).change).toEqual({ text: '+50%', tone: 'bad' });
    expect(lead(weekOf({ flakes: 1 }, { flakes: 1 }))).toMatchObject({ title: 'flake in 7 days', change: undefined });
    // nothing is no part of anything
    expect(lead(weekOf({ flakes: 3 }, { flakes: 0 }))).toMatchObject({
      before: '0 the week before',
      change: undefined,
    });
  });
  it('a week not counted in full is told as its days, and compared with nothing', () => {
    expect(lead(read('days'))).toMatchObject({ value: '6', title: 'flakes in the 3 days counted so far' });
    expect(lead(read('none'))).toMatchObject({ value: '–', before: 'not counted in full yet' });
    const l = lead(weekOf({ flakes: 4 }, { flakes: null }));
    expect(l.before).toBe('the week before is not counted in full');
    expect(l.change).toBeUndefined();
  });
  it('no flakes on code not known are not none', () => {
    const none = { flakes: 0, pipelines: 9, pipelines_known: 0 };
    expect(lead(weekOf(none)).value).toBe('–');
    expect(lead(weekOf({ flakes: 4 }, none))).toEqual({
      value: '4',
      title: 'flakes in 7 days',
      before: 'the code of the week before is not known',
    });
  });
  it('weeks of which not the same share is known are told, not compared', () => {
    const week = (flakes: number, known: number) => ({ flakes, pipelines: 100, pipelines_known: known });
    expect(lead(weekOf(week(11, 100), week(4, 40)))).toMatchObject({
      before: '4 the week before, when less of the code was known',
    });
    expect(lead(weekOf(week(11, 100), week(4, 40))).change).toBeUndefined();
    expect(lead(weekOf(week(4, 40), week(11, 100))).before).toContain('when more of the code was known');
    expect(lead(weekOf(week(4, 95), week(8, 100))).change?.text).toBe('−50%');
  });
  it('the shares are held against each other, not by their distance', () => {
    const week = (known: number, flakes = 4) => ({ flakes, pipelines: 100, pipelines_known: known });
    const said = (now: number, was: number) => lead(weekOf(week(now), week(was, 8)));
    // a fifth less is near enough, a bit more is not
    expect(said(80, 100).change?.text).toBe('−50%');
    expect(said(79, 100)).toMatchObject({ before: expect.stringContaining('when more of') });
    expect(said(100, 79)).toMatchObject({ before: expect.stringContaining('when less of') });
    expect(said(8, 10).change?.text).toBe('−50%');
    // two points apart, and five times as much
    expect(said(10, 2).change).toBeUndefined();
  });
  it('a week in which no pipeline ran is not one without flakes', () => {
    const idle = { flakes: 0, pipelines: 0, pipelines_known: 0 };
    expect(lead(weekOf({ flakes: 4, pipelines: 10, pipelines_known: 5 }, idle))).toEqual({
      value: '4',
      title: 'flakes in 7 days',
      before: 'no pipeline ran the week before',
    });
    expect(lead(weekOf(idle, { flakes: 9, pipelines: 10, pipelines_known: 10 }))).toEqual({
      value: '–',
      title: 'flakes in 7 days',
      before: 'no pipeline ran',
    });
  });
  it('nor are the days counted so far, when their code is not known', () => {
    const of = (all: number, known: number) => {
      const r = answer('days');
      r.total!.flakes_day = r.total!.flakes_day!.map((n) => n && 0);
      r.total!.pipelines_day!.fill(all, 25);
      r.total!.pipelines_known_day!.fill(known, 25);
      return lead(readFlakes(r));
    };
    const title = 'flakes in the 3 days counted so far';
    expect(of(6, 0)).toEqual({ value: '–', title, before: 'the code that ran is not known' });
    expect(of(0, 0)).toEqual({ value: '–', title, before: 'no pipeline ran' });
    expect(of(6, 1)).toMatchObject({ value: '0', title });
  });
});

describe('the facts of the week', () => {
  const said = (week: FlakesWeek) => {
    const { value, rest = '', more = '' } = chance({ week });
    return [value, rest, more].filter(Boolean).join(' ');
  };
  it('the forecast is out of the pipelines whose code is known', () => {
    expect(said({ pipelines: 90, pipelines_known: 40, pipelines_hit: 8 })).toBe('1 in 5 pipelines hits a flake');
    expect(said({ pipelines: 9, pipelines_known: 9, pipelines_hit: 8 })).toBe('8 of 9 pipelines hit a flake');
    // one in a whole number only where that is near
    expect(said({ pipelines: 50, pipelines_known: 50, pipelines_hit: 33 })).toBe('33 of 50 pipelines hit a flake');
    expect(said({ pipelines: 50, pipelines_known: 50, pipelines_hit: 21 })).toBe('21 of 50 pipelines hit a flake');
    expect(said({ pipelines: 50, pipelines_known: 50, pipelines_hit: 20 })).toBe('1 in 3 pipelines hits a flake');
    expect(said({ pipelines: 9, pipelines_known: 1, pipelines_hit: 0 })).toBe('none of 1 pipeline hit a flake');
  });
  it('tells what is not counted, not known and not there apart', () => {
    expect(said({ pipelines: null, pipelines_known: null, pipelines_hit: null })).toBe('– not counted in full yet');
    expect(said({ pipelines: 9, pipelines_known: 0, pipelines_hit: 0 })).toBe('– the code of no pipeline is known');
    expect(said({ pipelines: 0, pipelines_known: 0, pipelines_hit: 0 })).toBe('– no pipeline ran');
  });
  it('the time lost and the pull requests, with those before when known', () => {
    const f = { week: { lost_s: 3 * 3600, pulls_hit: 2 }, before: { lost_s: 0, pulls_hit: null } };
    expect(weekFact(f, 'lost_s')).toEqual({ value: '3h 00m', rest: '0m before' });
    expect(weekFact(f, 'pulls_hit')).toEqual({ value: '2', rest: undefined });
    expect(weekFact({ week: {}, before: {} }, 'lost_s').value).toBe('–');
  });
  it('nothing lost on code not known is not nothing', () => {
    const none = { lost_s: 0, pulls_hit: 0, pipelines: 9, pipelines_known: 0 };
    const some = { lost_s: 60, pulls_hit: 1, pipelines: 9, pipelines_known: 9 };
    for (const key of ['lost_s', 'pulls_hit'] as const) {
      expect(weekFact({ week: none, before: some }, key)).toEqual({
        value: '–',
        rest: 'the code that ran is not known',
      });
      expect(weekFact({ week: some, before: none }, key).rest).toBeUndefined();
    }
  });
  it('the week before is told only where the flakes are compared too', () => {
    const week = (all: number, known: number) => ({ lost_s: 60, pulls_hit: 1, pipelines: all, pipelines_known: known });
    for (const key of ['lost_s', 'pulls_hit'] as const) {
      const rest = (now: FlakesWeek, before: FlakesWeek) => weekFact({ week: now, before }, key).rest;
      expect(rest(week(100, 90), week(100, 80))).toMatch(/ before$/);
      expect(rest(week(100, 90), week(100, 40))).toBeUndefined();
      expect(rest(week(9, 9), week(0, 0))).toBeUndefined();
      expect(rest(week(0, 0), week(9, 9))).toBe('no pipeline ran');
    }
  });
});

describe('dayGap', () => {
  /** The days of no numbers, as runs of the reason: c not counted, u not known. */
  const gaps = (mode: FlakesMode) => {
    const f = read(mode);
    return f.dates.map((_, d) => ({ n: '.', 'not counted in full': 'c' })[dayGap(f, d)?.words ?? 'n'] ?? 'u').join('');
  };
  it('of a week counted in part only the days whose code is not known are told so', () => {
    const f = readFlakes(partly({ known: 0 }));
    expect([17, 18, 20, 21].map((d) => dayGap(f, d)?.words)).toEqual([
      'not counted in full',
      'the code that ran is not known',
      'the code that ran is not known',
      undefined,
    ]);
  });
  it('a day no pipeline ran is no gap in what is known', () => {
    expect(dayGap(readFlakes(partly({ all: 0, known: 0 })), 19)).toEqual({ words: 'no pipeline ran', idle: true });
  });
  it('tells the days not counted, and each week whose code is not known, wherever it is', () => {
    expect(gaps('whole')).toBe('.'.repeat(28));
    expect(gaps('days')).toBe('c'.repeat(25) + '...');
    expect(gaps('part')).toBe('u'.repeat(14) + '.'.repeat(14));
    expect(gaps('late')).toBe('.'.repeat(21) + 'u'.repeat(7));
    expect(gaps('middle')).toBe('.'.repeat(14) + 'u'.repeat(7) + '.'.repeat(7));
    expect(gaps('unknown')).toBe('u'.repeat(28));
  });
});

describe('cellOf', () => {
  const step = read().steps[0]!;
  const cell = (d: { runs?: number; flakes?: number; real?: number; unknown?: number }, counted = 0) =>
    cellOf(
      {
        ...step,
        days: { runs: [d.runs ?? 0], flakes: [d.flakes ?? 0], real: [d.real ?? 0], unknown: [d.unknown ?? 0] },
      },
      0,
      counted,
    );
  it('tells flakes, runs, code not known and no run apart', () => {
    expect(cell({ runs: 5, flakes: 1 })).toMatchObject({ look: 'f1', words: '1 flake in 5 runs' });
    expect(cell({ runs: 9, flakes: 7, real: 1 })).toMatchObject({
      look: 'f3',
      words: '7 flakes, 1 real failure in 9 runs',
    });
    expect(cell({ runs: 1 })).toMatchObject({ look: 'ran', words: '0 flakes in 1 run' });
    expect(cell({ unknown: 3 })).toMatchObject({ look: 'unknown', words: '3 runs on code not known' });
    expect(cell({})).toMatchObject({ look: 'none', words: 'did not run' });
  });
  it('the server tells null of a day not counted: no number of it is drawn', () => {
    const [s] = read('days').steps;
    const r = answer('days');
    expect(r.steps![0]!.flakes_day!.slice(0, 25)).toEqual(Array(25).fill(null));
    expect(cellOf(s!, 24, 25)).toEqual({ look: 'open', flakes: 0, real: 0, words: 'not counted in full' });
  });
  it('a day not counted is not one without runs', () => {
    expect(cell({}, 1)).toMatchObject({ look: 'open', words: 'not counted in full' });
  });
});

describe('nothing', () => {
  const kind = (mode: FlakesMode) => nothing(read(mode))?.kind;
  it('tells why no step is listed', () => {
    expect(kind('whole')).toBeUndefined();
    expect(kind('none')).toBe('counting');
    expect(kind('empty')).toBe('idle');
    expect(kind('unknown')).toBe('unknown');
    expect(kind('once')).toBe('once');
    expect(kind('quiet')).toBe('none');
  });
  it('says when some of the days are still to come, and when some of the code is not known', () => {
    const f = { ...read('quiet'), counting: true, counted: 21, workflowRunsKnown: 1000 };
    expect(nothing(f)?.text).toMatch(/of 1008 workflow runs is not known.*still being counted/);
  });
  it('says what the filters leave out', () => {
    for (const mode of ['none', 'empty', 'unknown', 'once', 'quiet'] as const) {
      expect(nothing(read(mode))?.text).toContain('Pipelines started by hand are left out.');
      const t = nothing(read(mode), { manual: true, workflow: 'web' })?.text;
      expect(t).not.toContain('by hand');
      expect(t).toContain('Only the workflow web is looked at.');
    }
    expect(nothing(read('empty'), { workflow: 'web' })?.title).toBe('No run of web ended in these 28 days');
  });
});

describe('noFailure', () => {
  const r = readStep(flakyStep(1, 28, false, 'days', NOW)!);
  it('that a step did not fail is told only of a day that is counted', () => {
    expect(noFailure(r, '2026-12-22')).toBe('It did not fail on that day.');
    expect(noFailure(r, '2026-12-19')).toBe(
      'Dec 19 is not counted in full yet, so whether the step failed then is not known.',
    );
    expect(noFailure(r, '2026-10-01')).toBe('Oct 1 is not one of these 28 days: its failures are not told here.');
    expect(noFailure(r)).toBe('It did not fail in the 3 days counted so far.');
  });
  it('one that did not run is told as such, and pipelines missed leave it open', () => {
    const none = { ...r.step, days: { ...r.step.days, runs: Array(28).fill(0), unknown: Array(28).fill(0) } };
    expect(noFailure({ ...r, step: none }, '2026-12-22')).toBe('It did not run on that day.');
    const missed = '3 pipelines of the days counted are not in the numbers.';
    expect(noFailure({ ...r, missed: 3 }, '2026-12-22')).toBe(`No failure of it is known on that day: ${missed}`);
    expect(noFailure({ ...r, missed: 3 })).toBe(`No failure of it is known in the 3 days counted so far: ${missed}`);
    expect(noFailure({ ...r, missed: 3, step: none }, '2026-12-22')).toBe(
      `No run of it is known on that day: ${missed}`,
    );
  });
});

describe('noFlake', () => {
  const r = readStep(flakyStep(14, 28, false, 'whole', NOW)!);
  const of = (runs: number, unknownRuns: number) => noFlake({ ...r, step: { ...r.step, runs, unknownRuns } });
  it('is not told of runs whose code is not known', () => {
    expect(of(92, 0)).toBe('No flake of it was seen in these 28 days.');
    expect(of(90, 2)).toMatch(/^No flake .* The code of 2 runs is not known: no flake is told in those\.$/);
    expect(of(0, 92)).toBe('Whether it flaked in these 28 days is not known: nor is the code of any of its 92 runs.');
    expect(of(0, 1)).toContain('nor is the code of its one run.');
  });
});

describe('failuresStamp', () => {
  it('changes with what the list of failures would tell', () => {
    const stamp = (mode: FlakesMode, days = 84) => failuresStamp(readStep(flakyStep(1, days, false, mode, NOW)!));
    expect(stamp('whole')).toBe(stamp('whole'));
    expect(stamp('month')).not.toBe(stamp('whole'));
  });
  it('and with each number of it alone, the days counted being the same', () => {
    const r = readStep(flakyStep(1, 28, false, 'whole', NOW)!);
    const before = failuresStamp(r);
    for (const change of [
      { flakes: r.step.flakes + 1 },
      { real: r.step.real + 1 },
      { unknownFailures: 1 },
      { lastAt: '2026-12-22T08:59:00Z' },
    ])
      expect(failuresStamp({ ...r, step: { ...r.step, ...change } }), Object.keys(change)[0]).not.toBe(before);
    expect(failuresStamp({ ...r, since: '2026-12-01' })).not.toBe(before);
  });
});

describe('what the page says of its gaps', () => {
  it('nothing when all is counted', () => {
    expect(gapSaid(read())).toBeUndefined();
    expect(gapSaid(read('month', 28))).toBeUndefined();
  });
  it('up to where it is counted, and whether there is more to come', () => {
    expect(gapSaid(read('days'))).toBe(
      'Every day since Dec 20 is counted. The days before, back to Nov 25, are still being counted: there may be more flakes than are shown.',
    );
    expect(gapSaid(read('month', 84))).toBe('Every day since Nov 25 is counted. The days before are not counted.');
    expect(gapSaid(read('none'))).toMatch(/^No day is counted in full yet\./);
  });
  it('and the pipelines that are not in the numbers', () => {
    expect(gapSaid(read('missed'))).toBe(
      '3 pipelines of the days counted are not in the numbers: there may be more flakes than are shown.',
    );
    expect(rangeSaid({ ...read('days'), missed: 1 })).toMatch(
      /are still being counted\. 1 pipeline of the days counted is not in the numbers: there may be more/,
    );
    expect(nothing({ ...read('quiet'), missed: 3 })?.text).toContain('3 pipelines of the days counted are not');
  });
  it('and when much of the code is not known; a little is said under the list only', () => {
    expect(gapSaid(read('part'))).toBe(
      'The code of 504 of 1008 workflow runs is not known: no flake is told in those.',
    );
    const f = { ...read(), workflowRunsKnown: 1000 };
    expect(gapSaid(f)).toBeUndefined();
    expect(reachSaid(f)).toMatch(
      /^A flake shows only on code that ran more than once: 52 of 168 commits did\. The code of 8 /,
    );
  });
});

describe('words', () => {
  it('a part of the runs is never none when there is one', () => {
    expect([percent(9, 104), percent(1, 10), percent(1, 9000), percent(0, 5), percent(0, 0)]).toEqual([
      '8.7%',
      '10%',
      '<0.1%',
      '0.0%',
      '–',
    ]);
  });
  it('the time lost has no seconds', () => {
    expect([lost(0), lost(20), lost(360), lost(3599), lost(21_900)]).toEqual(['0m', '<1m', '6m', '1h 00m', '6h 05m']);
  });
  it('the failures of a step', () => {
    expect(failuresSaid({ flakes: 1, real: 2, unknownFailures: 0 })).toBe('1 flake and 2 real failures');
    expect(failuresSaid({ flakes: 0, real: 1, unknownFailures: 3 })).toBe(
      '0 flakes, 1 real failure and 3 on code not known',
    );
  });
  it('the runs of a flake in the order they came', () => {
    const f = { failed: { step_id: 5 }, failed_at: '2026-12-22T09:00:00Z', passed: { step_id: 2 } };
    // by time: a step restarted late has a greater id, whichever ended first
    expect(failureOf({ ...f, passed_at: '2026-12-22T09:30:00Z' }).runs.map((r) => r.kind)).toEqual(['fail', 'ok']);
    expect(failureOf({ ...f, passed_at: '2026-12-22T08:59:59Z' }).runs.map((r) => r.kind)).toEqual(['ok', 'fail']);
    expect(failureOf(f).runs.map((r) => r.kind)).toEqual(['fail', 'ok']);
    expect(failureOf({ failed: { step_id: 5 } }).runs).toHaveLength(1);
  });
  it('which run it was, and when', () => {
    expect([failureOf({ run: 2, runs: 3 }).nth, failureOf({ run: 1, runs: 1 }).nth, failureOf({}).nth]).toEqual([
      'run 2 of 3',
      '1 run',
      'code not known',
    ]);
    expect(when('2026-12-01T21:17:52Z')).toEqual(['Dec 1', '21:17']);
    expect(when(undefined)).toEqual(['', '']);
  });
});

describe('listed', () => {
  const { steps } = read();
  it('by flakes as the server has them, or by the time lost, and by name', () => {
    expect(listed(steps, undefined, false).map((s) => s.id)).toEqual(steps.map((s) => s.id));
    const byLost = listed(steps, undefined, true).map((s) => s.lost);
    expect(byLost).toEqual([...byLost].sort((a, b) => b - a));
    expect(listed(steps, ' AUTOpilot', false).map((s) => s.name)).toEqual(['mtr: columnstore/autopilot']);
  });
});

describe('readStep', () => {
  it('takes the kind off a signature, but only that of its cause', () => {
    const r = readStep(flakyStep(1, 28, false, 'whole', NOW)!);
    expect(r.causes[0]!.signature).toMatch(/^autopilot/);
    const [c] = readStep({ causes: [{ signature: 'error: x', example: { cause: { kind: 'panic' } } }] }).causes;
    expect(c!.signature).toBe('error: x');
  });
});

describe('briefLines', () => {
  it('a head or a quote in a fence is a line of a log', () => {
    const text = ['# Head', '> quote', '````', '# not a head', '```', '````', 'end'].join('\n');
    const lines = briefLines(text);
    expect(lines.map((l) => l.look)).toEqual(['head', 'quote', 'fence', undefined, undefined, 'fence', undefined]);
    expect(lines.map((l) => l.text).join('\n')).toBe(text);
  });
});
