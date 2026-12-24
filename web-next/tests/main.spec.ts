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

// Main by the states its rows may be in (HeadsMode of the fixtures): what each
// tells, what opens under one that is broken, and that nothing read moves away.
import { test, expect, type Page } from '@playwright/test';
import type { HeadList } from '../src/lib/api/types';
import { contrast } from './contrast.ts';
import { clashes } from './text';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const MAIN = `head-${COL}/branch/stable-23.10`;
const NIGHTLY = `head-${COL}/cron/nightly`;
const OTHER = 'head-LaGrunge/stratim/branch/main';
const OFF = `head-${COL}/cron/pr-ubuntu26.04-11.8/weekly`;

const row = (page: Page, id: string) => page.getByTestId(id);
const details = (page: Page, id: string) => row(page, id).getByRole('button', { name: /^Details of/ });
const top = (page: Page, id: string) => row(page, id).evaluate((e) => Math.round(e.getBoundingClientRect().top));

async function open(page: Page, mode: string) {
  await page.request.post('/__fixture/heads?mode=' + mode);
  // what the page before kept, as late as it was left, is of another mode
  await page.goto('/api/v2/whoami');
  await page.evaluate(() => sessionStorage.clear());
  await page.goto('/main');
  await expect(page.getByTestId('heads').locator('.hr').first()).toBeVisible();
}

/** The rows change on the server, and an event has them read again. */
async function becomes(page: Page, mode: string) {
  await page.request.post('/__fixture/heads?mode=' + mode);
  const read = page.waitForResponse(/\/api\/v2\/heads/);
  await page.request.post('/__fixture/create?repo=LaGrunge/stratim');
  await read;
}

/** Has the rows of the answer edited. */
async function edit(page: Page, fn: (rows: HeadList['items']) => void) {
  await page.route(/\/api\/v2\/heads/, async (route) => {
    const headers = { ...route.request().headers() };
    delete headers['if-none-match'];
    const response = await route.fetch({ headers });
    const json = (await response.json()) as HeadList;
    fn(json.items);
    await route.fulfill({ response, json });
  });
}
const is = (h: HeadList['items'][number], id: string) => `head-${h.repo}/${h.kind}/${h.name}` === id;

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

test('main is red: who repairs it, why, and the pushes that may have broken it', async ({ page }) => {
  await open(page, 'red');
  const main = row(page, MAIN);
  await expect(page.locator('.mn-hd p')).toHaveText('1 red · 3 green · 1 off');
  await expect(main).toContainText('Red since #4517');
  await expect(main).toContainText('6h ago · 3 runs');
  await expect(main.locator('.cm')).toContainText('Drop the unused snapshot thread (#3311)');
  await expect(main.locator('.cm a')).toHaveAttribute('href', /github\.com\/.*\/commit\/[0-9a-f]{40}$/);
  await expect(main.locator('.own')).toContainText('astrid-vale repairs it');
  await expect(main.getByRole('link', { name: 'Compare with last green' })).toHaveAttribute(
    'href',
    /\/compare\/.+\.\.\..+/,
  );

  // open by itself, three of the seven steps at first
  await expect(details(page, MAIN)).toHaveAttribute('aria-expanded', 'true');
  const steps = main.locator('.det .f');
  await expect(main.locator('.det')).toContainText('7 in 4 workflows · #4522');
  await expect(steps).toHaveCount(3);
  const more = main.getByRole('button', { name: 'Show 4 more' });
  await more.click();
  await expect(steps).toHaveCount(7);
  await expect(main.getByRole('button', { name: 'Show fewer' })).toBeFocused();
  await expect(main.getByRole('button', { name: 'Show fewer' })).toHaveAttribute('aria-expanded', 'true');

  const pushes = main.locator('.det .q');
  await expect(main.locator('.det')).toContainText('Pushed after #4505, up to #4517 4');
  await expect(pushes).toHaveCount(4);
  await expect(pushes.first()).toContainText('astrid-vale · PR #3309');
  await pushes.first().getByRole('link', { name: 'Faster LIKE' }).click();
  await expect(page).toHaveURL(new RegExp(`/r/${COL}/pull/3309$`));
  await page.goBack();
  await steps.first().click();
  await expect(page).toHaveURL(/\/p\/4522\?step=91/);
});

test('a cron that is red is closed, and tells its first cause; the button opens it', async ({ page }) => {
  await open(page, 'cron');
  const cron = row(page, NIGHTLY);
  await expect(page.getByTestId('heads').locator('.hr').first()).toHaveAttribute('data-testid', NIGHTLY);
  await expect(cron).toContainText('3 nights');
  await expect(cron.locator('.own')).toContainText('2 pushes may have broken it, after #4480');
  await expect(cron.locator('.one')).toContainText('sanitizer');
  const button = details(page, NIGHTLY);
  await expect(button).toHaveAttribute('aria-expanded', 'false');
  await button.focus();
  await page.keyboard.press('Enter');
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  await expect(page).toHaveURL('/main');
  const id = await button.getAttribute('aria-controls');
  await expect(page.locator(`[id="${id}"]`)).toHaveAccessibleName('Details of nightly');
  await expect(cron.locator('.one')).toHaveCount(0);
  // what is open is next for the keyboard
  await page.keyboard.press('Tab');
  await expect(cron.locator('.det .path').first()).toBeFocused();
});

test('one red run is told apart, on no red ground and closed', async ({ page }) => {
  await open(page, 'once');
  const main = row(page, MAIN);
  await expect(main).toContainText('Red once, #4522');
  await expect(main).toContainText('not confirmed, may be a flake');
  await expect(main).not.toHaveClass(/\bred\b/);
  await expect(details(page, MAIN)).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('link', { name: 'Main 1', exact: true })).toBeVisible();
});

test('a cron that did not start: why, whether it is tried again, and its empty place', async ({ page }) => {
  await open(page, 'missed');
  const cron = row(page, NIGHTLY);
  await expect(cron).toContainText(/Did not start at \d\d:\d\d/);
  await expect(cron).toContainText(/the forge did not answer · next try at \d\d:\d\d/);
  await expect(cron.locator('.strip > *').last()).toHaveAccessibleName(
    /^Did not start at .*: the forge did not answer/,
  );
  await expect(cron).toContainText('the last run that started was green');
  await expect(page.getByRole('link', { name: 'Main 1', exact: true })).toBeVisible();
  await open(page, 'spent');
  await expect(cron).toContainText('the forge refused the token · not tried again');
});

test('a run that waits for an agent, and a cron that is off', async ({ page }) => {
  await open(page, 'waits');
  await expect(row(page, MAIN)).toContainText('Waits for an agent');
  await expect(row(page, MAIN)).toContainText(/since \d\d:\d\d, 38 min · green before it/);
  await expect(row(page, MAIN)).toContainText('#4523 · queued');
  const off = page.getByTestId('heads').locator('.hr').last();
  await expect(off).toHaveAttribute('data-testid', OFF);
  await expect(off).toContainText(/Off.*disabled.*no next run/);
});

test('a run held by a limit waits to start, not for an agent', async ({ page }) => {
  await open(page, 'held');
  await expect(page.locator('.mn-hd p')).toHaveText('3 green · 1 waiting · 1 off');
  await expect(row(page, MAIN)).toContainText(/Waiting to start.*green before it/);
  await expect(row(page, MAIN)).not.toContainText('agent');
  await expect(row(page, MAIN).getByRole('img', { name: 'waits to start' })).toBeVisible();
  // the side of Actions tells of those that are to run
  await page.goto('/');
  await expect(page.getByTestId('side-heads')).toContainText('Waiting to start');
  await expect(page.getByTestId('side-heads')).not.toContainText('weekly');
});

test('a queued run comes to wait for an agent without an event', async ({ page }) => {
  await page.clock.install();
  await open(page, 'held');
  await expect(row(page, MAIN)).toContainText('Waiting to start');
  await page.request.post('/__fixture/heads?mode=waits');
  await page.clock.runFor(11_000);
  await expect(row(page, MAIN)).toContainText('Waits for an agent');
});

test('a branch red in run after run is red, also when each fails in another way', async ({ page }) => {
  await edit(page, (rows) => (rows.find((h) => is(h, MAIN))!.break!.confirmed = false));
  await open(page, 'red');
  await expect(page.locator('.mn-hd p')).toHaveText('1 red · 3 green · 1 off');
  await expect(row(page, MAIN)).toContainText('6h ago · 3 runs · not the same failure');
  await expect(row(page, MAIN)).toHaveClass(/\bred\b/);
  await expect(details(page, MAIN)).toHaveAttribute('aria-expanded', 'true');
});

test('a run canceled before it started is told so, and says nothing of the branch', async ({ page }) => {
  await edit(page, (rows) => {
    const h = rows.find((x) => is(x, MAIN))!;
    h.runs = [...h.runs.slice(1), { id: 1, number: 4523, status: 'canceled' }];
  });
  await open(page, 'green');
  await expect(row(page, MAIN)).toContainText('18 runs in a row');
  await expect(row(page, MAIN)).toContainText('#4523 · canceled');
});

test('a red cron that did not start, and one that is off with a break', async ({ page }) => {
  await edit(page, (rows) => {
    const red = rows.find((h) => is(h, NIGHTLY))!;
    red.missed = { at: new Date().toISOString(), code: 'forge', text: 'the forge did not answer' };
    rows.find((h) => is(h, OFF))!.break = red.break;
  });
  await open(page, 'cron');
  await expect(row(page, NIGHTLY)).toContainText('Did not start');
  await expect(row(page, NIGHTLY)).toContainText('the last run that started was red');
  await expect(details(page, NIGHTLY)).toBeVisible();
  await expect(details(page, OFF)).toHaveCount(0);
});

test('the rows are read every minute, every 10 s while a run is queued, and on coming back', async ({ page }) => {
  await page.clock.install();
  await open(page, 'green');
  let reads = 0;
  page.on('response', (r) => /\/api\/v2\/heads/.test(r.url()) && reads++);
  await page.clock.runFor(55_000);
  expect(reads).toBe(0);
  await page.request.post('/__fixture/heads?mode=held');
  await page.clock.runFor(10_000);
  await expect(row(page, MAIN)).toContainText('Waiting to start');
  expect(reads).toBe(1);
  await page.clock.runFor(11_000);
  await expect.poll(() => reads).toBe(2);
  await page.request.post('/__fixture/heads?mode=green');
  await page.clock.runFor(11_000);
  await expect(row(page, MAIN)).toContainText('in a row');
  expect(reads).toBe(3);
  await page.clock.runFor(45_000);
  expect(reads).toBe(3);

  await page.request.post('/__fixture/heads?mode=once');
  await page.evaluate(() => window.dispatchEvent(new Event('blur')));
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await page.clock.runFor(100);
  await expect(row(page, MAIN)).toContainText('Red once');
});

test('without a network the rows are told as of before', async ({ page, context }) => {
  await page.clock.install();
  await open(page, 'green');
  await context.setOffline(true);
  await page.clock.runFor(61_000);
  await expect(page.locator('.mn .note')).toContainText('This device is offline.');
  await context.setOffline(false);
});

test('rows of an earlier visit are told as old while the server does not answer', async ({ page }) => {
  await page.clock.install();
  await open(page, 'green');
  await page.goto('/api/v2/whoami');
  await page.clock.setSystemTime(Date.now() + 5 * 3600_000);
  let answer = () => {};
  const wait = new Promise<void>((done) => (answer = done));
  await page.route(/\/api\/v2\/heads/, async (route) => {
    await wait;
    await route.continue();
  });
  await page.request.post('/__fixture/heads?mode=red');
  await page.goto('/main');
  await expect(row(page, MAIN)).toContainText('Green');
  await expect(page.locator('.mn .note')).toHaveCount(0);
  await page.clock.runFor(1500);
  await expect(page.locator('.mn .note')).toContainText(/, 5h ago\. The server has not answered yet\./);
  await expect(page.locator('.mn-hd p')).toContainText(/^as of .+: 4 green/);
  // main is red since: it is open by itself, and first
  answer();
  await expect(details(page, MAIN)).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('.mn .note')).toHaveCount(0);
});

test('back in a tab that was hidden for long, the rows are told as old after a second only', async ({ page }) => {
  await page.clock.install();
  await open(page, 'green');
  const shown = (visible: boolean) =>
    page.evaluate((on) => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => !on });
      Object.defineProperty(document, 'visibilityState', {
        configurable: true,
        get: () => (on ? 'visible' : 'hidden'),
      });
      document.dispatchEvent(new Event('visibilitychange', { bubbles: true }));
    }, visible);
  await shown(false);
  await page.route(/\/api\/v2\/heads/, () => {}); // the server does not answer
  await page.clock.runFor(5 * 60_000);
  const note = page.locator('.mn .note');
  await expect(note).toHaveCount(0);
  await shown(true);
  await page.clock.runFor(900);
  await expect(note).toHaveCount(0);
  await page.clock.runFor(200);
  await expect(note).toContainText('5m ago. The server has not answered yet.');
});

test('e opens the row of the cursor, else the first that is broken', async ({ page }) => {
  await open(page, 'cron');
  await page.keyboard.press('e');
  await expect(details(page, NIGHTLY)).toHaveAttribute('aria-expanded', 'true');
  await page.keyboard.press('e');
  await expect(details(page, NIGHTLY)).toHaveAttribute('aria-expanded', 'false');
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await page.keyboard.press('e');
  await expect(page.locator('.det')).toHaveCount(0);
});

for (const [width, height] of [
  [1280, 620],
  [390, 700],
] as const)
  test(`an event does not move what is read, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await open(page, 'cron');
    await details(page, NIGHTLY).click();
    await expect(row(page, NIGHTLY).locator('.det')).toBeVisible();
    const before = await top(page, NIGHTLY);
    // main turns red: it would be above, and is not opened by itself
    await becomes(page, 'both');
    await expect(row(page, MAIN)).toContainText('Red since #4517');
    await expect(details(page, NIGHTLY)).toHaveAttribute('aria-expanded', 'true');
    await expect(details(page, MAIN)).toHaveAttribute('aria-expanded', 'false');
    expect(await top(page, NIGHTLY)).toBe(before);

    // one above it grows
    await details(page, NIGHTLY).click();
    await open(page, 'both');
    await details(page, NIGHTLY).click();
    await row(page, NIGHTLY).evaluate((e) => e.scrollIntoView({ block: 'start' }));
    const at = await top(page, NIGHTLY);
    await becomes(page, 'cron');
    await expect(row(page, MAIN)).toContainText('Green');
    expect(Math.abs((await top(page, NIGHTLY)) - at)).toBeLessThanOrEqual(1);
  });

for (const width of [1280, 390])
  test(`a row that is opened again stays where it is, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 700 });
    await open(page, 'both');
    // main opened by choice, then nightly under it, and main closed
    for (const id of [MAIN, MAIN, NIGHTLY, MAIN]) await details(page, id).click();
    await expect(details(page, MAIN)).toHaveAttribute('aria-expanded', 'false');
    const before = await top(page, MAIN);
    await details(page, MAIN).click();
    await expect(row(page, MAIN).locator('.det')).toBeVisible();
    expect(await top(page, MAIN)).toBe(before);
  });

/** Another default branch is as red as main, above it. */
const twoRed = (rows: HeadList['items']) => {
  const red = rows.find((h) => is(h, MAIN))!;
  const i = rows.findIndex((h) => is(h, OTHER));
  const [other] = rows.splice(i, 1);
  rows.unshift({ ...red, repo: other!.repo, repo_id: other!.repo_id, name: other!.name });
};

test('a row that is closed keeps its button under the pointer, whatever else is open', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 500 });
  await edit(page, twoRed);
  await open(page, 'red');
  await expect(page.locator('.det')).toHaveCount(2);
  await row(page, OTHER).evaluate((e) => {
    e.scrollIntoView({ block: 'start' });
    // the one under it is in view too
    e.closest('main')!.scrollTop += 60;
  });
  await expect(row(page, MAIN)).toBeInViewport();
  const before = await top(page, OTHER);
  await details(page, OTHER).click();
  await expect(page.locator('.det')).toHaveCount(1);
  expect(Math.abs((await top(page, OTHER)) - before)).toBeLessThanOrEqual(1);
});

test('a branch that is open by itself stays where it is when another turns red', async ({ page }) => {
  await open(page, 'red');
  await expect(row(page, MAIN).locator('.det')).toBeVisible();
  const before = await top(page, MAIN);
  await edit(page, twoRed);
  await becomes(page, 'red');
  await expect(page.locator('.mn-hd p')).toContainText('2 red');
  expect(await top(page, MAIN)).toBe(before);
});

test('once the last row is closed the worst comes first again', async ({ page }) => {
  await open(page, 'cron');
  await details(page, NIGHTLY).click();
  await details(page, NIGHTLY).click();
  await becomes(page, 'both');
  await expect(row(page, MAIN)).toContainText('Red since');
  await expect(page.getByTestId('heads').locator('.hr').first()).toHaveAttribute('data-testid', MAIN);
});

test('what is read in a list that is scrolled stays, with no row open', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 320 });
  await open(page, 'green');
  await row(page, OTHER).evaluate((e) => e.scrollIntoView({ block: 'start' }));
  const before = await top(page, OTHER);
  await becomes(page, 'once');
  await expect(row(page, MAIN)).toContainText('Red once');
  expect(Math.abs((await top(page, OTHER)) - before)).toBeLessThanOrEqual(1);
});

test('what could not be read again is told as of when it was read', async ({ page }) => {
  await page.clock.install();
  await open(page, 'red');
  let asked = 0;
  await page.route(/\/api\/v2\/heads/, (r) => {
    asked++;
    return r.abort();
  });
  await page.clock.runFor(4 * 60_000);
  const note = page.locator('.mn .note');
  await expect(note).toContainText(
    /This is as of \d\d:\d\d, [34]m ago\. The server cannot be reached\. It is asked again/,
  );
  await expect(page.locator('.mn-hd p')).toContainText(/^as of \d\d:\d\d: 1 red/);
  await expect(row(page, MAIN)).toContainText(/#4522 · \d\d:\d\d/);
  await expect(row(page, MAIN).locator('.det')).toBeVisible();
  expect(asked).toBeGreaterThan(3);
  await page.unrouteAll();
  await note.getByRole('button', { name: 'Ask now' }).click();
  await expect(note).toHaveCount(0);
  await expect(row(page, MAIN)).toContainText('ago');
});

test('the choice of repositories tells how each stands', async ({ page }) => {
  await open(page, 'cron');
  await page.locator('.scope').click();
  const item = (name: string) => page.getByRole('menuitemcheckbox', { name: new RegExp(name) });
  await expect(item(COL).getByRole('img')).toHaveAccessibleName('1 of its crons is red or did not start');
  await expect(item(COL)).toContainText(/\d+ PRs · \d+ red/);
  await expect(item('LaGrunge/stratim').getByRole('img')).toHaveAccessibleName('green');
  await expect(item('LaGrunge/stratim')).toContainText(/\d+ PRs?/);
});

for (const width of [390, 360, 768, 1600])
  test(`the choice of repositories has their names whole, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await open(page, 'cron');
    if (width < 700) await page.getByRole('button', { name: 'More' }).click();
    await page.locator('.scope').click();
    const name = page.getByRole('menuitemcheckbox', { name: new RegExp(COL) }).locator('.repos-own > span');
    await expect(page.locator('.repos-cnt').first()).toBeVisible();
    // the owner may be cut on a phone
    for (const part of width < 700 ? [name.last()] : await name.all())
      expect(await part.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
  });

test('without the states the choice of repositories is as good', async ({ page }) => {
  await page.route(/\/repos\/state/, (r) => r.fulfill({ status: 500, body: '{}' }));
  await page.goto('/main');
  await page.locator('.scope').click();
  const item = page.getByRole('menuitemcheckbox', { name: new RegExp(COL) });
  await expect(item.getByRole('img')).toHaveAccessibleName('its state is not known');
  await item.click();
  await expect(item).toHaveAttribute('aria-checked', 'true');
});

for (const width of [1920, 1600, 1280, 1181, 1000, 999, 768, 700, 390, 360, 320])
  test.describe(`${width} px wide`, () => {
    const phone = width < 700;
    test.use({ viewport: { width, height: 900 }, isMobile: phone, hasTouch: phone });

    test('every state keeps to its card, whole and handy', async ({ page }) => {
      const long = 'nightly_regression_of_every_suite_with_sanitizers';
      await page.route(/\/api\/v2\/heads/, async (r) => {
        const response = await r.fetch();
        const list = (await response.json()) as HeadList;
        for (const h of list.items) {
          h.commit!.title += long;
          for (const s of h.failed_steps ?? []) s.name += long;
          for (const s of h.break?.suspects ?? []) s.title += long;
          if (h.break) h.break.owner = 'a-rather-long-name-of-somebody';
        }
        await r.fulfill({ response, json: list });
      });
      for (const mode of ['both', 'missed', 'spent', 'once', 'waits', 'held']) {
        await open(page, mode);
        for (const b of await page.locator('.xp[aria-expanded="false"]').all()) await b.click();
        for (const b of await page.getByRole('button', { name: /^Show \d+ more/ }).all()) await b.click();
        const found = await page.evaluate((phone) => {
          const card = document.querySelector('.mn-list')!.getBoundingClientRect();
          const all = [...document.querySelectorAll('.mn-list *')];
          const wide = all.filter((e) => e.getBoundingClientRect().right > card.right + 1).map((e) => e.className);
          const low = all.filter((e) => {
            const r = e.getBoundingClientRect();
            return e.matches('button.xp') && phone && Math.min(r.width, r.height) < 44;
          });
          // a link's area for a finger is wider than its word
          const cut = [...document.querySelectorAll('.st > :not(a), .facts, .who')].filter(
            (e) => e.scrollWidth > e.clientWidth + 1 && e.clientWidth,
          );
          return {
            wide,
            low: low.length,
            cut: cut.map((e) => e.textContent),
            sideways: document.documentElement.scrollWidth > innerWidth,
          };
        }, phone);
        expect(found, mode).toEqual({ wide: [], low: 0, cut: [], sideways: false });
        expect(await clashes(page.locator('.mn .hr')), mode).toEqual([]);
      }
    });
  });

for (const theme of ['graphite', 'espresso', 'porcelain', 'linen'])
  test(`the text is read in ${theme}`, async ({ page }) => {
    test.slow();
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    const TEXT =
      '.mn :is(.nm b, .s, .st > *, .st small, .nw, .nw small, .sha, .by, .cm .t, .who, .facts, .why, .why b, .path, h3, h3 .c, .tt, .n, .lnk, .hint, .mn-hd p)';
    for (const width of [1600, 390]) {
      await page.setViewportSize({ width, height: 900 });
      for (const mode of ['both', 'missed', 'waits', 'held']) {
        await open(page, mode);
        for (const b of await page.locator('.xp[aria-expanded="false"]').all()) await b.click();
        for (const el of await page.locator(TEXT).all())
          if (await el.isVisible())
            expect
              .soft(await contrast(el), `${mode} ${await el.evaluate((e) => e.className + ': ' + e.textContent)}`)
              .toBeGreaterThanOrEqual(4.5);
      }
    }
  });
