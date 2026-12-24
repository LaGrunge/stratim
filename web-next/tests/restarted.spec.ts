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

// The page of a restart from what failed: what it says of the steps that passed before.
import { expect, test, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
const PASSED = 4672;
const FAILED = 4674;
/** Of ten workflows, one of which ran again. */
const TEN = 4676;

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/restarts');
});

const fold = (page: Page) => page.getByTestId('credit-fold');

for (const [on, size] of [
  ['a desktop', undefined],
  ['a phone of 360 px', { width: 360, height: 780 }],
  ['a phone of 390 px', { width: 390, height: 844 }],
] as const)
  test.describe(`on ${on}`, () => {
    test.beforeEach(async ({ page }) => {
      if (size) await page.setViewportSize(size);
    });
    /** Nothing is wider than the window. */
    const fits = async (page: Page) =>
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

    test('the head tells from which step it went on and what passed before', async ({ page }) => {
      await page.goto(REPO + PASSED);
      await expect(page.getByTestId('restart-text')).toHaveText(
        'This run goes on from mtr, 10 steps not run again (#4669)',
      );
      await fits(page);
    });

    test('the counts tell apart what ran here and what passed before', async ({ page }) => {
      await page.goto(REPO + PASSED);
      const bar = page.getByTestId('step-bar');
      await expect(bar).toContainText(/^5passed/);
      await expect(page.getByTestId('ended-before')).toHaveText('10 passed in #4669');
      await expect(bar).toContainText('5 steps ran here');
      await expect(page.getByText('5 of 5 passed here · 10 passed in #4669')).toBeVisible();
      await fits(page);
    });

    test('the tree has them in one row, each a link to where it ran', async ({ page }) => {
      await page.goto(REPO + PASSED);
      await page.locator('.wf .row').first().click();
      if (size) await page.getByRole('button', { name: /^Steps/ }).click();
      await expect(fold(page)).toHaveText('10 passed in #4669');
      await expect(fold(page)).toHaveAttribute('aria-expanded', 'false');
      const build = page.getByRole('treeitem', { name: /^build/ });
      await expect(build).toHaveCount(0);
      await fold(page).click();
      await expect(page.locator('a[role=treeitem]')).toHaveCount(10);
      await fits(page);
      await build.click();
      await expect(page).toHaveURL(/\/4669\?.*step=\d+/);
      // the sheet does not stay over the page it leads to
      await expect(page.locator('dialog[open]')).toHaveCount(0);
      await expect(page.getByTestId('log-note')).toContainText(/\d lines/);
    });

    test('the workflows that were not run again are one row, a way to their run', async ({ page }) => {
      await page.goto(REPO + TEN);
      await expect(page.getByRole('heading', { name: /^Workflows/ })).toContainText('Workflows 1 of 10');
      const row = page.getByTestId('taken-over');
      await expect(row).toHaveText('9 workflows passed in #4675 · not run again');
      await expect(page.locator('.wf .row')).toHaveCount(2);
      await fits(page);
      await row.click();
      await expect(page).toHaveURL(/\/4675$/);
      await expect(page.getByRole('heading', { name: /^Workflows/ })).not.toContainText(' of ');
    });

    test('the count of the steps before opens them in the tree', async ({ page }) => {
      await page.goto(REPO + TEN);
      const chip = page.getByTestId('ended-before');
      await expect(chip).toHaveText('10 passed in #4675');
      if (size) expect((await chip.boundingBox())!.height).toBeGreaterThanOrEqual(44);
      await chip.click();
      await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
      await expect(page.locator('a[role=treeitem]').first()).toBeInViewport();
      await expect(page.locator('dialog[open]')).toHaveCount(size ? 1 : 0);
    });

    test('the number in the head leads to that run', async ({ page }) => {
      await page.goto(REPO + TEN);
      await page.getByTestId('restart-text').getByRole('link', { name: '#4675' }).click();
      await expect(page).toHaveURL(/\/4675$/);
    });

    test('the tests are told as those of this run, where others were not run again', async ({ page }) => {
      await page.goto(REPO + TEN);
      await expect(page.getByTestId('tests-entry')).toContainText(/^Tests [\d\s]+ here/);
      await page.goto(REPO + '4675');
      await expect(page.getByTestId('tests-entry')).toBeVisible();
      await expect(page.getByTestId('tests-entry')).not.toContainText('here');
    });

    if (size)
      test('the cause of a failure begins in the upper half', async ({ page }) => {
        await page.goto(REPO + FAILED);
        await expect(page.getByTestId('restart-text')).toBeVisible();
        await expect(page.getByTestId('tests-entry')).toBeVisible();
        const card = (await page.getByTestId('first-cause').boundingBox())!;
        expect(card.y).toBeLessThan(size.height / 2);
        const tests = (await page.getByTestId('tests-entry').boundingBox())!;
        expect(tests.y).toBeGreaterThanOrEqual(card.y + card.height);
        await fits(page);
      });
  });

test('several workflows that went on are told at a press, and a long line in full', async ({ page }) => {
  await page.route('**/api/v2/pipelines/**', async (r) => {
    const answer = await r.fetch();
    const p = await answer.json().catch(() => undefined);
    const [w] = p?.workflows ?? [];
    if (!w?.restart) return r.fulfill({ response: answer });
    p.workflows.push({ ...w, id: w.id + 1, name: 'arm', steps: [], restart: { text: 'from the start: why' } });
    return r.fulfill({ response: answer, json: p });
  });
  await page.goto(REPO + PASSED);
  const text = page.getByTestId('restart-text');
  await expect(text).toContainText('1 more');
  await expect(text).not.toContainText('from the start');
  await text.getByRole('button').click();
  await expect(text).toContainText('arm goes from the start: why');
  await expect(text.getByRole('button', { name: 'Less' })).toHaveAttribute('aria-expanded', 'true');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('the keys open a step where it ran; one whose run was deleted is no link', async ({ page }) => {
  await page.route('**/api/v2/pipelines/**', async (r) => {
    const answer = await r.fetch();
    const p = await answer.json().catch(() => undefined);
    const c = p?.workflows?.[0]?.restart?.credited;
    if (!c) return r.fulfill({ response: answer });
    delete c[0].pipeline_id;
    c[0].log_gone = true;
    return r.fulfill({ response: answer, json: p });
  });
  await page.goto(REPO + PASSED);
  await page.locator('.wf .row').first().click();
  await fold(page).click();
  await expect(page.locator('a[role=treeitem]')).toHaveCount(9);
  await expect(page.locator('[role=treeitem][title="#4669 was deleted"]')).toHaveCount(1);
  await page.getByPlaceholder('Filter steps by name').fill('cmapi-test');
  await page.keyboard.press('Escape');
  const tree = page.getByTestId('tree-scroll');
  await tree.focus();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/4669\?.*step=/);
  // the page of the other run may still ask
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('the number of a run that was deleted is a text', async ({ page }) => {
  await page.route('**/api/v2/pipelines/**', async (r) => {
    const answer = await r.fetch();
    const p = await answer.json().catch(() => undefined);
    const credited = p?.workflows?.[0]?.restart?.credited;
    if (!credited) return r.fulfill({ response: answer });
    for (const c of credited) Object.assign(c, { pipeline_id: undefined, log_gone: true });
    return r.fulfill({ response: answer, json: p });
  });
  await page.goto(REPO + PASSED);
  const text = page.getByTestId('restart-text');
  await expect(text).toContainText('(#4669)');
  await expect(text.getByRole('link')).toHaveCount(0);
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('Enter opens the link that has the focus, not the row of the cursor', async ({ page }) => {
  await page.goto(REPO + PASSED);
  await page.locator('.wf .row').first().click();
  await fold(page).click();
  const build = page.getByRole('treeitem', { name: /^build/ });
  const href = (await build.getAttribute('href'))!;
  await build.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(href);
});

test('the key of the row of the cursor closes the sheet too', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(REPO + PASSED);
  await page.getByTestId('ended-before').click();
  await page.getByPlaceholder('Filter steps by name').fill('cmapi-test');
  await expect(page.locator('a[role=treeitem]')).toHaveCount(1);
  await page.getByTestId('tree-scroll').focus();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/4669\?.*step=/);
  await expect(page.locator('dialog[open]')).toHaveCount(0);
});

test('a failure that the config ignores is not told as passed', async ({ page }) => {
  await page.route('**/api/v2/pipelines/**', async (r) => {
    const answer = await r.fetch();
    const p = await answer.json().catch(() => undefined);
    const c = p?.workflows?.[0]?.restart?.credited;
    if (!c) return r.fulfill({ response: answer });
    c[0].status = 'failure';
    return r.fulfill({ response: answer, json: p });
  });
  await page.goto(REPO + PASSED);
  await expect(page.getByTestId('ended-before')).toHaveText(['9 passed in #4669', '1 failed in #4669, ignored']);
  await expect(page.getByText('9 passed in #4669 · 1 failed in #4669, ignored')).toBeVisible();
  await page.locator('.wf .row').first().click();
  await expect(fold(page)).toHaveText('9 passed in #4669 · 1 failed in #4669, ignored');
  await fold(page).click();
  await expect(page.getByText('· failed, ignored')).toHaveCount(1);
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('a step that was skipped did not run here', async ({ page }) => {
  await page.route('**/api/v2/pipelines/**', async (r) => {
    const answer = await r.fetch();
    const p = await answer.json().catch(() => undefined);
    const steps = p?.workflows?.[0]?.steps;
    if (!steps || p.number !== FAILED) return r.fulfill({ response: answer });
    // after the one that failed nothing more ran
    for (const s of steps.slice(3)) s.status = 'skipped';
    return r.fulfill({ response: answer, json: p });
  });
  await page.goto(REPO + FAILED);
  await expect(page.getByTestId('step-bar')).toContainText('3 steps ran here');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});
