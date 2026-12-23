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

import { renderToStaticMarkup } from 'react-dom/server';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRootRoute, createRouter, RouterContextProvider } from '@tanstack/react-router';
import { describe, expect, it } from 'vitest';
import { statsReport, statsSteps, type StatsMode } from '../../../fixtures/stats';
import { REPO, REPO_ID } from '../../../fixtures/data';
import { STR_REPO } from '../../../fixtures/history';
import { keys } from '../../lib/api/client';
import { readStats } from '../../lib/model/stats';
import type { StatsReport } from '../../lib/api/generated';
import type { StatsSearch } from '../../lib/model/statsQuery';
import { HOW } from './How';
import { StatsView } from './StatsView';

const NOW = Date.parse('2026-12-22T09:00:00Z');

function html(search: StatsSearch = {}, mode: StatsMode = 'whole', days = 28, stepsMode = mode) {
  return draw(statsReport(new Set([REPO, STR_REPO]), days, mode, NOW), search, stepsMode);
}

function draw(answer: StatsReport, search: StatsSearch = {}, mode: StatsMode = 'whole') {
  const days = answer.total!.agent_s!.length;
  const qc = new QueryClient();
  qc.setQueryData(keys.statsSteps(REPO_ID, 'rocky9-arm64', days), statsSteps(REPO_ID, 'rocky9-arm64', days, mode, NOW));
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <RouterContextProvider router={router as never}>
        <StatsView s={readStats(answer)} search={search} onSearch={() => {}} />
      </RouterContextProvider>
    </QueryClientProvider>,
  );
}
const text = (h: string) => h.replace(/<[^>]+>/g, '');

describe('StatsView', () => {
  it('answers first: the week, the runs, the cost and what slowed', () => {
    const t = text(html());
    expect(t).toMatch(/\d+hof agent time in 7 days, \d+% more than the week before/);
    expect(t).toMatch(/\d+ pipelines, was \d+\. One costs 1h \d\dm of agents, was 1h \d\dm/);
    expect(t).toMatch(/Slowed most: \S+-arm64, its mtr: columnstore\/devregression takes 1\dm, was 6m \d\ds\./);
    expect(t).not.toContain('is counted');
  });

  it('draws a bar a day and lists eight workflows, the rest behind a line', () => {
    const h = html();
    expect(h.match(/class="dy"/g)).toHaveLength(28);
    expect(h.match(/data-row="/g)).toHaveLength(8);
    expect(text(h)).toMatch(/4 more workflows/);
    expect(h).toContain('/r/mariadb-corporation/mariadb-columnstore-engine/pull/3312');
  });

  it('an open workflow shows its steps and its part of each day', () => {
    const h = html({ open: `${REPO_ID}/rocky9-arm64` });
    expect(h).toContain('data-testid="steps"');
    expect(text(h)).toMatch(/11 shorter steps · \d+h/);
    expect(text(h)).toContain('everything else');
  });

  it('the dearest pull requests follow Superseded, and say what they come to', () => {
    const card = (h: string) => text(h.slice(h.indexOf('Most expensive pull requests')));
    expect(card(html())).toMatch(/\d+h across \d+/);
    const times = [...card(html({ mode: 'superseded' })).matchAll(/([\d.]+)([hm])#\d+[^#]*?runs?of \d/g)].map(
      ([, n, unit]) => Number(n) * (unit === 'h' ? 60 : 1),
    );
    expect(times.length).toBeGreaterThan(3);
    expect(times).toEqual(times.toSorted((a, b) => b - a));
    expect(card(html({ mode: 'superseded' }, 'empty'))).not.toContain('across');
  });

  it('a row that is not there opens nothing', () => {
    const h = html({ open: '9/none' });
    expect(h).not.toContain('data-testid="steps"');
    expect(text(h)).not.toContain('everything else');
  });

  it('a cut without medians has shares, a workflow has them; superseded alone, its part of each', () => {
    const H = 3600;
    // the second week of a row: a h a day, of them s h superseded; the first week 1 h
    const row = (a: number, s: number, runs: number) => ({
      agent_s: [...Array<number>(7).fill(H), ...Array<number>(7).fill(a * H)],
      superseded_s: [...Array<number>(7).fill(s ? H / 2 : 0), ...Array<number>(7).fill(s * H)],
      runs,
      superseded_runs: s ? 2 : 0,
    });
    const small: StatsReport = {
      from: '2026-12-08',
      to: '2026-12-21',
      counted_since: '2026-12-08',
      counting: false,
      total: {
        agent_s: Array<number>(14).fill(4 * H),
        superseded_s: Array<number>(14).fill(0),
        pipelines: Array<number>(14).fill(1),
      },
      workflows: [
        {
          repo_id: 1,
          name: 'build',
          ...row(3, 1, 9),
          p50_s: 600,
          p50_prev_s: 300,
          p50_day_s: Array<null>(14).fill(null),
        },
      ],
      // 14 h with 10.5 h superseded, 28 h with none
      events: [
        { event: 'push', ...row(3, 0, 5) },
        { event: 'pull_request', ...row(1, 1, 7) },
      ],
      archs: [
        { arch: 'arm64', ...row(3, 0, 5) },
        { arch: 'amd64', ...row(1, 1, 7) },
      ],
      repos: [{ repo_id: 1, repo: 'o/build' }],
      pulls: [],
    };
    /** The cells of each row: the time, the runs, the median or share, the change. */
    const cells = (search: StatsSearch) =>
      draw(small, search)
        .split('data-row="')
        .slice(1)
        .map((r) => [
          r.slice(0, r.indexOf('"')),
          ...[...r.split('</button>')[0]!.matchAll(/<span class="r[^"]*"[^>]*>([^<]*)</g)].map((m) => m[1]),
        ]);
    expect(cells({})).toEqual([['1/build', '28h', '9', '10m', '5m slower']]);
    expect(cells({ mode: 'superseded' })).toEqual([['1/build', '11h', '2', '38%', '100% more']]);
    for (const [by, a, b] of [
      ['event', 'push', 'pull_request'],
      ['arch', 'arm64', 'amd64'],
    ] as const) {
      expect(cells({ by })).toEqual([
        [a, '28h', '5', '67%', '200% more'],
        [b, '14h', '7', '33%', 'no change'],
      ]);
      expect(cells({ by, mode: 'superseded' })).toEqual([[b, '11h', '2', '75%', '100% more']]);
    }
    expect(text(draw(small, { mode: 'superseded' }))).toContain('Of its time');
    expect(text(draw(small, { by: 'event' }))).toContain('Share');
  });

  it('a week before counted in part is neither summed as one nor compared', () => {
    const h = html({}, 'week');
    const t = text(h);
    expect(t).toMatch(/Every pipeline since Dec 12 is counted, those back to Nov 24 are still being counted/);
    expect(t).toMatch(/hof agent time in 7 days /);
    expect(t).not.toMatch(/week before\b(?! to compare)/);
    expect(t).toContain('No whole week before to compare with yet.');
    expect(t.match(/not counted(?! )/g)?.length).toBeGreaterThanOrEqual(2);
    expect(t).toMatch(/h in 3d/);
    expect(t).not.toMatch(/slower|faster|was \d/);
  });

  it('the last week counted in part is told as days', () => {
    const t = text(html({}, 'days'));
    expect(t).toContain('of agent time in the 3 days counted so far');
    expect(t).not.toMatch(/\d last 7 days|h last 7 days/);
  });

  it('the steps are told as far as they are counted themselves', () => {
    const open = { open: `${REPO_ID}/rocky9-arm64` };
    const steps = (h: string) => h.slice(h.indexOf('data-testid="steps"'), h.indexOf('shorter steps'));
    expect(steps(html(open))).toMatch(/slower/);
    expect(steps(html(open, 'whole', 28, 'week'))).not.toMatch(/slower|faster|no change/);
    const part = { ...open, mode: 'superseded' as const };
    expect(steps(html(part))).toMatch(/% (more|less)/);
    expect(steps(html(part, 'whole', 28, 'week'))).not.toMatch(/% (more|less)|no change|none/);
  });

  it('nothing counted yet, and nothing ran', () => {
    expect(text(html({}, 'none'))).toContain('Stats go back to Nov 24.');
    expect(text(html({}, 'empty'))).toContain('No pipeline has ended in these 28 days');
    const quiet = html({}, 'quiet');
    expect(text(quiet)).toContain('No pipeline has ended in the 10 days counted so far');
    expect(quiet).toContain('data-testid="stats-gap"');
  });

  it('a history that goes no further back is not still counted', () => {
    const t = text(html({}, 'month', 84));
    expect(t).toMatch(/Every pipeline since Nov 24 is counted, none from before/);
    expect(t).not.toContain('still');
  });

  it('nothing slowed: of which workflows that is said', () => {
    const a = statsReport(new Set([REPO, STR_REPO]), 28, 'whole', NOW);
    expect(text(draw({ ...a, slowed_most: undefined }))).toContain(
      'No workflow with 10h of agent time and 5 runs a week slowed.',
    );
  });

  it('the weeks superseded are told in words', () => {
    expect(html({}, 'week')).toMatch(
      /aria-label="Superseded by week, the oldest first: not counted, not counted, not counted, \d+%"/,
    );
  });

  it('twelve weeks have a sum each', () => {
    const h = html({}, 'whole', 84);
    expect(h.match(/<text class="w"/g)).toHaveLength(12);
    expect(h.match(/class="dy"/g)).toHaveLength(84);
  });
});

it('every hint has a title and tells what it counts', () => {
  for (const of of Object.values(HOW)) expect(of(28).length).toBeGreaterThanOrEqual(3);
  expect(HOW.pulls(56)[1]).toContain('56 days');
});
