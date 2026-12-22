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

// Flakes against the fixture server: the list and the map, a step opened with
// its failures and its brief, the filters in the URL, the keyboard, what is
// said when there is nothing, and when a part of it is not there.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { LONG_NAME, textRight } from './text';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const row = (page: Page, id: number) => page.locator(`[data-row="${id}"]`);
const panel = (page: Page) => page.getByTestId('step-panel');
const mode = (page: Page, m: string) => page.request.post('/__fixture/flakes?mode=' + m);
const params = (page: Page) => Object.fromEntries(new URL(page.url()).searchParams);

/** The last day of the report, as the fixture tells it. */
const today = async (page: Page) => {
  const { to } = (await (await page.request.get('/api/v2/flakes')).json()) as { to: string };
  return new Date(to).toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
};
/** The contrast of the text of an element with what is behind it. */
const contrast = (page: Page, selector: string) =>
  page
    .locator(selector)
    .first()
    .evaluate((el) => {
      const pen = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!;
      const chain: Element[] = [];
      for (let e: Element | null = el; e; e = e.parentElement) chain.unshift(e);
      const draw = (color: string, alpha = 1) => {
        pen.globalAlpha = alpha;
        pen.fillStyle = color;
        pen.fillRect(0, 0, 1, 1);
      };
      const light = () => {
        const [r, g, b] = [...pen.getImageData(0, 0, 1, 1).data].map((v) => {
          const c = v / 255;
          return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
      };
      chain.forEach((e) => draw(getComputedStyle(e).backgroundColor));
      const under = light();
      draw(
        getComputedStyle(el).color,
        chain.reduce((a, e) => a * Number(getComputedStyle(e).opacity), 1),
      );
      const text = light();
      return (Math.max(under, text) + 0.05) / (Math.min(under, text) + 0.05);
    });

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test('the rail leads to it; a step opens beside the list, and Esc gives the focus back', async ({ page }) => {
  await page.goto('/pipelines');
  await page.locator('.rail nav').getByRole('link', { name: 'Flakes' }).click();
  await expect(page).toHaveURL(/\/flakes$/);
  await expect(page.getByTestId('week')).toContainText('flakes in 7 days');
  await expect(page.getByTestId('latest')).toBeVisible();
  await row(page, 1).click();
  await expect(panel(page)).toBeFocused();
  await expect(panel(page)).toContainText('Last 60 runs');
  await expect(page.getByTestId('latest')).toHaveCount(0);
  await expect(page.getByTestId('cause-log').locator('.hit')).toContainText('mcs4049');
  expect(params(page)).toEqual({ step: '1' });
  await page.keyboard.press('Escape');
  await expect(panel(page)).toHaveCount(0);
  await expect(row(page, 1)).toBeFocused();
  await expect(page).toHaveURL(/\/flakes$/);
});

test('another cause has its lines read from the log', async ({ page }) => {
  await page.goto('/flakes?step=1');
  const log = page.waitForRequest((r) => /\/steps\/\d+\/log/.test(r.url()));
  await panel(page)
    .getByRole('button', { name: /timed out waiting for writer/ })
    .click();
  expect(new URL((await log).url()).searchParams.get('around')).toBe('cause');
  await expect(page.getByTestId('cause-log').locator('.hit')).toContainText('timed out waiting for writer');
});

test('a log that is gone, one that has no cause, and one that cannot be read', async ({ page }) => {
  await page.goto('/flakes?step=11');
  await panel(page).getByRole('button', { name: 'Excerpt' }).first().click();
  await expect(panel(page)).toContainText('There is no log of this step any more.');

  await page.goto('/flakes?step=10&tab=failures');
  await panel(page).getByRole('button', { name: 'Excerpt' }).first().click();
  await expect(panel(page)).toContainText('No cause was found in the log; it ends with:');
  await expect(page.getByTestId('excerpt')).toContainText('exit status 128');

  await page.route(/\/steps\/\d+\/log/, (r) => r.fulfill({ status: 500, body: '{}' }));
  await page.goto('/flakes?step=4&tab=failures');
  await panel(page).getByRole('button', { name: 'Excerpt' }).first().click();
  await expect(panel(page)).toContainText('The log could not be read');
  await page.unroute(/\/steps\/\d+\/log/);
  await panel(page).getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByTestId('excerpt').locator('.hit')).toContainText('read-only mode');
});

test('the failures of a step come a page at a time', async ({ page }) => {
  await page.goto('/flakes?days=84&step=1&tab=failures');
  const failures = panel(page).locator('[data-outcome]');
  await expect(failures).toHaveCount(20);
  await panel(page).getByRole('button', { name: 'Older failures' }).click();
  await expect(failures).toHaveCount(22);
  await expect(failures.nth(20).locator('a').first()).toBeFocused();
  await expect(panel(page).getByRole('button', { name: 'Older failures' })).toHaveCount(0);
});

test('a run leads to the log of its step, at the cause', async ({ page }) => {
  await page.goto('/flakes?step=1');
  await expect(panel(page).getByRole('link', { name: 'Failing log' })).toHaveAttribute(
    'href',
    new RegExp(`/r/${COL}/p/\\d+\\?step=\\d+&L=\\d+$`),
  );
  const runs = page.getByTestId('runs');
  await runs.locator('[tabindex="0"]').focus();
  await page.keyboard.press('ArrowLeft');
  await expect(runs.locator('.sb').nth(58)).toBeFocused();
  await expect(page.locator('.dc-tip')).toContainText(/passed|flaked/);
});

test('the brief is shown and copied', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.goto('/flakes?step=1');
  await panel(page).getByRole('tab', { name: 'Overview' }).focus();
  await page.keyboard.press('ArrowLeft');
  await expect(panel(page).getByRole('tab', { name: 'Brief for an agent' })).toBeFocused();
  await expect(page.getByTestId('brief')).toContainText('# Flaky CI step');
  expect(params(page)).toEqual({ step: '1', tab: 'brief' });
  await panel(page).getByRole('button', { name: 'Copy' }).click();
  await expect(panel(page).getByRole('button', { name: 'Copied' })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/^# Flaky CI step `mtr/);
});

test('the filters, the order and the view live in the URL', async ({ page }) => {
  await page.goto('/flakes?repo=' + COL);
  await page.locator('[data-filter=last]').click();
  await page.getByRole('menuitemradio', { name: /84 days/ }).click();
  await expect(row(page, 1)).toBeVisible();
  await expect(row(page, 8)).toHaveCount(0);
  await page.getByRole('switch', { name: 'With manual runs' }).click();
  await page.getByRole('button', { name: 'Lost', exact: true }).click();
  await page.getByRole('radio', { name: 'Heat map' }).click();
  await page.getByRole('textbox', { name: 'Filter steps by name' }).fill('mtr');
  await expect(page.locator('[data-row]')).toHaveCount(4);
  const want = { days: '84', repo: COL, q: 'mtr', manual: 'true', sort: 'lost', view: 'map' };
  await expect.poll(() => params(page)).toEqual(want);
  await page.reload();
  await expect(page.getByTestId('heat-map').locator('[data-row]')).toHaveCount(4);
  await expect(page.getByRole('textbox', { name: 'Filter steps by name' })).toHaveValue('mtr');
  await expect(page.getByRole('switch', { name: 'With manual runs' })).toBeChecked();
});

test('one workflow only', async ({ page }) => {
  await page.goto('/flakes');
  await page.getByRole('button', { name: /^Workflow/ }).click();
  await page.getByRole('menuitemradio', { name: 'packaging' }).click();
  await expect(page.locator('[data-row]')).toHaveCount(1);
  expect(params(page)).toEqual({ workflow: 'packaging' });
});

test('j, k and m; the keys go over the days of the map', async ({ page }) => {
  await page.goto('/flakes');
  await page.getByTestId('ranking').waitFor();
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await page.keyboard.press('k');
  await expect(row(page, 1)).toBeFocused();
  await page.keyboard.press('m');
  await expect(page.getByTestId('heat-map')).toBeVisible();
  await page.keyboard.press('j');
  await page.keyboard.press('ArrowLeft');
  // today, of the server
  await expect(page.locator('[data-testid=heat-map] [role=status]')).toHaveText(
    new RegExp(` ${await today(page)}: 1 flake`),
  );
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('failures')).toContainText('Failures of the pipelines of');
  await expect(panel(page).locator('[data-outcome]')).toHaveCount(1);
  await page.getByRole('button', { name: 'All 28 days' }).click();
  await expect(panel(page).locator('[data-outcome]')).toHaveCount(10);
});

test('a click on a day of the map opens its failures, one on the name the step', async ({ page }) => {
  await page.goto('/flakes?view=map');
  await page.locator('[data-cell="3.19"]').click();
  await expect(panel(page).locator('[data-outcome]')).toHaveCount(3);
  await row(page, 2).locator('.nm').click();
  await expect(panel(page)).toContainText('Last 60 runs');
  expect(params(page)).toEqual({ view: 'map', step: '2' });
});

test('the steps that never flaked are behind a line', async ({ page }) => {
  await page.goto('/flakes');
  await page.getByRole('button', { name: /2 more steps failed/ }).click();
  await page.getByTestId('never-flaked').locator('[data-row]').first().click();
  await expect(panel(page).locator('[data-outcome="fail"]').first()).toBeVisible();
  await expect(panel(page).locator('[data-outcome="flaky"]')).toHaveCount(0);
});

for (const [m, kind, words] of [
  ['none', 'counting', 'being counted'],
  ['empty', 'idle', 'No workflow ended'],
  ['unknown', 'unknown', 'which commit it checked out'],
  ['once', 'once', 'Nothing ran twice'],
  ['quiet', 'none', 'No step was seen to flake'],
] as const)
  test(`nothing to list: ${kind}`, async ({ page }) => {
    await mode(page, m);
    await page.goto('/flakes');
    await expect(page.getByTestId('flakes-empty')).toHaveAttribute('data-kind', kind);
    await expect(page.getByTestId('flakes-empty')).toContainText(words);
    // zeroes only of what was counted
    await expect(page.getByTestId('week')).toHaveCount(kind === 'none' ? 1 : 0);
  });

test('a history still being counted: it says so, and the page follows by itself', async ({ page }) => {
  await page.clock.install();
  await mode(page, 'days');
  await page.goto('/flakes');
  await expect(page.getByTestId('week')).toContainText('flakes in the 3 days counted so far');
  await expect(page.getByTestId('week')).toContainText('not counted in full yet');
  await expect(page.getByTestId('flakes-gap')).toContainText('still being counted');
  await mode(page, 'whole');
  await page.clock.runFor(16_000);
  await expect(page.getByTestId('week')).toContainText('the week before');
  await expect(page.getByTestId('flakes-gap')).toHaveCount(0);
});

test('weeks whose code is not known are not weeks without flakes', async ({ page }) => {
  await mode(page, 'part');
  await page.goto('/flakes?view=map');
  await expect(page.getByTestId('flakes-gap')).toContainText('504 of 1008 workflow runs is not known');
  await expect(page.locator('.lgd')).toContainText('ran, code not known');
  await page.locator('[data-cell="1.2"]').hover();
  await expect(page.locator('.dc-tip')).toContainText('on code not known');
});

test('a server that does not answer: said, and tried again', async ({ page }) => {
  await mode(page, 'error');
  await page.goto('/flakes');
  await expect(page.getByTestId('report-error')).toContainText('could not be read', { timeout: 15_000 });
  await mode(page, 'whole');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByTestId('ranking')).toBeVisible();
});

test('a read that fails later leaves the page as it was, and says so', async ({ page }) => {
  await page.clock.install();
  await page.goto('/flakes');
  await expect(page.getByTestId('ranking')).toBeVisible();
  await mode(page, 'error');
  await expect(async () => {
    await page.clock.runFor(30_000);
    await expect(page.getByTestId('report-stale')).toBeVisible({ timeout: 200 });
  }).toPass();
  await expect(page.getByTestId('ranking')).toBeVisible();
});

test('a step that is not there', async ({ page }) => {
  await page.goto('/flakes?step=999');
  await expect(panel(page).getByTestId('report-error')).toBeVisible({ timeout: 15_000 });
  await expect(page.getByTestId('ranking')).toBeVisible();
  await panel(page).getByRole('button', { name: 'Close' }).click();
  await expect(panel(page)).toHaveCount(0);
});

test('other days on the map: the day the keys chose is dropped, or stays where it is', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.goto('/flakes?view=map&days=84');
  await row(page, 1).focus();
  await page.keyboard.press('ArrowRight'); // the first of the 84 days
  await page.locator('[data-filter=last]').click();
  await page.getByRole('menuitemradio', { name: /28 days/ }).click();
  await expect(page.locator('[data-cell^="1."]')).toHaveCount(28);
  await row(page, 1).focus();
  await expect(page.locator('[data-testid=heat-map] [role=status]')).toHaveText('');
  await page.keyboard.press('ArrowLeft');
  const at = await page.locator('[data-testid=heat-map] [role=status]').textContent();
  await page.locator('[data-filter=last]').click();
  await page.getByRole('menuitemradio', { name: /84 days/ }).click();
  await expect(page.locator('[data-cell^="1."]')).toHaveCount(84);
  await row(page, 1).focus();
  await expect(page.locator('[data-testid=heat-map] [role=status]')).toHaveText(at!);
  expect(errors).toEqual([]);
});

test('the failures follow the step: other numbers, another list from its first page', async ({ page }) => {
  await page.clock.install();
  await page.goto('/flakes?days=84&step=1&tab=failures');
  const failures = panel(page).locator('[data-outcome]');
  await panel(page).getByRole('button', { name: 'Older failures' }).click();
  await expect(failures).toHaveCount(22);
  const all = panel(page).getByRole('tab', { name: /^Every failure/ });
  await expect(all).toContainText('22');
  // the same numbers: the pages are not read again
  const read: string[] = [];
  page.on('request', (r) => r.url().includes('/failures') && read.push(new URL(r.url()).search));
  const again = page.waitForResponse((r) => /steps\/1\?/.test(r.url()));
  await page.clock.runFor(61_000);
  await again;
  expect(read).toEqual([]);
  // one more, but the list cannot be read: the old one stands, and says so
  await page.route(/\/failures/, (r) => r.fulfill({ status: 500, body: '{}' }));
  await mode(page, 'more');
  await expect(async () => {
    await page.clock.runFor(30_000);
    await expect(page.getByTestId('failures').getByTestId('report-stale')).toBeVisible({ timeout: 200 });
  }).toPass();
  await expect(failures).toHaveCount(22);
  await expect(all).toContainText('23');
  await page.unroute(/\/failures/);
  read.length = 0;
  await page.getByTestId('failures').getByRole('button', { name: 'Try again' }).click();
  await expect(failures).toHaveCount(20);
  await expect(page.getByTestId('report-stale')).toHaveCount(0);
  expect(read).toHaveLength(1);
  expect(read[0]).not.toContain('cursor');
});

test('another day has no failures of the day before, not while they are read nor when that fails', async ({ page }) => {
  await page.goto('/flakes?view=map');
  await page.locator('[data-cell="3.19"]').click();
  const failures = panel(page).locator('[data-outcome]');
  await expect(failures).toHaveCount(3);
  let answer = () => {};
  const held = new Promise<void>((f) => (answer = f));
  await page.route(/\/failures/, async (r) => {
    await held;
    await r.fulfill({ status: 500, body: '{}' });
  });
  await page.locator('[data-cell="3.13"]').click();
  await expect(page.getByTestId('failures')).toContainText('Reading the failures…');
  await expect(failures).toHaveCount(0);
  answer();
  await expect(page.getByTestId('failures').getByRole('alert')).toContainText('The failures could not be read', {
    timeout: 15_000,
  });
  await expect(failures).toHaveCount(0);
});

test('a next page that cannot be read: those read stand, and it is asked for again', async ({ page }) => {
  await page.goto('/flakes?days=84&step=1&tab=failures');
  const failures = panel(page).locator('[data-outcome]');
  await expect(failures).toHaveCount(20);
  await page.route(/\/failures\?.*cursor=/, (r) => r.fulfill({ status: 500, body: '{}' }));
  await panel(page).getByRole('button', { name: 'Older failures' }).click();
  const alert = page.getByTestId('failures').getByRole('alert');
  await expect(alert).toContainText('More failures could not be read', { timeout: 15_000 });
  await expect(failures).toHaveCount(20);
  await page.unroute(/\/failures\?.*cursor=/);
  await alert.getByRole('button', { name: 'Try again' }).click();
  await expect(failures).toHaveCount(22);
  await expect(alert).toHaveCount(0);
});

test('the brief follows the step', async ({ page }) => {
  await page.clock.install();
  await page.goto('/flakes?days=84&step=1&tab=brief');
  const brief = page.getByTestId('brief');
  await expect(brief).toBeVisible();
  const before = await brief.textContent();
  await page.route(/\/brief/, (r) => r.fulfill({ status: 500, body: '{}' }));
  await mode(page, 'month');
  await expect(async () => {
    await page.clock.runFor(30_000);
    await expect(panel(page).getByTestId('report-stale')).toBeVisible({ timeout: 200 });
  }).toPass();
  await expect(brief).toHaveText(before!, { useInnerText: false });
  await page.unroute(/\/brief/);
  await panel(page).getByRole('button', { name: 'Try again' }).click();
  await expect(panel(page).getByTestId('report-stale')).toHaveCount(0);
  expect(await brief.textContent()).not.toBe(before);
});

test('a log with no lines is not said to have been empty', async ({ page }) => {
  await page.goto('/flakes?step=12&tab=failures');
  await panel(page).getByRole('button', { name: 'Excerpt' }).first().click();
  await expect(panel(page)).toContainText('they were deleted, or the step wrote none');
});

for (const [what, search] of [
  ['brief', '?step=1&tab=brief'],
  ['excerpt', '?step=1'],
] as const)
  test(`the arrows scroll the ${what} that has the focus; j still goes over the steps`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 500 });
    await page.goto('/flakes' + search);
    const text = page.getByTestId(what);
    await text.focus();
    for (const key of ['ArrowDown', 'ArrowUp']) {
      await page.keyboard.press(key);
      await expect(text, key).toBeFocused();
    }
    await page.keyboard.press('j');
    await expect(text).not.toBeFocused();
    await expect(page.locator('[data-row]:focus')).toHaveCount(1);
  });

test('a repository taken out of the address closes the step', async ({ page }) => {
  await page.goto('/flakes?repo=LaGrunge/stratim&workflow=web&step=8&tab=failures&day=2026-12-10');
  await expect(panel(page)).toBeVisible();
  await expect(row(page, 1)).toHaveCount(0);
  await page.getByRole('button', { name: 'Take out LaGrunge/stratim' }).click();
  await expect.poll(() => params(page)).toEqual({});
  await expect(panel(page)).toHaveCount(0);
  await expect(row(page, 1)).toBeVisible();
  await expect(page.locator('[data-filter=repo]')).toHaveCount(0);
});

test('an empty page of a repository of the address leads back to those in scope', async ({ page }) => {
  await mode(page, 'quiet');
  await page.goto('/flakes?repo=' + COL);
  await page.getByTestId('flakes-empty').getByRole('button', { name: 'Show the repositories in scope' }).click();
  await expect.poll(() => params(page)).toEqual({});
});

test('so do other repositories in scope, unless the URL names its own', async ({ page }) => {
  const chosen = 'workflow=web&step=8&tab=failures&day=2026-12-10';
  const pick = async () => {
    await page.locator('button.scope').click();
    await page
      .getByRole('dialog', { name: 'Repositories in scope' })
      .getByRole('menuitemcheckbox', { name: COL })
      .click();
  };
  await page.goto(`/flakes?q=e&${chosen}`);
  await expect(panel(page)).toBeVisible();
  await pick();
  await expect.poll(() => params(page)).toEqual({ q: 'e' });
  await expect(panel(page)).toHaveCount(0);
  await expect(row(page, 1)).toBeVisible();
  await expect(row(page, 8)).toHaveCount(0);

  await page.evaluate(() => localStorage.removeItem('stratim.scope'));
  await page.goto(`/flakes?repo=LaGrunge/stratim&${chosen}`);
  await expect(panel(page)).toBeVisible();
  await pick();
  await expect(page.locator('button.scope')).not.toContainText('My repositories');
  expect(params(page)).toMatchObject({ workflow: 'web', step: '8' });
});

test('another period drops the day chosen, not the step', async ({ page }) => {
  await page.goto('/flakes?days=84&step=1&tab=failures&day=2026-10-10');
  await expect(panel(page)).toBeVisible();
  await page.locator('[data-filter=last]').click();
  await page.getByRole('menuitemradio', { name: /14 days/ }).click();
  await expect.poll(() => params(page)).toEqual({ days: '14', step: '1', tab: 'failures' });
  await expect(panel(page)).toContainText('in these 14 days, the newest first');
});

test('an empty page tells of its own filters until the answer for others is in', async ({ page }) => {
  await mode(page, 'quiet');
  await page.goto('/flakes');
  const empty = page.getByTestId('flakes-empty');
  await expect(empty).toContainText('started by hand are left out');
  let answer = () => {};
  const held = new Promise<void>((f) => (answer = f));
  await page.route(/\/api\/v2\/flakes\?.*manual=true/, async (r) => {
    await held;
    await r.continue();
  });
  await empty.getByRole('button', { name: 'With manual runs' }).click();
  await expect(page.locator('.rp-body.was')).toBeVisible();
  await expect(empty).toContainText('started by hand are left out');
  answer();
  await expect(empty).not.toContainText('started by hand are left out');
});

test('a filter hides nothing silently: an empty page offers what it leaves out', async ({ page }) => {
  await mode(page, 'quiet');
  await page.goto('/flakes?workflow=web');
  const empty = page.getByTestId('flakes-empty');
  await expect(empty).toContainText('Only the workflow web is looked at. Pipelines started by hand are left out.');
  await empty.getByRole('button', { name: 'All workflows' }).click();
  await empty.getByRole('button', { name: 'With manual runs' }).click();
  await expect.poll(() => params(page)).toEqual({ manual: 'true' });
});

test('long names of steps and workflows keep to their columns', async ({ page }) => {
  await mode(page, 'long');
  const left = (l: Locator) => l.evaluate((e) => e.getBoundingClientRect().left);
  const right = (l: Locator) => l.evaluate((e) => e.getBoundingClientRect().right);
  /** each text of a name ends before what is beside it */
  const keeps = async (texts: Locator, end: number, what: string) => {
    expect(await texts.count(), what).toBeGreaterThan(0);
    for (const text of await texts.all()) expect(await textRight(text), what).toBeLessThanOrEqual(end + 0.5);
  };
  for (const width of [1920, 1440, 1180]) {
    await page.setViewportSize({ width, height: 900 });
    for (const search of ['', '?step=1', '?view=map', '?view=map&step=1', '?step=1&tab=failures']) {
      const at = `${width} ${search}`;
      await page.goto('/flakes' + search);
      const map = search.includes('map');
      const first = page.locator('[data-row]').first();
      await expect(first).toContainText(LONG_NAME);
      const names = first.locator('.nm b, .nm small > span:last-child');
      await keeps(names, await left(first.locator(map ? '.ws' : '.rate')), at + ' row');
      if (!search)
        for (const flake of (await page.locator('.lf').all()).slice(0, 3))
          await keeps(flake.locator('.a button'), await left(flake.locator('time')), at + ' latest');
      if (!search.includes('step')) continue;
      const head = panel(page).locator('.ph');
      await keeps(head.locator('h2, .s > span:not(.tag)'), await left(head.getByRole('button')), at + ' panel');
      const body = panel(page).locator('.pb');
      if (search.includes('failures')) {
        await body.locator('.cz').first().waitFor();
        await keeps(
          body.locator('.cz'),
          await left(body.getByRole('button', { name: 'Excerpt' }).first()),
          at + ' cause',
        );
      } else await keeps(body.locator('.cl .t').first(), await left(body.locator('.cl .mt').first()), at + ' cause');
    }
  }
  await page.goto('/flakes');
  await page.getByRole('button', { name: /^Workflow/ }).click();
  const item = page.getByRole('menuitemradio', { name: LONG_NAME }).first();
  await keeps(item.locator('span'), await right(item), 'menu');
});

for (const theme of ['graphite', 'espresso', 'porcelain', 'linen'])
  test(`${theme}: the dates of the map can be read; nothing is wider than its place`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto('/flakes?view=map');
    await page.getByTestId('heat-map').waitFor();
    for (const text of ['.ds .we', '.ds i:not(.we)'])
      expect(await contrast(page, '.hm ' + text), text).toBeGreaterThanOrEqual(4.5);
    for (const width of [1920, 1440, 1180])
      for (const search of ['', '?view=map', '?step=1', '?view=map&step=1&tab=failures']) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto('/flakes' + search);
        await (search.includes('step') ? panel(page).locator('.pb') : page.getByTestId('week')).waitFor();
        const over = await page.evaluate(() =>
          [document.documentElement, ...document.querySelectorAll('.fk-body, .fk .card, .fk .pb')]
            .filter((e) => e.scrollWidth > e.clientWidth + 1)
            .map((e) => e.className),
        );
        expect(over, `${width} ${search}`).toEqual([]);
      }
  });
