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

// Actions of somebody who may push: what waits for their approval comes first.
import { test, expect, type Page } from '@playwright/test';

const HELD = 'mariadb-corporation/mariadb-columnstore-engine/p/4524';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

const section = (page: Page) => page.locator('[data-bucket="held"]');
const moves = (page: Page) => page.locator('.act-hd p');

test('what is to approve is first, with why and since when, and goes once decided', async ({ page, context }) => {
  await page.goto('/');
  await expect(page.locator('.act-l [data-bucket]').first()).toHaveAttribute('data-bucket', 'held');
  await expect(section(page)).toContainText('To approve');
  await expect(section(page).locator('.id')).toHaveText('col#3318');
  await expect(section(page).locator('.s')).toHaveText('by anna · from a fork');
  await expect(section(page).locator('.cks')).toContainText('pipeline #4524');
  await expect(page.getByTestId('actions-foot')).toContainText('10 open PRs');
  await expect(page.getByTestId('actions-foot')).not.toContainText('to approve');
  await expect(section(page).locator('.age')).toHaveText('2m');
  await expect(moves(page)).toContainText('4 moves are yours');
  await expect(page.locator('.rail nav .n.mine')).toHaveText('4');
  const review = section(page).getByRole('link', { name: 'Review' });
  await expect(review).toHaveAttribute('href', new RegExp(`${HELD}$`));

  const other = await context.newPage();
  await other.goto(`/r/${HELD}`);
  await other.getByTestId('approve').click();
  await expect(section(page)).toHaveCount(0, { timeout: 8000 });
  await expect(moves(page)).toContainText('3 moves are yours');
});

test('the keys go through it to the pull requests', async ({ page }) => {
  await page.goto('/');
  await expect(section(page)).toBeVisible();
  await expect(page.locator('.act-l [data-bucket]:not([data-bucket="held"]) .pr').first()).toBeVisible();
  await page.keyboard.press('j');
  await expect(section(page).locator('.sel')).toHaveCount(1);
  await page.keyboard.press('j');
  await expect(section(page).locator('.sel')).toHaveCount(0);
  await expect(page.locator('.act-l .pr.sel')).toHaveCount(1);
  await page.keyboard.press('k');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`${HELD}$`));
});

test('one who may not push has none; where that is not known it is told', async ({ page }) => {
  await page.request.post('/__fixture/rights?mode=pull');
  await page.goto('/');
  await expect(page.locator('.act-l [data-bucket]').first()).toBeVisible();
  await expect(section(page)).toHaveCount(0);
  await expect(page.getByTestId('approvals-asking')).toHaveCount(0);
  await expect(moves(page)).toContainText('3 moves are yours');
  await page.request.post('/__fixture/rights?mode=away');
  await page.evaluate(() => sessionStorage.clear());
  await page.reload();
  await expect(page.getByTestId('approvals-asking')).toHaveText(
    'Pipelines wait for approval in mariadb-corporation/mariadb-columnstore-engine: asking whether you may push there…',
  );
});

for (const width of [390, 360])
  test.describe(`a phone of ${width} px`, () => {
    test.use({ viewport: { width, height: 844 }, isMobile: true, hasTouch: true });
    test('it is first there too, and fits', async ({ page }) => {
      await page.goto('/');
      const review = section(page).getByRole('link', { name: 'Review' });
      expect((await review.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      await review.tap();
      await expect(page).toHaveURL(new RegExp(`${HELD}$`));
    });
  });

const NOTHING = 'Nothing is waiting on you';

/** So many wait, those of the answer the first of them; more than told when total says so. */
async function many(page: Page, count: number, total = count) {
  await page.route('**/api/v2/approvals*', async (route) => {
    const response = await route.fetch();
    const list = (await response.json()) as { items: { id: number; number: number }[] };
    const [one] = list.items;
    const items = [...Array(count).keys()].map((i) => (i ? { ...one, id: 100 + i, number: 100 + i } : one));
    await route.fulfill({ response, json: { ...list, items, total } });
  });
}

/** Nobody has open pull requests. */
async function noPulls(page: Page) {
  await page.route('**/api/v2/pulls?*', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...((await response.json()) as object), items: [] } });
  });
}

test('while it is not known what waits nothing is said of it; not read, that is told, and tried again', async ({
  page,
}) => {
  await noPulls(page);
  let answer = () => {};
  const slow = new Promise<void>((done) => (answer = done));
  let away = true;
  await page.route('**/api/v2/approvals*', async (route) => {
    await slow;
    if (!away) return route.fallback();
    await route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store is away' } } });
  });
  const pulls = page.waitForResponse('**/api/v2/pulls?*');
  await page.goto('/');
  await pulls;
  await expect(page.locator('.act-l .sk')).toBeVisible();
  await expect(page.locator('.act')).not.toContainText(NOTHING);
  answer();
  const unread = page.getByRole('alert');
  await expect(unread).toContainText('What waits for your approval could not be read.', { timeout: 15_000 });
  await expect(page.locator('.act')).not.toContainText(NOTHING);
  await expect(moves(page)).toHaveCount(0);
  await expect(page.locator('.rail nav .n.mine')).toHaveCount(0);

  await page.getByRole('link', { name: 'Pipelines' }).first().click();
  await expect(page).toHaveURL(/pipelines$/);
  await expect(unread).toContainText('What waits for your approval could not be read.', { timeout: 15_000 });
  await expect(page.locator('.grp', { hasText: 'Waiting for approval' })).toContainText('until somebody decides');
  away = false;
  await unread.getByRole('button', { name: 'Try again' }).click();
  await expect(unread).toHaveCount(0);
  await expect(page.locator('.grp').first()).toContainText('To approve1');
});

test('with nothing to approve and no pull requests nothing is waiting', async ({ page }) => {
  await noPulls(page);
  await page.request.post('/__fixture/rights?mode=pull');
  await page.goto('/');
  await expect(page.getByTestId('actions-empty')).toContainText(NOTHING);
  await expect(moves(page)).toHaveText(NOTHING);
});

test('ten of many are shown, the rest once asked for, and it is told that there are more', async ({ page }) => {
  await many(page, 100, 105);
  await page.goto('/');
  await expect(section(page).locator('.bk')).toContainText('105waiting for you, longest first');
  await expect(moves(page)).toContainText('108 moves are yours');
  await expect(section(page).locator('.pr')).toHaveCount(10);
  // the keys go on to the pull requests, not through what is not shown
  for (let i = 0; i < 11; i++) await page.keyboard.press('j');
  await expect(page.locator('.act-l .pr.sel')).toHaveCount(1);
  await expect(section(page).locator('.pr.sel')).toHaveCount(0);
  await section(page).getByRole('button', { name: 'Show 90 more' }).press('Enter');
  await expect(section(page).locator('.pr')).toHaveCount(100);
  await expect(section(page)).toContainText('5 more, shown as these are decided');
  // the keyboard goes on where the button was, and Back finds the list as it was left
  await expect(section(page).locator('.pr').nth(10).locator('a').first()).toBeFocused();
  await page.getByRole('link', { name: 'Flakes' }).first().click();
  await expect(page).toHaveURL(/flakes/);
  await page.goBack();
  await expect(section(page).locator('.pr')).toHaveCount(100);
});

test('a few more than ten are all shown', async ({ page }) => {
  await many(page, 12);
  await page.goto('/');
  await expect(section(page).locator('.pr')).toHaveCount(12);
  await expect(section(page).getByRole('button')).toHaveCount(0);
});

for (const width of [1440, 390])
  test(`ten of many are above what runs in Pipelines too, at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await many(page, 100, 130);
    await page.goto('/pipelines');
    const list = page.getByTestId('list-scroll');
    const head = list.locator('.grp').first();
    await expect(head).toContainText('To approve130the 100 that wait longest of 130');
    await expect(page.locator('.pls-hd p')).toContainText('130 to approve');
    const more = list.getByRole('button', { name: 'Show 90 more' });
    await expect(more).toBeVisible();
    const above = (what: string) =>
      list.locator('.vr').evaluateAll((rows, what) => {
        const texts = rows.map((r) => r.textContent ?? '');
        return texts.findIndex((t) => t.startsWith(what));
      }, what);
    expect(await above('Show 90 more')).toBe(11);
    expect(await above('Running')).toBe(12);
    // the keys go on to what runs, not through what is not shown
    for (let i = 0; i < 11; i++) await page.keyboard.press('j');
    await expect(list.locator('.prow.sel')).toHaveCount(1);
    await expect(list.locator('.prow.sel')).not.toContainText('approval');
    const running = await list.locator('.prow.sel').textContent();
    await page.keyboard.press('k');
    await expect(list.locator('.prow.sel')).not.toHaveText(running ?? '');
    await more.press('Enter');
    await expect(more).toHaveCount(0);
    await expect(list.locator('a[href$="/p/110"]').first()).toBeFocused();
    await page.keyboard.press('j');
    await expect(list.locator('a:focus')).toHaveCount(0); // Enter opens the one selected
    await page.keyboard.press('k');
    await expect(list.locator('.prow.sel')).toHaveCount(1);
    await expect(head).toContainText('To approve130');
    for (let i = 0; i < 90; i++) await page.keyboard.press('j');
    await expect(list.locator('.prow.sel')).toContainText('#199');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/p\/199$/);
    await page.goBack();
    // open as it was left, and where it was
    await expect(list.locator('a[href$="/p/199"]').first()).toBeVisible();
    await expect(more).toHaveCount(0);
  });

test('decided by the user it is gone at once, though no event tells', async ({ page }) => {
  await many(page, 3);
  await page.goto('/');
  await expect(moves(page)).toContainText('6 moves are yours');
  await page.route('**/api/v2/events*', (route) => route.abort());
  await section(page).locator('.pr').first().getByRole('link', { name: 'Review' }).click();
  // the next answer does not come: what is shown is what the page knows itself
  await page.unroute('**/api/v2/approvals*');
  await page.route('**/api/v2/approvals*', () => {});
  await page.getByTestId('approve').click();
  await expect(page.getByTestId('approve')).toHaveCount(0);
  await page.goBack();
  await expect(section(page).locator('.pr')).toHaveCount(2);
  await expect(section(page).locator('.n').first()).toHaveText('2');
  await expect(page.locator('.rail nav .n.mine')).toHaveText('5');
});

test("the user's own pull request that waits is told once", async ({ page }) => {
  await page.route('**/api/v2/pulls?*', async (route) => {
    const response = await route.fetch();
    const list = (await response.json()) as { items: { bucket: string; author: string }[] };
    const everybody = (await (await page.request.get('/api/v2/pulls')).json()) as typeof list;
    const mine = everybody.items.filter((p) => p.bucket === 'approve').map((p) => ({ ...p, author: 'LaGrunge' }));
    await route.fulfill({ response, json: { ...list, items: [...list.items, ...mine] } });
  });
  await page.goto('/');
  await expect(section(page)).toBeVisible();
  await expect(page.locator('[data-bucket="approve"]')).toHaveCount(0);
  await expect(page.locator('.act-l')).toContainText('MCOL-5523');
  expect(await page.locator('.act-l .pr', { hasText: 'MCOL-5523' }).count()).toBe(1);
});

test("the user's own pull requests are not told as all there is to do while the rest is not known", async ({
  page,
}) => {
  await page.route('**/api/v2/approvals*', (route) =>
    route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store is away' } } }),
  );
  await page.goto('/');
  await expect(page.locator('.act-l .pr').first()).toBeVisible();
  await expect(page.getByRole('alert')).toBeVisible({ timeout: 15_000 });
  await expect(moves(page)).toHaveCount(0);
  await expect(page.locator('.rail nav .n.mine')).toHaveCount(0);
});
