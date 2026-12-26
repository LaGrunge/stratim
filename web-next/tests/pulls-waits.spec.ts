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

// What a pull request of the list waits for: the column, the filter by it, and
// the search for a reviewer, with their addresses, keys and names.
// cspell:ignore dagny oskar activedescendant
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const rows = (page: Page) => page.locator('.pulls .it');
const row = (page: Page, n: number) => page.getByTestId('pull-' + n);
const search = (page: Page) => page.getByRole('combobox', { name: 'Search the open pull requests' });
const filter = (page: Page) => page.locator('[data-filter="waits for"]');
const menu = (page: Page) => page.getByRole('menu', { name: 'Waits for' });
const people = (page: Page) => page.getByRole('listbox', { name: 'People' });
const tag = (page: Page, who: string) => page.getByRole('button', { name: 'Remove reviewer ' + who });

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

test('the opened row tells why, all that stands in the way, and whose it is', async ({ page }) => {
  await open(page);
  const say = async (n: number) => {
    await row(page, n).locator('.xp').click();
    return row(page, n);
  };
  const silent = await say(5109);
  await expect(silent.getByTestId('pull-why')).toHaveText(
    'Waits for Review · oskar-lind 8d · no reviewer has answered · reminder is yours',
  );
  await expect((await say(223)).getByTestId('pull-also')).toHaveText('Also behind');
  await expect(row(page, 223).locator('.vb > span').first()).toHaveAttribute('title', 'a reviewer waits for an answer');
});

test('the target is after the title, and moves no row', async ({ page }) => {
  await page.setViewportSize({ width: 1180, height: 1600 });
  await open(page);
  const heights = () =>
    page.locator('.pulls .rw:not(.cols)').evaluateAll((all) => all.map((e) => (e as HTMLElement).offsetHeight));
  const into = page.locator('.pulls .it .into');
  await expect(into.first()).toBeVisible();
  const before = await heights();
  for (const e of await into.all()) {
    const [title, at] = [await e.locator('xpath=../a').boundingBox(), await e.boundingBox()];
    expect(at!.x).toBeGreaterThan(title!.x + title!.width);
    expect(Math.abs(at!.y + at!.height / 2 - title!.y - title!.height / 2)).toBeLessThan(3);
  }
  await page.addStyleTag({ content: '.into { display: none !important }' });
  expect(await heights()).toEqual(before);
});

test('the filter by what it waits for: in the address, with the tabs and the other filters', async ({ page }) => {
  await open(page);
  await filter(page).click();
  const item = (name: string) => menu(page).getByRole('menuitemradio', { name: new RegExp('^' + name) });
  await expect(item('anything')).toHaveAttribute('aria-checked', 'true');
  for (const name of ['Fix CI', 'Remind', 'Run CI', 'CI to finish', 'Do not merge'])
    await expect(item(name)).toBeVisible();
  // the numbers may be more than the rows: said to all
  await expect(menu(page).getByRole('group', { name: 'one pull request may wait for two things' })).toBeVisible();
  await expect(menu(page).locator('p')).toBeInViewport({ ratio: 1 });
  const n = Number(await item('Review').locator('.c').first().textContent());
  await item('Review').first().click();
  await expect(page).toHaveURL(/\/pulls\?waits=review$/);
  await expect(filter(page)).toBeFocused();
  await expect(filter(page)).toContainText('Review');
  await expect(rows(page)).toHaveCount(n);
  await page.locator('[data-filter="author"]').click();
  await page.getByRole('menuitemradio', { name: /^dagny/ }).click();
  await expect(rows(page)).toHaveCount(2);
  await page.locator('[data-tab="failing"]').click();
  await expect(rows(page)).toHaveCount(0);
  await expect(page).toHaveURL(/waits=review/);
  // Escape in the search takes them all away
  await page.keyboard.press('f');
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/\/pulls$/);
});

test('the keys of the menu: down, Home, End, Enter, Escape', async ({ page }) => {
  await open(page);
  await filter(page).focus();
  await page.keyboard.press('Enter');
  const items = menu(page).getByRole('menuitemradio');
  // opened by a key: on what is set
  await expect(items.first()).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(items.nth(1)).toBeFocused();
  await page.keyboard.press('End');
  await expect(items.last()).toBeFocused();
  await page.keyboard.press('Home');
  await expect(items.first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(menu(page)).toHaveCount(0);
  await expect(filter(page)).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/waits=fix_ci$/);
  await expect(filter(page)).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(items.nth(1)).toBeFocused();
});

test('the run that the user may approve is theirs, also in a repository out of the scope', async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await open(page);
  const cell = row(page, 3318).locator('.tn');
  await expect(cell).toHaveText(/^Approve the run.*you$/);
  // another scope, whose runs to approve do not tell of this one
  await page.evaluate(() => {
    localStorage.setItem('stratim.scope', 'LaGrunge/stratim');
    sessionStorage.clear();
  });
  await open(page, '/pulls?repo=mariadb-corporation/mariadb-columnstore-engine');
  await expect(cell).toHaveText(/^Approve the run.*you$/);
  const none = { items: [], total: 0, asking: [], event_id: 1 };
  await page.route(/\/api\/v2\/approvals/, (r) => r.fulfill({ json: none }));
  await page.evaluate(() => sessionStorage.clear());
  await open(page, '/pulls?repo=mariadb-corporation/mariadb-columnstore-engine');
  await expect(cell).toHaveText(/^Approve the run.*an admin$/);
});

test('while reviews are being read a filter by them says that there may be more', async ({ page }) => {
  await page.request.post('/__fixture/team?mode=unread');
  await open(page);
  const note = page.getByTestId('pulls-reviews-unread');
  await expect(note).toHaveCount(0);
  await page.goto('/pulls?reviewer=nobody-yet');
  await expect(page.getByTestId('pulls-none')).toBeVisible();
  await expect(note).toHaveText(/^Reviews of \d+ more pull requests are still being read\.$/);
});

test('the search offers a person as a reviewer and as an author, by the keys', async ({ page }) => {
  await open(page);
  const before = (await filter(page).boundingBox())!.x;
  await page.keyboard.press('f');
  await page.keyboard.type('os');
  await expect(people(page)).toHaveCount(0);
  await page.keyboard.type('kar');
  await expect(people(page).getByRole('option')).toHaveText(['oskar-lind as reviewer5', 'oskar-lind as author1']);
  await expect(search(page)).toHaveAttribute('aria-expanded', 'true');
  const chosen = async () => page.locator(`[id="${await search(page).getAttribute('aria-activedescendant')}"]`);
  // none before an arrow: Enter is of the text
  await expect(search(page)).not.toHaveAttribute('aria-activedescendant');
  await page.keyboard.press('Enter');
  await expect(search(page)).not.toBeFocused();
  await expect(search(page)).toHaveValue('oskar');
  await expect(page).toHaveURL(/\/pulls\?q=oskar$/);
  await search(page).focus();
  await page.keyboard.press('ArrowDown');
  await expect(await chosen()).toContainText('as reviewer');
  await page.keyboard.press('ArrowDown');
  await expect(await chosen()).toContainText('as author');
  await page.keyboard.press('ArrowUp');
  // away with the offer, the text stays; one more letter brings it back
  await page.keyboard.press('Escape');
  await expect(people(page)).toHaveCount(0);
  await expect(search(page)).toHaveValue('oskar');
  await page.keyboard.type('-');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/pulls\?reviewer=oskar-lind$/);
  await expect(search(page)).toHaveValue('');
  await expect(rows(page)).toHaveCount(5);
  // after the filters, which keep their places
  expect((await filter(page).boundingBox())!.x).toBe(before);
  const [into, own] = [
    await page.locator('[data-filter="into"]').boundingBox(),
    await tag(page, 'oskar-lind').boundingBox(),
  ];
  expect(own!.x).toBeGreaterThan(into!.x + into!.width);
  await tag(page, 'oskar-lind').click();
  await expect(page).toHaveURL(/\/pulls$/);
  await expect(page.locator('[data-filter="into"]')).toBeFocused();
});

test('a click takes a person; the address of a reviewer opens as it was', async ({ page }) => {
  await open(page);
  await search(page).fill('oskar');
  await people(page)
    .getByRole('option', { name: /as author/ })
    .click();
  await expect(page).toHaveURL(/\/pulls\?author=oskar-lind$/);
  await expect(rows(page)).toHaveCount(1);
  await open(page, '/pulls?waits=remind&reviewer=OSKAR-lind');
  await expect(rows(page)).toHaveCount(2);
  await expect(tag(page, 'OSKAR-lind')).toBeVisible();
  // one of a later client is no filter
  await open(page, '/pulls?waits=tomorrow');
  await expect(filter(page)).toContainText('anything');
  await expect(page.locator('[data-tab="all"] .c')).toHaveText('23');
});

for (const width of [360, 390])
  test(`on a phone of ${width}: the filters, the menu and the search fit, all large enough`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await open(page, '/pulls?waits=review&reviewer=oskar-lind');
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
    const boxes = await page
      .locator('.pulls .filter-bar :is(.fl, .find)')
      .evaluateAll((all) => all.map((e) => e.getBoundingClientRect().toJSON() as DOMRect));
    expect(boxes).toHaveLength(5);
    for (const [i, a] of boxes.entries()) {
      expect(Math.min(a.width, a.height)).toBeGreaterThanOrEqual(44);
      expect(a.right).toBeLessThanOrEqual(width);
      for (const b of boxes.slice(i + 1))
        expect(a.right <= b.left || b.right <= a.left || a.bottom <= b.top || b.bottom <= a.top).toBe(true);
    }
    // what it waits for and whom on one line
    const cell = row(page, 5109).locator('.tn');
    expect((await cell.boundingBox())!.height).toBeLessThan(30);
    expect(await fits()).toBe(true);
    await tag(page, 'oskar-lind').click();
    await filter(page).click();
    await menu(page)
      .getByRole('menuitemradio', { name: /^Do not merge/ })
      .click();
    await expect(rows(page)).toHaveCount(1);
    await search(page).fill('');
    await search(page).focus();
    await page.keyboard.type('oskar');
    await expect(people(page).getByRole('option').first()).toBeVisible();
    expect(await fits()).toBe(true);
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
