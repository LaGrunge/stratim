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

// The second of two quick clicks at one place does nothing to what the first
// one brought there; a click elsewhere, a later one and a key are never lost.
import { test, expect, type Page } from '@playwright/test';
import { heardAgain } from './heardAgain.ts';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const AT = `${REPO}/settings/secrets`;
const ONE = 'COVERITY_TOKEN';

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const form = (page: Page) => page.getByRole('form');
const middle = async (page: Page, name: string) => {
  const one = button(page, name).last();
  await one.scrollIntoViewIfNeeded();
  const b = (await one.boundingBox())!;
  return [b.x + b.width / 2, b.y + b.height / 2] as const;
};
/** The clicks that came to the page. */
const heard = (page: Page) => page.evaluate(() => (window as unknown as { heard: number }).heard);

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.addInitScript(() => {
    const w = window as unknown as { heard: number };
    w.heard = 0;
    addEventListener('click', () => w.heard++);
  });
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('a click at the same place soon after is lost, no other is', async ({ page }) => {
  await page.goto(AT);
  const cancel = async () => {
    await button(page, 'Edit ' + ONE).click();
    await expect(form(page)).toBeVisible();
    // the form was opened by a click too
    await heardAgain(page);
    const at = await middle(page, 'Cancel');
    await page.mouse.click(...at);
    await expect(form(page)).toHaveCount(0);
    return { at, was: await heard(page) };
  };
  let { at, was } = await cancel();
  await page.waitForTimeout(150);
  await page.mouse.click(...at);
  expect(await heard(page)).toBe(was);
  await expect(form(page)).toHaveCount(0);

  // the focus is where the first one has put it
  await expect(button(page, 'Edit ' + ONE)).toBeFocused();

  // what is there is another thing, and is not of this test
  const inert = () => page.addStyleTag({ content: '.held .btn { pointer-events: none }' });
  const style = await inert();
  await style.evaluate((e) => (e as HTMLStyleElement).remove());
  await heardAgain(page);
  ({ at, was } = await cancel());
  let off = await inert();
  await page.mouse.click(at[0] - 30, at[1]);
  expect(await heard(page)).toBe(was + 1);
  await off.evaluate((e) => (e as HTMLStyleElement).remove());

  ({ at, was } = await cancel());
  off = await inert();
  await heardAgain(page);
  await page.mouse.click(...at);
  expect(await heard(page)).toBe(was + 1);
});

test('two quick keys are both heard, and so are clicks without a pointer and after another', async ({ page }) => {
  await page.goto(AT);
  await button(page, 'Edit ' + ONE).click();
  await expect(form(page)).toBeVisible();
  await button(page, 'Cancel').focus();
  await page.keyboard.press('Enter');
  await expect(button(page, 'Edit ' + ONE)).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(form(page)).toBeVisible();
  await heardAgain(page);
  await page.mouse.click(...(await middle(page, 'Cancel')));
  await expect(form(page)).toHaveCount(0);
  // one elsewhere tells that the next is on purpose
  await page.mouse.click(...(await middle(page, 'Edit ' + ONE)));
  await expect(form(page)).toBeVisible();
  const at = await middle(page, 'Cancel');
  await page.mouse.click(...at);
  await expect(form(page)).toHaveCount(0);
  const was = await heard(page);
  await page.mouse.click(2, 890);
  await page.mouse.click(...at);
  expect(await heard(page)).toBe(was + 2);
  await page.keyboard.press('Escape');
  await page.reload();
  await button(page, 'Edit ' + ONE).evaluate((e) => (e as HTMLElement).click());
  await expect(form(page)).toBeVisible();
});

test('what its own button closes it opens again at once; a pick in it is not made twice', async ({ page }) => {
  await page.goto('/stats');
  const last = page.getByRole('button', { name: /^Last/ });
  const card = page.getByRole('dialog', { name: 'Period' });
  const b = (await last.boundingBox())!;
  const at = [b.x + b.width / 2, b.y + b.height / 2] as const;
  await page.mouse.click(...at);
  await expect(card).toBeVisible();
  await page.mouse.click(...at);
  await expect(card).toHaveCount(0);
  await page.mouse.click(...at);
  await expect(card).toBeVisible();

  const pick = (await card.getByRole('menuitemradio').last().boundingBox())!;
  const there = [pick.x + pick.width / 2, pick.y + pick.height / 2] as const;
  await page.mouse.click(...there);
  await expect(card).toHaveCount(0);
  const was = await heard(page);
  await page.mouse.click(...there);
  expect(await heard(page)).toBe(was);
});

test('two clicks that close a form or delete one open nothing of the next row', async ({ page }) => {
  await page.goto(AT);
  await button(page, 'Edit ' + ONE).click();
  await expect(form(page)).toBeVisible();
  let at = await middle(page, 'Cancel');
  await page.mouse.click(...at);
  await page.waitForTimeout(100);
  await page.mouse.click(...at);
  await page.waitForTimeout(500);
  await expect(form(page)).toHaveCount(0);

  await button(page, 'Delete ' + ONE).click();
  await expect(button(page, 'Keep')).toBeFocused();
  at = await middle(page, 'Delete');
  await page.mouse.click(...at);
  await expect(page.locator(`[data-name="${ONE}"]`)).toHaveCount(0);
  await page.mouse.click(...at);
  await page.waitForTimeout(500);
  await expect(page.getByTestId('held').getByRole('group')).toHaveCount(0);
});

test('a second click on Start opens nothing of the page of the run', async ({ page }) => {
  // a slow machine takes longer than a double click to open the page: events have a slower clock here
  await page.addInitScript(() => {
    const at = Object.getOwnPropertyDescriptor(Event.prototype, 'timeStamp')!.get!;
    Object.defineProperty(Event.prototype, 'timeStamp', {
      get(this: Event) {
        return (at.call(this) as number) / 100;
      },
    });
  });
  await page.goto(REPO + '/run');
  const start = page.getByRole('button', { name: /^Start/ }).last();
  await expect(start).toBeEnabled();
  await expect(page.getByTestId('run-start')).toContainText('Start');
  const b = (await start.boundingBox())!;
  const at = [b.x + b.width / 2, b.y + b.height / 2] as const;
  await page.mouse.click(...at);
  await expect(page).toHaveURL(/\/p\/\d+$/);
  // the address comes before the page
  await expect(page.locator('.ppl')).toBeVisible();
  const [url, was] = [page.url(), await heard(page)];
  await page.mouse.click(...at);
  expect(await heard(page)).toBe(was);
  expect(page.url()).toBe(url);
});

test.describe('on a phone', () => {
  test.use({ hasTouch: true });
  const twice = async (page: Page, at: readonly [number, number], gap: number) => {
    await page.touchscreen.tap(...at);
    await page.waitForTimeout(gap);
    await page.touchscreen.tap(...at);
    await page.waitForTimeout(600);
  };
  test('the veil of a sheet does not close it as it opens, and does later', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(AT);
    await button(page, 'Add a secret').scrollIntoViewIfNeeded();
    const b = (await button(page, 'Add a secret').boundingBox())!;
    const veil = [b.x < 195 ? 380 : 10, 5] as const;
    await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2);
    await page.getByRole('dialog').waitFor();
    await page.touchscreen.tap(...veil);
    await expect(form(page)).toBeVisible();
    await heardAgain(page);
    await page.touchscreen.tap(...veil);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });
  test('what Back has closed opens again by the next tap', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(AT);
    const at = await middle(page, 'More for ' + ONE);
    await page.touchscreen.tap(...at);
    await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeVisible();
    await page.evaluate(() => history.back());
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await page.touchscreen.tap(...at);
    await expect(page.getByRole('menuitem', { name: 'Edit' })).toBeVisible();
  });
  for (const width of [360, 390])
    test(`two taps of ${width} on what a sheet has leave the page as it is`, async ({ page }) => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(AT);
      const sheet = page.getByRole('dialog');
      const edit = async () => {
        await button(page, 'More for ' + ONE).tap();
        await heardAgain(page);
        await page.getByRole('menuitem', { name: 'Edit' }).tap();
        await expect(form(page)).toBeVisible();
        await heardAgain(page);
      };
      for (const gap of [0, 200]) {
        await edit();
        await twice(page, await middle(page, 'Cancel'), gap);
        await expect(sheet).toHaveCount(0);
        expect(page.url()).toContain(AT);
        await edit();
        await page.getByLabel('Note').fill('of ' + gap);
        await twice(page, await middle(page, 'Save'), gap);
        await expect(sheet).toHaveCount(0);
        expect(page.url()).toContain(AT);
        await button(page, 'More for ' + ONE).tap();
        await heardAgain(page);
        const b = (await page.getByRole('menuitem', { name: 'Delete…' }).boundingBox())!;
        await twice(page, [b.x + b.width / 2, b.y + b.height / 2], gap);
        await expect(page.getByRole('group', { name: `Delete ${ONE}?` })).toBeVisible();
        expect(page.url()).toContain(AT);
        await button(page, 'Keep').tap();
        await heardAgain(page);
        await twice(page, await middle(page, 'Add a secret'), gap);
        await expect(form(page)).toBeVisible();
        await button(page, 'Cancel').tap();
        await heardAgain(page);
      }
    });
});
