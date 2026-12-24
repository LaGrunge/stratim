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

// The map of Where the time goes under a finger: what a tap tells, the ways
// in and out, and that everything fits and can be hit.
import { test, expect, type Page } from '@playwright/test';

test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

const map = (page: Page) => page.getByTestId('map');
const cell = (page: Page, key: string) => map(page).locator(`.tm-c[data-key="${key}"]`);
const smaller = (page: Page) => map(page).locator('.tm-c.rest:not(.gone)');
const card = (page: Page) => page.locator('.btm-tip');
const ROW = '2/rocky9-arm64';

async function open(page: Page, at = '/stats') {
  await page.addInitScript(() => localStorage.setItem('stratim.stats', 'map'));
  await page.goto(at);
  await map(page).locator('.tm-c').first().waitFor();
  await expect(map(page).locator('.tm-m')).not.toHaveClass(/still/);
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test('a tap tells of the cell, a button opens its steps, and Back closes one thing at a time', async ({ page }) => {
  await open(page);
  await cell(page, ROW).tap();
  await expect(card(page)).toContainText(/rocky9-arm64.*Agent time.*Median run/);
  await expect(page).toHaveURL(/\/stats$/);
  // the same cell again closes it, another tells of itself
  await cell(page, ROW).tap();
  await expect(card(page)).toHaveCount(0);
  await cell(page, ROW).tap();
  await cell(page, '2/rocky9-amd64').tap();
  await expect(card(page)).toContainText('rocky9-amd64');
  await page.goBack();
  await expect(card(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/stats$/);
  await cell(page, ROW).tap();
  await card(page).getByRole('button', { name: 'Show its steps' }).tap();
  await expect(card(page)).toHaveCount(0);
  await expect(cell(page, 'build')).toBeVisible();
  // of a step there is nothing more to open
  await cell(page, 'build').tap();
  await expect(card(page)).toContainText('build');
  await expect(card(page).getByRole('button')).toHaveCount(1);
  await card(page).getByRole('button', { name: 'Close' }).tap();
  await smaller(page).tap();
  await expect(cell(page, 'build')).toHaveCount(0);
  await map(page).getByRole('button', { name: 'rocky9-arm64', exact: true }).tap();
  await expect(cell(page, 'build')).toBeVisible();
  await page.goBack();
  await expect(cell(page, ROW)).toBeVisible();
  await expect(page).toHaveURL(/\/stats$/);
});

test('what tells of a cell does not lie on it', async ({ page }) => {
  await open(page);
  for (const c of await map(page).locator('.tm-c:not(.rest)').all()) {
    await c.tap();
    const [tip, of] = [(await card(page).boundingBox())!, (await c.boundingBox())!];
    expect(Math.min(of.y + of.height, of.y + 60)).toBeLessThanOrEqual(tip.y + 1);
    await page.keyboard.press('Escape');
    await expect(card(page)).toHaveCount(0);
  }
  // the frame has not been moved for it
  expect(await page.evaluate(() => document.documentElement.scrollTop + document.body.scrollTop)).toBe(0);
});

test('an event is chosen by a tap, and not by another', async ({ page }) => {
  await open(page, '/stats?by=event');
  await cell(page, 'manual').tap();
  await expect(card(page)).toContainText('By hand');
  await expect(cell(page, 'manual')).toHaveAttribute('aria-pressed', 'true');
  await cell(page, 'manual').tap();
  await expect(cell(page, 'manual')).toHaveAttribute('aria-pressed', 'false');
  await expect(card(page)).toHaveCount(0);
});

test('at 320 px the times of the answer are whole: they go on in the next line', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await open(page);
  const cut = await page.locator('.ans').evaluate((ans) => {
    const all = [...ans.querySelectorAll('.nb, .ans-m b, .ans-m .mono')];
    // where what holds them ends, inside of its edge
    const right = ans.querySelector('.ans-w')!.getBoundingClientRect().right + 1;
    return [all.length > 2, ...all.filter((e) => e.getBoundingClientRect().right > right).map((e) => e.textContent)];
  });
  expect(cut).toEqual([true]);
  // the numbers of the fixture move with the day
  await expect(page.locator('.ans')).toContainText(/ takes \d+m( \d+s)?, was \d+m \d+s\./);
});

for (const width of [320, 360, 390])
  test(`no two words of the chart lie over each other, and none leaves the card: ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    // weeks counted whole, in part, and not at all
    for (const mode of ['whole', 'week', 'days']) {
      await page.request.post('/__fixture/stats?mode=' + mode);
      await page.goto('/stats');
      await expect(page.locator('.ans svg text').first()).toBeVisible();
      const over = await page.locator('.ans').evaluate((ans) => {
        const card = ans.getBoundingClientRect();
        const all = [...ans.querySelectorAll('svg text, .dc-lg > span')].map(
          (t) => [t.textContent, t.getBoundingClientRect()] as const,
        );
        return all.flatMap(([text, a], i) => [
          ...(a.right > card.right ? [`${text} sticks out`] : []),
          ...all
            .slice(i + 1)
            .filter(([, b]) => Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0.5)
            .filter(([, b]) => Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 2)
            .map(([other]) => `${text} is over ${other}`),
        ]);
      });
      expect(over, mode).toEqual([]);
    }
  });

for (const [width, height] of [
  [320, 640],
  [360, 800],
  [390, 844],
  [768, 1024],
  [844, 390],
] as const)
  test(`fits ${width} by ${height}, and a finger hits everything`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await open(page);
    const check = async (where: string) => {
      const small = await page.evaluate(() => {
        const page = document.querySelector('.rp-body')!;
        const all = [
          ...document.querySelectorAll('.tm button:not(.gone), .btm-tip button, .st-cols .sec-h .segs button'),
        ];
        return [
          ...(page.scrollWidth > page.clientWidth ? ['the page goes sideways'] : []),
          ...all
            .map((b) => [b.textContent, b.getBoundingClientRect()] as const)
            .filter(([, r]) => r.height < 43.5 || r.width < 43.5 || r.left < 0 || r.right > window.innerWidth)
            .map(([t, r]) => `${t}: ${r.width} by ${r.height} at ${r.left}`),
        ];
      });
      expect(small, where).toEqual([]);
    };
    await check('all workflows');
    await cell(page, ROW).tap();
    await check('a card');
    await card(page).getByRole('button', { name: 'Show its steps' }).tap();
    await expect(cell(page, 'build')).toBeVisible();
    await page.waitForTimeout(700);
    await check('the steps');
    await smaller(page).tap();
    await expect(cell(page, 'build')).toHaveCount(0);
    await page.waitForTimeout(700);
    await check('the smaller steps');
    await page.goto('/stats?by=event');
    await cell(page, 'manual').waitFor();
    await check('events');
  });
