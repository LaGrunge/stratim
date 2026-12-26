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

// U3 against the fixture server: Actions (the home page) painted from the kept
// answer on a reload, the matrix of a pull request with 30 attempts, Main's
// strips, and the keyboard between them and the pipeline page.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { LONG_NAME, textRight } from './text';
import { markAt } from './budget';
import type { PullDetail } from '../src/lib/api/types';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';

/** The API requests started before a mark. */
async function apiBefore(page: Page, at: number): Promise<string[]> {
  return page.evaluate(
    (t) =>
      performance
        .getEntriesByType('resource')
        .filter((e) => e.name.includes('/api/') && e.startTime < t)
        .map((e) => new URL(e.name).pathname + new URL(e.name).search),
    at,
  );
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.describe('Actions', () => {
  // how fast is a budget (budgets.spec.ts)
  test('a reload paints from the kept answer: no request before content', async ({ page }) => {
    await page.goto('/');
    await markAt(page, 'actions:content');
    await expect(page.getByTestId('pull-3312')).toBeVisible();
    // what the page keeps is written once its answers are in
    await page.waitForFunction(
      () => Object.keys(sessionStorage).filter((k) => k.startsWith('stratim.snap.')).length >= 3,
    );
    for (let i = 0; i < 3; i++) {
      await page.reload();
      await markAt(page, 'actions:content');
      expect(await apiBefore(page, await markAt(page, 'actions:commit'))).toEqual([]);
    }
    await expect(page.getByTestId('pull-3312')).toBeVisible();
    // and the server is asked behind it
    await page.waitForFunction(() =>
      performance.getEntriesByType('resource').some((e) => e.name.includes('/api/v2/pulls')),
    );
  });

  test('a first visit: whoami, then the pull requests, what is to approve and the heads at once', async ({ page }) => {
    await page.goto('/');
    const commit = await markAt(page, 'actions:commit');
    const api = await apiBefore(page, commit);
    console.log('  requests:', api.join(', '));
    expect(api[0]).toBe('/api/v2/whoami');
    expect(api.slice(1).sort()).toEqual(['/api/v2/approvals', '/api/v2/heads', '/api/v2/pulls?author=LaGrunge']);
  });

  test('buckets in order, with the cause under a red row and the counts below', async ({ page }) => {
    await page.goto('/');
    const sections = page.locator('[data-bucket]');
    await expect(sections.first()).toHaveAttribute('data-bucket', 'held');
    expect(await sections.evaluateAll((s) => s.map((x) => x.getAttribute('data-bucket')))).toEqual([
      'held',
      'fix_ci',
      'rerun_ci',
      'running',
      'green',
    ]);
    await expect(page.getByTestId('pull-3312')).toContainText('rocky9-amd64 › unit-tests');
    await expect(page.getByTestId('pull-3312')).toContainText('try 2');
    await expect(page.getByTestId('actions-foot')).toContainText('10 open PRs');
    // the rail counts the moves and the red heads
    await expect(page.locator('.rail nav .n.mine')).toHaveText('4');
    await expect(page.locator('.rail nav .n.alert')).toHaveText('1');
    await expect(page.getByTestId('side-heads')).toContainText('red once, #4517');
  });

  test('j/k move, Enter opens the pull request, c opens the cause', async ({ page }) => {
    await page.goto('/');
    await page.getByTestId('pull-3312').waitFor();
    await page.locator('[data-bucket="held"]').waitFor();
    // the first is the one to approve
    for (let i = 0; i < 3; i++) await page.keyboard.press('j');
    await expect(page.locator('.pr.sel')).toHaveAttribute('data-testid', 'pull-3312');
    await page.keyboard.press('c');
    await expect(page).toHaveURL(new RegExp(`${REPO}/p/4518\\?step=\\d+`));
    await page.goto('/');
    await page.getByTestId('pull-3312').waitFor();
    await page.locator('[data-bucket="held"]').waitFor();
    // the first is the one to approve
    for (let i = 0; i < 3; i++) await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`${REPO}/pull/3312$`));
    await expect(page.getByTestId('matrix')).toBeVisible();
  });

  test('j and Enter are the list’s after a click on the rail', async ({ page }) => {
    await page.goto('/main');
    await page.getByTestId('heads').waitFor();
    await page.locator('.rail nav a', { hasText: 'Actions' }).click();
    await page.getByTestId('pull-3312').waitFor();
    await page.locator('[data-bucket="held"]').waitFor();
    for (let i = 0; i < 2; i++) await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/pull\/\d+$/);
    await page.locator('.rail nav a', { hasText: 'Main' }).click();
    await page.getByTestId('heads').waitFor();
    await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/p\/\d+$/);
  });

  test('the bar of the buckets keeps its height after a visit to Pull requests and Pipelines', async ({ page }) => {
    for (const screen of ['Pull requests', 'Pipelines']) {
      await page.goto('/');
      const bar = page.getByTestId('actions-foot').locator('.fb i');
      const heights = () => bar.evaluateAll((l) => l.map((i) => i.getBoundingClientRect().height));
      await bar.first().waitFor();
      const before = await heights();
      expect(Math.min(...before)).toBe(8);
      await page.locator('.rail nav a', { hasText: screen }).click();
      await page.locator('.filter-bar').waitFor();
      await page.locator('.rail nav a', { hasText: 'Actions' }).click();
      await bar.first().waitFor();
      expect(await heights()).toEqual(before);
    }
  });

  test('an open menu of the rail keeps the arrows from the list, on Actions and Main', async ({ page }) => {
    for (const [at, row] of [
      ['/', '.pr'],
      ['/main', '.hr'],
    ] as const) {
      await page.goto(at);
      await page.locator(row).first().waitFor();
      for (const title of ['Repositories in scope', 'Theme']) {
        const button = page.locator(`.rail .bot button[title="${title}"]`);
        await button.click();
        await expect(button).toHaveAttribute('aria-expanded', 'true');
        await page.locator('.rail .bot .pop').waitFor();
        await page.keyboard.press('ArrowDown');
        // inside it too
        await page.keyboard.press('Tab');
        await page.keyboard.press('ArrowDown');
        await expect(page.locator(row + '.sel')).toHaveCount(0);
        await page.keyboard.press('Escape');
      }
      await page.keyboard.press('ArrowDown');
      await expect(page.locator(row + '.sel')).toHaveCount(1);
    }
  });

  test('r restarts the row under the cursor: a stopped run whole', async ({ page }) => {
    await page.goto('/');
    await page.getByTestId('pull-3301').waitFor();
    await page.locator('[data-bucket="held"]').waitFor();
    // #3301 is the fourth row: one is to approve, Fix CI has two
    for (let i = 0; i < 4; i++) await page.keyboard.press('j');
    await expect(page.locator('.pr.sel')).toHaveAttribute('data-testid', 'pull-3301');
    const post = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/restart'));
    await page.keyboard.press('r');
    const req = await post;
    expect(req.headers()['idempotency-key']).toBeTruthy();
    // #3301 was stopped, not failed: all of it runs again
    expect(req.postDataJSON()).toMatchObject({ failed_only: false });
    await expect(page.getByTestId('pull-3301').getByTestId('restarted')).toBeVisible();
  });
});

test.describe('Actions while the server reads the pull requests', () => {
  test('says so, asks again, then lists them', async ({ page }) => {
    let first = true;
    await page.route('**/api/v2/pulls?*', async (r) => {
      if (!first) return r.fallback();
      await r.fulfill({
        json: {
          items: [],
          counts: { fix_ci: 0, rerun_ci: 0, approve: 0, running: 0, green: 0, total: 0 },
          errors: [{ repo: 'mariadb-corporation/mariadb-columnstore-engine', code: 'warming' }],
          event_id: 1,
        },
      });
    });
    await page.goto('/');
    await expect(page.getByTestId('pulls-warming')).toContainText('mariadb-columnstore-engine');
    // only once seen: a second is less than a busy machine may take to look
    first = false;
    await expect(page.getByTestId('pull-3312')).toBeVisible({ timeout: 5_000 });
    await expect(page.getByTestId('pulls-warming')).toHaveCount(0);
  });

  test('lists them as last read when the forge has not answered for a while', async ({ page }) => {
    await page.route('**/api/v2/pulls?*', async (r) => {
      const res = await r.fetch();
      const json = await res.json();
      json.errors = [{ repo: 'mariadb-corporation/mariadb-columnstore-engine', code: 'stale' }];
      await r.fulfill({ response: res, json });
    });
    await page.goto('/');
    await expect(page.getByTestId('pulls-stale')).toContainText('mariadb-columnstore-engine');
    await expect(page.getByTestId('pull-3312')).toBeVisible();
    await expect(page.getByTestId('pulls-warming')).toHaveCount(0);
  });
});

test.describe('Actions without a login', () => {
  test('asks for no pull requests and says the login is not known', async ({ page }) => {
    await page.route('**/api/v2/whoami', (r) => r.fulfill({ json: { user: { id: 1 } } }));
    const pulls: string[] = [];
    page.on('request', (r) => {
      if (r.url().includes('/api/v2/pulls')) pulls.push(r.url());
    });
    await page.goto('/');
    await expect(page.getByTestId('actions-no-login')).toBeVisible();
    await expect(page.getByTestId('pull-3312')).toHaveCount(0);
    expect(pulls, 'an empty author would be every author').toEqual([]);
  });
});

test.describe('pull request page', () => {
  test('the matrix of a pull request with 30 attempts', async ({ page }) => {
    await page.goto(`${REPO}/pull/3240`);
    const matrix = page.getByTestId('matrix');
    await expect(matrix).toBeVisible();
    // a column per attempt, besides the check and the verdict
    await expect(matrix.locator('thead th')).toHaveCount(30 + 2);
    await expect(matrix.locator('tbody tr')).toHaveCount(6);
    await expect(page.getByTestId('pipelines')).toContainText('18 older');
    // the verdict stays in view while the attempts scroll
    const verdict = matrix.locator('thead th.vd');
    await matrix.evaluate((m) => (m.scrollLeft = 0));
    await expect(verdict).toBeInViewport();
  });

  test('a check that still runs is told as failed when a step of it did', async ({ page }) => {
    await page.route('**/api/v2/pulls/*/*/3312*', async (route) => {
      const res = await route.fetch();
      const d = (await res.json()) as PullDetail;
      const head = d.commits.find((c) => c.is_head)!.attempts.at(-1)!;
      for (const cell of head.workflows) if (cell.failed_step) cell.status = 'running';
      await route.fulfill({ response: res, json: d });
    });
    await page.goto(`${REPO}/pull/3312`);
    const row = page.getByTestId('matrix').locator('tbody tr').filter({ hasText: 'rocky9-arm64' });
    await expect(row.locator('td.vd')).toHaveText('red since a91c0de, still runs');
    await expect(row.locator('td.vd')).toHaveClass(/t-fail/);
    await expect(row.locator('td:not(.vd)').last()).toHaveClass(/k-fail/);
  });

  test('a check that a restart did not run again keeps its verdict', async ({ page }) => {
    await page.route('**/api/v2/pulls/*/*/3312*', async (route) => {
      const res = await route.fetch();
      const d = (await res.json()) as PullDetail;
      const attempts = d.commits.find((c) => c.is_head)!.attempts;
      attempts.at(-1)!.workflows = attempts.at(-1)!.workflows.filter((w) => w.name !== 'ubuntu26.04-amd64');
      await route.fulfill({ response: res, json: d });
    });
    await page.goto(`${REPO}/pull/3312`);
    const row = page.getByTestId('matrix').locator('tbody tr').filter({ hasText: 'ubuntu26.04-amd64' });
    // the first attempt of the head failed it, and it is what the check came to
    await expect(row.locator('td:not(.vd)').last()).toHaveText('–');
    await expect(row.locator('td.vd')).toHaveClass(/t-fail/);
  });

  test('#3312: red since a commit, a flake, a killed check, the causes of the head', async ({ page }) => {
    await page.goto(`${REPO}/pull/3312`);
    const rows = page.getByTestId('matrix').locator('tbody tr');
    await expect(rows.filter({ hasText: 'rocky9-arm64' }).locator('td.vd')).toHaveText('red since a91c0de');
    await expect(rows.filter({ hasText: 'ubuntu26.04-amd64' }).locator('td.vd')).toHaveText('flake: passed on retry');
    await expect(rows.filter({ hasText: 'debian12-amd64' }).locator('td.vd')).toHaveText('killed on try 2 only');
    await expect(page.getByTestId('blocker')).toContainText('3 checks fail on the head 3f2a1c9, 2 attempts');
    await expect(page.getByTestId('why')).toContainText('same cause in 2 steps');
    // a cell opens its pipeline at its workflow
    await rows.filter({ hasText: 'rocky9-arm64' }).locator('td a').last().click();
    // the pipeline page turns ?workflow= into its failed step
    await expect(page).toHaveURL(new RegExp(`${REPO}/p/4518\\?(workflow|step)=\\d+`));
  });

  test('one run with four failed steps: no commit is blamed, and each failure is told', async ({ page }) => {
    const names = ['next-e2e-2', 'next-e2e-3', 'next-e2e-4', 'next-e2e-5'];
    const cause = (size: number) => ({
      kind: 'playwright',
      title: `menus.spec.ts:430 › on a phone › the menus and the config at ${size}: expect(received).toBe(expected)`,
      confidence: 'high',
      untrusted: true,
    });
    await page.route('**/api/v2/pulls/**/3312', async (r) => {
      const d = (await (await r.fetch()).json()) as PullDetail;
      const commit = d.commits.at(-1)!;
      const run = commit.attempts.at(-1)!;
      run.attempt = 1;
      run.pipeline.failed_steps = [
        ...names.map((name, i) => ({
          id: 900 + i,
          name,
          workflow: 'web',
          workflow_id: 1,
          status: 'failure',
          cause: cause(i % 2 ? 360 : 390),
        })),
        {
          id: 910,
          name: 'size',
          workflow: 'web',
          workflow_id: 1,
          status: 'failure',
          cause: { kind: 'exit', title: 'exit code 1: too large', confidence: 'low' },
        },
      ];
      run.workflows = [
        {
          name: 'web',
          pid: 1,
          status: 'failure',
          flaky: false,
          failed_step: { id: 900, name: names[0]!, cause_title: cause(390).title },
          failed_step_names: names,
        },
        { name: 'docs', pid: 2, status: 'success', flaky: false, duration_s: 6, failed_step: null },
      ];
      await r.fulfill({ json: { ...d, commits: [{ ...commit, attempts: [run] }], rows: ['web', 'docs'] } });
    });
    await page.goto(`${REPO}/pull/3312`);
    const web = page.getByTestId('matrix').locator('tbody tr').filter({ hasText: 'web' });
    await expect(web.locator('td.vd')).toHaveText('failed');
    await expect(web.getByRole('link')).toHaveAccessibleName(
      /next-e2e-2\s*, next-e2e-3, next-e2e-4, next-e2e-5 failed/,
    );
    await expect(web.getByText('+3')).toBeVisible();
    await expect(page.getByTestId('matrix')).not.toContainText('broke it');
    await expect(page.locator('.mx-legend')).toHaveCount(0);
    const why = page.getByTestId('why').locator('.cause');
    await expect(why).toHaveCount(3);
    await expect(why.first()).toContainText(
      'playwright menus.spec.ts:430 › on a phone › the menus and the config at 390',
    );
    await expect(why.first()).toContainText('same cause in 2 steps');
    await expect(why.last().locator('.a')).toHaveText('exit code 1: too large');
    // on a phone the verdict is in view, with nothing to scroll
    for (const width of [390, 360]) {
      await page.setViewportSize({ width, height: 900 });
      await expect
        .poll(() => page.getByTestId('matrix').evaluate((m) => m.scrollWidth - m.clientWidth), `at ${width}`)
        .toBeLessThanOrEqual(0);
    }
  });

  test('the pipeline page leads up to its pull request: the button and u', async ({ page }) => {
    await page.goto(`${REPO}/p/4518`);
    await expect(page.getByTestId('pull-link')).toHaveText(/Pull request #3312/);
    await page.getByTestId('first-cause').waitFor();
    await page.keyboard.press('u');
    await expect(page).toHaveURL(new RegExp(`${REPO}/pull/3312$`));
    await page.getByTestId('matrix').waitFor();
    await page.keyboard.press('p');
    await expect(page).toHaveURL(new RegExp(`${REPO}/p/4518$`));
  });
});

const right = (l: Locator) => l.evaluate((e) => e.getBoundingClientRect().right);
const left = (l: Locator) => l.evaluate((e) => e.getBoundingClientRect().left);
/** Has the first cron of the answer under another name. */
const longCron = (page: Page, name: string) =>
  page.route('**/api/v2/heads*', async (route) => {
    const answer = await route.fetch();
    const list = (await answer.json()) as { items: { kind: string; name: string }[] };
    list.items.find((h) => h.kind === 'cron')!.name = name;
    await route.fulfill({ response: answer, json: list });
  });

test('the filters of Pipelines stay on the page, and on one line where there is room', async ({ page }) => {
  const bar = page.locator('.filter-bar');
  const over = () => bar.evaluate((b) => b.scrollWidth - b.clientWidth);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto('/pipelines');
  await expect(bar.locator('.fb-seg')).toBeVisible();
  expect(await over()).toBe(0);
  for (const width of [1720, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/pipelines' + (width === 1920 ? '?branch=stable-23.10&author=LaGrunge' : ''));
    await expect(bar.locator('.fb-seg')).toBeVisible();
    expect(await over()).toBe(0);
    expect((await bar.boundingBox())!.height).toBeLessThan(60);
  }
});

test('Actions: the avatars are round, a long name of a cron keeps off its state', async ({ page }) => {
  for (const [width, name] of [1280, 1440].flatMap((w) =>
    ['pr-ubuntu26.04-11.8/nightly', LONG_NAME].map((n) => [w, n] as const),
  )) {
    await page.unroute('**/api/v2/heads*');
    await longCron(page, name);
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/');
    await page.locator('.side .lt .av').first().waitFor();
    await page.getByTestId('side-heads').getByText(name).waitFor();
    const sizes = await page.locator('.side .lt .av').evaluateAll((l) =>
      l.map((e) => {
        const { width, height } = e.getBoundingClientRect();
        return `${width}x${height}`;
      }),
    );
    expect(new Set(sizes)).toEqual(new Set(['20x20']));
    const row = page.getByTestId('side-heads').locator('.br', { hasText: name });
    // the name, and what is said after it
    const text = Math.max(await textRight(row.locator('.nm')), await right(row.locator('.nm .c')));
    expect(text).toBeLessThanOrEqual(await left(row.locator('.stt')));
  }
});

test.describe('Main', () => {
  test('a row per default branch and cron, the red one first with its cause', async ({ page }) => {
    // a cron that is due this very minute is told as next now
    await page.clock.setFixedTime(Date.now() - 2 * 60_000);
    await page.goto('/main');
    const rows = page.getByTestId('heads').locator('.hr');
    await expect(rows).toHaveCount(4);
    const red = rows.first();
    await expect(red).toContainText('stable-23.10');
    await expect(red).toContainText('Red once, #4517');
    await expect(red).toContainText('mcs7224_regr_avgx');
    // 30 runs, heights by duration, oldest left
    const bars = red.locator('.strip .sb');
    await expect(bars).toHaveCount(30);
    const heights = await bars.evaluateAll((b) => b.map((x) => (x as HTMLElement).getBoundingClientRect().height));
    expect(Math.max(...heights)).toBeLessThanOrEqual(40);
    expect(Math.min(...heights)).toBeGreaterThanOrEqual(12);
    await expect(rows.last()).toContainText('next in ');
  });

  for (const [width, name] of [1100, 1279, 1280, 1440, 1800, 1920].flatMap((w) =>
    ['pr-ubuntu26.04-11.8/nightly-with-every-suite', LONG_NAME].map((n) => [w, n] as const),
  ))
    test(`a row keeps to its card and a long name to its column, at ${width}: ${name}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await longCron(page, name);
      await page.goto('/main');
      const row = page.getByTestId('heads').locator('.hr', { hasText: name });
      await expect(row.locator('b', { hasText: name })).toBeVisible();
      expect(await right(row.locator('.nm .s > span:not(.tag)'))).toBeLessThanOrEqual(await left(row.locator('.st')));
      expect(await textRight(row.locator('b', { hasText: name }))).toBeLessThanOrEqual(await left(row.locator('.st')));
      const over = await page
        .locator('.mn .hr')
        .evaluateAll((rows) =>
          rows.map(
            (r) =>
              Math.max(...[...r.children].map((c) => c.getBoundingClientRect().right)) -
              r.getBoundingClientRect().right,
          ),
        );
      expect(Math.max(...over)).toBeLessThanOrEqual(0);
    });

  test('j brings a row under the fold into view', async ({ page }) => {
    await page.setViewportSize({ width: 1100, height: 400 });
    await page.goto('/main');
    const rows = page.getByTestId('heads').locator('.hr');
    await rows.first().waitFor();
    for (let i = 0; i < 4; i++) await page.keyboard.press('j');
    await expect(rows.last()).toHaveAttribute('aria-current', 'true');
    await expect(rows.last()).toBeInViewport({ ratio: 1 });
  });

  test('j and Enter open the newest run of a row', async ({ page }) => {
    await page.goto('/main');
    await page.getByTestId('heads').waitFor();
    await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`${REPO}/p/4522$`));
  });
});
