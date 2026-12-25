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

// A step with an after tells how its commands ended first, then what its after does.
import { test, expect, type Page } from '@playwright/test';

const P4518 = '/r/mariadb-corporation/mariadb-columnstore-engine/p/4518';
const UNIT = 9118 * 1000 + 4;

/** The step with other fields, wherever an answer has it. */
async function stepIs(page: Page, fields: () => object) {
  await page.route(/\/api\/v2\/pipelines[/?]/, async (route) => {
    const res = await route.fetch();
    if (!res.headers()['content-type']?.includes('json')) return route.fulfill({ response: res });
    const json = JSON.parse(await res.text(), (_, v) => (v?.id === UNIT && v.workflow ? { ...v, ...fields() } : v));
    await route.fulfill({ response: res, json });
  });
}

const passed = { commands_status: 'success', commands_exit_code: 0, commands_finished_at: '2026-12-24T10:00:00Z' };
const until = '2026-12-24T14:32:00Z';

for (const width of [1440, 390, 360])
  test(`an after that failed is told with its mark in the log, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await stepIs(page, () => ({
      status: 'failure',
      exit_code: 7,
      error: 'after: exit code 7',
      after: {
        ...passed,
        status: 'failure',
        exit_code: 7,
        error: 'after: exit code 7',
        log_from: 5,
        started_at: '2026-12-24T10:00:00Z',
        finished_at: '2026-12-24T10:02:14Z',
      },
    }));
    await page.goto(`${P4518}?step=${UNIT}`);
    const panel = page.locator('.panel');
    await expect(panel.locator('.ti .s')).toContainText('Commands passed · after: failed, exit code 7');
    await expect(panel.locator('.ti .s')).not.toContainText('exit 0');
    const cut = await panel.locator('.ti .s').evaluate((e) => e.scrollWidth > e.clientWidth);
    expect(cut, 'all of it is seen').toBe(false);
    // its lines are a group of the log, whose header tells of it
    const log = page.getByTestId('log');
    await log.press('Home');
    const head = log.getByRole('button', { name: /^after:/ });
    await expect(head).toContainText('exit 7');
    await expect(head).toContainText('2m 14s');
    await expect(head).toHaveAttribute('title', /run when its own end, whatever the result/);
    await expect(log.locator('.gh')).toHaveClass(/\bbad\b/);
    const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(over).toBeLessThanOrEqual(0);
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/after-${width}.png` });
  });

test('an after that began is told by its event, and nothing is read before it', async ({ page }) => {
  await page.clock.install();
  let reads = 0;
  page.on('request', (r) => r.url().includes('/api/v2/pipelines/9118') && !r.url().includes('/outputs') && reads++);
  let after: object = { status: 'pending' };
  await stepIs(page, () => ({
    status: 'running',
    exit_code: undefined,
    finished_at: undefined,
    cause: undefined,
    after,
  }));
  await page.goto(`${P4518}?step=${UNIT}`);
  const said = page.locator('.panel .ti .s');
  await expect(said).toContainText('Running');
  after = { ...passed, status: 'running', until, log_from: 5 };
  await expect(page.locator('.app, body').getByText('live', { exact: true }).first()).toBeVisible();
  const before = reads;
  await page.clock.runFor(120_000);
  expect(reads, 'the page lives on events').toBe(before);
  await page.request.post(`/__fixture/after?step=${UNIT}`);
  await expect(said).toContainText(/Commands passed · after:\srunning, until \d\d:\d\d at most/);
  await expect(page.locator(`#tree-s${UNIT}`)).toContainText('after: running');
  expect(reads).toBe(before + 1);
  if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/after-running.png` });
});
