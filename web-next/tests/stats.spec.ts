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

// Stats against the fixture server: the answer and its days, a workflow
// opened, the cuts and the menus in the URL, the keyboard, a history that is
// still counted, and that no event of a pipeline has the numbers read again.
import { test, expect, type Locator, type Page } from '@playwright/test';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const ROW = '2/rocky9-arm64';

const row = (page: Page, key: string) => page.locator(`[data-row="${key}"]`);
const mode = (page: Page, m: string) => page.request.post('/__fixture/stats?mode=' + m);
/** Counts the reads of the statistics from now on. */
function counted(page: Page): () => number {
  let n = 0;
  page.on('request', (r) => {
    if (/\/api\/v2\/stats(\?|$)/.test(r.url())) n++;
  });
  return () => n;
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test('the rail leads to it; a week, what it is made of, and the steps of a workflow', async ({ page }) => {
  await page.goto('/pipelines');
  await page.locator('.rail nav').getByRole('link', { name: 'Stats' }).click();
  await expect(page).toHaveURL(/\/stats$/);
  await expect(page.getByTestId('answer')).toHaveText(/^of agent time in 7 days/);
  await expect(page.locator('g.dy')).toHaveCount(28);
  const steps = page.waitForRequest((r) => r.url().includes('/api/v2/stats/steps'));
  await row(page, ROW).click();
  expect(new URL((await steps).url()).searchParams.get('workflow')).toBe('rocky9-arm64');
  await expect(page.getByTestId('steps')).toContainText('mtr: columnstore/autopilot');
  await expect(page).toHaveURL(/open=2\/rocky9-arm64/);
  await expect(page.locator('.dc-lg')).toContainText('rocky9-arm64');
  await page.getByRole('button', { name: /shorter steps/ }).click();
  await expect(page.getByTestId('steps')).toContainText('publish-logs');
  await page.getByRole('button', { name: 'Show everything' }).click();
  await expect(page.getByTestId('steps')).toHaveCount(0);
  await expect(page).toHaveURL(/\/stats$/);
});

test('the table for a screen reader shows nothing on the page, its caption neither', async ({ page }) => {
  await page.goto('/stats');
  const caption = page.locator('.dc caption');
  await expect(caption).toHaveText('Agent time by day');
  // a table grows over the size it is given, and not every browser clips its caption
  const box = (await page.locator('.dc .vh', { has: page.locator('caption') }).boundingBox())!;
  expect([box.width, box.height]).toEqual([1, 1]);
});

test('the cuts, the period and the repositories live in the URL', async ({ page }) => {
  await page.goto('/stats');
  await page.getByRole('radio', { name: 'Superseded' }).click();
  await page.getByRole('radio', { name: 'Event' }).click();
  await expect(row(page, 'pull_request')).toBeVisible();
  await expect(row(page, 'cron')).toHaveCount(0);
  await page.locator('[data-filter=last]').click();
  await page.getByRole('menuitemradio', { name: /84 days/ }).click();
  await expect(page.locator('g.dy')).toHaveCount(84);
  await page.locator('[data-filter=repo]').click();
  await page.getByRole('menuitemcheckbox', { name: COL }).click();
  await expect(page.locator('[data-filter=repo]')).toContainText('col');
  await expect(page.locator('[data-measure=verdict] .ml')).toHaveCount(1);
  const u = new URL(page.url());
  expect(Object.fromEntries(u.searchParams)).toEqual({ days: '84', repo: COL, by: 'event', mode: 'superseded' });
  await page.reload();
  await expect(page.locator('g.dy')).toHaveCount(84);
  await expect(row(page, 'pull_request')).toBeVisible();
});

test('j and k move over the rows, Enter opens and closes one', async ({ page }) => {
  await page.goto('/stats');
  await page.getByTestId('where').waitFor();
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await page.keyboard.press('k');
  await expect(page.locator('[data-row]').first()).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('steps')).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('steps')).toHaveCount(0);
});

test('a hint opens and closes; a measure opens its table; a day tells its numbers', async ({ page }) => {
  await page.goto('/stats');
  await page.locator('[data-how=verdict]').click();
  await expect(page.getByRole('note')).toContainText('restarts are not counted');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('note')).toHaveCount(0);
  await page.getByRole('button', { name: 'Details of Push → verdict' }).click();
  await expect(page.locator('[data-measure=verdict] table a').first()).toHaveAttribute('href', /\/p\/\d+$/);
  await page.locator('g.dy').nth(26).hover();
  await expect(page.locator('.dc-tip')).toContainText(/Agent time[\d.]+[hm]/);
});

test('events of pipelines do not have it read again', async ({ page }) => {
  await page.clock.install();
  const reads = counted(page);
  const heads = (r: { url(): string }) => r.url().includes('/api/v2/heads');
  const first = page.waitForResponse(heads);
  await page.goto('/stats');
  await first;
  await expect(page.getByTestId('live')).toHaveClass(/\blive live\b/);
  await expect(page.getByTestId('answer')).toBeVisible();
  // the rail follows the event: it has come
  const rail = page.waitForRequest(heads);
  await page.request.post('/__fixture/create?repo=LaGrunge/stratim');
  await expect(async () => {
    await page.clock.runFor(1000);
    await Promise.race([rail, page.waitForTimeout(50).then(() => Promise.reject(new Error('no event yet')))]);
  }).toPass();
  await page.clock.runFor(60_000);
  expect(reads()).toBe(1);
});

test('a history still being counted: no whole week is made of a part', async ({ page }) => {
  await page.clock.install();
  const reads = counted(page);
  await mode(page, 'days');
  await page.goto('/stats');
  await expect(page.getByTestId('answer')).toHaveText('of agent time in the 3 days counted so far');
  await expect(page.getByTestId('stats-gap')).toContainText('still being counted');
  await expect(page.locator('main')).not.toContainText(/slower|faster|than the week before/);
  // and the page follows the count by itself
  await mode(page, 'whole');
  await page.clock.runFor(14_000);
  expect(reads()).toBe(1);
  await page.clock.runFor(2000);
  await expect(page.getByTestId('answer')).toContainText('the week before');
  await expect(page.getByTestId('stats-gap')).toHaveCount(0);
});

test('a tab left open overnight has the new day when it is looked at', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-12-21T22:00:00Z') });
  const reads = counted(page);
  await page.goto('/stats');
  await expect(page.getByTestId('answer')).toBeVisible();
  const show = (state: string) =>
    page.evaluate((state) => {
      Object.defineProperty(document, 'visibilityState', { value: state, configurable: true });
      document.dispatchEvent(new Event('visibilitychange', { bubbles: true }));
    }, state);
  await show('hidden');
  await page.clock.fastForward('30:00');
  await show('visible');
  await page.clock.runFor(1000);
  expect(reads()).toBe(1); // half an hour old: not yet
  await show('hidden');
  await page.clock.fastForward('02:00:00');
  expect(reads()).toBe(1); // nothing is read for a tab nobody sees
  await show('visible');
  await expect.poll(reads).toBe(2);
});

test('left and opened again before midnight, it has the new day right after it', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-12-21T23:10:00Z') });
  const reads = counted(page);
  await page.goto('/stats');
  await expect(page.getByTestId('answer')).toBeVisible();
  await page.clock.runFor('42:00');
  const rail = page.locator('.rail nav');
  await rail.getByRole('link', { name: 'Pipelines' }).click();
  await expect(page.getByTestId('answer')).toHaveCount(0);
  await page.clock.runFor('03:00');
  await rail.getByRole('link', { name: 'Stats' }).click();
  await expect(page.getByTestId('answer')).toBeVisible();
  expect(reads()).toBe(1);
  await page.clock.runFor('07:30');
  await expect.poll(reads).toBe(2);
});

test('a kept report is read again on opening; a read that failed is told beside the numbers', async ({ page }) => {
  const reads = counted(page);
  await page.goto('/stats');
  await expect(page.locator('g.dy')).toHaveCount(28);
  // kept once the login is known
  await expect
    .poll(() => page.evaluate(() => Object.keys(sessionStorage).some((k) => k.includes('"stats"'))))
    .toBe(true);
  await page.reload();
  await expect(page.locator('g.dy')).toHaveCount(28);
  await expect.poll(reads).toBe(2);
  await mode(page, 'error');
  await page.reload();
  await expect(page.getByTestId('report-stale')).toContainText('the store does not answer');
  await expect(page.locator('g.dy')).toHaveCount(28);
  await mode(page, 'whole');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByTestId('report-stale')).toHaveCount(0);
  await expect(page.locator('.st-body')).toBeFocused();
});

test('repositories chosen one after another are asked for once', async ({ page }) => {
  await page.goto('/stats');
  await expect(page.getByTestId('answer')).toBeVisible();
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes('/api/v2/stats?') && asked.push(r.url()));
  await page.locator('[data-filter=repo]').click();
  await page.getByRole('menuitemcheckbox', { name: COL }).click();
  await page.getByRole('menuitemcheckbox', { name: 'LaGrunge/stratim' }).click();
  await page.getByRole('menuitemcheckbox', { name: 'LaGrunge/stratim' }).click();
  await expect(page.getByRole('menuitemcheckbox', { name: COL })).toHaveAttribute('aria-checked', 'true');
  // closing does not wait
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/repo=/);
  await expect(page.locator('[data-measure=verdict] .ml')).toHaveCount(1);
  expect(asked.map((u) => new URL(u).searchParams.getAll('repo'))).toEqual([[COL]]);
});

test('of more repositories than are asked for at once, the menu says so', async ({ page }) => {
  const cut = page.getByText('the first 20 of your repositories');
  let n = 21;
  await page.route('**/api/v2/repos*', (route) =>
    route.fulfill({ json: { items: Array.from({ length: n }, (_, i) => ({ id: i + 1, full_name: `o/r${i + 1}` })) } }),
  );
  await page.goto('/stats');
  await page.locator('[data-filter=repo]').click();
  await expect(cut).toBeVisible();
  n = 20;
  await page.reload();
  await page.locator('[data-filter=repo]').click();
  await expect(page.getByRole('menuitemcheckbox', { name: 'o/r20' })).toBeVisible();
  await expect(cut).toHaveCount(0);
});

test('Jump to opens it', async ({ page }) => {
  await page.goto('/pipelines');
  await page.locator('.rail nav').waitFor();
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog');
  await dialog.locator('input').fill('stats');
  await expect(dialog.getByText('Stats')).toBeVisible();
  await expect(dialog).not.toContainText('later step');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/stats$/);
  await expect(page.getByTestId('answer')).toBeVisible();
});

test('the focus is never lost, and the arrows are of what has it', async ({ page }) => {
  await page.goto('/stats');
  await page.getByTestId('where').waitFor();
  const last = page.locator('[data-filter=last]');
  await last.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('ArrowDown');
  await expect(page.getByRole('menuitemradio', { name: /14 days/ })).toBeFocused();
  await page.keyboard.press('j');
  await expect(page.getByRole('menuitemradio', { name: /14 days/ })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(last).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.press('ArrowUp');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/days=84/);
  await expect(last).toBeFocused();

  await page.getByRole('radio', { name: 'Workflow' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('radio', { name: 'Event' })).toBeFocused();
  await expect(row(page, 'push')).toBeVisible();
  await page.keyboard.press('ArrowLeft');
  await expect(row(page, ROW)).toBeVisible();

  const listed = await page.locator('[data-row]').count();
  await page.getByTestId('more-workflows').click();
  await expect(page.locator('[data-row]').nth(listed)).toBeFocused();

  await row(page, ROW).click();
  await page.getByRole('button', { name: /shorter steps/ }).click();
  await expect(page.getByTestId('steps').locator('.tr').nth(7)).toBeFocused();
  const rows = await page.locator('[data-row]').evaluateAll((all) => all.map((r) => (r as HTMLElement).dataset.row!));
  await page.keyboard.press('j');
  await expect(row(page, rows[rows.indexOf(ROW) + 1]!)).toBeFocused();
  await page.getByRole('button', { name: 'Show everything' }).click();
  await expect(row(page, ROW)).toBeFocused();
});

test('Show everything from Superseded: the focus goes to the row, or to the first if it is not listed', async ({
  page,
}) => {
  for (const key of [ROW, '5/web']) {
    await page.goto('/stats?mode=superseded');
    await row(page, key).click();
    await expect(page.getByTestId('steps')).toBeVisible();
    await page.getByRole('button', { name: 'Show everything' }).click();
    await expect(page.getByRole('radio', { name: 'Agent time' })).toBeChecked();
    await expect(row(page, '5/web')).toHaveCount(0);
    await expect(row(page, ROW)).toBeFocused();
  }
});

test('an arrow with Alt, Ctrl or Meta is the browser’s', async ({ page }) => {
  await page.goto('/stats');
  await page.getByTestId('where').waitFor();
  /** whether the page lets the key be */
  const left = (at: Locator, key: string, mod: string) =>
    at.evaluate(
      (el, [key, mod]) =>
        el.dispatchEvent(new KeyboardEvent('keydown', { key, [mod!]: true, bubbles: true, cancelable: true })),
      [key, mod],
    );
  const chart = page.getByTestId('day-chart');
  const workflow = page.getByRole('radio', { name: 'Workflow' });
  await page.locator('[data-filter=last]').click();
  const item = page.getByRole('menuitemradio', { name: /14 days/ });
  for (const mod of ['altKey', 'ctrlKey', 'metaKey']) {
    expect(await left(chart, 'ArrowLeft', mod)).toBe(true);
    expect(await left(workflow, 'ArrowRight', mod)).toBe(true);
    expect(await left(item, 'ArrowDown', mod)).toBe(true);
  }
  await expect(page.locator('.dc-tip')).toHaveCount(0);
  await expect(workflow).toBeChecked();
  expect(await left(chart, 'ArrowLeft', 'shiftKey')).toBe(false);
});

test('Left and Right go over the days', async ({ page }) => {
  await page.goto('/stats');
  const chart = page.getByTestId('day-chart');
  await chart.focus();
  await page.keyboard.press('ArrowLeft');
  const yesterday = await page.locator('.dc-tip .hd').textContent();
  await page.keyboard.press('ArrowLeft');
  await expect(page.locator('.dc-tip .hd')).not.toHaveText(yesterday!);
  await expect(chart.getByRole('status')).toContainText(/: Agent time [\d.]+[hm], Superseded .*, Pipelines \d+/);
  await page.keyboard.press('Tab');
  await expect(page.locator('.dc-tip')).toHaveCount(0);
});

test('a day not counted is told as such at the pointer', async ({ page }) => {
  await page.request.post('/__fixture/stats?mode=days');
  await page.goto('/stats');
  await page.getByTestId('day-chart').locator('[data-d="2"]').hover();
  await expect(page.locator('.dc-tip')).toContainText('Not counted in full');
});

test('nothing counted, nothing ran, and a read that failed and is tried again', async ({ page }) => {
  await mode(page, 'none');
  await page.goto('/stats');
  await expect(page.getByTestId('stats-counting')).toBeVisible();
  await mode(page, 'empty');
  await page.goto('/stats?days=14');
  await expect(page.getByTestId('stats-empty')).toContainText('these 14 days');
  await mode(page, 'error');
  await page.goto('/stats?days=56');
  await expect(page.getByTestId('report-error')).toContainText('the store does not answer');
  await mode(page, 'whole');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.locator('g.dy')).toHaveCount(56);
});
