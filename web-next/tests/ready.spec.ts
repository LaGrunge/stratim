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

// What is ready to merge, as the server judges it: told on Actions as the
// author's move and in the list of pull requests, on a screen and on a phone.
import { test, expect, type Page } from '@playwright/test';
import type { PullList } from '../src/lib/api/types';

const SIZES = [
  { width: 1920, height: 1080 },
  { width: 1180, height: 800 },
  { width: 390, height: 844 },
  { width: 360, height: 780 },
];

/** Has the server judge every green pull request: the first ready though nobody reviewed it, the next blocked by the forge. */
async function judge(page: Page) {
  const judged: number[] = [];
  await page.route(/\/api\/v2\/pulls(\?|$)/, async (route) => {
    const response = await route.fetch();
    const list = (await response.json()) as PullList;
    const green = list.items.filter((p) => p.bucket === 'green').sort((a, b) => a.number - b.number);
    judged.length = 0;
    green.forEach((p, i) => {
      judged.push(p.number);
      const group = i === 0 ? 'approved_merge' : 'approved_blocked';
      Object.assign(p, { group, mover_role: 'author', movers: [p.author], unreviewed: true, mergeable: 'yes' });
    });
    await route.fulfill({ response, json: list });
  });
  return judged;
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

for (const size of SIZES)
  test(`ready to merge, ${size.width} px wide`, async ({ page }) => {
    await page.setViewportSize(size);
    const judged = await judge(page);
    for (const at of ['/', '/pulls']) {
      await page.goto(at);
      // Actions has the move, the list how it stands
      const ready = at === '/' ? page.locator('.mv-good') : page.getByTestId('ready');
      await expect(ready).toHaveCount(1);
      await expect(ready).toHaveText(at === '/' ? /^Merge/ : 'Ready to merge');
      await expect(ready).toHaveAttribute('title', /No review is required/);
      const row = page.getByTestId('pull-' + judged[0]);
      await expect(row.locator(at === '/' ? '.mv-good' : '[data-testid=ready]')).toBeVisible();
      // whole, on one line and in its row
      await ready.scrollIntoViewIfNeeded();
      const fits = await ready.evaluate((e) => {
        const text = document.createRange();
        text.selectNodeContents(e.firstChild!); // on Actions words for a screen reader follow
        const is = text.getBoundingClientRect();
        const row = e.closest('[data-pull]')!.getBoundingClientRect();
        const lines = new Set([...text.getClientRects()].map((r) => Math.round(r.top))).size;
        return lines === 1 && e.scrollWidth <= e.clientWidth + 1 && is.left >= row.left && is.right <= row.right;
      });
      expect(fits, at).toBe(true);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), at).toBe(true);
    }
  });

test('what is ready counts as a move of yours', async ({ page }) => {
  await judge(page);
  await page.goto('/');
  await expect(page.locator('.mv-good')).toHaveCount(1);
  // two failed, one stopped, one ready, one to approve
  await expect(page.locator('.act-hd p')).toContainText('5 moves are yours');
  await expect(page.locator('.rail nav .n.mine')).toHaveText('5');
});
