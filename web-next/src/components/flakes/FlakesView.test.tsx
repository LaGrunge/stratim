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
import { flakeFailures, flakesReport, flakyBrief, flakyStep, type FlakesMode } from '../../../fixtures/flakes';
import { REPO } from '../../../fixtures/data';
import { STR_REPO } from '../../../fixtures/history';
import { keys } from '../../lib/api/client';
import { reportsQ } from '../../lib/api/reports';
import type { FlakeFailurePage, FlakesReport, FlakyStepReport } from '../../lib/api/generated';
import { failuresStamp, readFlakes, readStep, type Asked } from '../../lib/model/flakes';
import type { FlakesSearch } from '../../lib/model/flakesQuery';
import { FlakesView } from './FlakesView';

const NOW = Date.parse('2026-12-22T09:00:00Z');

const report = (mode: FlakesMode = 'whole', days = 28) =>
  flakesReport(new Set([REPO, STR_REPO]), '', days, false, mode, NOW);

function draw(
  answer: FlakesReport,
  search: FlakesSearch = {},
  step: FlakyStepReport | undefined = search.step ? flakyStep(search.step, 28, false, 'whole', NOW) : undefined,
  failures?: FlakeFailurePage,
  asked: Asked = { workflow: search.workflow, manual: search.manual },
) {
  const qc = new QueryClient();
  const f = readFlakes(answer);
  const days = { days: f.dates.length, manual: search.manual };
  if (search.step && step) {
    const { step: id } = search;
    qc.setQueryData(keys.flakyStep(id, days), step);
    qc.setQueryData(keys.flakyBrief(id, days), flakyBrief(id, 28, false, 'whole', NOW, 'http://ci')!);
    qc.setQueryData(reportsQ.flakeFailures(id, days, search.day, failuresStamp(readStep(step))).queryKey, {
      pages: [
        failures ?? flakeFailures(id, new URL('http://x/?' + (search.day ? 'day=' + search.day : '')), 'whole', NOW)!,
      ],
      pageParams: [''],
    });
  }
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <RouterContextProvider router={router as never}>
        <FlakesView f={f} search={search} asked={asked} now={NOW} onSearch={() => {}} onRepo={() => {}} />
      </RouterContextProvider>
    </QueryClientProvider>,
  );
}
const text = (h: string) => h.replace(/<[^>]+>/g, '');

describe('FlakesView', () => {
  it('the week first, then the steps, and the last flakes beside them', () => {
    const h = draw(report());
    expect(text(h)).toMatch(/11flakes in 7 days.*17 the week before, −35%today so far included/);
    expect(h.match(/data-row="/g)).toHaveLength(12);
    expect(text(h)).toContain('2 more steps failed, no flake seen');
    expect(h.match(/class="lf"/g)).toHaveLength(13);
    expect(h).not.toContain('flakes-gap');
  });

  it('a row says all of itself to a screen reader', () => {
    expect(draw(report())).toMatch(
      /aria-label="mtr: columnstore\/autopilot, ubuntu26.04-amd64: 9 flakes in 104 runs, 1 real failure, \d pull requests hit, \S+ \S+ of agent time lost, last \S+ ago"/,
    );
  });

  it('the last flakes of two workflows of a matrix are told apart', () => {
    expect(text(draw(report()))).toMatch(/e2e DB=mariadb/);
  });

  it('pipelines that could not be counted are told of, on the page and of a step', () => {
    const h = text(draw(report('missed'), { step: 1 }, flakyStep(1, 28, false, 'missed', NOW)));
    expect(h.match(/3 pipelines of the days counted are not in the numbers/g)).toHaveLength(2);
  });

  it('the map has a button a step, and numbers where it flaked', () => {
    const h = draw(report(), { view: 'map' });
    expect(h.match(/<button[^>]*data-row="/g)).toHaveLength(12);
    expect(h.match(/data-cell="1\./g)).toHaveLength(28);
    expect(h).toMatch(/class="c-f2" data-cell="1\.15"><b>2<\/b>/);
    expect(text(h)).not.toContain('not counted in full');
    expect(h).not.toContain('data-testid="latest"');
  });

  it('what is not counted, or on code not known, does not look like no flakes', () => {
    const days = draw(report('days'), { view: 'map' });
    expect(days).toContain('class="c-open"');
    expect(text(days)).toContain('not counted in full');
    expect(text(days)).toContain('Forecast – not counted in full yet');
    const part = draw(report('part'), { view: 'map' });
    expect(part).toContain('class="c-unknown"');
    expect(text(part)).toContain('ran, code not known');
    expect(part).toContain('<td colSpan="1">the code that ran is not known</td>');
  });

  it.each(['late', 'middle'] as const)('%s: a week whose code is not known is not drawn as zeros', (mode) => {
    const h = draw(report(mode));
    expect(h.match(/<td colSpan="1">the code that ran is not known<\/td>/g)).toHaveLength(7);
    expect(text(h).includes('Agent time lost – the code that ran is not known')).toBe(mode === 'late');
  });

  it('a week counted in part whose code is not known has no sum', () => {
    const r = report('week');
    r.total!.pipelines_known_day!.fill(0, 18, 21);
    const h = draw(r);
    expect(h).not.toContain('in 3d');
    expect(h.match(/<td colSpan="1">the code that ran is not known<\/td>/g)).toHaveLength(3);
    // counted and known: its three days have one
    expect(draw(report('week'))).toContain('in 3d');
  });

  it('a day no pipeline ran is told as such, and is no hole in the chart', () => {
    const r = report();
    r.total!.pipelines_day![5] = r.total!.pipelines_known_day![5] = 0;
    const h = draw(r);
    expect(h).toContain('<td colSpan="1">no pipeline ran</td>');
    expect(h).not.toContain('class="none"');
  });

  it('an empty page tells of the filters it was read with', () => {
    const h = text(draw(report('quiet'), { workflow: 'web', manual: true }, undefined, undefined, {}));
    expect(h).toContain('Pipelines started by hand are left out.');
    expect(h).toContain('With manual runs');
    expect(h).not.toContain('Only the workflow');
    expect(h).not.toContain('All workflows');
  });

  it('the last flakes are those of the steps with the name', () => {
    const h = draw(report(), { q: 'AUTOpilot' });
    const names = h.match(/<button type="button" title="[^"]*">[^<]*/g)!;
    expect(names.length).toBeGreaterThan(0);
    for (const name of names) expect(name).toContain('autopilot');
  });

  it('a list cut by the server says so', () => {
    const r = report();
    const t = text(draw({ ...r, steps_total: 240 }));
    expect(t).toMatch(/Flaky steps 240.*the 12 with the most flakes of 240/);
    // a name is looked for in what is listed only
    const no = text(draw({ ...r, steps_total: 240 }, { q: 'nope' }));
    expect(no).toContain('None of the 12 steps listed has “nope” in its name');
    expect(no).toContain('There are 240 in all');
  });

  it('a name that no step has can be undone', () => {
    const t = text(draw(report(), { q: 'nope' }));
    expect(t).toContain('No flaky step has “nope” in its name');
    expect(t).toContain('Show all 12');
  });

  it.each([
    ['none', 'The last weeks are being counted', false],
    ['empty', 'No workflow ended', false],
    ['unknown', 'the code that ran is not known', false],
    ['once', 'Nothing ran twice', false],
    ['quiet', 'No step was seen to flake', true],
  ] as const)('%s: says why nothing is listed; only counted weeks have a card', (mode, title, week) => {
    const h = draw(report(mode));
    expect(text(h)).toContain(title);
    expect(h.includes('data-testid="week"')).toBe(week);
  });
});

describe('the panel of a step', () => {
  it('has its runs, the causes and the log of the first', () => {
    const h = draw(report(), { step: 1 });
    expect(text(h)).toContain('9 flakes in 104 runs, 8.7%');
    expect(h.match(/class="sb k-/g)).toHaveLength(60);
    expect(h.match(/class="sb[^>]*tabindex="0"/g)).toHaveLength(1);
    expect(h.match(/class="cl( on)?" aria-pressed/g)).toHaveLength(3);
    expect(h).toMatch(/<div class="hit"><i>\d+<\/i><span>autopilot\.mcs4049/);
    expect(h).not.toContain('data-testid="latest"');
  });

  it('a log is text, whatever is in it', () => {
    const r = flakyStep(1, 28, false, 'whole', NOW)!;
    const bad = '<img src=x onerror=alert(1)>';
    r.causes![0]!.signature = bad;
    r.causes![0]!.excerpt = [{ n: 1, text: bad }];
    const h = draw(report(), { step: 1 }, r);
    expect(h).not.toContain('<img');
    expect(h.match(/&lt;img src=x/g)).toHaveLength(2);
  });

  it('a cause whose lines were not kept has them read', () => {
    const r = flakyStep(1, 28, false, 'whole', NOW)!;
    r.causes![0]!.excerpt = [];
    expect(text(draw(report(), { step: 1 }, r))).toContain('Reading the log…');
    r.causes![0]!.example!.failed!.deleted = true;
    expect(text(draw(report(), { step: 1 }, r))).toContain('The pipeline was deleted, and its log with it.');
  });

  it('every failure, and only those of a day', () => {
    const all = draw(report(), { step: 1, tab: 'failures' });
    expect(all.match(/data-outcome="/g)).toHaveLength(10);
    expect(text(all)).toContain('9 flakes and 1 real failure in these 28 days');
    expect(text(all)).toContain('has not passed on this code');
    const day = draw(report(), { step: 1, tab: 'failures', day: '2026-12-10' });
    expect(day.match(/data-outcome="/g)).toHaveLength(2);
    expect(text(day)).toContain('All 28 days');
  });

  it('a step that never flaked is told as such', () => {
    const t = text(draw(report(), { step: 14 }));
    expect(t).toContain('No flake of it was seen in these 28 days.');
    expect(t).not.toContain('Why it flakes');
  });

  it('while the days are being counted, only those counted are told of', () => {
    const step = (id: number) => flakyStep(id, 28, false, 'days', NOW);
    for (const search of [{ step: 1 }, { step: 14 }, { step: 1, tab: 'failures' }] as const) {
      const t = text(draw(report('days'), search, step(search.step)));
      const panel = t.slice(t.indexOf('Brief for an agent'));
      // the sums have what is found so far of the other days too
      expect(panel).toContain(
        search.step === 14 ? 'No flake of it was seen in the 3 days counted so far' : 'so far in 28 days',
      );
      expect(panel).toContain('are still being counted');
      expect(panel).not.toMatch(/in these 28 days/);
    }
  });

  it.each([
    ['2026-12-19', 'Dec 19 is not counted in full yet, so whether the step failed then is not known.'],
    ['2026-10-01', 'Oct 1 is not one of these 28 days'],
    ['2026-12-22', 'It did not fail on that day.'],
    [undefined, 'It did not fail in the 3 days counted so far.'],
  ])('no failure of %s: says what is known of it', (day, words) => {
    const step = flakyStep(1, 28, false, 'days', NOW);
    const t = text(draw(report('days'), { step: 1, tab: 'failures', day }, step, { items: [] }));
    expect(t).toContain(words);
  });

  it('a history that ends before the days do: its sums are of what is counted', () => {
    const step = flakyStep(1, 84, false, 'month', NOW);
    const t = text(draw(report('month', 84), { step: 1, tab: 'failures' }, step));
    expect(t).toContain('in what is counted of 84 days, the newest first.');
  });

  it('the brief is shown as it is copied', () => {
    const h = draw(report(), { step: 1, tab: 'brief' });
    const pre = /<pre[^>]*>(.*)<\/pre>/s.exec(h)![1]!;
    expect(text(pre).trimEnd()).toBe(
      flakyBrief(1, 28, false, 'whole', NOW, 'http://ci')!
        .text!.trimEnd()
        .replaceAll('"', '&quot;')
        .replaceAll('<', '&lt;')
        .replaceAll('>', '&gt;'),
    );
  });
});
