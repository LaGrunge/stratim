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

// The page that turns on a repository of the forge, and what leads to it.
import { test, expect, type Page } from '@playwright/test';
import { session } from './session.ts';

const AT = '/settings/turn-on';
const NEW = 'mariadb-corporation/server-docs';
const row = (page: Page, name: string) => page.locator(`[data-name="${name}"]`);
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const find = (page: Page) => page.getByRole('textbox', { name: 'Find a repository' });
const TURN = /\/api\/repos\?forge_remote_id=/;

function changes(page: Page) {
  const sent: string[] = [];
  page.on('request', (r) => TURN.test(r.url()) && sent.push(new URL(r.url()).search));
  return sent;
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('is found, turned on once for two presses, and leads to its settings', async ({ page }) => {
  const sent = changes(page);
  await page.goto('/settings');
  await page.getByRole('link', { name: 'Turn on another repository…' }).click();
  await expect(page).toHaveURL(AT);
  await expect(page.getByRole('listitem')).toHaveCount(7);
  await find(page).fill('docs server');
  await expect(page.getByRole('listitem')).toHaveCount(1);
  await page.route(TURN, async (r) => {
    await new Promise((ok) => setTimeout(ok, 400));
    await r.fallback();
  });
  await button(page, `Turn on ${NEW}`).dblclick();
  await expect(row(page, NEW)).toContainText('On.');
  await expect(row(page, NEW).getByRole('link')).toBeFocused();
  await expect(page.getByText(`${NEW} is turned on: the next push starts a pipeline.`)).toBeVisible();
  expect(sent).toEqual(['?forge_remote_id=f2']);
  await find(page).fill('zzz');
  await expect(page.getByText('None has “zzz” in its name.')).toBeVisible();
});

test('one that is off, that has the name of another, or is not on the forge', async ({ page }) => {
  await page.request.post('/__fixture/repository?off=1');
  await page.goto(AT);
  const off = 'mariadb-corporation/mariadb-columnstore-engine';
  await expect(row(page, off)).toContainText('Off.');
  await expect(row(page, off).getByRole('link')).toHaveAttribute('href', `/r/${off}/settings/repository`);
  await expect(row(page, 'mariadb-corporation/remade')).toContainText('An older one of this name is here');
  await expect(row(page, 'mariadb-corporation/left')).toContainText(
    'GitHub has it archived, does not have it any more',
  );
  for (const name of ['remade', 'left']) {
    await expect(row(page, 'mariadb-corporation/' + name).getByRole('button')).toHaveCount(0);
    await expect(row(page, 'mariadb-corporation/' + name).getByRole('link')).toHaveText('See the one here');
  }
  await button(page, `Turn on ${off}`).click();
  await expect(row(page, off)).toContainText('On.');
});

test('why it was not turned on is told in its row; a lost answer is found out', async ({ page }) => {
  await page.request.post('/__fixture/repository?off=1');
  await page.goto(AT);
  const refuse = (r: import('@playwright/test').Route) =>
    r.fulfill({ status: 403, contentType: 'text/plain', body: 'Repo owner is not allowed' });
  await page.route(TURN, refuse);
  await button(page, `Turn on ${NEW}`).click();
  await expect(row(page, NEW).getByRole('alert')).toHaveText('It was not turned on. Repo owner is not allowed.');
  await expect(button(page, `Turn on ${NEW}`)).toBeVisible();
  await page.unroute(TURN, refuse);
  const lose = (r: import('@playwright/test').Route) => r.abort();
  await page.route(TURN, lose);
  await button(page, `Turn on ${NEW}`).click();
  await expect(row(page, NEW).getByRole('alert')).toContainText('It is not known whether it was turned on.');
  // it comes through, its answer does not
  await page.unroute(TURN, lose);
  await page.route(TURN, async (r) => {
    await r.fetch();
    await r.abort();
  });
  const off = 'mariadb-corporation/mariadb-columnstore-engine';
  await button(page, `Turn on ${off}`).click();
  await expect(row(page, off)).toContainText('On.');
  await expect(page.getByRole('status').filter({ hasText: `${off} is turned on` })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('one that somebody else turned on is on; a renamed one leads to where it is here', async ({ page }) => {
  await page.goto(AT);
  await expect(page.getByRole('listitem')).toHaveCount(7);
  await page.request.post('/api/repos?forge_remote_id=f2');
  await button(page, `Turn on ${NEW}`).click();
  await expect(row(page, NEW)).toContainText('On.');
  await expect(page.getByRole('alert')).toHaveCount(0);
  const now = 'mariadb-corporation/columnstore';
  await page.request.post(`/__fixture/repository?off=1&renamed=${now}`);
  await page.goto(AT);
  await expect(row(page, now).getByRole('link')).toHaveAttribute(
    'href',
    '/r/mariadb-corporation/mariadb-columnstore-engine/settings/repository',
  );
  await button(page, `Turn on ${now}`).click();
  await expect(row(page, now).getByRole('link')).toHaveAttribute('href', `/r/${now}/settings`);
});

for (const off of [false, true])
  test(`a long name goes on in the next line after a / or a -${off ? ', beside what is off too' : ''}`, async ({
    page,
  }) => {
    if (off) await page.request.post('/__fixture/repository?off=1');
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(AT);
    const one = row(page, 'mariadb-corporation/mariadb-columnstore-engine');
    const name = one.locator('b');
    await expect(name).toBeVisible();
    if (off) {
      // under the name, not beside it
      const [is, state] = [(await name.boundingBox())!, (await one.getByText('Off.').boundingBox())!];
      expect(state.y).toBeGreaterThanOrEqual(is.y + is.height);
      expect(is.width).toBeGreaterThan(150);
    }
    const lines = await name.evaluate((b) => {
      const lines: string[] = [];
      let top: number | undefined;
      const all = document.createTreeWalker(b, NodeFilter.SHOW_TEXT);
      for (let text = all.nextNode(); text; text = all.nextNode())
        for (let i = 0; i < text.textContent!.length; i++) {
          const at = document.createRange();
          at.setStart(text, i);
          at.setEnd(text, i + 1);
          const y = Math.round(at.getBoundingClientRect().top);
          if (y !== top) lines.push('');
          top = y;
          lines.push((lines.pop() ?? '') + text.textContent![i]);
        }
      return lines;
    });
    expect(lines.length).toBeGreaterThan(1);
    expect(lines.length).toBeLessThan(5);
    for (const line of lines.slice(0, -1)) expect(line).toMatch(/[/_-]$/);
  });

test('one that fails after the page was left is told over the next', async ({ page }) => {
  await page.route(TURN, async (r) => {
    await new Promise((ok) => setTimeout(ok, 700));
    await r.fulfill({ status: 403, contentType: 'text/plain', body: 'Repo owner is not allowed' });
  });
  await page.goto(AT);
  await button(page, `Turn on ${NEW}`).click();
  await page.locator('.crumbs').getByRole('link', { name: 'Settings' }).click();
  await expect(page.locator('.over-page')).toContainText(`${NEW} was not turned on. Repo owner is not allowed.`);
});

test('a list that does not come is asked for again, and read again from the forge', async ({ page }) => {
  const list = /\/api\/user\/repos\?/;
  await page.route(list, (r) =>
    r.fulfill({ status: 500, contentType: 'text/plain', body: 'Error fetching repository list. bad gateway' }),
  );
  await page.goto(AT);
  await expect(page.getByRole('alert')).toContainText(
    'The repositories could not be read. Error fetching repository list',
  );
  await page.unroute(list);
  await button(page, 'Try again').click();
  await expect(page.getByRole('listitem')).toHaveCount(7);
  const again = page.waitForRequest(/\/api\/user\/repos\/refresh$/);
  await button(page, 'Read again from GitHub').click();
  await again;
  await expect(page.getByText('Read just now.')).toBeVisible();
  await page.route(/\/refresh$/, (r) => r.fulfill({ status: 500, body: '' }));
  await button(page, 'Read again from GitHub').click();
  await expect(page.getByRole('alert')).toContainText(
    'They could not be read again. The forge did not answer as it should.',
  );
});

test('with many a hundred are shown, and the search finds the others', async ({ page }) => {
  await page.request.post('/__fixture/repository?many=1');
  await page.goto(AT);
  await expect(page.getByRole('listitem')).toHaveCount(100);
  await expect(page.getByText('100 of 147 are shown')).toBeVisible();
  await find(page).fill('tool-239');
  await expect(page.getByRole('listitem')).toHaveCount(1);
});

for (const width of [360, 390])
  test(`fits a phone of ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(AT);
    await expect(page.getByRole('listitem')).toHaveCount(7);
    const { over, small } = await page.evaluate(() => ({
      over: document.documentElement.scrollWidth - window.innerWidth,
      small: [...document.querySelectorAll<HTMLElement>('.rep :is(button, a), .tof :is(button, .find)')]
        .filter((e) => e.offsetParent && e.getBoundingClientRect().height < 43.5)
        .map((e) => e.outerHTML),
    }));
    expect(over).toBeLessThanOrEqual(0);
    expect(small).toEqual([]);
  });

test.describe('without a session', () => {
  test.afterEach(({ page }) => session(page));

  test('its address leads to the login, and that back to it', async ({ page }) => {
    await session(page, 'out=1');
    await page.goto(AT);
    await expect(page).toHaveURL('/login?return_to=' + encodeURIComponent(AT));
    const to = new URL((await page.getByRole('link', { name: /^Sign in with/ }).getAttribute('href'))!, page.url());
    expect(to.searchParams.get('return_to')).toBe(AT);
    await session(page);
    await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
    await expect(page).toHaveURL(AT);
    await expect(button(page, `Turn on ${NEW}`)).toBeVisible();
  });

  test('that ended on the page: it tells so in the row, and turns it on after a login', async ({ page }) => {
    const who = page.waitForResponse(/whoami$/);
    await page.goto(AT);
    await who;
    // what the page reads by itself would lead to the login before the click
    const ended = /\/api\/(v2\/whoami|repos\?forge_remote_id=.*)$/;
    await page.route(ended, (r) => r.fulfill({ status: 401, body: 'User not authorized' }));
    await button(page, `Turn on ${NEW}`).click();
    const told = row(page, NEW).getByRole('alert');
    await expect(told).toContainText('It was not turned on. You are signed out');
    await expect(told.getByRole('link', { name: 'sign in again in another tab' })).toBeVisible();
    await page.unroute(ended);
    await session(page, 'csrf=another');
    await button(page, `Turn on ${NEW}`).click();
    await expect(row(page, NEW)).toContainText('On.');
  });
});
