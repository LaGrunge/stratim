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

// The frame in the window of a phone: the bar of screens, the sheets and what
// closes them, and, in a wide window too, a first answer that is late or fails.
import { test, expect, type Page } from '@playwright/test';
import { heardAgain } from './heardAgain.ts';

const PHONE = { width: 390, height: 844 };
const LISTS = {
  '/': '.act .pr',
  '/pulls': '.pulls .it',
  '/main': '.mn .hr',
  '/pipelines': '.pls .prow',
  '/team': '.team .it',
};

test.use({ viewport: PHONE, isMobile: true, hasTouch: true });

const bar = (page: Page) => page.getByRole('navigation', { name: 'Screens' });
const more = (page: Page) => bar(page).getByRole('button', { name: 'More' });
const sheet = (page: Page, name: string) => page.getByRole('dialog', { name, exact: true });

async function open(page: Page, at: keyof typeof LISTS) {
  await page.goto(at);
  await page.locator(LISTS[at]).first().waitFor();
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

test('the bar leads to the screens, and says where one is and what is counted', async ({ page }) => {
  await open(page, '/');
  await expect(bar(page).getByRole('link')).toHaveText([/Actions/, /Pull requests/, /Main/, /Pipelines/]);
  await bar(page).getByRole('link', { name: 'Pull requests, 10 open' }).tap();
  await page.locator('.pulls .it').first().waitFor();
  await expect(bar(page).locator('[aria-current="page"]')).toContainText('Pull requests');
});

test('More has the other screens that are there, the repositories and the theme', async ({ page }) => {
  await open(page, '/');
  await more(page).tap();
  const menu = sheet(page, 'Menu');
  await expect(menu.getByRole('link')).toHaveText(['Flakes', 'Stats', 'Team', 'Settings', 'LaGrunge']);
  await menu.getByRole('button', { name: /Theme/ }).tap();
  await page.getByText('Porcelain').tap();
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'porcelain');
  // it stays, to try another; the menu is under it
  await page.goBack();
  await menu.getByRole('link', { name: 'Stats' }).tap();
  await expect(page).toHaveURL('/stats');
  await expect(menu).toHaveCount(0);
  await expect(more(page)).toHaveClass('on');
  // the steps of the history are in back.spec.ts
  await page.goBack();
  await expect(page.getByRole('heading', { level: 1, name: 'Actions' })).toBeVisible();
  await expect(menu).toHaveCount(0);
});

test('Back, Esc and a tap beside it close a sheet, and the focus returns', async ({ page }) => {
  await open(page, '/main');
  await open(page, '/pulls');
  const menu = sheet(page, 'Menu');
  const beside = async () => {
    // one that comes at once is not for the sheet
    await heardAgain(page);
    await page.touchscreen.tap(195, 60);
  };
  const closers = [() => page.goBack(), () => page.keyboard.press('Escape'), beside];
  for (const close of closers) {
    await more(page).tap();
    await expect(menu).toBeVisible();
    await close();
    await expect(menu).toHaveCount(0);
    await expect(page).toHaveURL('/pulls');
    await expect(more(page)).toBeFocused();
    await page.waitForFunction(() => !history.state.sheet);
  }
  await page.goBack();
  await expect(page).toHaveURL('/main');
});

test('the focus returns also while styles load', async ({ page }) => {
  await open(page, '/pulls');
  await more(page).tap();
  await expect(sheet(page, 'Menu')).toBeVisible();
  let answer = () => {};
  const wait = new Promise<void>((done) => (answer = done));
  await page.route('**/late.css', async (route) => {
    await wait;
    await route.fulfill({ contentType: 'text/css', body: '' });
  });
  await page.evaluate(() => {
    const link = Object.assign(document.createElement('link'), { rel: 'stylesheet', href: '/late.css' });
    document.head.append(link);
  });
  await page.keyboard.press('Escape');
  await expect(sheet(page, 'Menu')).toHaveCount(0);
  answer();
  await expect(more(page)).toBeFocused();
});

test('the focus stays in a sheet', async ({ page }) => {
  await open(page, '/');
  await more(page).tap();
  for (let i = 0; i < 9; i++) {
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => !document.activeElement?.closest('main, .tabbar'))).toBe(true);
  }
});

test('every sheet has its name and a button to close it', async ({ page }) => {
  await open(page, '/pulls');
  await page.locator('[data-filter="author"]').tap();
  await expect(sheet(page, 'Author').locator('.sh-h')).toHaveText('Author');
  await sheet(page, 'Author').getByRole('button', { name: 'Close' }).tap();
  await expect(sheet(page, 'Author')).toHaveCount(0);
  await more(page).tap();
  await sheet(page, 'Menu').getByRole('button', { name: 'Close' }).tap();
  await expect(sheet(page, 'Menu')).toHaveCount(0);
});

test('the arrows go over the menu in a sheet, not over the page', async ({ page }) => {
  await open(page, '/pulls');
  await page.locator('[data-filter="author"]').tap();
  const items = sheet(page, 'Author').getByRole('menuitemradio');
  await page.keyboard.press('ArrowDown');
  await expect(items.nth(0)).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(items.nth(1)).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(items.nth(0)).toBeFocused();
  await expect(page.locator('.pulls .it.sel')).toHaveCount(0);
});

test('the filters of Pipelines are in a sheet, one closed at a time', async ({ page }) => {
  await open(page, '/pipelines');
  await page.locator('.pls .prow').first().waitFor();
  await page.getByRole('button', { name: 'Filters' }).tap();
  const filters = page.getByRole('dialog', { name: 'Filters' });
  await filters.locator('[data-filter="status"]').tap();
  await page.locator('dialog.pop').getByText('Failed', { exact: true }).tap();
  await expect(page).toHaveURL(/status=failure/);
  await page.goBack();
  await expect(page.locator('dialog.pop')).toHaveCount(0);
  await expect(filters).toBeVisible();
  await page.goBack();
  await expect(filters).toHaveCount(0);
  await expect(page).toHaveURL(/status=failure/);
  await expect(page.getByRole('button', { name: 'Filters 1' })).toBeVisible();
});

test('Clear in the sheet clears every filter of it', async ({ page }) => {
  await page.goto('/pipelines?branch=main&event=push&author=LaGrunge&status=success');
  await page.getByRole('button', { name: 'Filters 4' }).tap();
  const filters = page.getByRole('dialog', { name: 'Filters' });
  for (const name of ['branch', 'event', 'author', 'status'])
    await expect(filters.locator(`[data-filter="${name}"]`)).not.toHaveText(/any(one)?$/);
  await filters.getByRole('button', { name: 'Clear' }).tap();
  await expect(page).toHaveURL('/pipelines');
  await expect(page.getByRole('button', { name: 'Filters', exact: true })).toBeVisible();
});

test('the quick sets are left where they were scrolled to, whatever their counts do', async ({ page }) => {
  await open(page, '/pipelines');
  const sets = page.locator('.fb-seg');
  const left = () => sets.evaluate((e) => e.scrollLeft);
  const mine = sets.getByRole('radio', { name: 'Mine' });
  await expect(mine).toHaveText(/\d/);
  const before = await mine.textContent();
  await sets.evaluate((e) => (e.scrollLeft = 1000));
  const end = await left();
  expect(end).toBeGreaterThan(50);
  await page.getByRole('button', { name: 'Filters' }).tap();
  await sheet(page, 'Filters').locator('[data-filter="status"]').tap();
  await sheet(page, 'Status').getByText('Failed', { exact: true }).tap();
  await expect(page).toHaveURL(/status=failure/);
  await expect(mine).not.toHaveText(before!);
  expect(Math.abs((await left()) - end)).toBeLessThan(12);
  // another one chosen comes into view
  await page.goto('/pipelines?scope=crons');
  await expect.poll(left).toBeGreaterThan(50);
});

test('the quick sets scrolled before their counts are in stay there', async ({ page }) => {
  let go = () => {};
  const held = new Promise<void>((done) => (go = done));
  await page.route(/\/api\/v2\/pipelines\?/, async (r) => {
    await held;
    await r.continue();
  });
  await page.goto('/pipelines');
  const sets = page.locator('.fb-seg');
  await expect(page.locator('.pls .sk')).toBeVisible();
  await sets.evaluate((e) => (e.scrollLeft = 1000));
  const end = await sets.evaluate((e) => e.scrollLeft);
  expect(end).toBeGreaterThan(20);
  go();
  await expect(sets.getByRole('radio', { name: 'Mine' })).toHaveText(/\d/);
  await page.waitForTimeout(100);
  expect(await sets.evaluate((e) => e.scrollLeft)).toBeGreaterThanOrEqual(end - 1);
});

const PULL = '/r/mariadb-corporation/mariadb-columnstore-engine';

test('the styles held back of a report, a pull request or a pipeline: its skeleton, or its title', async ({ page }) => {
  let go = () => {};
  let held = Promise.resolve();
  await page.route(/assets\/(Stats|Flakes|Pull|Pipeline)Phone-.*\.css/, async (r) => {
    await held;
    await r.continue();
  });
  for (const [address, waits, drawn] of [
    ['/stats', '[data-testid="stats-loading"]', '.st-body svg'],
    ['/flakes', '[data-testid="flakes-loading"]', '.fk-body .rate'],
    [PULL + '/pull/3312', 'main [aria-busy] h1', '.pull'],
    [PULL + '/p/4518', 'main [aria-busy] h1', '.ppl'],
  ] as const) {
    held = new Promise((done) => (go = done));
    await page.goto(address, { waitUntil: 'commit' });
    await expect(page.locator(waits)).toBeVisible();
    await page.waitForTimeout(300);
    await expect(page.locator(drawn)).toHaveCount(0);
    go();
    await expect(page.locator(drawn).first()).toBeVisible();
  }
});

test('styles that never come: the list after 5 s, and no skeleton again', async ({ page }) => {
  await page.route(/assets\/PipelinesPhone-.*\.css/, () => {});
  // the page is not loaded either while they are waited for
  await page.goto('/pipelines', { waitUntil: 'commit' });
  await expect(page.locator('.pls .sk')).toBeVisible();
  await expect(page.locator('.pls .num').first()).toBeVisible({ timeout: 8000 });
  const set = (name: string) => page.locator('.fb-seg').getByRole('radio', { name });
  await set('Crons').tap();
  await expect(page).toHaveURL(/scope=crons/);
  await expect(page.locator('.pls .num').first()).toBeVisible();
  // the answer of All is there still: nothing is waited for
  await page.evaluate(() => {
    const seen = ((window as unknown as { seen: number[] }).seen = []);
    new MutationObserver(() => document.querySelector('.pls .sk') && (seen as number[]).push(1)).observe(document, {
      childList: true,
      subtree: true,
    });
  });
  await set('All').tap();
  await expect(page).not.toHaveURL(/scope/);
  await expect(page.locator('.pls .num').first()).toBeVisible();
  await page.waitForTimeout(500);
  expect(await page.evaluate(() => (window as unknown as { seen: number[] }).seen)).toEqual([]);
});

test('styles that failed in a wide window are asked for again in a narrow one', async ({ page }) => {
  const css = /assets\/PipelinesPhone-.*\.css/;
  await page.setViewportSize({ width: 1280, height: 800 });
  let failed = 0;
  await page.route(css, async (r) => {
    await r.abort();
    failed++;
  });
  await open(page, '/pipelines');
  await expect.poll(() => failed).toBeGreaterThan(0);
  await page.locator('aside.rail').getByRole('link', { name: 'Main' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Main' })).toBeVisible();
  await page.unroute(css);
  await page.setViewportSize({ width: 390, height: 844 });
  await bar(page).getByRole('link', { name: 'Pipelines' }).tap();
  await expect(page.locator('.pls .prow').first()).toBeVisible();
  await expect(page.locator('.pls .prow .chev').first()).toBeHidden();
});

test('the badge of the first cause in the log has a ground: the line does not show through', async ({ page }) => {
  // a phone has no badge: the line is told by its ground alone
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.goto(PULL + '/p/4518?step=9118048');
  const line = page.locator('.ln.hit');
  await line.locator('.badge').waitFor();
  const [ground, gap] = await line.evaluate((e) => {
    const badge = e.querySelector('.badge')!;
    return [
      getComputedStyle(badge).backgroundColor,
      e.getBoundingClientRect().right - badge.getBoundingClientRect().right,
    ];
  });
  expect(ground).toMatch(/^rgb\(/);
  expect(Math.abs(gap as number)).toBeLessThan(1);
});

const lost = (page: Page) => page.getByText('No connection.');

test('a stream the server refuses is told as no connection', async ({ page }) => {
  await page.route(/\/events/, (r) => r.fulfill({ status: 503, body: '' }));
  await open(page, '/');
  await expect(lost(page)).toBeVisible();
});

test('a network that is gone is told too, till it is back', async ({ page }) => {
  await open(page, '/');
  await more(page).tap();
  await expect(sheet(page, 'Menu').getByText('live')).toBeVisible();
  await page.goBack();
  await expect(lost(page)).toHaveCount(0);
  // no answer at all: the browser tries again by itself and says nothing
  await page.route(/\/events/, (r) => r.abort());
  await page.request.post('/__fixture/cut');
  await expect(lost(page)).toBeVisible({ timeout: 15_000 });
  await page.unroute(/\/events/);
  await expect(lost(page)).toHaveCount(0, { timeout: 15_000 });
});

test('a phone that says it is offline is believed at once', async ({ page, context }) => {
  await open(page, '/');
  await context.setOffline(true);
  await expect(lost(page)).toBeVisible({ timeout: 2000 });
  // a screen whose code was not read before: no address of a file in the reason
  await more(page).tap();
  await sheet(page, 'Menu').getByRole('link', { name: 'Stats' }).tap();
  const alert = page.getByRole('alert').filter({ hasText: 'could not' }).first();
  await expect(alert).toContainText('The server cannot be reached.');
  await expect(page.locator('main')).not.toContainText('assets/');
  // back again, the screen opens by itself
  await context.setOffline(false);
  await expect(page.getByRole('heading', { level: 1, name: 'Stats' })).toBeVisible();
});

test('the user in the menu leads to their own settings, and the menu is gone', async ({ page }) => {
  await open(page, '/');
  await more(page).tap();
  const user = sheet(page, 'Menu').getByRole('link', { name: 'LaGrunge' });
  expect((await user.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await user.tap();
  await expect(page).toHaveURL('/settings/you');
  await expect(sheet(page, 'Menu')).toHaveCount(0);
});

test('on a tablet the user in the rail is as big as a finger needs', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await open(page, '/');
  const user = page.locator('.rail').getByRole('link', { name: 'LaGrunge' });
  expect(await user.boundingBox()).toMatchObject({ width: 44, height: 44 });
});

test('a sheet comes with motion, and without it where it is not wanted', async ({ page }) => {
  await open(page, '/');
  await more(page).tap();
  await expect(sheet(page, 'Menu')).toHaveCSS('animation-name', 'sheet');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(sheet(page, 'Menu')).toHaveCSS('animation-name', 'none');
});

test('the parts of the screen that a phone covers are kept free', async ({ page }) => {
  await open(page, '/');
  const height = () => bar(page).evaluate((e) => e.getBoundingClientRect().height);
  const before = await height();
  // the browser of the tests has none: as if it told one
  const css = await page.evaluate(() =>
    [...document.styleSheets]
      .flatMap((s) => [...s.cssRules])
      .map((r) => r.cssText)
      .find((t) => t.includes('--sab:')),
  );
  expect(css).toContain('--sab: env(safe-area-inset-bottom');
  await page.addStyleTag({ content: ':root { --sab: 34px !important }' });
  expect(await height()).toBe(before + 34);
  await more(page).tap();
  await expect(sheet(page, 'Menu')).toHaveCSS('padding-bottom', '46px');
});

test('the rail as chosen in a wide window comes back after a narrow one', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await open(page, '/');
  const width = () => page.locator('aside.rail').evaluate((e) => e.getBoundingClientRect().width);
  const wide = await width();
  expect(wide).toBeGreaterThan(150);
  await page.setViewportSize({ width: 768, height: 1024 });
  await expect.poll(width).toBe(56);
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect.poll(width).toBe(wide);
  await page.getByTestId('rail-toggle').click();
  const narrow = await width();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator('aside.rail')).toHaveCount(0);
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect.poll(width).toBe(narrow);
});

test('a tablet has the narrow rail also where nothing may be stored', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.addInitScript(() =>
    Object.defineProperty(window, 'localStorage', {
      get() {
        throw new DOMException('blocked', 'SecurityError');
      },
    }),
  );
  await open(page, '/');
  await expect(page.locator('html')).toHaveAttribute('data-rail', 'narrow');
  await expect(page.locator('aside.rail .lbl:visible')).toHaveCount(0);
});

test('a sheet of a tablet comes from the side', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await open(page, '/');
  await page.evaluate(() => {
    const d = document.createElement('dialog');
    d.className = 'sheet late';
    document.body.append(d);
    d.showModal();
  });
  // once it has come
  await expect
    .poll(() =>
      page.locator('dialog.late').evaluate((d) => {
        const { left, right, top, bottom } = d.getBoundingClientRect();
        return [left, right, top, bottom];
      }),
    )
    .toEqual([768 - 420, 768, 0, 1024]);
});

test('the count that is an alarm can be read in every theme', async ({ page }) => {
  await open(page, '/');
  const n = bar(page).locator('.n.alert');
  await n.waitFor();
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    const ratio = await n.evaluate((e, theme) => {
      document.documentElement.dataset.theme = theme;
      const c = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!;
      const light = (color: string) => {
        c.fillStyle = color;
        c.fillRect(0, 0, 1, 1);
        const [r, g, b] = [...c.getImageData(0, 0, 1, 1).data].map((v) =>
          v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4,
        );
        return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
      };
      const s = getComputedStyle(e);
      const [a, b] = [light(s.color), light(s.backgroundColor)].sort((x, y) => y - x);
      return (a! + 0.05) / (b! + 0.05);
    }, theme);
    expect(ratio, theme).toBeGreaterThan(4.5);
  }
});

for (const [name, viewport] of Object.entries({ phone: PHONE, 'wide window': { width: 1440, height: 900 } }))
  test.describe(`the first answer in a ${name}`, () => {
    test.use({ viewport });

    for (const at of [...Object.keys(LISTS), '/r/mariadb-corporation/mariadb-columnstore-engine/p/4518'])
      test(`${at}: a failure is told with its reason, and Try again reads it`, async ({ page }) => {
        test.slow();
        const message = 'the store does not answer';
        await page.route(/\/api\/v2\/(?!events)/, (r) =>
          r.fulfill({ status: 503, json: { error: { code: 'unavailable', message } } }),
        );
        await page.goto(at);
        const again = page.getByRole('button', { name: 'Try again' }).first();
        await expect(again).toBeVisible({ timeout: 20_000 });
        await expect(page.getByText('The store does not answer.').first()).toBeVisible();
        await expect(page.getByText('Something went wrong')).toHaveCount(0);
        await page.unroute(/\/api\/v2\/(?!events)/);
        // one may be under another: the login, then the list
        await expect(async () => {
          if (await again.isVisible()) await again.click();
          await expect(page.locator(LISTS[at as keyof typeof LISTS] ?? '.ppl h1').first()).toBeVisible({
            timeout: 2000,
          });
        }).toPass({ timeout: 20_000 });
      });

    test('a late one leaves the page with its title, not an empty window', async ({ page }) => {
      await page.route(/\/api\/v2\//, () => {});
      for (const [at, title] of [
        ['/', 'Actions'],
        ['/pulls', 'Pull requests'],
        ['/main', 'Main'],
        ['/pipelines', 'Pipelines'],
      ] as const) {
        await page.goto(at);
        await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible({ timeout: 3000 });
        await expect(page.locator('main .sk').first()).toBeVisible();
      }
    });
  });
