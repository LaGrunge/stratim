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

// A pipeline that waits for an approval: why, who may let it run, and what
// becomes of an answer; on a phone the buttons are in the bar below.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const URL_ = `/r/${REPO}/p/4524`;
const THEMES = ['graphite', 'porcelain', 'espresso', 'linen'];

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

const rights = (page: Page, mode: string) => page.request.post('/__fixture/rights?mode=' + mode);
const why = (page: Page) => page.getByTestId('why-it-waits');
const state = (page: Page) => page.getByTestId('pipeline-header').locator('.state');

test('it tells why it waits and what set it, and runs once approved', async ({ page }) => {
  await page.goto(URL_);
  await expect(why(page)).toContainText('Somebody who may push has to let it run.');
  await expect(page.getByTestId('cancel'), 'it is declined').toHaveCount(0);
  await expect(why(page)).toContainText('It comes from a fork, and pipelines from forks wait.');
  await expect(why(page)).toContainText('set by mariadb-columnstore-engine');
  await expect(why(page).getByRole('link', { name: 'Wait for approval: Forks' })).toHaveAttribute(
    'href',
    /legacy\/repos\/2\/settings$/,
  );
  const sha = await why(page).locator('.wb code').innerText();
  expect(sha).toMatch(/^[0-9a-f]{7}$/);
  await expect(why(page).getByRole('link', { name: 'See the changes' })).toHaveAttribute(
    'href',
    new RegExp(`^https://github.com/${REPO}/compare/stable-23.10\\.\\.\\.${sha}`),
  );
  await page.getByTestId('approve').click();
  await expect(why(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/Running/i, { timeout: 5000 });
  await expect(page.locator('.det')).toContainText('Approved');
  await expect(page.locator('.det')).toContainText('by lagrunge', { ignoreCase: true });
});

test('declined, it tells by whom, there and on a page open beside', async ({ page, context }) => {
  await page.goto(URL_);
  const other = await context.newPage();
  await other.goto(URL_);
  await expect(why(other)).toBeVisible();
  await page.getByTestId('decline').click();
  for (const p of [page, other]) {
    await expect(why(p)).toHaveCount(0);
    await expect(state(p)).toHaveText(/Declined/i);
    await expect(p.locator('.det')).toContainText('Declined');
  }
});

test('one who may not push is told who may, and has no button; the setting is no link', async ({ page }) => {
  await rights(page, 'pull');
  await page.goto(URL_);
  await expect(page.getByTestId('who-decides')).toHaveText(
    `You may not push to ${REPO}: somebody who may approves or declines it.`,
  );
  await expect(page.getByTestId('approve')).toHaveCount(0);
  await expect(page.getByTestId('decline')).toHaveCount(0);
  await expect(why(page)).toContainText('Wait for approval: Forks');
  await expect(why(page).getByRole('link')).toHaveText(['See the changes']);
});

test('rights not known yet are asked for, and the buttons come', async ({ page }) => {
  await rights(page, 'asking');
  await page.goto(URL_);
  await expect(page.getByTestId('who-decides')).toHaveText(`Asking GitHub whether you may push to ${REPO}…`);
  await expect(page.getByTestId('approve')).toBeVisible({ timeout: 6000 });
  await expect(page.getByTestId('who-decides')).toHaveCount(0);
});

test('somebody was faster: what became of it is told, and shown', async ({ page }) => {
  await page.goto(URL_);
  const reason = 'the pipeline does not wait for an approval: anna approved it already';
  await page.route('**/approve', async (route) => {
    // anna's, before this one arrives
    await route.fetch();
    await route.fulfill({ status: 409, json: { error: { code: 'conflict', message: reason } } });
  });
  await page.getByTestId('approve').click();
  await expect(page.getByTestId('action-error')).toContainText('anna approved it already.');
  await expect(why(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/Running/i, { timeout: 5000 });
  await page.getByRole('button', { name: 'Dismiss' }).click();
  await expect(page.getByTestId('action-error')).toHaveCount(0);
});

/** The approval told with these fields too. */
const told = (page: Page, more: Record<string, unknown>) =>
  page.route('**/api/v2/pipelines/*', async (route) => {
    const response = await route.fetch();
    const p = (await response.json()) as { approval?: Record<string, unknown> };
    if (p.approval) Object.assign(p.approval, more);
    await route.fulfill({ response, json: p });
  });

test('a newer pipeline took its place: it leads there, and can only be declined', async ({ page }) => {
  await told(page, { newer_pipeline: 4530, newer_commit: 'fffffff012345' });
  await page.goto(URL_);
  await expect(page.getByTestId('outdated')).toHaveText('#4530 is newer and takes its place.');
  await expect(page.getByTestId('outdated').getByRole('link')).toHaveAttribute('href', /\/p\/4530$/);
  await expect(page.getByTestId('approve')).toHaveCount(0);
  await expect(page.getByTestId('decline')).toBeVisible();
});

test('of a pull request with a newer commit it can only be declined', async ({ page }) => {
  await told(page, { newer_commit: 'fffffff012345' });
  await page.goto(URL_);
  await expect(page.getByTestId('outdated')).toHaveText(
    'Its pull request has a newer commit, fffffff: only that can be approved.',
  );
  await expect(page.getByTestId('approve')).toHaveCount(0);
  await expect(page.getByTestId('decline')).toBeVisible();
});

test('where the forge shows the last commit alone it says that there may be more', async ({ page }) => {
  await told(page, { changes_url: 'https://forge.example.test/o/r/commit/a1', last_commit_only: true });
  for (const width of [1440, 390, 360]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto(URL_);
    await expect(why(page).getByRole('link', { name: 'See the last commit' })).toBeVisible();
    await expect(why(page).locator('.wb')).toContainText('there may be more');
    await expect(why(page).getByRole('link', { name: 'See the changes' })).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
});

/** Holds the answers of approve back until they are let go; counts what was sent. */
async function slowly(page: Page) {
  let go = () => {};
  const gate = new Promise<void>((r) => (go = r));
  const sent = { n: 0, go };
  await page.route('**/approve', async (route) => {
    sent.n++;
    const response = await route.fetch();
    await gate;
    await route.fulfill({ response }).catch(() => {});
  });
  return sent;
}

test('pressed twice it is sent once; the button keeps the focus, then the status has it', async ({ page }) => {
  const sent = await slowly(page);
  // the card stays until the answer: no event tells it sooner
  await page.route('**/api/v2/events*', (route) => route.abort());
  await page.goto(URL_);
  const approve = page.getByTestId('approve');
  await approve.focus();
  await approve.evaluate((b: HTMLElement) => (b.click(), b.click()));
  await expect(approve).toHaveAttribute('aria-disabled', 'true');
  await expect(approve).toBeFocused();
  await approve.press('Enter');
  await page.getByTestId('decline').click({ force: true });
  expect(sent.n).toBe(1);
  sent.go();
  await expect(why(page)).toHaveCount(0);
  await expect(state(page)).toBeFocused();
});

test('an answer that comes late is not told on the page of another pipeline', async ({ page }) => {
  let go = () => {};
  const gate = new Promise<void>((r) => (go = r));
  await page.route('**/approve', async (route) => {
    await gate;
    await route.fulfill({
      status: 503,
      json: { error: { code: 'unavailable', message: 'the forge does not answer' } },
    });
  });
  await page.goto('/pipelines');
  await page.getByTestId('pipeline-4524').click();
  await page.getByTestId('approve').click();
  await page.goBack();
  await page.getByTestId('pipeline-4523').click();
  await expect(page.getByTestId('pipeline-header')).toContainText('#4523');
  const answered = page.waitForResponse('**/approve');
  go();
  await answered;
  await expect(page.getByTestId('action-error')).toHaveCount(0);
});

test('a slow answer does not undo what came of it meanwhile', async ({ page }) => {
  const sent = await slowly(page);
  await page.goto(URL_);
  await page.getByTestId('approve').click();
  await expect(state(page)).toHaveText(/Running/i, { timeout: 8000 });
  const answered = page.waitForResponse('**/approve');
  sent.go();
  await answered;
  await page.waitForTimeout(300);
  await expect(state(page)).toHaveText(/Running/i);
});

test('the list has it by itself, and follows the approval', async ({ page, context }) => {
  await page.goto('/pipelines');
  const row = page.getByTestId('pipeline-4524');
  await expect(row).toContainText('waits for approval');
  await expect(row).not.toContainText('in line');
  await expect(row).not.toContainText('agent');
  await expect(page.locator('.grp', { hasText: 'Waiting for approval' })).toContainText('1');
  const other = await context.newPage();
  await other.goto(URL_);
  await other.getByTestId('approve').click();
  await expect(page.locator('.grp', { hasText: 'Waiting for approval' })).toHaveCount(0);
  await expect(row).toContainText('running', { timeout: 8000 });
});

test('a login that ended is told', async ({ page }) => {
  await page.goto(URL_);
  await page.route('**/approve', (route) =>
    route.fulfill({ status: 401, json: { error: { code: 'unauthorized', message: 'who are you' } } }),
  );
  await page.getByTestId('approve').click();
  await expect(page.getByTestId('action-error')).toContainText('Sign in to approve pipelines.');
  await expect(page.getByTestId('approve')).toHaveAttribute('aria-disabled', 'false');
});

test('Actions leads to the pull requests to approve', async ({ page }) => {
  await page.goto('/');
  await page.getByTestId('to-approve').click();
  await expect(page).toHaveURL(/\/pulls\?state=approve$/);
});

test('the forge is away: it waits on, and can be tried again', async ({ page }) => {
  await page.goto(URL_);
  await page.route('**/approve', (route) =>
    route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the forge does not answer' } } }),
  );
  await page.getByTestId('approve').click();
  await expect(page.getByTestId('action-error')).toContainText('It still waits: the forge does not answer.');
  await expect(page.getByTestId('approve')).toBeEnabled();
  await page.unrouteAll();
  await page.getByTestId('approve').click();
  await expect(why(page)).toHaveCount(0);
  await expect(page.getByTestId('action-error')).toHaveCount(0);
});

test('a pull request that waits leads to the page of its pipeline', async ({ page }) => {
  // anna's too
  await page.route('**/api/v2/pulls?author=*', async (route) =>
    route.fulfill({ response: await route.fetch({ url: route.request().url().replace(/\?.*/, '') }) }),
  );
  await page.goto('/');
  const move = page.getByTestId('open-approval').first();
  await expect(move).toHaveAttribute('href', /\/p\/4524$/);
  await move.click();
  await expect(why(page)).toBeVisible();
});

test('the card is legible in every theme', async ({ page }) => {
  for (const theme of THEMES) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto(URL_);
    for (const part of ['.wy > b', '.wy p', '.wy small', '.wb .lnk', '.wb code'])
      expect(await contrast(why(page).locator(part).first()), `${theme} ${part}`).toBeGreaterThanOrEqual(4.5);
  }
});

for (const width of [390, 360]) {
  test.describe(`a phone of ${width} px`, () => {
    test.use({ viewport: { width, height: 844 }, isMobile: true, hasTouch: true });

    test('the bar has Back, Decline, Approve and More in one line, the card only the changes', async ({ page }) => {
      await page.goto(URL_);
      await expect(why(page).getByRole('button')).toHaveCount(0);
      await expect(why(page).getByRole('link', { name: 'See the changes' })).toBeVisible();
      const bar = page.locator('.acts-bar');
      const buttons = bar.locator('.r').locator('button, a');
      await expect(buttons).toHaveCount(4);
      const boxes = await buttons.evaluateAll((all) => all.map((e) => e.getBoundingClientRect().toJSON() as DOMRect));
      for (const b of boxes) {
        expect(b.height).toBeGreaterThanOrEqual(43.5);
        expect(Math.abs(b.top - boxes[0]!.top), 'one line').toBeLessThanOrEqual(1);
        expect(b.right).toBeLessThanOrEqual(width);
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      await bar.getByTestId('approve').tap();
      await expect(why(page)).toHaveCount(0);
      await expect(page.getByTestId('cancel')).toBeVisible();
    });

    test('the list and Actions tell of it', async ({ page }) => {
      await page.goto('/pipelines');
      const row = page.getByTestId('pipeline-4524');
      await expect(row).toBeVisible();
      await expect(row).not.toContainText('in line');
      await expect(row).not.toContainText('agent');
      await page.goto('/');
      const link = page.getByTestId('to-approve');
      await expect(link).toBeVisible();
      expect((await link.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    });

    test('one who may not push has the ways out in the bar', async ({ page }) => {
      await rights(page, 'pull');
      await page.goto(URL_);
      await expect(page.getByTestId('who-decides')).toBeVisible();
      await expect(page.locator('.acts-bar').getByTestId('approve')).toHaveCount(0);
      await expect(page.locator('.acts-bar').getByTestId('more')).toBeVisible();
    });
  });
}
