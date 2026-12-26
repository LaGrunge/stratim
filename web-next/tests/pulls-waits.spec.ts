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

// What a pull request of the list waits for: the column, and what it is beside.
// cspell:ignore oskar
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const rows = (page: Page) => page.locator('.pulls .it');
const row = (page: Page, n: number) => page.getByTestId('pull-' + n);

async function open(page: Page, at = '/pulls') {
  await page.goto(at);
  await rows(page).first().waitFor();
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/team?mode=moves');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('a row tells what it waits for, whom and for how long', async ({ page }) => {
  await open(page);
  const cell = (n: number) => row(page, n).getByRole('group', { name: 'Waits for' });
  await expect(cell(5121)).toHaveText(/^Fix CI5h.*you$/);
  await expect(cell(5098)).toHaveText('Fix CI3dits author');
  await expect(cell(5109)).toHaveText(/^Review8d.*oskar-lind$/);
  await expect(cell(5109).getByRole('img', { name: /^waits 8 days, since \d+ \w{3}$/ })).toHaveClass(/over/);
  await expect(row(page, 5109).locator('.also')).toHaveText('reminder is yours');
  await expect(cell(5104)).toHaveText(/^Review again3d.*you$/);
  await expect(row(page, 5104).locator('.also')).toHaveText('reminder is its author’s');
});

test('no build of the commit, and not to be merged at the end of its state', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 2400 });
  await open(page);
  await expect(row(page, 5107).locator('.s')).toHaveText(/^no build of this commit\s*also Run CI$/);
  await expect(row(page, 5094).locator('.tn')).toHaveText(/^Do not merge\s*nobody’s move$/);
  const at = (of: string) =>
    rows(page).evaluateAll((all, of) => all.findLastIndex((e) => !!e.querySelector(of)), '.rw > ' + of);
  const ids = await rows(page).evaluateAll((all) => all.map((e) => e.getAttribute('data-testid')));
  expect(ids.indexOf('pull-5094')).toBe(await at('.g-ok'));
  expect(await at('.g-fail')).toBeLessThan(3);
});

test('the branch is in the details, below 1700 px only there', async ({ page }) => {
  await open(page);
  await expect(row(page, 5121).locator('.br')).toBeHidden();
  await expect(row(page, 5099).locator('.df.into')).toHaveText('→ stable-23.02');
  await page.keyboard.press('j');
  await page.keyboard.press('e');
  await expect(page.getByTestId('pull-branch')).toHaveText(/^Branch \S+ into \S+$/);
  await page.setViewportSize({ width: 1700, height: 900 });
  await expect(row(page, 5121).locator('.br')).toBeVisible();
  await expect(row(page, 5121).locator('.tn')).toBeVisible();
});

test('is read in every theme, and a long wait is framed in the light ones too', async ({ page }) => {
  await open(page);
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.evaluate((t) => localStorage.setItem('stratim.theme', t), theme);
    await open(page);
    for (const [n, of] of [
      [5121, '.vb'],
      [5121, '.age'],
      [5113, '.vb'],
      [5113, '.age'],
      [5109, '.vb'],
      [5109, '.age'],
      [5109, '.also'],
      [221, '.vb'],
      [5098, '.wh'],
    ] as const)
      expect(await contrast(row(page, n).locator(of).first()), `${theme} ${n} ${of}`).toBeGreaterThanOrEqual(4.5);
  }
});
