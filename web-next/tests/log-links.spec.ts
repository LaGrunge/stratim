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

// The addresses in a log are links: a click opens one, and the text around and in it is selected as before.
import { expect, test } from '@playwright/test';

const UNIT = 9118 * 1000 + 4;
const ADDRESS = 'https://ci.dev/report?id=7';

test.beforeEach(async ({ page, context }) => {
  await page.request.post('/__fixture/reset');
  await context.route('https://ci.dev/**', (route) => route.fulfill({ body: 'the report' }));
  // every fifth line has one
  await page.route(/\/logs?\?/, async (route) => {
    const res = await route.fetch();
    const log = (await res.json()) as { lines?: { n: number; text: string; s?: unknown }[] };
    for (const l of log.lines ?? []) if (l.n % 5 === 0) [l.text, l.s] = [`report: ${ADDRESS}.`, undefined];
    await route.fulfill({ response: res, json: log });
  });
  await page.goto(`/r/mariadb-corporation/mariadb-columnstore-engine/p/4518?step=${UNIT}`);
});

test('an address in the log opens in a new tab, and the line is not picked', async ({ page, context }) => {
  const link = page.getByTestId('log').getByRole('link', { name: ADDRESS }).first();
  await expect(link).toHaveAttribute('href', ADDRESS);
  const at = page.url();
  const [tab] = await Promise.all([context.waitForEvent('page'), link.click()]);
  await expect(tab).toHaveURL(ADDRESS);
  expect(await tab.evaluate(() => window.opener)).toBeNull();
  expect(page.url()).toBe(at);
  // the row it is on is picked by its number, and the log still goes by the keys once it is gone
  await page.locator('.ln:has(a) .n').first().click();
  await expect(page).toHaveURL(/[?&]L=\d+/);
  await link.focus();
  const first = await page.locator('.ln').first().getAttribute('data-n');
  for (let i = 0; i < 3; i++) await page.keyboard.press('PageUp');
  await expect(page.locator('.ln').first()).not.toHaveAttribute('data-n', first!);
});

test('a part of an address is selected with the mouse, and opens nothing', async ({ page, context }) => {
  const box = (await page.getByTestId('log').getByRole('link').first().boundingBox())!;
  const y = box.y + box.height / 2;
  await page.mouse.move(box.x + 2, y);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2, y, { steps: 5 });
  await page.mouse.up();
  const text = await page.evaluate(() => String(getSelection()));
  expect(text.length).toBeGreaterThan(5);
  expect(ADDRESS).toContain(text);
  await page.waitForTimeout(300);
  expect(context.pages()).toHaveLength(1);
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

  test('a tap on an address opens it, one beside it picks the line', async ({ page, context }) => {
    await page.getByTestId('crash-files').waitFor();
    // after the cause: in the window for sure
    const link = page.locator('.ln.hit ~ .ln a').first();
    const at = async () => (await link.boundingBox())!;
    const { x, y } = await at();
    const [tab] = await Promise.all([context.waitForEvent('page'), page.touchscreen.tap(x + 40, y + 6)]);
    await expect(tab).toHaveURL(ADDRESS);
    await tab.close();
    expect(page.url()).not.toContain('L=');
    await page.touchscreen.tap(x - 20, (await at()).y + 6);
    await expect(page).toHaveURL(/[?&]L=\d+/);
  });
});
