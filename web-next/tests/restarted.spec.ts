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

// cspell:ignore mcol
// The page of a restart from what failed: the runs it goes on from, and what it says of the steps
// that passed before.
import { expect, test, type Page } from '@playwright/test';
import type { PipelineSummary, RestartTry, Workflow } from '../src/lib/api/types';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
/** From 4670, it runs; from 4669, it passed; the third of 4668, it failed for another cause. */
const RUNS = 4671;
const PASSED = 4672;
const FAILED = 4674;
/** Of ten workflows, one of which ran again. */
const TEN = 4676;

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/restarts');
});

const fold = (page: Page) => page.getByTestId('credit-fold');
/** The rows of the tree of the steps that ran before. */
const credited = (page: Page) => page.locator('[role=treeitem].was');

/** Changes the summaries of restarts that the server answers. */
async function told(page: Page, change: (p: PipelineSummary, w: Workflow) => void) {
  await page.route('**/api/v2/pipelines/**', async (r) => {
    const answer = await r.fetch();
    const p = await answer.json().catch(() => undefined);
    const w = p?.workflows?.[0];
    if (w?.restart) change(p, w);
    return r.fulfill(w?.restart ? { response: answer, json: p } : { response: answer });
  });
}
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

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
        'This run went on from mtr, 10 steps not run again (#4669) · saved ~46m · 3h 0m over 2 attempts',
      );
      await fits(page);
    });

    test('a file of a step that ran before tells of which run it is', async ({ page }) => {
      await page.goto(REPO + FAILED);
      await page.getByTestId('ended-before').click();
      await page.getByRole('treeitem', { name: /^build #/ }).click();
      await page.getByRole('tab', { name: /^Files/ }).click();
      await page
        .getByTestId('files-tab')

        .getByRole('button', { name: 'Open', exact: true })
        .click();
      await expect(page.locator('.txf-n')).toHaveText(/build-log › build\/ninja\.log\s·\s[\d.]+\sMB\s·\sfrom #4668$/);
      await fits(page);
      // no part of the head is past the edge
      expect(await page.locator('.txf-h').evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true);
      await expect(page.locator('.txf-n .sz').last()).toBeInViewport({ ratio: 1 });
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

    test('the tree has them in one row, and each opens its log here', async ({ page }) => {
      await page.goto(REPO + PASSED);
      await page.locator('.wf .row').first().click();
      if (size) await page.getByRole('button', { name: /^Steps/ }).click();
      await expect(fold(page)).toHaveText('10 passed in #4669');
      await expect(fold(page)).toHaveAttribute('aria-expanded', 'false');
      const build = page.getByRole('treeitem', { name: /^build #/ });
      await expect(build).toHaveCount(0);
      await fold(page).click();
      await expect(credited(page)).toHaveCount(10);
      await expect(build).toContainText('#4669');
      await fits(page);
      await build.click();
      await expect(page).toHaveURL(/\/4672\?.*step=\d+/);
      await expect(page.locator('dialog[open]')).toHaveCount(0);
      await expect(page.getByTestId('ran-in')).toContainText(/^From #4669, .* ago\. This step was not run again\./);
      await expect(page.getByTestId('log-note')).toContainText(/\d lines/);
      await fits(page);
      // its fold is open when one comes to it
      if (!size) {
        await page.reload();
        await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
        await expect(build).toBeInViewport();
      }
      await page.getByTestId('ran-in').getByRole('link', { name: 'Open #4669' }).click();
      await expect(page).toHaveURL(/\/4669\?.*step=/);
      await expect(page.getByTestId('ran-in')).toHaveCount(0);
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
      await expect(credited(page).first()).toBeInViewport();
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

test('several workflows that went on are told at a press, the one that failed first', async ({ page }) => {
  await told(page, (p, w) => {
    const restart = { text: 'from the start: why' };
    p.workflows.unshift({ ...w, id: w.id + 1, name: 'arm', status: 'success', steps: [], restart });
  });
  await page.goto(REPO + FAILED);
  const text = page.getByTestId('restart-text');
  await expect(text).toContainText('went on from mtr');
  await expect(text).toContainText('1 more');
  await expect(text).not.toContainText('from the start');
  await text.getByRole('button').click();
  await expect(text).toContainText('arm went from the start: why');
  await expect(text.getByRole('button', { name: 'Less' })).toHaveAttribute('aria-expanded', 'true');
});

test('of a run that was deleted it says so wherever its number is', async ({ page }) => {
  await told(page, (p, w) => {
    for (const c of w.restart!.credited!) Object.assign(c, { pipeline_id: undefined, log_gone: true });
    for (const r of p.reused!) r.pipeline_deleted = true;
    // as the server tells it: one that was deleted is none of the attempts
    p.restart = { ...p.restart!, tries: p.restart!.tries.slice(-1), tries_total: 1, earlier_deleted: true };
  });
  await page.goto(REPO + TEN);
  const text = page.getByTestId('restart-text');
  await expect(text).toContainText('(#4675 was deleted)');
  await expect(text.getByRole('link')).toHaveCount(0);
  await expect(page.getByTestId('restart-of')).toHaveText(/^Attempts\s*earlier deleted\s*#4676$/);
  await expect(page.getByTestId('restart-of').getByRole('link')).toHaveCount(1);
  await expect(page.getByTestId('files-entry')).toHaveCount(0);
  const row = page.getByTestId('taken-over');
  await expect(row).toHaveText('9 workflows passed in #4675, which was deleted · not run again');
  await expect(page.locator('a[data-testid=taken-over]')).toHaveCount(0);
  await page.locator('.wf .row').first().click();
  await fold(page).click();
  await expect(credited(page).first()).toContainText('#4675 was deleted');
  await expect(credited(page).locator('.of-mark')).toHaveCount(0);
  const asked: string[] = [];
  page.on('request', (r) => asked.push(r.url()));
  await page.getByRole('treeitem', { name: /^build #/ }).click();
  await expect(page.getByRole('tab', { name: /^Files/ })).toHaveCount(0);
  await expect(page.getByText('#4675 was deleted, and its logs with it.')).toBeVisible();
  await expect(page.getByTestId('ran-in')).toContainText('From #4675');
  // nothing of it is there to be read
  expect(asked.filter((u) => u.includes('/api/v2/steps/'))).toEqual([]);
  await expect(page.getByTestId('ran-in').getByRole('link')).toHaveCount(0);
  // nor by the address of a file
  await page.goto(`${page.url()}&tab=files&file=1:build-log/build/ninja.log`);
  await expect(page.getByText('#4675 was deleted, and its logs with it.')).toBeVisible();
  await expect(page.getByTestId('text-file')).toHaveCount(0);
  const step = new URL(page.url()).searchParams.get('step');
  expect(asked.filter((u) => u.includes(`/api/v2/steps/${step}/`))).toEqual([]);
});

test('a key opens a step that ran before, here', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(REPO + PASSED);
  await page.getByTestId('ended-before').click();
  await page.getByPlaceholder('Filter steps by name').fill('cmapi-test');
  await expect(credited(page)).toHaveCount(1);
  await page.getByTestId('tree-scroll').focus();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('ran-in')).toBeVisible();
  await expect(page.locator('dialog[open]')).toHaveCount(0);
});

test('the tree opened by the count goes to the step that is open the next time', async ({ page }) => {
  await page.goto(REPO + TEN);
  await page.getByTestId('ended-before').click();
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('.tfoot')).toContainText('1 of 10 workflows');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('first-cause')).toBeVisible();
  await page.getByTestId('tests-entry').click();
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'false');
  await expect(page.locator('[role=treeitem].sel')).toBeInViewport();
});

test('a failure that the config ignores is not told as passed', async ({ page }) => {
  await told(page, (_, w) => void (w.restart!.credited![0]!.status = 'failure'));
  await page.goto(REPO + PASSED);
  await expect(page.getByTestId('ended-before')).toHaveText(['9 passed in #4669', '1 failed in #4669, ignored']);
  await expect(page.getByText('9 passed in #4669 · 1 failed in #4669, ignored')).toBeVisible();
  await page.locator('.wf .row').first().click();
  await expect(fold(page)).toHaveText('9 passed in #4669 · 1 failed in #4669, ignored');
  await fold(page).click();
  await expect(page.getByText('· failed, ignored')).toHaveCount(1);
});

test('a step that was skipped did not run here', async ({ page }) => {
  // after the one that failed nothing more ran
  await told(page, (_, w) => w.steps.slice(3).forEach((s) => (s.status = 'skipped')));
  await page.goto(REPO + FAILED);
  await expect(page.getByTestId('step-bar')).toContainText('3 steps ran here');
});

test('which attempt it is, the runs before and the time, and whether it failed as before', async ({ page }) => {
  await page.goto(REPO + FAILED);
  const of = page.getByTestId('restart-of');
  await expect(of).toContainText(/^Attempt 3 of 3/);
  await expect(page.getByTestId('restart-text')).toContainText(/ · saved ~46m · \dh \d+m over 3 attempts$/);
  const runs = of.getByRole('group', { name: 'Attempts' }).getByRole('link');
  await expect(runs).toHaveText(['#4668', '#4673', '#4674']);
  await expect(runs.nth(2)).toHaveAttribute('aria-current', 'page');
  // what comes is told apart from what was
  await expect(page.getByTestId('plan-line')).toContainText('Next restart: from mtr · 10 steps are not run again');
  const verdict = page.getByTestId('cause-before');
  await expect(verdict).toHaveText('A different failure than in #4673');
  await expect(page.getByTestId('first-cause')).toContainText(/In #4673 it was: .*mcol-5512/);
  await runs.nth(1).click();
  await expect(page).toHaveURL(/4673$/);
  await expect(of).toContainText('Attempt 2');
  await expect(verdict).toHaveText('The same failure as in #4668');
  await of.getByRole('link', { name: '#4668' }).click();
  await expect(page).toHaveURL(/4668$/);
  await expect(page.getByTestId('first-cause')).toBeVisible();
  await expect(of).toHaveCount(0);
});

test('while it runs: how it failed last time', async ({ page }) => {
  await page.goto(REPO + RUNS);
  await expect(page.getByTestId('restart-text')).toContainText('This run goes on from mtr');
  await expect(page.getByTestId('running-now')).toContainText(/mtr.*last time failed: MTR: columnstore/s);
});

test('workflows that passed with other variables are told apart', async ({ page }) => {
  await page.goto(REPO + FAILED);
  await expect(page.getByTestId('taken-over')).toHaveText([
    / passed in #4668 · not run again$/,
    /ARCH=arm64 passed in #4668 with other variables: MTR_SUITE, SANITIZER \+1, not checked again$/,
  ]);
});

test('files of a run before tell of which, and a log that is gone tells so', async ({ page }) => {
  await page.goto(REPO + FAILED);
  await expect(page.getByTestId('files-entry')).toContainText('from #4668');
  await page.getByTestId('ended-before').click();
  await page.getByRole('treeitem', { name: /^build #/ }).click();
  await expect(page.locator('.panel .ti')).toContainText('Passed in #4668 · 40m');
  const files = page.getByRole('tab', { name: /^Files/ });
  await expect(files).toContainText('from #4668');
  await files.click();
  await expect(page.getByText('build-log').first()).toBeVisible();
  await page.getByRole('treeitem', { name: /^smoke #/ }).click();
  await expect(page.getByText('The log of #4668 was removed: logs are kept 30 days.')).toBeVisible();
  await expect(page.getByRole('group', { name: 'Lines' })).toHaveCount(0);
});

test('of many attempts the newest are told, and how many there were before', async ({ page }) => {
  await told(page, (p) => {
    const [first] = p.restart!.tries as [RestartTry];
    const tries = Array.from({ length: 9 }, (_, i) => ({ ...first, id: 9000 + i, number: 4600 + i }));
    p.restart = { ...p.restart!, tries: [...tries, p.restart!.tries.at(-1)!], tries_total: 12 };
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(REPO + FAILED);
  const of = page.getByTestId('restart-of');
  await expect(of).toContainText(/^Attempt 12 of 12\s*2 earlier/);
  await expect(of.getByRole('link')).toHaveCount(10);
  await expect(of.getByRole('link', { name: '#4674' })).toBeInViewport({ ratio: 0.9 });
  // the time of two of them is not known
  await expect(page.getByTestId('restart-text')).toContainText('saved ~46m');
  await expect(page.getByTestId('restart-text')).not.toContainText('over');
});

test('a workflow that did not pass in a run that was deleted leads nowhere', async ({ page }) => {
  await told(page, (p) => Object.assign(p.reused![0]!, { status: 'failure', pipeline_deleted: true }));
  await page.goto(REPO + FAILED);
  const row = page.getByTestId('reused-workflow');
  await expect(row).toContainText('in #4668, which was deleted');
  await expect(page.locator('a[data-testid=reused-workflow]')).toHaveCount(0);
});

test('the code of the brief is read before it is asked for', async ({ page }) => {
  const read = page.waitForRequest(/\/brief-[^/]*\.js$/);
  await page.goto(REPO + FAILED);
  await read;
});

test('the brief is copied within the press, though its code is still to come', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { asked: number; copied: string[] };
    Object.assign(w, { asked: 0, copied: [] });
    class Item {
      of: Record<string, Promise<Blob>>;
      constructor(of: Record<string, Promise<Blob>>) {
        this.of = of;
      }
    }
    Object.assign(window, { ClipboardItem: Item });
    const write = async ([item]: [Item]) => {
      w.asked++;
      w.copied.push(await (await item.of['text/plain']!).text());
    };
    const writeText = () => Promise.reject(new Error('not within the press'));
    Object.defineProperty(navigator, 'clipboard', { value: { write, writeText } });
  });
  let go = () => {};
  const held = new Promise<void>((r) => (go = r));
  await page.route(/\/brief-[^/]*\.js$/, async (r) => {
    await held;
    await r.continue();
  });
  await page.goto(REPO + FAILED);
  await page.getByTestId('first-cause').getByTestId('brief').click();
  const of = (what: 'asked' | 'copied') =>
    page.evaluate((k) => (window as unknown as Record<string, unknown>)[k], what);
  expect(await of('asked')).toBe(1);
  expect(await of('copied')).toEqual([]);
  go();
  await expect.poll(() => of('copied')).toEqual([expect.stringContaining('Restart of: ')]);
});

test('a phone has six lines of the log at the cause', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(REPO + FAILED);
  const lines = page.getByTestId('cause-lines');
  await expect(lines.locator('div')).toHaveCount(5);
  await expect(lines.locator('.hit')).toBeVisible();
  expect((await lines.boundingBox())!.height).toBeLessThanOrEqual(6 * 20 + 10);
});

test('the brief of the card and that of the log tell what a restart runs', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { copied: string[] };
    w.copied = [];
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: (t: string) => Promise.resolve(void w.copied.push(t)) },
    });
  });
  const copied = () => page.evaluate(() => (window as unknown as { copied: string[] }).copied);
  await page.goto(REPO + FAILED);
  await expect(page.getByTestId('plan-line')).toContainText('Next restart: from mtr');
  await page.getByTestId('first-cause').getByTestId('brief').click();
  await expect.poll(copied).toHaveLength(1);
  await page.getByTestId('open-log-at-cause').click();
  await page.getByRole('button', { name: /^Brief/ }).click();
  await expect.poll(copied).toHaveLength(2);
  for (const text of await copied()) {
    expect(text).toMatch(/Restart of: .*4668.*4673/);
    expect(text).toContain('## What a restart runs');
    expect(text).toMatch(/"plan_key": "plan-9674"/);
  }
});
