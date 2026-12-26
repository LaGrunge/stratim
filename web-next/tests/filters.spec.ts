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

// The filters of Pipelines by a part of a branch, and the repositories of
// the screens: those of the switcher in the rail, unless the address names one.
import { expect, test, type Page } from '@playwright/test';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const STR = 'LaGrunge/stratim';

test.beforeEach(({ request }) => request.post('/__fixture/reset'));

const rows = (page: Page) => page.locator('[data-testid^="pipeline-"]');
const only = (page: Page) => page.locator('.fb-only');
const takeOut = (page: Page, repo: string) => page.getByRole('button', { name: `Take out ${repo}`, exact: true });

async function pickBranch(page: Page, text: string) {
  await page.locator('[data-filter=branch]').click();
  await page.getByRole('textbox', { name: 'Branch' }).fill(text);
  await page.keyboard.press('Enter');
}

/** The pipelines asked for, by their query without the size of a page. */
function asked(page: Page) {
  const out: URLSearchParams[] = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname === '/api/v2/pipelines') out.push(u.searchParams);
  });
  return out;
}

test('a part of a branch finds the pull requests from it, on every page', async ({ page }) => {
  await page.goto('/pipelines');
  await rows(page).first().waitFor();
  const queries = asked(page);
  await pickBranch(page, 'MCP-Bran');
  await expect(page).toHaveURL(/\?branch_contains=MCP-Bran$/);
  await expect(page.locator('[data-filter=branch]')).toHaveText('Branch MCP-Bran');
  await expect(rows(page).first()).toContainText('fix/mcp-branches');
  for (const r of await rows(page).all()) await expect(r).toContainText('fix/mcp-branches');
  expect(queries.map((q) => q.get('branch_contains'))).toEqual(queries.map(() => 'MCP-Bran'));

  // pages: each asks with the same filter
  await pickBranch(page, 's');
  await expect(page).toHaveURL(/branch_contains=s$/);
  await rows(page).first().waitFor();
  const next = page.waitForRequest((r) => r.url().includes('cursor='));
  await page.getByTestId('list-scroll').hover();
  for (let i = 0; i < 12; i++) await page.mouse.wheel(0, 2000);
  expect(new URL((await next).url()).searchParams.get('branch_contains')).toBe('s');
});

test('a pipeline that comes by an event joins the branch it is of only', async ({ page }) => {
  const create = async () => {
    const res = await page.request.post('/__fixture/create?repo=' + STR);
    return ((await res.json()) as { number: number }).number;
  };
  // the fixture's new pipeline: find what it is of
  await page.goto('/pipelines?repo=' + STR);
  await rows(page).first().waitFor();
  const n = await create();
  await page.getByTestId(`pipeline-${n}`).waitFor();
  const list = await page.request.get(`/api/v2/pipelines?repo=${STR}&number=${n}`);
  const p = ((await list.json()) as { items: { trigger: string; branch: string; source_branch?: string }[] }).items[0]!;
  const pull = p.trigger.startsWith('pull_request');
  const of = (pull ? p.source_branch : p.branch)!;

  await page.goto(`/pipelines?branch_contains=${encodeURIComponent(of.slice(1).toUpperCase())}`);
  await rows(page).first().waitFor();
  const n2 = await create();
  await expect(page.getByTestId(`pipeline-${n2}`)).toBeVisible();

  await page.goto('/pipelines?branch_contains=no-such');
  await expect(page.locator('.pls .tail')).toHaveText('No pipelines of a branch with “no-such” in its name');
  const n3 = await create();
  // it is read, and left out
  await page.waitForResponse((r) => r.url().includes(`number=${n3}`));
  await expect(rows(page)).toHaveCount(0);
});

test('a link with a whole branch asks for it as before, and the button tells so', async ({ page }) => {
  const queries = asked(page);
  await page.goto('/pipelines?branch=stable-23.10');
  await rows(page).first().waitFor();
  expect(queries[0]!.get('branch')).toBe('stable-23.10');
  expect(queries[0]!.has('branch_contains')).toBe(false);
  await expect(page.locator('[data-filter=branch]')).toHaveText('Branch = stable-23.10');
  await pickBranch(page, 'stable');
  await expect(page).toHaveURL(/\/pipelines\?branch_contains=stable$/);
});

test('f goes to the first filter, which is the branch', async ({ page }) => {
  await page.goto('/pipelines');
  await rows(page).first().waitFor();
  await page.keyboard.press('f');
  await expect(page.locator('[data-filter=branch]')).toBeFocused();
  // Jump to a repository: its pipelines, with its tag
  await page.keyboard.press('Control+k');
  await page.getByRole('dialog').locator('input').fill('lagrunge/str');
  await page.keyboard.press('Enter');
  await expect(only(page)).toHaveText('Only stratim');
});

for (const path of ['/pipelines', '/pulls', '/stats']) {
  test(`${path}: no menu of repositories; one of the address is a tag that can be taken out`, async ({ page }) => {
    await page.goto(path);
    await page.locator('h1').waitFor();
    await expect(page.locator('[data-filter=repo]')).toHaveCount(0);
    await expect(only(page)).toHaveCount(0);
    // another one is chosen in the rail: the tag tells what is shown
    await page.evaluate((r) => localStorage.setItem('stratim.scope', r), STR);
    await page.goto(`${path}?repo=${COL}`);
    await expect(only(page)).toHaveText('Only mariadb-columnstore-engine');
    await expect(page.locator('button.scope')).toContainText('str');
    await takeOut(page, COL).click();
    await expect(page).toHaveURL(new RegExp(path + '$'));
    await expect(only(page)).toHaveCount(0);
    // the focus is on the filter beside, not lost with the tag
    const beside = { '/pipelines': 'branch', '/pulls': 'waits for', '/stats': 'last' }[path];
    await expect(page.locator(`[data-filter="${beside}"]`)).toBeFocused();
  });

  test(`${path}: a choice in the rail changes what is shown at once, in place of the address`, async ({ page }) => {
    await page.goto(`${path}?repo=${COL}`);
    await expect(only(page)).toBeVisible();
    const of = page.waitForRequest((r) => {
      const u = new URL(r.url());
      return u.pathname === '/api/v2' + path && u.searchParams.getAll('repo').join() === STR;
    });
    await page.locator('button.scope').click();
    await page
      .getByRole('dialog', { name: 'Repositories in scope' })
      .getByRole('menuitemcheckbox', { name: STR })
      .click();
    await of;
    await expect(page).toHaveURL(new RegExp(path + '$'));
    await expect(only(page)).toHaveCount(0);
    if (path === '/pipelines') await expect(page.getByTestId('pipeline-4518')).toHaveCount(0);
    if (path === '/pulls') await expect(page.locator('[data-count=all], .tabs .c').first()).toHaveText('2');
    if (path === '/stats') await expect(page.locator('[data-measure=verdict] .ml')).toHaveCount(1);
  });
}

test('an empty list of a repository of the address goes back to those in scope', async ({ page }) => {
  const back = page.getByRole('button', { name: 'Show the repositories in scope' });
  await page.goto(`/pipelines?repo=${STR}&branch_contains=no-such`);
  await back.click();
  await expect(page).toHaveURL(/\/pipelines\?branch_contains=no-such$/);
  await expect(back).toHaveCount(0);
  await expect(page.locator('[data-filter=branch]')).toBeFocused();

  await page.goto(`/pulls?repo=${STR}&q=no-such`);
  await back.click();
  await expect(page).toHaveURL(/\/pulls\?q=no-such$/);

  await page.request.post('/__fixture/stats?mode=empty');
  await page.goto(`/stats?repo=${STR}`);
  await expect(page.getByTestId('stats-empty')).toBeVisible();
  // the link goes to the pipelines of the same repository
  await expect(page.getByRole('link', { name: 'Open Pipelines' })).toHaveAttribute('href', /\/pipelines\?repo=/);
  await back.click();
  await expect(page).toHaveURL(/\/stats$/);
});

test('Stats: another choice in the rail closes the row that was open', async ({ page }) => {
  for (const repo of ['', `&repo=${COL}`]) {
    await page.evaluate(() => localStorage.removeItem('stratim.scope')).catch(() => undefined);
    await page.goto('/stats?by=event&open=push' + repo);
    await expect(page.locator('[data-row=push]')).toHaveAttribute('aria-pressed', 'true');
    // a load of the page is no other choice
    await expect(page).toHaveURL(/open=push/);
    await page.locator('button.scope').click();
    await page
      .getByRole('dialog', { name: 'Repositories in scope' })
      .getByRole('menuitemcheckbox', { name: STR })
      .click();
    await expect(page).toHaveURL(/\/stats\?by=event$/);
  }
});

test('more than three repositories of an address are one tag', async ({ page }) => {
  await page.goto(`/pipelines?repo=${STR},${COL}`);
  await expect(only(page).getByRole('button')).toHaveText(['Only stratim', 'and mariadb-columnstore-engine']);
  await takeOut(page, STR).click();
  await expect(only(page)).toHaveText('Only mariadb-columnstore-engine');
  await expect(takeOut(page, COL)).toBeFocused();
  await page.goto(`/pipelines?repo=${STR},${COL},a/b,c/d`);
  await expect(only(page)).toHaveText('Only 4 repositories');
  // two of them are not there: the page says so, and goes back
  await expect(page.locator('.pls').getByRole('alert')).toContainText('could not be read');
  await page.getByRole('button', { name: 'Show the repositories in scope' }).click();
  await expect(rows(page).first()).toBeVisible();
});

test('Jump to finds any repository of the user, read once it is opened', async ({ page }) => {
  await page.request.post('/__fixture/many-repos');
  await page.goto('/pipelines');
  await page.evaluate((r) => localStorage.setItem('stratim.scope', r), COL);
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes('/api/v2/repos?limit=') && asked.push(r.url()));
  await page.goto('/pipelines');
  await rows(page).first().waitFor();
  expect(asked).toHaveLength(0);
  await page.keyboard.press('Control+k');
  const jump = page.getByRole('dialog', { name: 'Jump to' });
  await expect(jump).toContainText('more repositories');
  // those in scope come first, then the others; the keys bring a row into view
  await expect(jump.locator('[role=option]:has-text("/")').first()).toContainText(COL);
  for (let i = 0; i < 30; i++) await page.keyboard.press('ArrowDown');
  await expect(jump.locator('[aria-selected=true]')).toBeInViewport();
  await jump.locator('input').fill('tool-19');
  await expect(jump.getByRole('option').first()).toContainText('acme/tool-190');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/repo=acme(\/|%2F)tool-190/);
  expect(asked).toHaveLength(1);
});

test('the address that is shown follows the filters, back and forward', async ({ page }) => {
  const shown = page.locator('.fb-url');
  const same = async () => {
    const { pathname, search } = new URL(page.url());
    await expect(shown.locator('.u')).toHaveText(pathname + search);
    await expect(shown).toHaveAttribute('title', pathname + search);
  };
  await page.goto('/pipelines?status=failure');
  await same();
  await page.goto('/pulls?state=failing');
  await same();
  await page.locator('[data-tab=all]').click();
  await expect(page).toHaveURL(/pulls$/);
  await same();
  await page.goBack();
  await expect(page).toHaveURL(/failing/);
  await same();
  await page.goForward();
  await expect(page).toHaveURL(/pulls$/);
  await same();
});
