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
import { readStats, reposShown } from '../../lib/model/stats';
import { stillCounting, type StatsSearch } from '../../lib/model/statsQuery';
import { axisTop } from './DayChart';
import { HOW } from './How';
import { StatsView } from './StatsView';

const NOW = Date.parse('2026-12-22T09:00:00Z');

function html(search: StatsSearch = {}, mode: StatsMode = 'whole', days = 28) {
  const qc = new QueryClient();
  qc.setQueryData(keys.statsSteps(REPO_ID, 'rocky9-arm64', days), statsSteps(REPO_ID, 'rocky9-arm64', days, mode, NOW));
  const answer = statsReport(new Set([REPO, STR_REPO]), days, mode, NOW);
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <RouterContextProvider router={router as never}>
        <StatsView s={readStats(answer)} counting={stillCounting(answer)} search={search} onSearch={() => {}} />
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

  it('a row that is not there opens nothing', () => {
    const h = html({ open: '9/none' });
    expect(h).not.toContain('data-testid="steps"');
    expect(text(h)).not.toContain('everything else');
  });

  it('superseded alone: only what was superseded, by its share', () => {
    const t = text(html({ mode: 'superseded', by: 'event' }));
    expect(t).toContain('Of its time');
    expect(t).toContain('Pull requests');
    expect(t).not.toContain('Crons');
  });

  it('a week before counted in part is neither summed as one nor compared', () => {
    const h = html({}, 'week');
    const t = text(h);
    expect(t).toMatch(/Every pipeline since Dec 12 is counted, the days before are still being counted/);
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

  it('nothing counted yet, and nothing ran', () => {
    expect(text(html({}, 'none'))).toContain('The last weeks are being counted');
    expect(text(html({}, 'empty'))).toContain('No pipeline has ended in these 28 days');
  });

  it('twelve weeks have a sum each', () => {
    const h = html({}, 'whole', 84);
    expect(h.match(/<text class="w"/g)).toHaveLength(12);
    expect(h.match(/class="dy"/g)).toHaveLength(84);
  });
});

it('the axis ends at a round number over the highest day', () => {
  expect([0.1, 0.5, 2.4, 5, 36, 40.1, 170].map((h) => axisTop(h * 3600) / 3600)).toEqual([
    expect.closeTo(0.2),
    expect.closeTo(0.6),
    4,
    6,
    40,
    60,
    200,
  ]);
});

it('every hint has a title and tells what it counts', () => {
  for (const of of Object.values(HOW)) expect(of(28).length).toBeGreaterThanOrEqual(3);
  expect(HOW.pulls(56)[1]).toContain('56 days');
});

it('the repositories on the button', () => {
  expect(reposShown([])).toBe('mine');
  expect(reposShown([STR_REPO, REPO])).toBe('str + col');
  expect(reposShown(['a/a', 'a/b', 'a/c', 'a/d'])).toBe('4 repositories');
});
