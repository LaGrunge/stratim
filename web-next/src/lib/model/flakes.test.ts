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
  briefLines,
  cellOf,
  chance,
  failuresSaid,
  gapSaid,
  lead,
  listed,
  lost,
  nothing,
  pair,
  percent,
  reachSaid,
  readFlakes,
  readStep,
  runSaid,
  toldFrom,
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
});

describe('the facts of the week', () => {
  const said = (week: FlakesWeek) => {
    const { value, rest = '', more = '' } = chance({ week });
    return [value, rest, more].filter(Boolean).join(' ');
  };
  it('the forecast is out of the pipelines whose code is known', () => {
    expect(said({ pipelines: 90, pipelines_known: 40, pipelines_hit: 8 })).toBe('1 in 5 pipelines hits a flake');
    expect(said({ pipelines: 9, pipelines_known: 9, pipelines_hit: 8 })).toBe('8 of 9 pipelines hit a flake');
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
});

describe('toldFrom', () => {
  it('leaves out the weeks not counted, and those whose code is not known', () => {
    expect(toldFrom(read())).toBe(0);
    expect(toldFrom(read('days'))).toBe(25);
    expect(toldFrom(read('part'))).toBe(14);
    expect(toldFrom(read('unknown'))).toBe(28);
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
  it('a day not counted is not one without runs', () => {
    expect(cell({}, 1)).toMatchObject({ look: 'open', words: 'not counted in full' });
    expect(cell({ runs: 2, flakes: 1 }, 1)).toMatchObject({
      look: 'f1',
      words: '1 flake in 2 runs; not counted in full',
    });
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
});

describe('what the page says of its gaps', () => {
  it('nothing when all is counted', () => {
    expect(gapSaid(read())).toBeUndefined();
    expect(gapSaid(read('month', 28))).toBeUndefined();
  });
  it('up to where it is counted, and whether there is more to come', () => {
    expect(gapSaid(read('days'))).toBe(
      'Every workflow since Dec 20 is counted. The days before, back to Nov 25, are still being counted: there may be more flakes than are shown.',
    );
    expect(gapSaid(read('month', 84))).toBe('Every workflow since Nov 25 is counted. The days before are not counted.');
    expect(gapSaid(read('none'))).toMatch(/^No day is counted in full yet\./);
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
    const f = { failed: { step_id: 5 }, passed: { step_id: 9 } };
    expect(pair(f).map((r) => r.kind)).toEqual(['fail', 'ok']);
    expect(pair({ ...f, passed: { step_id: 2 } }).map((r) => r.kind)).toEqual(['ok', 'fail']);
    expect(pair({ failed: { step_id: 5 } })).toHaveLength(1);
  });
  it('which run it was, and when', () => {
    expect([runSaid({ run: 2, runs: 3 }), runSaid({ run: 1, runs: 1 }), runSaid({})]).toEqual([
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
