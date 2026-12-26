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

// The steps of the browser's history with something open over a page of a
// phone. In Chromium and in Firefox, whose listeners hear of a step in another
// order, and in CI in WebKit. Each test asks for the screen and for the entry, not for the address
// alone: that of an entry left behind is the page's too.
import { test, expect, type Page } from '@playwright/test';

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

const bar = (page: Page) => page.getByRole('navigation', { name: 'Screens' });
const more = (page: Page) => bar(page).getByRole('button', { name: 'More' });
const sheets = (page: Page) => page.locator('dialog');
const press = (page: Page, name: string) => page.getByRole('button', { name, exact: true }).click();

/** The screen shown, with nothing over it and no entry left. */
async function at(page: Page, screen: string) {
  await expect(page.getByRole('heading', { level: 1, name: screen })).toBeVisible();
  await expect(sheets(page)).toHaveCount(0);
  await expect.poll(() => page.evaluate(() => !!history.state.sheet)).toBe(false);
}
const back = (page: Page) => page.evaluate(() => history.back());

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.goto('/main');
  await page.locator('.mn .hr').first().waitFor();
  await bar(page).getByRole('link', { name: 'Pipelines' }).click();
  await page.locator('.pls .prow').first().waitFor();
});

test('a page opened from a sheet is one step from the page under it', async ({ page }) => {
  await more(page).click();
  await sheets(page).getByRole('link', { name: 'Stats' }).click();
  await at(page, 'Stats');
  await back(page);
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
  await page.goForward();
  await at(page, 'Pipelines');
  await page.goForward();
  await at(page, 'Stats');
});

test('a filter picked in a sheet is a step of its own', async ({ page }) => {
  await press(page, 'Filters');
  await sheets(page).locator('[data-filter="status"]').click();
  await page.locator('dialog.pop').getByText('Failed', { exact: true }).click();
  await expect(page).toHaveURL(/status=failure/);
  await back(page);
  await expect(page.locator('dialog.pop')).toHaveCount(0);
  await expect(sheets(page)).toHaveCount(1);
  await expect.poll(() => page.evaluate(() => !!history.state.sheet)).toBe(true);
  await back(page);
  await at(page, 'Pipelines');
  await expect(page.getByRole('button', { name: 'Filters 1' })).toBeVisible();
  await back(page);
  await expect(page.getByRole('button', { name: 'Filters', exact: true })).toBeVisible();
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});

test('several steps back leave the page, with nothing over it', async ({ page }) => {
  await more(page).click();
  await page.evaluate(() => history.go(-2));
  await at(page, 'Main');
  await page.goForward();
  await at(page, 'Pipelines');
  await press(page, 'Filters');
  await sheets(page).locator('[data-filter="status"]').click();
  await expect(sheets(page)).toHaveCount(2);
  await page.evaluate(() => history.go(-2));
  await at(page, 'Main');
});

test('Back twice at once closes two sheets, and leaves no step', async ({ page, browserName }) => {
  test.skip(browserName === 'webkit', 'takes two steps asked for at once as one');
  await press(page, 'Filters');
  await sheets(page).locator('[data-filter="status"]').click();
  await expect(sheets(page)).toHaveCount(2);
  await page.evaluate(() => {
    history.back();
    history.back();
  });
  // on whichever page the second one ended, the address and the screen are of it
  await expect(async () => {
    const on = new URL(page.url()).pathname === '/main' ? 'Main' : 'Pipelines';
    await expect(page.getByRole('heading', { level: 1, name: on })).toBeVisible({ timeout: 100 });
  }).toPass();
  await page.waitForTimeout(300);
  await at(page, new URL(page.url()).pathname === '/main' ? 'Main' : 'Pipelines');
});

test('loaded again with a sheet open, there is no sheet and no step of it', async ({ page }) => {
  await more(page).click();
  await expect(sheets(page)).toBeVisible();
  await page.reload();
  await page.locator('.pls .prow').first().waitFor();
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});

test('Forward after a sheet is closed opens nothing and leaves no step', async ({ page }) => {
  await more(page).click();
  await expect(sheets(page)).toBeVisible();
  await back(page);
  await at(page, 'Pipelines');
  await page.evaluate(() => history.forward());
  await page.waitForTimeout(200);
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});

test('the sheet within closed by the browser, the one under it stays', async ({ page }) => {
  await press(page, 'Filters');
  await sheets(page).locator('[data-filter="status"]').click();
  await page.locator('dialog.pop').evaluate((d: HTMLDialogElement) => d.requestClose());
  await expect(page.locator('dialog.pop')).toHaveCount(0);
  await expect(page.getByRole('dialog', { name: 'Filters' })).toBeVisible();
  await page.waitForTimeout(200);
  await expect(page.getByRole('dialog', { name: 'Filters' })).toBeVisible();
  await page.getByRole('dialog', { name: 'Filters' }).evaluate((d: HTMLDialogElement) => d.requestClose());
  await at(page, 'Pipelines');
});

for (const name of ['More', 'Filters'])
  test(`${name}: turned on its side and back, the phone has no sheet and no step of it`, async ({ page }) => {
    await press(page, name);
    await expect(sheets(page)).toBeVisible();
    await page.setViewportSize({ width: 844, height: 390 });
    await at(page, 'Pipelines');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.waitForTimeout(200);
    await at(page, 'Pipelines');
    await back(page);
    await at(page, 'Main');
  });

test('a page opened while a closed sheet steps off is one step from the page under it', async ({ page }) => {
  // the step takes its time, as on a slow phone: the link is pressed before it is made
  await page.evaluate(() => {
    const go = history.go.bind(history);
    history.go = (by) => void setTimeout(() => go(by), 100);
  });
  await more(page).click();
  await expect(sheets(page)).toHaveCount(1);
  await page.evaluate(() => {
    document.querySelector<HTMLElement>('dialog [aria-label="Close"]')!.click();
    setTimeout(() => document.querySelector<HTMLElement>('.tabbar a[href$="/pulls"]')!.click(), 30);
  });
  await page.waitForTimeout(500);
  await at(page, 'Pull requests');
  await expect(page).toHaveURL('/pulls');
  await back(page);
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});

test('Jump to closes by Back and by its button, and gives the focus back', async ({ page }) => {
  const jump = page.getByRole('dialog', { name: 'Jump to' });
  for (const close of [() => back(page), () => press(page, 'Close'), () => page.keyboard.press('Escape')]) {
    await more(page).click();
    await sheets(page).getByRole('button', { name: 'Jump to…' }).click();
    await expect(jump.getByRole('combobox')).toBeFocused();
    await close();
    await expect(jump).toHaveCount(0);
    await at(page, 'Pipelines');
    await expect(more(page)).toBeFocused();
  }
  await more(page).click();
  await sheets(page).getByRole('button', { name: 'Jump to…' }).click();
  await jump.getByRole('option', { name: /Flakes/ }).click();
  await at(page, 'Flakes');
  await back(page);
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});

test('Back in the second step of Jump to leads to the first, then closes it', async ({ page }) => {
  const jump = page.getByRole('dialog', { name: 'Jump to' });
  const field = jump.getByRole('combobox');
  const open = async () => {
    await more(page).click();
    await sheets(page).getByRole('button', { name: 'Jump to…' }).click();
    await field.fill('timeout');
    await jump.getByRole('option', { name: /^Timeout/ }).click();
    await expect(field).toHaveAccessibleName('Which repository?');
  };
  await open();
  await back(page);
  await expect(field).toHaveAccessibleName('Jump to');
  await expect(field).toHaveValue('timeout');
  // again, as often as one likes
  await jump.getByRole('option', { name: /^Timeout/ }).click();
  await expect(field).toHaveAccessibleName('Which repository?');
  await back(page);
  await expect(field).toHaveValue('timeout');
  await back(page);
  await expect(jump).toHaveCount(0);
  await at(page, 'Pipelines');
  // its button closes both at once, and leaves no entry
  await open();
  await press(page, 'Close');
  await expect(jump).toHaveCount(0);
  await at(page, 'Pipelines');
  // a place picked there is one step from the page under it
  await open();
  await jump.getByRole('option', { name: /^stratim/ }).click();
  await expect(page).toHaveURL('/r/LaGrunge/stratim/settings/builds#timeout_minutes');
  await expect(page.locator('[data-setting="timeout_minutes"]')).toBeFocused();
  await back(page);
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});

test('Back twice at once in the second step of Jump to closes both, and stays on the page', async ({
  page,
  browserName,
}) => {
  test.skip(browserName !== 'webkit', 'the others make the step forward, and leave out or make the one back');
  const jump = page.getByRole('dialog', { name: 'Jump to' });
  await more(page).click();
  await sheets(page).getByRole('button', { name: 'Jump to…' }).click();
  await jump.getByRole('combobox').fill('timeout');
  await jump.getByRole('option', { name: /^Timeout/ }).click();
  await expect(jump.getByRole('combobox')).toHaveAccessibleName('Which repository?');
  // the second is pressed while the step forward after the first is on its way
  await page.evaluate(() => {
    const go = history.go.bind(history);
    history.go = (by) => {
      history.go = go;
      go(by);
      history.back();
    };
    history.back();
  });
  await expect(jump).toHaveCount(0);
  await at(page, 'Pipelines');
  await back(page);
  await at(page, 'Main');
});
