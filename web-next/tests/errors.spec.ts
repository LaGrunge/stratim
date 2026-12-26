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

// The errors of a pipeline itself, against the fixture server: #3999 did not
// run (no workflow, the server's error, a warning of its config); #4502 ran
// green with one warning.
import { test, expect, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const SECRET = 'secret "aws_access_key_id" is not allowed to be used with pipeline event "push"';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test('a pipeline that did not run tells its error, then its warnings', async ({ page }) => {
  await page.goto(REPO + '/p/3999');
  const block = page.getByTestId('pipeline-errors');
  await expect(block).toContainText('Did not run');
  await expect(block).toContainText('Pipeline error');
  await expect(block.locator('li').first()).toContainText('generic');
  await expect(block.locator('li').first()).toContainText(SECRET);
  // the warning below the error, where it is, with its docs
  const warn = block.locator('.wl');
  await expect(warn).toContainText('1 warning');
  await expect(warn).not.toContainText('it ran all the same');
  // nothing ran: no step bar nor counts, the block right under the header
  await expect(page.getByTestId('step-bar')).toHaveCount(0);
  await expect(page.getByText('0 steps in 0 workflows')).toHaveCount(0);
  await expect(warn).toContainText('deprecation');
  await expect(warn).toContainText('.woodpecker/package.yaml › steps.publish.secrets');
  await expect(warn.getByRole('link', { name: 'docs' })).toHaveAttribute('href', /^https:\/\/woodpecker-ci\.org\//);
  // its warnings are told in the block, not by a chip; no empty workflows card
  await expect(page.getByTestId('warnings-chip')).toHaveCount(0);
  await expect(page.locator('.sec.wf')).toHaveCount(0);
  // nothing failed to restart: all of it runs again, by the button or r
  const restart = page.getByTestId('restart');
  await expect(restart).toContainText('Restart');
  await expect(restart).not.toContainText('from failed');
  // r does the same: a full restart
  const post = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/restart'));
  await page.keyboard.press('r');
  expect((await post).postDataJSON()).toMatchObject({ failed_only: false });
});

test('a pipeline that ran with a warning has a chip that opens it', async ({ page }) => {
  await page.goto(REPO + '/p/4502');
  const chip = page.getByTestId('warnings-chip');
  await expect(chip).toHaveText('1 warning');
  await expect(chip).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByTestId('pipeline-warnings')).toHaveCount(0);
  await chip.click();
  await expect(chip).toHaveAttribute('aria-expanded', 'true');
  const warn = page.getByTestId('pipeline-warnings');
  await expect(warn).toContainText('it ran all the same');
  await expect(warn).toContainText('bad habit');
  await expect(warn).toContainText('"privileged" is not needed');
  await expect(warn).toContainText('build › steps.build');
  await chip.click();
  await expect(page.getByTestId('pipeline-warnings')).toHaveCount(0);
  // a pipeline without warnings has no chip
  await page.goto(REPO + '/p/4518');
  await page.getByTestId('first-cause').waitFor();
  await expect(page.getByTestId('warnings-chip')).toHaveCount(0);
});

test('the list tells the error of a pipeline that did not run as its cause line', async ({ page }) => {
  await page.goto('/pipelines?branch=feat/broken-config');
  const row = page.getByTestId('pipeline-3999');
  await expect(row.getByTestId('pipeline-error')).toContainText('did not run');
  await expect(row.getByTestId('pipeline-error')).toContainText(SECRET);
});

test('a pipeline that ran and failed tells its own errors beside its first cause, without "Did not run"', async ({
  page,
}) => {
  await page.goto(REPO + '/p/4509');
  const block = page.getByTestId('pipeline-errors');
  await expect(block).toContainText('Pipeline error');
  await expect(block).toContainText('could not start: no agent of platform linux/arm64');
  await expect(block).not.toContainText('Did not run');
  await expect(page.getByTestId('first-cause')).toBeVisible();
  await expect(page.getByTestId('step-bar')).toBeVisible();
});

/** Answers the summary of #3999 with n errors (20 told at most) and w warnings, as the server would. */
async function capped(page: Page, n: number, w: number) {
  await page.route('**/api/v2/pipelines/9001', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    const all = [
      ...Array.from({ length: n }, (_, i) => ({ type: 'compiler', message: `error ${i + 1}` })),
      ...Array.from({ length: w }, (_, i) => ({ type: 'linter', message: `warning ${i + 1}`, is_warning: true })),
    ];
    p.errors = all.slice(0, 20);
    p.errors_total = n;
    p.warnings = w;
    p.error = n ? 'error 1' : undefined;
    await route.fulfill({ response: res, json: p, headers: { ...res.headers(), etag: '' } });
  });
}

test('beyond 20, the block says how many errors and warnings it does not show', async ({ page }) => {
  await capped(page, 21, 1);
  await page.goto(REPO + '/p/3999');
  const block = page.getByTestId('pipeline-errors');
  await expect(block.locator('> ul > li')).toHaveCount(20);
  await expect(block).toContainText('1 more error not shown');
  await expect(block.locator('.wl')).toContainText('1 warning');
  await expect(block.getByTestId('warnings-hidden')).toHaveText('· showing 0 of 1');
});

test('25 warnings: the chip and the block count all of them, the block shows 20', async ({ page }) => {
  await capped(page, 0, 25);
  await page.goto(REPO + '/p/3999');
  const chip = page.getByTestId('warnings-chip');
  await expect(chip).toHaveText('25 warnings');
  await chip.click();
  const warn = page.getByTestId('pipeline-warnings');
  await expect(warn.locator('li')).toHaveCount(20);
  await expect(warn).toContainText('25 warnings');
  await expect(warn.getByTestId('warnings-hidden')).toHaveText('· showing 20 of 25');
});

/** Adds to the open pull requests one by me whose head is as given, first in its bucket. */
async function withPull(page: Page, head: Record<string, unknown>, workflows: unknown[]) {
  await page.route('**/api/v2/pulls?**', async (route) => {
    const res = await route.fetch();
    const list = await res.json();
    const me = list.items[0];
    const base = list.items.find((x: { head?: unknown }) => x.head)!.head;
    list.items.unshift({
      ...me,
      number: 3999,
      title: 'MCOL-5599 A config that does not run',
      bucket: 'fix_ci',
      attempt: 1,
      head: { ...base, id: 9001, number: 3999, status: 'error', failed_steps: [], steps_failed: 0, ...head },
      workflows,
    });
    list.counts.fix_ci += 1;
    list.counts.total += 1;
    await route.fulfill({ response: res, json: list, headers: { ...res.headers(), etag: '' } });
  });
}

test('Actions: a head its config stopped offers its error, and r restarts nothing', async ({ page }) => {
  await withPull(page, { error: SECRET }, []);
  let restarts = 0;
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().includes('/restart')) restarts++;
  });
  await page.goto('/');
  const row = page.getByTestId('pull-3999');
  await expect(row.getByTestId('open-error')).toHaveText('Open error');
  await expect(row.getByTestId('pull-error')).toContainText(SECRET);
  // the first row after the one to approve, by the keys
  await page.locator('[data-bucket="held"]').waitFor();
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await expect(page.locator('.pr.sel')).toHaveAttribute('data-testid', 'pull-3999');
  await page.keyboard.press('r');
  await page.waitForTimeout(500);
  expect(restarts).toBe(0);
});

test('Actions: a head in which no workflow ran, without an error, restarts all of it', async ({ page }) => {
  await withPull(page, {}, []);
  await page.goto('/');
  const row = page.getByTestId('pull-3999');
  await expect(row.getByTestId('restart-failed')).toHaveText(/^\s*Restart$/);
  // the first row after the one to approve, by the keys
  await page.locator('[data-bucket="held"]').waitFor();
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await expect(page.locator('.pr.sel')).toHaveAttribute('data-testid', 'pull-3999');
  const post = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/restart'));
  await page.keyboard.press('r');
  expect((await post).postDataJSON()).toMatchObject({ failed_only: false });
});

test('the errors of workflows are told beside a failed step, under its cause, and without one', async ({ page }) => {
  await page.request.post('/__fixture/workflow-errors');
  await page.goto(REPO + '/p/4509');
  const own = page.getByTestId('workflow-errors');
  await expect(own).toContainText('the agent was lost 3 times');
  const cause = page.getByTestId('cause-lines');
  expect((await own.boundingBox())!.y).toBeGreaterThan((await cause.boundingBox())!.y);

  await page.request.post('/__fixture/workflow-errors?steps=0');
  await page.goto(REPO + '/p/4502');
  const card = page.getByTestId('failed-without-step');
  await expect(card.getByRole('listitem').first()).toContainText('the agent was lost 3 times');
  await expect(card.getByRole('listitem').first()).toContainText(', ');
  await expect(own, 'told once').toHaveCount(0);
});
