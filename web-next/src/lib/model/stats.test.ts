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

import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import type { StatsReport } from '../api/generated';
import {
  activeRepos,
  answer,
  BOUNDS,
  daysSaid,
  gapWords,
  more,
  readStats,
  readSteps,
  redRuns,
  redWords,
  slowedWords,
  slower,
  supersededWords,
  verdictWords,
} from './stats';
import { lastWeeks, weeksOf } from './weeks';

const H = 3600;
/** 14 days up to Dec 21: a h an ordinary day of the week before, b h of the last. */
const twoWeeks = (a: number, b: number) => [...Array<number>(7).fill(a), ...Array<number>(7).fill(b)];
const nulls = (n: number) => Array<null>(n).fill(null);

const report = (extra: Partial<StatsReport> = {}): StatsReport => ({
  from: '2026-12-08',
  to: '2026-12-21',
  counted_since: '2026-11-01',
  counting: false,
  history_from: '2026-11-01',
  total: { agent_s: twoWeeks(20 * H, 24 * H), superseded_s: twoWeeks(0, H), pipelines: twoWeeks(10, 10) },
  workflows: [],
  events: [],
  archs: [],
  repos: [],
  pulls: [],
  ...extra,
});

const read = (extra: Partial<StatsReport> = {}) => readStats(report(extra));
const said = (extra: Partial<StatsReport> = {}) => answer(read(extra));

describe('how much more', () => {
  it('tells the week before, the runs and the cost of one', () => {
    expect(said()).toEqual({
      value: '168',
      unit: 'h',
      title: 'of agent time in 7 days, 20% more than the week before',
      pipelines: { now: 70, before: 70 },
      each: { now: '2h 24m', before: '2h 00m', said: { text: '20% more', tone: 'bad' } },
    });
  });

  it('less is better only for the cost of a run; the sum has no tone', () => {
    const a = said({
      total: { agent_s: twoWeeks(20 * H, 10 * H), superseded_s: twoWeeks(0, 0), pipelines: twoWeeks(10, 10) },
    });
    expect(a.title).toBe('of agent time in 7 days, 50% less than the week before');
    expect(a.each?.said).toEqual({ text: '50% less', tone: 'ok' });
    expect(more(2, 1)).toEqual({ text: '100% more' });
  });

  it('never 100% less while something is left', () => {
    expect(more(1, 1000)?.text).toBe('99% less');
    expect(more(0, 1000)?.text).toBe('none now');
  });

  it('under 3% is no change', () => {
    const a = said({
      total: { agent_s: twoWeeks(100 * H, 102 * H), superseded_s: twoWeeks(0, 0), pipelines: twoWeeks(10, 10) },
    });
    expect(a.title).toBe('of agent time in 7 days, about as much as the week before');
    expect(a.each?.said).toBeUndefined();
  });

  it('a week without a run on either side has no percent', () => {
    const none = { superseded_s: twoWeeks(0, 0) };
    const first = said({ total: { ...none, agent_s: twoWeeks(0, H), pipelines: twoWeeks(0, 1) } });
    expect(first.title).toBe('of agent time in 7 days, none in the week before');
    expect(first.each).toEqual({ now: '1h 00m' });
    const last = said({ total: { ...none, agent_s: twoWeeks(H, 0), pipelines: twoWeeks(1, 0) } });
    expect(last).toMatchObject({ value: '0', unit: 'm', title: 'of agent time in 7 days, 7.0h in the week before' });
    expect(last.each).toBeUndefined();
    expect([more(0, 0), more(1, 0), more(0, 1)].map((x) => x?.text)).toEqual(['no change', 'none before', 'none now']);
  });
});

describe('days not counted in full', () => {
  it('a part of the week before is not compared with', () => {
    const s = read({ counted_since: '2026-12-10' });
    expect(s.counted).toBe(2);
    expect(answer(s)).toEqual({
      value: '168',
      unit: 'h',
      title: 'of agent time in 7 days',
      pipelines: { now: 70 },
      each: { now: '2h 24m' },
    });
    expect(lastWeeks(s.total.agent, s.counted)).toEqual([168 * H, null]);
    expect(weeksOf(s.total.agent, s.counted)).toEqual([
      { first: 0, days: 5, sum: 100 * H },
      { first: 7, days: 7, sum: 168 * H },
    ]);
  });

  it('a part of the last week is told as its days, not as a week', () => {
    const a = said({ counted_since: '2026-12-19', counting: true });
    expect(a).toMatchObject({
      value: '72',
      title: 'of agent time in the 3 days counted so far',
      pipelines: { now: 30 },
    });
    expect(said({ counted_since: '2026-12-21' }).title).toBe('of agent time in the 1 day counted');
  });

  it('nor are the medians and the measures of such weeks told', () => {
    const repo = {
      repo_id: 1,
      repo: 'o/r',
      verdict: {
        p50_s: 100,
        p50_prev_s: 50,
        p50_day_s: Array<number>(14).fill(9),
        p90_s: 120,
        max_s: 130,
        week_runs: 4,
      },
      red: { count: 1, of: 4, prev_count: 1, prev_of: 2 },
      weeks: [
        { from: '2026-12-08', agent_s: 2, runs: 2, superseded_s: 1, superseded_runs: 1 },
        { from: '2026-12-15', agent_s: 4, runs: 4, superseded_s: 1, superseded_runs: 1 },
      ],
    };
    const of = (since: string | undefined) => read({ counted_since: since, repos: [repo] }).repos[0]!;
    const whole = of('2026-12-08');
    expect(whole.verdict).toMatchObject({ now: 100, before: 50 });
    expect([whole.red.before, whole.superseded[0]?.s]).toEqual([[1, 2], 1]);
    const week = of('2026-12-09');
    expect(week.verdict).toMatchObject({ now: 100, before: null, p90: 120 });
    expect(week.verdict.days.slice(0, 2)).toEqual([null, 9]);
    expect([week.red.now, week.red.before]).toEqual([[1, 4], null]);
    expect(week.superseded).toEqual([null, { s: 1, of: 4, runs: 1, ofRuns: 4 }]);
    const days = of('2026-12-16');
    expect(days.verdict).toMatchObject({ now: null, before: null, p90: null, max: null });
    expect([days.red.now, days.superseded.at(-1)]).toEqual([null, null]);
    expect(of(undefined).verdict.days.every((d) => d === null)).toBe(true);
  });

  it('the nulls of the server are weeks not counted, not zeros', () => {
    const none = { agent_s: null, runs: null, superseded_s: null, superseded_runs: null };
    const [r] = read({
      repos: [
        { red: { count: 0, of: 3, prev_count: null, prev_of: null }, weeks: [none, { ...none, agent_s: 0, runs: 0 }] },
      ],
    }).repos;
    expect(r!.superseded).toEqual([null, { s: 0, of: 0, runs: 0, ofRuns: 0 }]);
    expect(r!.red).toEqual({ now: [0, 3], before: null });
  });

  it('is said once on top, with the reason', () => {
    const gap = (since: string, counting: boolean) =>
      gapWords(read({ counted_since: since, counting, history_from: '2026-11-24' }));
    expect(gap('2026-12-08', true)).toBeUndefined();
    expect(gap('2026-12-10', true)).toMatch(
      /^Every pipeline since Dec 10 is counted, those back to Nov 24 are still being counted\. /,
    );
    expect(gap('2026-12-10', false)).toMatch(/^Every pipeline since Dec 10 is counted, none from before\. /);
  });

  it('no day counted yet', () => {
    const s = read({ counted_since: undefined, counting: true });
    expect(s.counted).toBe(14);
    expect(answer(s)).toMatchObject({ value: '0', title: 'of agent time in the 0 days counted so far' });
    // the server tells the day after the last one while it begins
    expect(read({ counted_since: '2026-12-22' }).counted).toBe(14);
  });
});

describe('what slowed', () => {
  const slowed = { repo_id: 1, workflow: 'rocky9', p50_s: 2712, p50_prev_s: 2469 };

  it('names the step that slowed, else the workflow', () => {
    expect(slowedWords(read())).toBeUndefined();
    expect(slowedWords(read({ slowed_most: slowed }))).toEqual({ workflow: 'rocky9', now: '45m', before: '41m' });
    expect(
      slowedWords(read({ slowed_most: { ...slowed, step: 'mtr', step_p50_s: 671, step_p50_prev_s: 407 } })),
    ).toEqual({ workflow: 'rocky9', step: 'mtr', now: '11m', before: '6m 47s' });
  });

  it('a step that took no time before is told, not left out', () => {
    const s = read({ slowed_most: { ...slowed, step: 'fetch', step_p50_s: 90, step_p50_prev_s: 0 } });
    expect(slowedWords(s)).toEqual({ workflow: 'rocky9', step: 'fetch', now: '1m 30s', before: '0s' });
    expect(slower(90, 0)?.text).toBe('1m 30s slower');
  });

  it('two times that read the same are told with their seconds', () => {
    const words = (now: number, before: number) => {
      const w = slowedWords(read({ slowed_most: { ...slowed, p50_s: now, p50_prev_s: before } }))!;
      return [w.now, w.before];
    };
    expect(words(685, 635)).toEqual(['11m 25s', '10m 35s']);
    expect(words(685, 640)).toEqual(['11m 25s', '10m 40s']);
    expect(words(685, 620)).toEqual(['11m', '10m']);
    // one pipeline costs 685 s, was 635: 8% more
    const total = { superseded_s: twoWeeks(0, 0), pipelines: twoWeeks(1, 1) };
    const cost = (now: number, before: number) => said({ total: { ...total, agent_s: twoWeeks(before, now) } }).each;
    expect(cost(685, 635)).toMatchObject({ now: '11m 25s', before: '10m 35s', said: { text: '8% more' } });
    expect(cost(680, 670)).toEqual({ now: '11m', before: '11m' });
  });

  it('slower and faster from 5% and 10 seconds on', () => {
    expect(slower(2712, 2469)).toEqual({ text: '4m slower', tone: 'bad' });
    expect(slower(2100, 2300)).toEqual({ text: '3m faster', tone: 'ok' });
    expect(slower(95, 60)).toEqual({ text: '35s slower', tone: 'bad' });
    expect(slower(60, 51)?.text).toBe('no change'); // 9 s
    expect(slower(1040, 1000)?.text).toBe('no change'); // 4%
    expect(slower(1050, 1000)?.text).toBe('50s slower'); // 5% exactly
    expect(slower(7200, 3600)?.text).toBe('1h 00m slower');
    expect(slower(5, null)).toBeUndefined();
    expect(slower(null, 5)).toBeUndefined();
  });
});

describe('the measures', () => {
  it('red runs, of those before', () => {
    expect(redWords({ now: [2, 10], before: [2, 9] })).toEqual({
      now: '2 of 10',
      before: { text: 'was 2 of 9', tone: undefined },
    });
    expect(redWords({ now: [0, 10], before: [2, 8] }).before?.tone).toBe('ok');
    expect(redWords({ now: [5, 10], before: [2, 10] }).before?.tone).toBe('bad');
    expect(redWords({ now: [0, 0], before: [0, 0] })).toEqual({
      now: 'no runs',
      none: true,
      before: { text: 'no runs before' },
    });
    expect(redWords({ now: [0, 0], before: [1, 2] }).before?.tone).toBeUndefined();
    expect(redWords({ now: [1, 2], before: null })).toEqual({ now: '1 of 2' });
    expect(redWords({ now: null, before: null })).toEqual({ now: '–' });
  });

  it('the superseded share, of the week before', () => {
    const week = (s: number, of = 100) => ({ s, of, runs: 1, ofRuns: 2 });
    expect(supersededWords([week(8), week(4)])).toEqual({ now: '4%', before: { text: 'was 8%', tone: 'ok' } });
    expect(supersededWords([week(4), week(5)]).before?.tone).toBeUndefined();
    expect(supersededWords([null, week(5)])).toEqual({ now: '5%' });
    expect(supersededWords([week(0, 0), week(5)]).before?.text).toBe('none before');
    expect(supersededWords([week(4), week(0, 0)])).toEqual({ now: 'no agent time', none: true });
    expect(supersededWords([week(4), { ...week(0, 0), ofRuns: 0 }])).toEqual({ now: 'no runs', none: true });
    expect(supersededWords([week(4), null])).toEqual({ now: '–' });
  });

  it('leaves out a repository that ran nothing', () => {
    const repo = (id: number, runs: number) => ({
      repo_id: id,
      weeks: [
        { agent_s: 0, runs, superseded_s: 0, superseded_runs: 0 },
        { agent_s: 0, runs: 0, superseded_s: 0, superseded_runs: 0 },
      ],
    });
    expect(activeRepos(read({ repos: [repo(1, 2), repo(2, 0)] })).map((r) => r.id)).toEqual([1]);
  });
});

describe('readSteps', () => {
  it('sums the days and takes a null as no median', () => {
    const { rows, counted } = readSteps({
      from: '2026-12-08',
      to: '2026-12-21',
      counted_since: '2026-12-09',
      steps: [{ name: 'build', agent_s: twoWeeks(1, 2), superseded_s: twoWeeks(0, 1), runs: 9, p50_day_s: nulls(14) }],
    });
    const [step] = rows;
    expect(counted).toBe(1);
    expect(step).toMatchObject({ name: 'build', total: 21, supersededTotal: 7, runs: 9, supersededRuns: 0 });
    expect(step!.medians).toMatchObject({ now: null, before: null });
  });
});

describe('no more is said than is counted', () => {
  const of = (since: string, counting = true) => read({ counted_since: since, counting });

  it('the days of a sentence', () => {
    expect(daysSaid(of('2026-12-08'))).toBe('these 14 days');
    expect(daysSaid(of('2026-12-09'))).toBe('the 13 days counted so far');
    expect(daysSaid(of('2026-12-09', false))).toBe('the 13 days counted');
    expect(daysSaid(of('2026-12-09'), 7)).toBe('the last 7 days');
    expect(daysSaid(of('2026-12-19'), 7)).toBe('the 3 days counted so far');
  });

  it('a red run from before the days counted is not listed', () => {
    const run = (number: number, ended_at: string) => ({ number, red: true, ended_at });
    const runs = [run(1, '2026-12-18T23:00:00Z'), run(2, '2026-12-19T00:10:00Z'), run(3, '2026-12-20T10:00:00Z')];
    const s = read({ counted_since: '2026-12-19', repos: [{ repo_id: 1, default_branch_runs: runs }] });
    expect(redRuns(s, s.repos).map((r) => r.number)).toEqual([3, 2]);
  });

  it('a week not counted does not make a repository active', () => {
    const none = { agent_s: null, runs: null, superseded_s: null, superseded_runs: null };
    const s = read({
      repos: [
        { repo_id: 1, weeks: [none, none] },
        { repo_id: 2, weeks: [none, none] },
        { repo_id: 3, weeks: [none, none], default_branch_runs: [{ number: 1 }] },
      ],
      workflows: [{ repo_id: 2, name: 'w' }],
    });
    expect(activeRepos(s).map((r) => r.id)).toEqual([2, 3]);
  });

  it('runs without a verdict are not no runs', () => {
    const last = (runs: number) => ({
      repos: [
        {
          repo_id: 1,
          verdict: { p50_s: null },
          weeks: [{}, { agent_s: 0, runs, superseded_s: 0, superseded_runs: 0 }],
        },
      ],
    });
    expect(verdictWords(read(last(3)).repos[0]!)).toEqual({ now: 'no verdict', none: true });
    expect(verdictWords(read(last(0)).repos[0]!)).toEqual({ now: 'no runs', none: true });
    expect(verdictWords(read({ ...last(3), counted_since: '2026-12-19' }).repos[0]!)).toEqual({ now: '–' });
  });
});

it('the bounds are those of the server', () => {
  const go = readFileSync(new URL('../../../../server/view/stats.go', import.meta.url), 'utf8');
  const of = (name: string) => {
    const [, value] = new RegExp(`^\\t${name}\\s+= ([\\d.* ]+)$`, 'm').exec(go)!;
    return value!.split('*').reduce((a, x) => a * Number(x), 1);
  };
  expect(BOUNDS).toEqual({
    part: of('slowedPart'),
    seconds: of('slowedMinGrowth'),
    agent: of('slowedMinS'),
    runs: of('slowedMinRuns'),
    pulls: of('MaxStatsPulls'),
  });
});
