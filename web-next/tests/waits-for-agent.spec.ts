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

// A pipeline none of whose workflows started tells why each waits, until one runs.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const URL_ = '/r/mariadb-corporation/mariadb-columnstore-engine/p/4524';
const why = (page: Page) => page.getByTestId('why-it-waits');

async function waits(page: Page) {
  await page.request.post('/__fixture/waits');
  await page.goto(URL_);
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});
test.afterAll(async ({ request }) => {
  await request.post('/__fixture/reset');
});

for (const width of [1440, 390, 360])
  test(`it tells why each workflow waits, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await waits(page);
    await expect(why(page).getByRole('heading')).toHaveText('Why it waits 7 workflows, 4 min');
    const groups = why(page).locator('.wy');
    await expect(groups).toHaveCount(3);
    // those no agent will take are first
    await expect(groups.nth(0).locator('code')).toHaveText(['rocky9-amd64', 'ubuntu26.04-amd64', 'debian12-amd64']);
    await expect(groups.nth(0)).toContainText('x86-spot is turned off');
    await expect(groups.nth(0).getByRole('link', { name: 'Only on these agents' })).toHaveAttribute(
      'href',
      '/o/mariadb-corporation/settings/agents#only',
    );
    await expect(groups.nth(0)).toContainText('was on when the run was made. A new run or a restart goes by');
    await expect(groups.nth(1)).toContainText('No agent has the label sign=yes.');
    await expect(groups.nth(1).getByRole('link')).toHaveCount(0);
    await expect(groups.nth(2).locator('code')).toHaveText(['rocky9-arm64', 'ubuntu26.04-arm64']);
    await expect(groups.nth(2)).toContainText('4 workflows of other pipelines come first.');
    await expect(groups.nth(2).getByRole('link', { name: 'Agents of mariadb-corporation' })).toBeVisible();
    await expect(why(page).locator('.wo')).toHaveText('report waits for packaging to end.');
    // one length of waiting on the page, and one state
    await expect(page.getByTestId('pipeline-header')).toContainText('queued 4 min ago');
    await expect(page.locator('.det')).toContainText('queued 4 min ago');
    await expect(page.locator('.det')).not.toContainText('for agents');
    await expect(page.getByText('this run').locator('..')).toContainText('queued');
    await expect(page.getByText('waiting for approval')).toHaveCount(0);
    const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(over).toBeLessThanOrEqual(0);
    if (process.env.SHOTS)
      await page.screenshot({ path: `${process.env.SHOTS}/waits-${width}.png`, fullPage: width < 700 });
  });

test('it is read again by itself, and goes once a workflow runs', async ({ page }) => {
  await page.clock.install();
  await waits(page);
  await expect(why(page)).toBeVisible();
  await page.request.post('/__fixture/waits?now=taken');
  await page.clock.runFor(16_000);
  await expect(why(page)).toHaveCount(0);
  // the others still say why in their rows
  await expect(page.locator('.wf .wt')).toHaveCount(5);
});

for (const width of [1440, 390, 360])
  test(`while something runs the rows and the empty log tell why the others wait, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.request.post('/__fixture/waits');
    await page.request.post('/__fixture/waits?now=taken');
    await page.goto(URL_);
    const row = (name: string) => page.locator('.wf [data-testid^="workflow-"]', { hasText: name });
    await expect(row('packaging')).toContainText('No agent has the label sign=yes.');
    await expect(row('ubuntu26.04-arm64')).toContainText('All places for linux/arm64 are taken, 32 of 32.');
    await expect(why(page)).toHaveCount(0);
    // red is only for those no agent will take
    await expect(page.locator('.wf .wt.none')).toHaveCount(4);
    await expect(row('report').locator('.wt')).toHaveCount(0);
    for (const name of await page.locator('.wf .nm').all())
      expect(await name.evaluate((e) => e.scrollWidth <= e.clientWidth), 'the name is whole').toBe(true);
    expect(await contrast(page.locator('.wf .wt.none').first())).toBeGreaterThanOrEqual(4.5);
    const text = row('packaging').locator('.wt');
    expect(await text.evaluate((e) => e.scrollWidth <= e.clientWidth), 'whole').toBe(true);
    const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(over).toBeLessThanOrEqual(0);
    await row('packaging').scrollIntoViewIfNeeded();
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/waits-row-${width}.png` });
    await row('packaging').click();
    const log = page.getByTestId('log-waits');
    await expect(log).toContainText('No agent has the label sign=yes.');
    await expect(log).toContainText('Nothing starts until there is one.');
    await expect(page.getByTestId('log-note')).toHaveText('not started');
    await expect(page.getByText('streaming')).toHaveCount(0);
    await expect(page.getByText('No lines yet.')).toHaveCount(0);
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/waits-log-${width}.png` });
  });

for (const width of [1440, 390])
  test(`the card is there when nothing runs any more, whatever the status, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.request.post('/__fixture/waits?now=lost');
    await page.goto(URL_);
    // since the first of these waits, not since the pipeline was made
    await expect(why(page).getByRole('heading')).toHaveText('Why it waits 6 workflows, 2 min');
    await expect(why(page)).toContainText('x86-spot is turned off');
    await expect(page.locator('.wf .wt')).toHaveCount(0);
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/waits-lost-${width}.png` });
  });

test('an admin of the server is led to its queue, or its agents', async ({ page }) => {
  await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    const paused = { reason: 'queue_paused', title: 'The queue is paused.', message: 'An admin did it.' };
    json.workflows.slice(2).forEach((w: { waiting: object }) => (w.waiting = { ...paused, settings_of: 'server' }));
    for (const w of json.workflows.slice(0, 2)) w.waiting.settings_of = 'server';
    await route.fulfill({ response, json });
  });
  await waits(page);
  const link = (name: string) => why(page).getByRole('link', { name, exact: true });
  await expect(link('Queue')).toHaveAttribute('href', /\/settings\/server\/queue$/);
  await expect(link('Agents of the server')).toHaveAttribute('href', '/settings/server/agents');
});

test('the agents of an organization of another forge are found by that too', async ({ page }) => {
  await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    for (const w of json.workflows) if (w.waiting?.settings_of) w.waiting.settings_forge = 2;
    await route.fulfill({ response, json });
  });
  await waits(page);
  const link = why(page).getByRole('link', { name: 'Agents of mariadb-corporation' }).first();
  await expect(link).toHaveAttribute('href', '/o/mariadb-corporation/settings/agents?forge=2');
});

test('it is asked for again while the server does not tell why', async ({ page }) => {
  await page.clock.install();
  let told = false;
  await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    if (!told) for (const w of json.workflows) delete w.waiting;
    await route.fulfill({ response, json });
  });
  await waits(page);
  await expect(page.getByTestId('pipeline-header')).toContainText('queued');
  await expect(why(page)).toHaveCount(0);
  told = true;
  await page.clock.runFor(16_000);
  await expect(why(page)).toBeVisible();
});

test('no alarm for an agent that may be coming still', async ({ page }) => {
  await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    const since = new Date(Date.now() - 60_000).toISOString();
    for (const w of json.workflows) if (w.waiting?.since) w.waiting.since = since;
    await route.fulfill({ response, json });
  });
  await waits(page);
  await expect(why(page)).toContainText('No agent has the label sign=yes.');
  await expect(why(page).locator('b.none')).toHaveCount(0);
  await expect(page.locator('[data-testid^="workflow-"]', { hasText: 'no agent' })).toHaveCount(0);
});

for (const theme of ['graphite', 'porcelain', 'espresso', 'linen'])
  test(`it can be read in ${theme}`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await waits(page);
    for (const at of ['b.none', 'b:not(.none)', 'p', 'code'])
      expect(await contrast(why(page).locator(`.wy ${at}`).first()), at).toBeGreaterThanOrEqual(4.5);
    expect(await contrast(why(page).locator('.wo'))).toBeGreaterThanOrEqual(4.5);
  });
