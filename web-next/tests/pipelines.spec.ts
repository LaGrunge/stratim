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

// The pipelines list against the fixture server: the switcher, the live rows,
// the keyboard, and where it is scrolled to.
import { expect, test } from '@playwright/test';
import { markAt } from './budget';

const LIST = '/pipelines';

test.beforeEach(({ request }) => request.post('/__fixture/reset'));

test('the switcher lists the user’s repositories; picking one scopes the list', async ({ page }) => {
  await page.goto(LIST);
  await markAt(page, 'list:content');
  await page.locator('button.scope').click();
  const pop = page.getByRole('dialog', { name: 'Repositories in scope' });
  await expect(pop.getByRole('menuitemradio', { name: /My repositories/ })).toHaveAttribute('aria-checked', 'true');
  await expect(pop.getByRole('menuitemcheckbox')).toHaveCount(2);
  await pop.getByRole('menuitemcheckbox', { name: /LaGrunge\/stratim/ }).click();
  await expect(pop.getByRole('menuitemcheckbox', { name: /LaGrunge\/stratim/ })).toHaveAttribute(
    'aria-checked',
    'true',
  );
  await expect(page.getByTestId('pipeline-4518')).toHaveCount(0);
  expect(await page.evaluate(() => localStorage.getItem('stratim.scope'))).toBe('LaGrunge/stratim');
  await pop.getByRole('menuitemradio', { name: /My repositories/ }).click();
  await expect(page.getByTestId('pipeline-4518')).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem('stratim.scope'))).toBeNull();
});

test('the list updates from events without a reload', async ({ page }) => {
  await page.goto(LIST);
  await markAt(page, 'list:content');
  await page.evaluate(() => ((window as unknown as { __same: boolean }).__same = true));
  // a new pipeline: pipeline.created, then pipeline.started a second later
  const res = await page.request.post('/__fixture/create?repo=LaGrunge/stratim');
  const { number } = (await res.json()) as { number: number };
  const row = page.getByTestId('pipeline-' + number);
  await expect(row).toBeVisible({ timeout: 5000 });
  await expect(row.locator('.g')).toHaveAttribute('aria-label', 'running', { timeout: 5000 });
  // the live pipeline fails a step on rocky9-arm64: its row says so
  await expect(page.getByTestId('pipeline-4519')).toContainText('Already failing', { timeout: 15_000 });
  await expect(page.getByTestId('pipeline-4519')).toContainText('1 failed');
  expect(await page.evaluate(() => (window as unknown as { __same?: boolean }).__same)).toBe(true);
});

test('exactly one EventSource per tab across list → pipeline → list', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { __es: { made: number; open: number; max: number; urls: string[] } };
    w.__es = { made: 0, open: 0, max: 0, urls: [] };
    const Real = window.EventSource;
    class Counted extends Real {
      private done = false;
      constructor(url: string | URL, init?: EventSourceInit) {
        super(url, init);
        w.__es.made++;
        w.__es.open++;
        w.__es.max = Math.max(w.__es.max, w.__es.open);
        w.__es.urls.push(String(url));
      }
      override close() {
        if (!this.done) w.__es.open--;
        this.done = true;
        super.close();
      }
    }
    window.EventSource = Counted;
  });
  await page.goto(LIST);
  await markAt(page, 'list:content');
  await page.getByTestId('pipeline-4518').click();
  await markAt(page, 'pipeline:content');
  await page.goBack();
  await page.getByTestId('pipeline-4518').waitFor();
  await page.waitForTimeout(300);
  const es = await page.evaluate(
    () => (window as unknown as { __es: { made: number; open: number; max: number; urls: string[] } }).__es,
  );
  console.log('  streams:', es.urls.map((u) => new URL(u, page.url()).search).join(' → '));
  expect(es.max).toBe(1);
  expect(es.open).toBe(1);
  // the list at notice, then the pipeline focused: one reopen, none going back
  expect(es.made).toBe(2);
  expect(es.urls[1]).toContain('focus_pipeline=9118');
});

test('j/k move the selection, Enter opens the pipeline', async ({ page }) => {
  await page.goto(LIST);
  await markAt(page, 'list:content');
  const rows = page.locator('a.prow');
  const first = await rows.nth(0).getAttribute('data-testid');
  const second = await rows.nth(1).getAttribute('data-testid');
  await page.keyboard.press('j');
  await expect(page.locator('a.prow.sel')).toHaveAttribute('data-testid', first!);
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await page.keyboard.press('k');
  await expect(page.locator('a.prow.sel')).toHaveAttribute('data-testid', second!);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`/p/${second!.replace('pipeline-', '')}$`));
});

test('filters live in the URL', async ({ page }) => {
  await page.goto(LIST + '?status=failure&repo=mariadb-corporation/mariadb-columnstore-engine');
  await markAt(page, 'list:content');
  await expect(page.getByTestId('pipeline-4518')).toBeVisible();
  await expect(page.locator('a.prow .g-ok')).toHaveCount(0);
  await page.getByRole('radio', { name: /Crons/ }).click();
  await expect(page).toHaveURL(/scope=crons/);
  await expect(page).toHaveURL(/status=failure/);
});

test('another list begins at its top, one read before too; live rows and older ones leave it where it is', async ({
  page,
}) => {
  const scroller = page.getByTestId('list-scroll');
  const top = () => scroller.evaluate((e) => e.scrollTop);
  const pick = async (name: RegExp) => {
    await page.locator('button.scope').click();
    await page.getByRole('dialog', { name: 'Repositories in scope' }).getByRole('menuitemcheckbox', { name }).click();
    await page.keyboard.press('Escape');
  };
  await page.goto(LIST);
  await page.getByTestId('pipeline-4518').waitFor();
  await pick(/LaGrunge\/stratim/);
  await expect(page.getByTestId('pipeline-4518')).toHaveCount(0);
  await page.locator('a.prow').first().waitFor();

  // older ones are read as it is scrolled, a new one comes by an event
  const more = page.waitForResponse((r) => r.url().includes('cursor='));
  await scroller.evaluate((e) => (e.scrollTop = e.scrollHeight));
  await more;
  await scroller.evaluate((e) => (e.scrollTop = 900));
  const told = page.locator('.pls-hd p');
  const before = (await told.textContent())!;
  await page.request.post('/__fixture/create?repo=LaGrunge/stratim');
  await expect(told).not.toHaveText(before);
  await page.waitForTimeout(300);
  expect(await top()).toBeGreaterThanOrEqual(850);

  // back to the first list, which is kept
  await page.locator('button.scope').click();
  await page.getByRole('menuitemradio', { name: /My repositories/ }).click();
  await expect(page.getByTestId('pipeline-4519')).toBeInViewport();
  expect(await top()).toBe(0);
});

test('Pull requests of other repositories begin at the top too', async ({ page }) => {
  await page.request.post('/__fixture/pulls?crowd=190');
  const scroller = page.getByTestId('pulls-scroll');
  await page.goto('/pulls');
  const n = page.locator('.phd p');
  await expect(n).toContainText('200 open');
  await page.locator('button.scope').click();
  await page
    .getByRole('dialog', { name: 'Repositories in scope' })
    .getByRole('menuitemcheckbox', { name: /columnstore/ })
    .click();
  await expect(n).not.toContainText('200 open');
  await scroller.evaluate((e) => (e.scrollTop = 900));
  await page.getByRole('menuitemradio', { name: /My repositories/ }).click();
  await expect(n).toContainText('200 open');
  await expect.poll(() => scroller.evaluate((e) => e.scrollTop)).toBe(0);
});

test('every state is drawn', async ({ page }) => {
  await page.goto('/pipelines');
  await expect(page.locator('.prow svg.g').first()).toBeVisible();
  expect(await page.locator('svg.g').evaluateAll((l) => l.filter((e) => !e.querySelector('circle, path')).length)).toBe(
    0,
  );
  // nothing of them comes with the text that is copied
  expect(await page.locator('svg.g').evaluateAll((l) => l.map((e) => e.textContent).join(''))).toBe('');
});
