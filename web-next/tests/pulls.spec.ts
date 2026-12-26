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

// Pull requests against the fixture server: the tabs, the search and the menus
// with their state in the URL, the keyboard, a row opened into its details,
// live updates, and what the page says when there is nothing to list.
import { test, expect, type Page } from '@playwright/test';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const REPO = '/r/' + COL;

const rows = (page: Page) => page.locator('.pulls .it');
const tab = (page: Page, name: string) => page.locator(`[data-tab="${name}"]`);
const count = (page: Page, name: string) => tab(page, name).locator('.c');
const search = (page: Page) => page.getByLabel('Search the open pull requests');

async function open(page: Page, at = '/pulls') {
  await page.goto(at);
  await rows(page).first().waitFor();
}

/** Answers the list with what fn makes of the fixtures' answer. */
async function answer(page: Page, fn: (list: { items: unknown[]; errors?: unknown[] }) => void) {
  await page.route(/\/api\/v2\/pulls(\?|$)/, async (r) => {
    const response = await r.fetch();
    const json = await response.json();
    fn(json);
    await r.fulfill({ response, json });
  });
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

// a list asked for as the test ends is answered to nobody
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

test('lists everybody’s, in the server’s order, with the counts of the states', async ({ page }) => {
  const lists: string[] = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname === '/api/v2/pulls') lists.push(u.search);
  });
  await open(page);
  await expect(page.locator('.phd p')).toContainText('10 open');
  await expect(page.locator('.phd p')).toContainText('in 2 repositories');
  const api = (await (await page.request.get('/api/v2/pulls')).json()) as { items: { number: number }[] };
  const ids = await rows(page).evaluateAll((r) => r.map((x) => x.getAttribute('data-testid')));
  expect(ids).toEqual(api.items.map((p) => 'pull-' + p.number));
  const counts = await page.locator('.tabs [data-tab] .c').allTextContents();
  expect(Number(counts[0])).toBe(10);
  expect(counts.slice(1).reduce((n, c) => n + Number(c), 0)).toBe(10);
  // the rail counts them, and the user's moves among them with what is to approve
  await expect(page.locator('.rail nav a.on')).toContainText('Pull requests10');
  await expect(page.locator('.rail nav .n.mine')).toHaveText('5');
  await page.waitForTimeout(300);
  expect(lists).toEqual(['']);
});

test('the rail tells how many are open on another page without asking for the list', async ({ page }) => {
  const lists: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/api/v2/pulls')) lists.push(new URL(r.url()).search);
  });
  await page.goto('/main');
  await expect(page.locator('.rail nav a', { hasText: 'Pull requests' }).locator('.n')).toHaveText('10');
  expect(lists).toEqual(['?person=LaGrunge']);
});

test('a tab, a menu and the search filter the list; the URL has them all, and back undoes them', async ({ page }) => {
  await page.request.post('/__fixture/pulls?crowd=20');
  await open(page);
  await tab(page, 'failing').click();
  await expect(page).toHaveURL(/\/pulls\?state=failing$/);
  const failing = Number(await count(page, 'failing').textContent());
  await expect(rows(page)).toHaveCount(failing);
  await expect(rows(page).locator('.rw > .g-fail')).toHaveCount(failing);

  await page.locator('[data-filter="author"]').click();
  const menu = page.getByRole('menu', { name: 'Author' });
  await expect(menu.getByRole('menuitemradio', { name: /^anyone/ })).toHaveAttribute('aria-checked', 'true');
  const denis = menu.getByRole('menuitemradio', { name: /denis/ });
  const his = (await denis.locator('.c').textContent())!;
  await denis.click();
  await expect(menu).toHaveCount(0);
  await expect(page).toHaveURL(/state=failing&author=denis$|author=denis&state=failing$/);
  // the counts are of the menu's author
  await expect(count(page, 'all')).toHaveText(his);
  for (const who of await rows(page).locator('.au .nm').allTextContents()) expect(who).toBe('denis');

  await tab(page, 'all').click();
  await search(page).fill('did not run');
  await expect(page).toHaveURL(/q=did\+not\+run/);
  // his only one that did not run
  await expect(rows(page)).toHaveCount(1);
  await expect(count(page, 'all')).toHaveText('1');
  await expect(rows(page).first()).toContainText('Did not run');

  // typing is one step of the history with what was before it
  await page.goBack();
  await expect(search(page)).toHaveValue('');
  await expect(page).toHaveURL(/state=failing/);
  await page.goBack();
  await page.goBack();
  await expect(page).toHaveURL(/\/pulls$/);
  await expect(count(page, 'all')).toHaveText('30');
});

test('a link with filters opens as it was', async ({ page }) => {
  await open(page, `/pulls?repo=${COL}&state=failing&q=mcol-5512&sort=updated`);
  await expect(search(page)).toHaveValue('mcol-5512');
  await expect(rows(page)).toHaveCount(1);
  await expect(page.getByTestId('pull-3312')).toBeVisible();
  await expect(tab(page, 'failing')).toHaveAttribute('aria-checked', 'true');
  await expect(page.locator('.fb-only')).toHaveText('Only mariadb-columnstore-engine');
  await expect(page.locator('.cols .r')).toHaveText('Updated');
});

test('sorts by when they were opened, the newest first', async ({ page }) => {
  await open(page);
  await page.locator('[data-filter="sort"]').click();
  await page.getByRole('menuitemradio', { name: 'newest first' }).click();
  await expect(page).toHaveURL(/sort=opened/);
  await expect(rows(page).first()).toHaveAttribute('data-testid', 'pull-3318');
  await expect(page.locator('.cols .r')).toHaveText('Opened');
});

test('j/k move, e opens the details, Enter the pull request, c the cause', async ({ page }) => {
  await open(page);
  const sel = page.locator('.it.sel');
  await page.keyboard.press('j');
  const first = await sel.getAttribute('data-testid');
  await page.keyboard.press('j');
  await page.keyboard.press('k');
  await expect(sel).toHaveAttribute('data-testid', first!);
  // the row of the one with known causes
  while ((await sel.getAttribute('data-testid')) !== 'pull-3312') await page.keyboard.press('j');
  await page.keyboard.press('e');
  await expect(page.getByTestId('pull-details')).toBeVisible();
  await page.keyboard.press('e');
  await expect(page.getByTestId('pull-details')).toHaveCount(0);
  await page.keyboard.press('c');
  await expect(page).toHaveURL(new RegExp(`${REPO}/p/4518\\?step=\\d+`));
  await page.getByTestId('log').waitFor();
  await page.goBack();
  await rows(page).first().waitFor();
  await page.keyboard.press('j');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`/pull/${first!.replace('pull-', '')}$`));
});

test('f goes to the search; Esc there clears the filters; Enter on a button is the button’s', async ({ page }) => {
  await open(page, '/pulls?state=failing');
  await page.keyboard.press('f');
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('jek');
  await expect(search(page)).toHaveValue('jek');
  await expect(page.getByTestId('pulls-none')).toContainText('No open pull request matches');
  await page.keyboard.press('Escape');
  await expect(search(page)).not.toBeFocused();
  await expect(search(page)).toHaveValue('');
  await expect(page).toHaveURL(/\/pulls$/);
  // Esc closes an open menu only
  await tab(page, 'failing').click();
  await page.locator('[data-filter="into"]').focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('menu', { name: 'Into' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu', { name: 'Into' })).toHaveCount(0);
  await expect(page).toHaveURL(/state=failing/);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/\/pulls$/);
});

test('after a click elsewhere j and Enter are the list’s: on the rail, on a tab, on a menu', async ({ page }) => {
  const opened = async () => {
    await page.keyboard.press('j');
    const id = (await page.locator('.it.sel').getAttribute('data-testid'))!;
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/pull/${id.replace('pull-', '')}$`));
  };
  await page.goto('/main');
  await page.locator('.rail nav a', { hasText: 'Pull requests' }).click();
  await rows(page).first().waitFor();
  await opened();
  await open(page);
  await tab(page, 'failing').click();
  await expect(page).toHaveURL(/state=failing/);
  await opened();
  await open(page);
  await page.locator('[data-filter="into"]').focus();
  await opened();
});

test('j goes on from where its pull request was when that is gone; another tab starts over', async ({ page }) => {
  await page.clock.install();
  let gone = '';
  await answer(page, (l) => (l.items = l.items.filter((p) => String((p as { number: number }).number) !== gone)));
  await open(page);
  const ids = await rows(page).evaluateAll((r) => r.map((x) => x.getAttribute('data-testid')!));
  const sel = page.locator('.it.sel');
  for (let i = 0; i < 4; i++) await page.keyboard.press('j');
  await expect(sel).toHaveAttribute('data-testid', ids[3]!);
  gone = ids[3]!.replace('pull-', '');
  await page.clock.runFor(61_000);
  await expect(page.getByTestId(ids[3]!)).toHaveCount(0);
  await page.keyboard.press('j');
  await expect(sel).toHaveAttribute('data-testid', ids[4]!);
  await tab(page, 'running').click();
  await expect(sel).toHaveCount(0);
  await page.keyboard.press('j');
  await expect(rows(page).first()).toHaveAttribute('aria-current', 'true');
  // through another tab and back: from the top as well, not from where it was left
  await page.keyboard.press('j');
  await tab(page, 'all').click();
  await expect(rows(page)).toHaveCount(ids.length - 1);
  await tab(page, 'running').click();
  await expect(rows(page)).not.toHaveCount(ids.length - 1);
  await expect(sel).toHaveCount(0);
  await page.keyboard.press('j');
  await expect(rows(page).first()).toHaveAttribute('aria-current', 'true');
});

test('a merge is seen without its event within a minute, and at once on coming back; a hidden tab does not ask', async ({
  page,
}) => {
  await page.clock.install();
  // no events: only the clock has it read again
  await page.route('**/api/v2/events?*', (r) => r.abort());
  let merged = 0;
  let asked = 0;
  await answer(page, (l) => {
    asked++;
    l.items = l.items.filter((p) => (p as { number: number }).number !== merged);
  });
  await open(page);
  await expect(page.getByTestId('pull-3312')).toBeVisible();
  merged = 3312;
  await page.clock.runFor(61_000);
  await expect(page.getByTestId('pull-3312')).toHaveCount(0);
  const visibility = (state: string) =>
    page.evaluate((s) => {
      Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => s });
      document.dispatchEvent(new Event('visibilitychange'));
    }, state);
  await visibility('hidden');
  const before = asked;
  await page.clock.runFor(180_000);
  expect(asked).toBe(before);
  merged = 3315;
  await visibility('visible');
  await page.clock.runFor(1);
  await expect(page.getByTestId('pull-3315')).toHaveCount(0);
  expect(asked).toBe(before + 1);
  // back and forth, a merge right after a read: one read, a few seconds after the last
  merged = 3314;
  for (let i = 0; i < 5; i++) {
    await visibility('hidden');
    await page.clock.runFor(200);
    await visibility('visible');
    await page.clock.runFor(200);
  }
  expect(asked).toBe(before + 1);
  await page.clock.runFor(5000);
  await expect(page.getByTestId('pull-3314')).toHaveCount(0);
  expect(asked).toBe(before + 2);
});

test('a repository out of the scope is asked for by itself', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('stratim.scope', 'LaGrunge/stratim'));
  const lists: string[] = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname === '/api/v2/pulls') lists.push(u.searchParams.getAll('repo').join());
  });
  await open(page, `/pulls?repo=${COL}`);
  await expect(page.getByTestId('pull-3312')).toBeVisible();
  await expect(count(page, 'all')).toHaveText('8');
  expect(lists.sort()).toEqual(['LaGrunge/stratim', COL]);
  // the head tells of the scope
  await expect(page.locator('.phd p')).toContainText('2 open');
  await page.keyboard.press('Escape');
  await expect(rows(page)).toHaveCount(2);
});

test('a repository by its name in another case is listed, whatever is chosen', async ({ page }) => {
  for (const scope of ['', 'LaGrunge/stratim', COL]) {
    await page.goto('/main');
    await page.evaluate((s) => localStorage.setItem('stratim.scope', s), scope);
    await open(page, `/pulls?repo=${COL.toUpperCase()}`);
    await expect(count(page, 'all')).toHaveText('8');
    await expect(page.getByTestId('pull-3312')).toBeVisible();
    // the tag has its own name
    await expect(page.getByRole('button', { name: `Take out ${COL}`, exact: true })).toBeVisible();
  }
});

test('the keys are not the list’s while a menu is open', async ({ page }) => {
  await open(page);
  await page.keyboard.press('j');
  const at = (await page.locator('.it.sel').getAttribute('data-testid'))!;
  await page.locator('[data-filter="author"]').click();
  const menu = page.getByRole('menu', { name: 'Author' });
  await page.keyboard.press('ArrowDown');
  await expect(menu.getByRole('menuitemradio').first()).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(menu.getByRole('menuitemradio').nth(1)).toBeFocused();
  await expect(page.locator('.it.sel')).toHaveAttribute('data-testid', at);
  await page.keyboard.press('Escape');
  await page.keyboard.press('j');
  await expect(page.locator('.it.sel')).not.toHaveAttribute('data-testid', at);
});

test('details that cannot be read again say so and stay', async ({ page }) => {
  let down = false;
  await page.route(/\/api\/v2\/pulls\/.+\/3315$/, (r) =>
    down ? r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'it broke' } } }) : r.fallback(),
  );
  await open(page);
  await page.getByTestId('pull-3315').locator('.xp').click();
  const runs = page.getByTestId('pull-runs');
  await expect(runs.locator('.ln').first()).toBeVisible();
  down = true;
  // a step of it fails: its details are read again
  await expect(runs).toContainText('could not be read again', { timeout: 20_000 });
  await expect(runs.locator('.ln').first()).toBeVisible();
  down = false;
  await runs.getByRole('button', { name: 'Try again' }).click();
  await expect(runs).not.toContainText('could not be read');
});

test('a row opens into its causes, checks and runs, read once and only then', async ({ page }) => {
  const reads: string[] = [];
  page.on('request', (r) => {
    if (/\/api\/v2\/pulls\/.+\/\d+$/.test(r.url())) reads.push(r.url());
  });
  await open(page);
  await page.waitForTimeout(300);
  expect(reads).toEqual([]);
  const row = page.getByTestId('pull-3312');
  await row.getByRole('button', { name: 'Details of #3312' }).click();
  const d = row.getByTestId('pull-details');
  await expect(d).toContainText('Why it is red');
  await expect(d.getByTestId('pull-checks').locator('.ln')).toHaveCount(6);
  await expect(d.getByTestId('pull-checks')).toContainText('passed on retry');
  await expect(d.getByTestId('pull-runs').locator('.ln').first()).toContainText('#4518');
  expect(reads).toHaveLength(1);
  // one at a time
  const other = rows(page)
    .filter({ hasNot: page.getByTestId('pull-details') })
    .first();
  await other.locator('.xp').click();
  await expect(page.getByTestId('pull-details')).toHaveCount(1);
  await expect(row.getByTestId('pull-details')).toHaveCount(0);
  // the row itself opens the page of the pull request
  await row.locator('.tn').click();
  await expect(page).toHaveURL(new RegExp(`${REPO}/pull/3312$`));
});

test('the runs that cannot be read say so, and are asked for again', async ({ page }) => {
  let down = true;
  await page.route(/\/api\/v2\/pulls\/.+\/3312$/, (r) =>
    down ? r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'it broke' } } }) : r.fallback(),
  );
  await open(page);
  await page.getByTestId('pull-3312').locator('.xp').click();
  const runs = page.getByTestId('pull-runs');
  await expect(runs).toContainText('They could not be read. It broke.');
  await expect(page.getByTestId('pull-checks').locator('.ln')).toHaveCount(6);
  down = false;
  await runs.getByRole('button', { name: 'Try again' }).click();
  await expect(runs).toContainText('#4518');
});

test('follows the events: a step fails, its row says so', async ({ page }) => {
  await open(page);
  await expect(page.getByTestId('pull-3315')).toContainText('steps passed');
  await expect(page.getByTestId('pull-3315')).toContainText('1 failed already', { timeout: 15_000 });
});

test('more than 300 of a repository are counted as they are', async ({ page }) => {
  await page.request.post('/__fixture/pulls?crowd=292');
  await open(page);
  await expect(page.locator('.phd p')).toContainText('302 open');
  await expect(count(page, 'all')).toHaveText('302');
});

test.describe('200 pull requests', () => {
  test.beforeEach(async ({ page }) => {
    await page.request.post('/__fixture/pulls?crowd=190');
  });

  test('only the rows in view are drawn; the head stays; k at the top goes to the last', async ({ page }) => {
    await open(page);
    await expect(count(page, 'all')).toHaveText('200');
    expect(await rows(page).count()).toBeLessThan(40);
    await page.keyboard.press('k');
    await expect(page.locator('.it.sel')).toBeInViewport({ ratio: 1 });
    await expect(page.locator('.vr.last .it.sel')).toHaveCount(1);
    await expect(page.locator('.tabs')).toBeInViewport({ ratio: 1 });
    // details of the last row come into view whole
    await page.keyboard.press('e');
    await expect(page.locator('.xf')).toBeInViewport({ ratio: 1 });
    // another tab starts at its top
    await tab(page, 'passed').click();
    await expect.poll(() => page.getByTestId('pulls-scroll').evaluate((e) => e.scrollTop)).toBe(0);
  });

  test('a row reached with j is not under the head', async ({ page }) => {
    await open(page);
    for (let i = 0; i < 30; i++) await page.keyboard.press('j');
    for (let i = 0; i < 20; i++) await page.keyboard.press('k');
    const sel = (await page.locator('.it.sel').boundingBox())!;
    const head = (await page.locator('.thd').boundingBox())!;
    expect(sel.y).toBeGreaterThanOrEqual(head.y + head.height - 1.5);
  });
});

test.describe('nothing to list', () => {
  const none = (page: Page) => page.getByTestId('pulls-none');

  test('none is open', async ({ page }) => {
    await answer(page, (l) => (l.items = []));
    await page.goto('/pulls');
    await expect(none(page)).toContainText('No open pull requests');
    await expect(page.locator('.phd p')).toHaveText('none open');
    await none(page).getByRole('link', { name: 'Open pipelines' }).click();
    await expect(page).toHaveURL(/\/pipelines$/);
  });

  test('the server reads them for the first time: says so, asks again, then lists them', async ({ page }) => {
    let first = true;
    await answer(page, (l) => {
      if (first) Object.assign(l, { items: [], errors: [{ repo: COL, code: 'warming' }] });
    });
    await page.goto('/pulls');
    await expect(page.getByTestId('pulls-warming')).toContainText('mariadb-columnstore-engine');
    await expect(none(page)).toHaveCount(0);
    await expect(page.locator('.phd p')).toHaveText('');
    first = false;
    await expect(page.getByTestId('pull-3312')).toBeVisible();
    await expect(page.getByTestId('pulls-warming')).toHaveCount(0);
  });

  test('the forge does not answer: what is not listed and what is as last read', async ({ page }) => {
    await answer(page, (l) => {
      l.items = l.items.filter((p) => (p as { repo: string }).repo !== COL);
      l.errors = [
        { repo: COL, code: 'forge_unavailable' },
        { repo: 'LaGrunge/stratim', code: 'stale' },
        { repo: 'LaGrunge/fork', code: 'reviews_stale' },
      ];
    });
    await open(page);
    await expect(page.getByTestId('pulls-reviews-stale')).toContainText('The reviews of fork are as last read.');
    await expect(page.getByTestId('pulls-stale')).toContainText('stratim is as last read. GitHub has not answered');
    const down = page.getByTestId('pulls-down');
    await expect(down).toContainText('mariadb-columnstore-engine is not listed. The forge does not');
    await down.getByRole('link', { name: 'Its pull request runs' }).click();
    await expect(page).toHaveURL(
      new RegExp(`/pipelines\\?(repo=${COL}&event=pull_request|event=pull_request&repo=${COL})$`),
    );
  });

  test('a repository that is not read: no counts of it, and no claim that nothing matches', async ({ page }) => {
    let code = 'forge_unavailable';
    await answer(page, (l) => {
      l.items = l.items.filter((p) => (p as { repo: string }).repo !== COL);
      l.errors = [{ repo: COL, code }];
    });
    await page.goto(`/pulls?repo=${COL}`);
    await expect(none(page)).toContainText('No list to show yet');
    await expect(page.locator('.tabs .c')).toHaveCount(0);
    code = 'warming';
    await page.goto(`/pulls?repo=${COL}`);
    await page.reload();
    // no event tells that it is read now: asked again every 10 s
    await expect(page.getByTestId('pulls-loading')).toBeVisible({ timeout: 15_000 });
    await expect(page.locator('.tabs .c')).toHaveCount(0);
    // the other one is read
    await page.goto('/pulls?repo=LaGrunge/stratim');
    await expect(count(page, 'all')).toHaveText('2');
  });

  test('more repositories than the server takes: says that it is not all', async ({ page }) => {
    await answer(page, (l) => (l.errors = Array.from({ length: 18 }, (_, i) => ({ repo: 'o/r' + i, code: 'stale' }))));
    await open(page);
    await expect(page.getByTestId('pulls-most-repos')).toContainText('No more than 20 of your repositories');
    await expect(page.getByTestId('pulls-stale')).toContainText('The forge has not answered');
  });

  test('the forge never answered: does not say that none is open', async ({ page }) => {
    await answer(page, (l) => Object.assign(l, { items: [], errors: [{ repo: COL, code: 'forge_unavailable' }] }));
    await page.goto('/pulls');
    await expect(none(page)).toContainText('No list to show yet');
    await expect(page.getByText('none open')).toHaveCount(0);
  });

  test('a repository that is not active: says that it is not read', async ({ page }) => {
    await answer(page, (l) => Object.assign(l, { items: [], errors: [{ repo: COL, code: 'inactive' }] }));
    await page.goto('/pulls');
    await expect(page.getByTestId('pulls-inactive')).toContainText('mariadb-columnstore-engine is not active');
    await expect(page.getByTestId('pulls-down')).toHaveCount(0);
    await expect(page.getByText('none open')).toHaveCount(0);
  });

  test('the list cannot be read: says so, and tries again', async ({ page }) => {
    let down = true;
    await page.route(/\/api\/v2\/pulls(\?|$)/, (r) =>
      down ? r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'it broke' } } }) : r.fallback(),
    );
    await page.goto('/pulls');
    await expect(page.getByTestId('pulls-loading')).toBeVisible();
    await expect(none(page)).toContainText('The pull requests could not be read');
    await expect(none(page)).toContainText('It broke.');
    down = false;
    await none(page).getByRole('button', { name: 'Try again' }).click();
    await expect(page.getByTestId('pull-3312')).toBeVisible();
  });
});

for (const [name, pull, state, does] of [
  ['open', { state: 'open', draft: false }, 'Open', 'wants to merge'],
  ['draft', { state: 'open', draft: true }, 'Draft', 'wants to merge'],
  ['closed', { state: 'closed', draft: false }, 'Closed', 'wanted to merge'],
  ['merged', { state: 'merged', draft: false }, 'Merged', 'merged'],
  ['unknown', { state: 'unknown', draft: false }, 'Not open', 'wanted to merge'],
] as const)
  test(`the page of one ${name} tells so`, async ({ page }) => {
    await page.route(/\/api\/v2\/pulls\/.+\/3312$/, async (r) => {
      const response = await r.fetch();
      const json = await response.json();
      Object.assign(json.pull, pull);
      await r.fulfill({ response, json });
    });
    await page.goto(REPO + '/pull/3312');
    await expect(page.getByTestId('pull-state')).toHaveText(state);
    await expect(page.locator('.meta')).toContainText(new RegExp(`${does} \\d+ commit`));
  });

test('narrow screens: nothing is cut off, the author is a picture', async ({ page }) => {
  await page.setViewportSize({ width: 1180, height: 800 });
  await open(page, `/pulls?repo=${COL}&author=LaGrunge&into=stable-23.10&waits=update&reviewer=anna`);
  await expect(page.locator('.rvr')).toBeVisible();
  const box = page.getByTestId('pulls-scroll');
  expect(await box.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
  const bar = (await page.locator('.pulls .filter-bar').boundingBox())!;
  const last = (await page.locator('.rvr').boundingBox())!;
  expect(last.x + last.width).toBeLessThanOrEqual(bar.x + bar.width + 0.5);
  await expect(rows(page).first().locator('.au .nm')).toBeHidden();
  await expect(rows(page).first().locator('.au > .av')).toBeVisible();
});

test('the built styles keep the beat of a running glyph, and stop it when motion is reduced', async ({ page }) => {
  await open(page);
  const beat = page.locator('.pulls .it .g-run .beat').first();
  const name = () => beat.evaluate((e) => getComputedStyle(e).animationName);
  expect(await name()).toBe('beat');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  expect(await name()).toBe('none');
});

test('the marks of the forge: a conflict, the open threads and the reviewers, inside their cells at every width', async ({
  page,
}) => {
  await answer(page, (list) => {
    Object.assign(list.items[0]!, {
      title: 'A title that is much longer than any row of the table '.repeat(4),
      draft: true,
      author: 'a-login-longer-than-its-column',
      target_branch: 'release/a-long-name-of-a-branch-to-merge-into',
      threads_open: 128,
      conflict_since: '2026-12-01T09:00:00Z',
      reviewers: ['anna', 'denis', 'carl', 'roman'].map((login, i) => ({
        login,
        team: false,
        requested: i > 1,
        state: ['changes_requested', 'approved'][i],
      })),
    });
  });
  for (const width of [1180, 1360, 1440, 1700, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await open(page);
    const row = rows(page).first();
    await expect(row.locator('.also')).toHaveText('also conflict');
    await expect(row.locator('.th')).toHaveText('128');
    await expect(row.locator('.r1.fail')).toHaveAttribute('title', 'anna: requests changes');
    await expect(row.locator('.r1.ok')).toHaveAttribute('title', 'denis: approved');
    await expect(row.locator('.rr')).toHaveText('+2');
    const outside = await page.locator('.pulls .rw').evaluateAll((all) =>
      all.flatMap((rw) =>
        [...rw.children].flatMap((cell) => {
          const edge = cell.getBoundingClientRect().right + 0.5;
          return [...cell.querySelectorAll('.vb, .wh, .th, .r1, .rr, .opt')]
            .filter((mark) => mark.getBoundingClientRect().right > edge)
            .map((mark) => mark.className);
        }),
      ),
    );
    expect(outside, `at ${width}`).toEqual([]);
  }
});

test('a pull request that is merged leaves the list by its event, the list not read again', async ({ page }) => {
  await open(page);
  const asked: string[] = [];
  page.on('request', (r) => {
    const u = new URL(r.url());
    if (u.pathname === '/api/v2/pulls') asked.push(u.search);
  });
  const first = (await rows(page).first().getAttribute('data-testid'))!.replace('pull-', '');
  const total = Number(await count(page, 'all').textContent());
  await page.request.post('/__fixture/merge?number=' + first);
  await expect(page.getByTestId('pull-' + first)).toHaveCount(0);
  await expect(count(page, 'all')).toHaveText(String(total - 1));
  await expect(page.locator('.rail nav a.on')).toContainText('Pull requests' + (total - 1));
  expect(asked.length).toBeGreaterThan(0);
  for (const search of asked) expect(search).toContain('number=');
});

test('an event that changed nothing is asked about once, though the browser keeps the body', async ({ page }) => {
  // no other event, so that the answers are the same
  await page.request.post('/__fixture/reset?live=0');
  await open(page);
  // as they go over the network: the page itself sees a 304 as the 200 it kept
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Network.enable');
  const asked: string[] = [];
  const answered: number[] = [];
  cdp.on('Network.requestWillBeSent', (e) => {
    if (new URL(e.request.url).pathname === '/api/v2/pulls') asked.push(e.requestId);
  });
  cdp.on('Network.responseReceivedExtraInfo', (e) => {
    if (asked.includes(e.requestId)) answered.push(e.statusCode);
  });
  const number = (await rows(page).first().getAttribute('data-testid'))!.replace('pull-', '');
  for (const times of [1, 2, 3]) {
    await page.request.post('/__fixture/touch?number=' + number);
    await expect.poll(() => asked.length).toBe(times);
    await page.waitForTimeout(2500);
    expect(asked.length).toBe(times);
  }
  expect(answered).toEqual([200, 304, 304]);
});
