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
import { expect, it } from 'vitest';
import { axisTop, DayChart } from './DayChart';
import { Spark, sparkWords } from './Spark';

const HOURS = { unit: 3600, least: 0.2, label: String };

it('the axis ends at a round number over the highest day', () => {
  expect([0.1, 0.5, 2.4, 5, 36, 40.1, 170].map((h) => axisTop(h * 3600, HOURS) / 3600)).toEqual([
    expect.closeTo(0.2),
    expect.closeTo(0.6),
    4,
    6,
    40,
    60,
    200,
  ]);
  expect([0, 1, 3, 12].map((n) => axisTop(n, { unit: 1, least: 2 }))).toEqual([2, 2, 4, 20]);
});

it('a chart of any count by day: its bars, weeks and table', () => {
  const dates = Array.from({ length: 14 }, (_, i) => `2026-12-${String(i + 8).padStart(2, '0')}`);
  const html = renderToStaticMarkup(
    <DayChart
      dates={dates}
      counted={2}
      whole={{ name: 'Runs', values: dates.map(() => 3) }}
      hatched={{ name: 'Flaked', values: dates.map(() => 1) }}
      format={(n) => n + ' runs'}
      axis={{ unit: 1, least: 2, label: String }}
    />,
  );
  expect(html.match(/class="dy"/g)).toHaveLength(14);
  expect(html.match(/class="none"/g)).toHaveLength(2);
  expect(html.match(/class="hx"/g)).toHaveLength(12);
  expect(html).toContain('<tspan>15 runs</tspan> in 5d');
  expect(html).toContain('<tspan>21 runs</tspan> last 7 days');
  expect(html).toContain('<tr><th>Dec 9</th><td colSpan="2">not counted in full</td></tr>');
  expect(html).toContain('<tr><th>Dec 10</th><td>3 runs</td><td>1 runs</td></tr>');
});

it('a line says where it begins and ends, and its least and most', () => {
  const min = (s: number) => s + 'm';
  expect(sparkWords([null, 40, 35, null, 52, 45], min)).toBe('first 40m, least 35m, most 52m, last 45m');
  expect(sparkWords([null], min)).toBe('none');
  expect(renderToStaticMarkup(<Spark days={[1, 2]} label="Median" format={min} />)).toContain(
    'aria-label="Median: first 1m, least 1m, most 2m, last 2m"',
  );
});
