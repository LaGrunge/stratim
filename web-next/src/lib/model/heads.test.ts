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
import type { HeadView, RunCell } from '../api/types';
import { headCounts, headWord, MIN_BAR, streak, stripBars, until } from './heads';

const run = (number: number, status: string, duration_s?: number): RunCell => ({
  id: number,
  number,
  status,
  duration_s,
});

function head(state: string, runs: RunCell[], extra: Partial<HeadView> = {}): HeadView {
  return {
    repo: 'o/r',
    repo_id: 1,
    kind: 'branch',
    name: 'main',
    branch: 'main',
    state,
    red_since: null,
    last_green: null,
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

  it('names a red branch by the run it turned red at', () => {
    const h = head('red', [run(1, 'success'), run(2, 'failure'), run(3, 'failure')], {
      red_since: { id: 2, number: 2 },
      last_green: { id: 1, number: 1 },
    });
    expect(headWord(h)).toEqual({ text: 'Red since #2', sub: '2 runs · last green #1', tone: 'fail' });
  });

  it('counts nights for a cron and names a running run', () => {
    expect(headWord(head('green', [run(1, 'success')], { kind: 'cron' })).sub).toBe('1 night');
    expect(headWord(head('running', [run(1, 'success'), run(2, 'running')])).text).toBe('Running #2');
    expect(headWord(head('none', [])).text).toBe('No runs yet');
    expect(headWord(head('none', [run(1, 'success')], { kind: 'cron', disabled: true })).text).toBe('Off');
  });

  it('counts the heads by state', () => {
    expect(headCounts([head('red', []), head('green', []), head('green', []), head('running', [])])).toEqual({
      red: 1,
      running: 1,
      green: 2,
    });
  });
});

describe('until', () => {
  const now = Date.parse('2026-12-01T12:00:00Z');
  it('says how long until a time', () => {
    expect(until('2026-12-01T12:30:00Z', now)).toBe('in 30m');
    expect(until('2026-12-01T20:50:00Z', now)).toBe('in 8h 50m');
    expect(until('2026-12-01T11:00:00Z', now)).toBe('now');
  });
});
