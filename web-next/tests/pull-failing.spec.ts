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

// A pull request whose CI failed something and runs on: it is to be fixed at
// once, and its row tells the whole cause and how far the run is.
import { test, expect, type Locator, type Page } from '@playwright/test';
import type { PullList, PullView } from '../src/lib/api/types';

/** It runs, and is the user's: Actions tells only those. */
const N = 3315;
const CAUSE = 'menus.spec.ts:430 › on a phone › the menus and the config at 390: expect(received).toBe(expected)';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.route('**/api/v2/pulls?*', serve);
  await page.route('**/api/v2/pulls', serve);
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

/** The list with the pull request that runs failing. */
async function serve(route: Parameters<Parameters<Page['route']>[1]>[0]) {
  const response = await route.fetch();
  const list = (await response.json()) as PullList;
  const p = list.items.find((x) => x.number === N);
  if (p) {
    fail(p);
    list.counts.running--;
    list.counts.fix_ci++;
    list.items.sort((a, b) => Number(b.bucket === 'fix_ci') - Number(a.bucket === 'fix_ci'));
  }
  await route.fulfill({ response, json: list });
}

function fail(p: PullView) {
  const failed = (i: number, title: string) => ({
    id: 9_900_000 + i,
    name: 'next-e2e-' + i,
    workflow: 'web',
    workflow_id: 990_000,
    status: 'failure',
    exit_code: 1,
    cause: { kind: 'playwright', title, confidence: 'low' },
  });
  Object.assign(p, {
    bucket: 'fix_ci',
    group: 'ready_red',
    mover_role: 'author',
    movers: [p.author],
    also: ['ci_running'],
  });
  Object.assign(p.head!, {
    status: 'running',
    steps_ok: 57,
    steps_total: 68,
    steps_failed: 4,
    eta_s: 540,
    failed_steps: [2, 3, 4, 5].map((i) => failed(i, i === 2 ? CAUSE : CAUSE + i)),
  });
}

/** What of an element is wider than it, or out of the window. */
const cut = (line: Locator) =>
  line.evaluate((e) => {
    const { left, right } = e.getBoundingClientRect();
    return left < 0 || right > innerWidth || e.scrollWidth > e.clientWidth || e.scrollHeight > e.clientHeight + 1;
  });

for (const width of [1440, 1100, 820, 390, 360])
  for (const at of ['/', '/pulls'])
    test(`${at} tells what fails and how far it is, ${width} wide`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(at);
      const row = page.getByTestId('pull-' + N);
      const why = row.getByTestId('pull-failing');
      const run = row.locator('.on-run');
      await expect(why).toContainText('Failing · web › next-e2e-2: ' + CAUSE);
      await expect(why).toHaveAttribute('title', 'web › next-e2e-2: ' + CAUSE);
      const also = at === '/' ? '' : ' · also behind';
      await expect(run).toHaveText(new RegExp(`^\\+3 more · still running, 57 of 68 ok · ETA \\d+m${also}$`));
      await expect(row).not.toContainText('failed already');
      if (at === '/') await expect(row.getByTestId('open-cause')).toBeVisible();
      expect(await cut(run)).toBe(false);
      // one line, as the rows beside it have; on a phone the list has room for all of it
      if (width < 700 && at !== '/') expect(await cut(why)).toBe(false);
      else expect((await why.boundingBox())!.height).toBeLessThan(26);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    });
