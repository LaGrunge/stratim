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

// Whose move it is, on Actions: the groups and their order, how each move is
// done, what is told of the others, and that Team and the menu tell the same.
// cspell:ignore corte dagny kavya oskar yuki arai tomasz
import { expect, test, type Page } from '@playwright/test';
import type { ApprovalList, HeadList, PipelinePage, PullList, PullView } from '../src/lib/api/types';
import judged from '../fixtures/moves.json' with { type: 'json' };
import { contrast } from './contrast';

const COL = '/r/mariadb-corporation/mariadb-columnstore-engine';
const THEMES = ['graphite', 'porcelain'];

/** The user has every kind of move, and broke the default branch: again and again, or once. */
async function set(page: Page, team = 'moves', heads = 'red') {
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/team?mode=' + team);
  await page.request.post(`/__fixture/heads?mode=${heads}&owner=LaGrunge`);
  if (team === 'calm') await page.request.post('/__fixture/rights?mode=pull');
}
const row = (page: Page, n: number) => page.getByTestId('pull-' + n);
const group = (page: Page, is: string) => page.locator(`[data-group="${is}"]`);
const said = (page: Page) => page.locator('.act-hd p');
/** The pipelines of these rows are not among those here: another is restarted for them. Tells which were asked for. */
async function restartable(page: Page): Promise<string[]> {
  const asked: string[] = [];
  const { items } = (await (
    await page.request.get(`/api/v2/pipelines?status=failure&repo=${COL.slice(3)}`)
  ).json()) as PipelinePage;
  await page.route('**/api/v2/pipelines/*/restart', (route) => {
    const url = route.request().url();
    asked.push(url);
    return route.continue({ url: url.replace(/\d+(?=\/restart)/, String(items[0]!.id)) });
  });
  return asked;
}
/** Each page is read anew: nothing is kept from the last, and no event has a row read. */
async function anew(page: Page) {
  await page.addInitScript(() => {
    localStorage.clear();
    sessionStorage.clear();
  });
  await page.route('**/api/v2/events*', (route) => route.abort());
}
/** Changes the answer of an address. */
const edit = <T>(page: Page, at: string, how: (x: T) => void) =>
  page.route(at, async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as T;
    how(json);
    // without the tag of what it was: another change of it is another answer
    await route.fulfill({ response, json, headers: { ...response.headers(), etag: '' } });
  });

test.beforeEach(({ page }) => set(page));
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.request.post('/__fixture/reset');
});

test('the base first, then the user’s own, then what others wait for, the longest first', async ({ page }) => {
  await page.goto('/');
  await expect(said(page)).toHaveText('10 moves are yours · 3 wait for others');
  await expect(page.getByTestId('broken')).toContainText('stable-23.10 is red since #4517');
  await expect(page.getByTestId('broken')).toContainText('you pushed last');
  await expect(page.getByTestId('broken')).toContainText('1 PR waits for it');
  const moves = (is: string) =>
    group(page, is)
      .locator('.pr')
      .evaluateAll((rows) =>
        rows.map(
          (r) =>
            r.querySelector<HTMLElement>('.btn')!.innerText.replace(/\s+on the forge$/, '') +
            ' ' +
            r.querySelector('.age')!.textContent,
        ),
      );
  expect(await moves('mine')).toEqual(['Fix CI 5h', 'Remind 8d', 'Rebase 4d', 'Answer 1d', 'Merge 3h']);
  expect(await moves('others')).toEqual(['Review again 3d', 'Review 1d', 'Review 4h', 'Approve the run 2m']);
  await expect(group(page, 'mine').locator('.bk')).toHaveText('Your move5in your own pull requests');
  await expect(group(page, 'others').locator('.bk')).toHaveText('Others wait for you4the longest first');
  const top = async (l: ReturnType<typeof row>) => (await l.boundingBox())!.y;
  expect(await top(page.getByTestId('broken'))).toBeLessThan(await top(group(page, 'mine')));
  expect(await top(group(page, 'mine'))).toBeLessThan(await top(group(page, 'others')));
  // why it is their move, and what else stands in the way
  await expect(row(page, 5121).locator('.s')).toHaveText(/mtr\s*columnstore\/basic.window_frames/);
  await expect(row(page, 223).locator('.s')).toHaveText(/ines-corte\s*asked · 3 open threads\s*also behind/);
  await expect(row(page, 5126).locator('.s')).toHaveText(/dagny\s*waits\s*asked too:.*kavya-rn/);
  // from three days it is framed, from seven filled
  await expect(row(page, 5113).locator('.age')).toHaveClass(/\blong\b/);
  await expect(row(page, 5109).locator('.age')).toHaveClass(/\bover\b/);
  await expect(row(page, 5121).locator('.age')).not.toHaveClass(/\b(long|over)\b/);
});

test('each move leads to where it is done', async ({ page }) => {
  await page.goto('/');
  await expect(row(page, 5121).getByTestId('open-cause')).toHaveAttribute('href', /\/p\/14121\?step=\d+/);
  for (const [n, repo] of [
    [5109, 'mariadb-corporation/mariadb-columnstore-engine'],
    [5104, 'mariadb-corporation/mariadb-columnstore-engine'],
    [221, 'LaGrunge/stratim'],
  ] as const) {
    const move = row(page, n).getByTestId('on-forge');
    await expect(move).toHaveAttribute('href', `https://github.com/${repo}/pull/${n}`);
    await expect(move).toHaveAttribute('target', '_blank');
  }
  await expect(page.getByRole('link', { name: 'Approve the run' })).toHaveAttribute('href', /\/p\/4524$/);
  await expect(page.getByTestId('broken').getByRole('link', { name: 'Fix the base' })).toHaveAttribute(
    'href',
    /\/p\/\d+/,
  );
  // the row itself is the pull request
  await row(page, 5113).locator('.s').click();
  await expect(page).toHaveURL(new RegExp(COL + '/pull/5113$'));
});

test('whom they wait for is beside it, by person, then CI and the branches', async ({ page }) => {
  await page.goto('/');
  const waits = page.getByTestId('waits-for');
  await expect(waits.locator('h3')).toHaveText([
    /oskar-lind\s*to review/,
    /yuki-arai\s*to review/,
    /tomasz-bir\s*to review/,
    /CI\s*running/,
  ]);
  // the one the user is to remind of is told in both places, and why
  await expect(waits.locator('.wl', { hasText: '#5109' })).toContainText('reminder is yours');
  await expect(waits.locator('.wl', { hasText: '#5118' })).not.toContainText('reminder');
  await expect(waits.locator('.wl', { hasText: '#5116' })).toContainText('18 of 20 ok');
  await expect(page.getByTestId('side-heads')).toContainText('red since #4517');
  await expect(page.getByTestId('side-latest')).toHaveCount(0);
  await page.getByRole('link', { name: 'all pipelines' }).click();
  await expect(page).toHaveURL(/\/pipelines$/);
  await page.goBack();
  await waits.getByRole('link', { name: 'who waits for whom' }).click();
  await expect(page).toHaveURL(/\/team\?view=waits$/);
});

test('j and k go through the groups; r is told of only where it does something', async ({ page }) => {
  await page.goto('/');
  await expect(row(page, 5121)).toBeVisible();
  const keys = page.locator('.act-hd .keys');
  await expect(keys).not.toContainText('restart');
  const chosen = page.locator('.act-l [aria-current="true"]');
  await page.keyboard.press('j');
  await expect(chosen).toHaveAttribute('data-testid', 'broken');
  await expect(keys).not.toContainText('restart');
  await page.keyboard.press('j');
  await expect(chosen).toHaveAttribute('data-testid', 'pull-5121');
  await expect(keys).toContainText('restart from failed');
  const post = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/restart'));
  await page.keyboard.press('r');
  expect((await post).postDataJSON()).toMatchObject({ failed_only: true });
  await page.keyboard.press('j');
  await expect(chosen).toHaveAttribute('data-testid', 'pull-5109');
  await expect(keys).not.toContainText('restart');
  for (let i = 0; i < 9; i++) await page.keyboard.press('j');
  await expect(chosen).toContainText('Approve the run');
  await page.keyboard.press('k');
  await expect(chosen).toHaveAttribute('data-testid', 'pull-217');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/pull\/217$/);
});

test('one restart is enough, and when that fails too there is the cause again', async ({ page }) => {
  await page.clock.install();
  const asked = await restartable(page);
  let kept: PullList | undefined;
  let failed = false;
  // the list is behind the restart, and no event tells of it
  await page.route('**/api/v2/events*', (route) => route.abort());
  await page.route('**/api/v2/pulls?*', async (route) => {
    const response = await route.fetch();
    kept ??= (await response.json()) as PullList;
    const items = kept.items.map((p) =>
      p.number === 5121 && failed ? { ...p, head: { ...p.head!, id: 99_121, number: 15_121 } } : p,
    );
    await route.fulfill({ response, json: { ...kept, items }, headers: { ...response.headers(), etag: '' } });
  });
  await page.goto('/');
  await expect(row(page, 5121)).toBeVisible();
  await page.keyboard.press('j');
  await page.keyboard.press('j');
  await page.keyboard.press('r');
  await expect(row(page, 5121).getByTestId('restarted')).toBeVisible();
  await page.keyboard.press('r');
  await page.keyboard.press('r');
  await expect(row(page, 5121).getByTestId('restarted')).toBeVisible();
  expect(asked).toHaveLength(1);
  failed = true;
  await page.clock.runFor(61_000);
  await expect(row(page, 5121).getByTestId('open-cause')).toHaveAttribute('href', /\/p\/15121/);
  await expect(row(page, 5121).getByTestId('restarted')).toHaveCount(0);
});

test('without the stream the list is read again after a minute', async ({ page }) => {
  await page.clock.install();
  let gone = false;
  await page.route('**/api/v2/events*', (route) => route.abort());
  await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
    if (gone) l.items = l.items.filter((p) => p.number !== 5121);
  });
  await page.goto('/');
  await expect(row(page, 5121)).toBeVisible();
  gone = true;
  await page.clock.runFor(61_000);
  await expect(row(page, 5121)).toHaveCount(0);
  await expect(row(page, 5109)).toBeVisible();
});

for (const by of ['the pointer', 'the cursor'])
  test(`the rows do not wait for the branches, whose card moves no row under ${by}`, async ({ page }) => {
    let go = () => {};
    const wait = new Promise<void>((done) => (go = done));
    await page.route('**/api/v2/heads*', async (route) => {
      await wait;
      await route.fallback();
    });
    // no pull request tells of the base
    await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
      l.items = l.items.filter((p) => p.mover_role !== 'main_owner');
    });
    await page.goto('/');
    const at = row(page, 5113);
    await expect(at).toBeVisible();
    await expect(page.locator('.act .act-l .sk')).toHaveCount(0);
    // the number is not told till all is known
    await expect(said(page)).toHaveCount(0);
    if (by === 'the pointer') await at.hover();
    else await page.keyboard.press('j');
    const y = (await at.boundingBox())!.y;
    go();
    const card = page.getByTestId('broken');
    await expect(card).toBeVisible();
    await expect(said(page)).toContainText('10 moves are yours');
    expect((await at.boundingBox())!.y).toBe(y);
    expect((await card.boundingBox())!.y).toBeGreaterThan(y);
    if (by === 'the cursor') return;
    await page.mouse.move(5, 5);
    await expect.poll(async () => (await card.boundingBox())!.y).toBeLessThan(y);
  });

test('a screen reader hears what to do, of which, and since when', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1, name: 'Actions' })).toBeVisible();
  for (const name of ['Your move', 'Others wait for you'])
    await expect(page.getByRole('region', { name })).toBeVisible();
  await expect(
    page.getByRole('region', {
      name: 'stable-23.10 is red since #4517 in mariadb-corporation/mariadb-columnstore-engine',
    }),
  ).toBeVisible();
  const list = page.getByRole('list', { name: 'Your move' });
  await expect(list.getByRole('listitem')).toHaveCount(5);
  const remind = row(page, 5109);
  await expect(remind.getByTestId('on-forge')).toHaveAccessibleName(/^Remind/);
  await expect(remind.getByTestId('on-forge')).toHaveAccessibleDescription('Push LIMIT below the exchange');
  await expect(remind.locator('.age')).toHaveAttribute('aria-label', /^waits 8 days, since \d+ \w+$/);
  await expect(remind.locator('.tt')).toHaveAccessibleDescription(/oskar-lind\s*did not answer/);
  await expect(remind.getByRole('img', { name: 'CI: passed' })).toBeVisible();
});

test('a base that failed once may be a flake: it is run again', async ({ page }) => {
  await set(page, 'moves', 'once');
  const asked = await restartable(page);
  await page.goto('/');
  const card = page.getByTestId('broken');
  await expect(card).toContainText(/stable-23.10 failed once at #\d+/);
  await expect(card).toContainText('may be a flake');
  await expect(card).toHaveClass(/mv-warn/);
  await card.getByRole('button', { name: 'Rerun' }).click();
  await expect(card.getByTestId('restarted')).toBeVisible();
  expect(asked).toHaveLength(1);
});

test('the card is worked by keys: c opens the cause, r runs a flake again, but not while a run is under way', async ({
  page,
}) => {
  await set(page, 'moves', 'once');
  const asked = await restartable(page);
  let runs = true;
  await edit<HeadList>(page, '**/api/v2/heads*', (l) => {
    for (const h of l.items) if (runs && h.name === 'stable-23.10') h.state = 'running';
  });
  await page.goto('/');
  const card = page.getByTestId('broken');
  await expect(card).toContainText('failed once');
  await expect(card.getByRole('button')).toHaveCount(0);
  await expect(card.getByRole('link', { name: 'Fix the base' })).toBeVisible();
  await page.keyboard.press('j');
  await expect(card).toHaveAttribute('aria-current', 'true');
  await page.keyboard.press('r');
  runs = false;
  await page.reload();
  await expect(card.getByRole('button', { name: 'Rerun' })).toBeVisible();
  expect(asked).toEqual([]);
  await page.keyboard.press('j');
  await page.keyboard.press('r');
  await expect(card.getByTestId('restarted')).toBeVisible();
  expect(asked).toHaveLength(1);
  await page.keyboard.press('c');
  await expect(page).toHaveURL(/\/p\/\d+/);
});

test('two broken bases of repositories with one tag are told apart, and heard', async ({ page }) => {
  await edit<HeadList>(page, '**/api/v2/heads*', (l) => {
    const h = l.items.find((x) => x.name === 'stable-23.10')!;
    l.items.push({ ...h, repo: 'mariadb-corporation/columnstore-tools' });
  });
  await page.goto('/');
  const cards = page.getByTestId('broken');
  await expect(cards).toHaveCount(2);
  await expect(cards.locator('.repo-n')).toHaveText(['mariadb-columnstore-engine', 'columnstore-tools']);
  for (const repo of ['mariadb-columnstore-engine', 'columnstore-tools'])
    await expect(page.getByRole('region', { name: `is red since #4517 in mariadb-corporation/${repo}` })).toBeVisible();
});

test('how long it waits is marked on the runs to approve and on whom they wait for', async ({ page }) => {
  const days = (n: number) => new Date(Date.now() - n * 86_400_000).toISOString();
  await edit<ApprovalList>(page, '**/api/v2/approvals*', (l) => {
    l.items[0]!.created_at = days(4);
  });
  await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
    for (const p of l.items) for (const r of p.reviewers ?? []) if (p.number === 5118 && r.task) r.task_since = days(8);
  });
  await page.goto('/');
  const held = group(page, 'others').locator('.pr', { hasText: 'Approve the run' });
  await expect(held.locator('.age')).toHaveText('4d');
  await expect(held.locator('.age')).toHaveClass(/\blong\b/);
  const waits = page.getByTestId('waits-for').locator('.wl', { hasText: '#5118' }).first();
  await expect(waits.locator('.age')).toHaveText('8d');
  await expect(waits.locator('.age')).toHaveClass(/\bover\b/);
});

test('a clock behind the server’s, a missing picture', async ({ page }) => {
  await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
    for (const p of l.items) {
      if (p.number === 5113) p.waiting_since = new Date(Date.now() + 3_600_000).toISOString();
      // of nobody else: the picture of one is taken from any of their pull requests
      if (p.number === 5126) Object.assign(p, { author: 'no-picture', author_avatar: undefined });
      if (p.number === 217) Object.assign(p, { author: 'lost', author_avatar: '/__fixture/avatar/missing-x.svg' });
    }
  });
  await page.goto('/');
  await expect(row(page, 5113).locator('.age')).toHaveText('now');
  await expect(row(page, 5113).locator('.age')).toHaveAttribute('aria-label', /^waits 1 minute, /);
  for (const n of [5126, 217]) {
    const face = row(page, n).locator('.face').first();
    await expect(face).toBeVisible();
    expect((await face.boundingBox())!.width, `#${n}`).toBe(16);
    await expect(face.locator('img')).toHaveCount(0);
  }
});

test('a pull request that is closed while it is looked at goes, and the cursor stays in the list', async ({ page }) => {
  await page.clock.install();
  let closed = false;
  await page.route('**/api/v2/events*', (route) => route.abort());
  await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
    if (!closed) return;
    l.items = l.items.filter((p) => p.number !== 5109);
    l.moves--;
  });
  await page.goto('/');
  await expect(row(page, 5109)).toBeVisible();
  for (let i = 0; i < 3; i++) await page.keyboard.press('j');
  await expect(row(page, 5109)).toHaveAttribute('aria-current', 'true');
  closed = true;
  await page.clock.runFor(61_000);
  await expect(row(page, 5109)).toHaveCount(0);
  await expect(said(page)).toContainText('9 moves are yours');
  await page.keyboard.press('j');
  await expect(page.locator('.act-l [aria-current="true"]')).toHaveCount(1);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/pull\/\d+$/);
});

test('with nothing to do it says so, and where the others wait', async ({ page }) => {
  await set(page, 'calm', 'green');
  await page.goto('/');
  await expect(said(page)).toHaveText('2 of yours wait for others');
  const empty = page.getByTestId('actions-empty');
  await expect(empty).toContainText('Nothing is waiting on you. 2 pull requests of yours wait for others.');
  await expect(page.locator('.act-l [data-group]')).toHaveCount(0);
  await expect(page.locator('.rail nav .n.mine')).toHaveCount(0);
  await expect(empty.getByRole('link', { name: 'All 17 pull requests' })).toHaveAttribute('href', /\/pulls$/);
  await empty.getByRole('link', { name: 'Longest waits in Team' }).click();
  await expect(page).toHaveURL(/\/team/);
});

test('until the answers are in there is the shape of them, not a claim', async ({ page }) => {
  let go = () => {};
  const wait = new Promise<void>((done) => (go = done));
  await page.route('**/api/v2/pulls?*', async (route) => {
    await wait;
    await route.fallback();
  });
  await page.goto('/');
  await expect(page.locator('.act-l .sk .list')).toHaveCount(2);
  await expect(page.locator('.act-r .sk')).toHaveCount(1);
  await expect(page.locator('.act')).not.toContainText('Nothing is waiting');
  await expect(said(page)).toHaveCount(0);
  go();
  await expect(row(page, 5121)).toBeVisible();
  await expect(page.locator('.act .sk')).toHaveCount(0);
});

test('nothing is claimed of what is not read, or not all of it', async ({ page }) => {
  await set(page, 'alone', 'green');
  await page.request.post('/__fixture/rights?mode=pull');
  await anew(page);
  let how: (l: PullList) => void = () => {};
  let asking: string[] = [];
  await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
    Object.assign(l, { items: [], moves: 0 });
    how(l);
  });
  await edit<ApprovalList>(page, '**/api/v2/approvals*', (l) => Object.assign(l, { items: [], total: 0, asking }));
  const claim = page.locator('.act').getByText(/Nothing is waiting|You have no open/);
  await page.goto('/');
  await expect(claim.first()).toBeVisible();
  const error = (code: string) => (l: PullList) => (l.errors = [{ repo: 'LaGrunge/stratim', code }]);
  for (const [is, part] of [
    [error('warming'), 'pulls-warming'],
    [error('down'), 'pulls-down'],
    [(l: PullList) => (l.reviews_unread = 1), 'reviews-unread'],
  ] as const) {
    how = is;
    await page.reload();
    await expect(page.getByTestId(part)).toBeVisible();
    await expect(claim, part).toHaveCount(0);
  }
  how = () => {};
  asking = ['LaGrunge/stratim'];
  await page.reload();
  await expect(page.getByTestId('approvals-asking')).toBeVisible();
  await expect(claim).toHaveCount(0);
});

test('runs to approve that are long in coming hide none of the user’s own moves', async ({ page }) => {
  await page.route('**/api/v2/approvals*', () => {});
  await page.goto('/');
  await expect(row(page, 5121)).toBeVisible({ timeout: 3000 });
  await expect(page.locator('.act .act-l .sk')).toHaveCount(0);
  await expect(page.locator('.act')).not.toContainText('Nothing is waiting');
});

for (const width of [1440, 390])
  test(`what is hours old and cannot be read now says so, ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('/');
    await expect(row(page, 5121)).toBeVisible();
    await expect(page.getByTestId('actions-old')).toHaveCount(0);
    await page.route('**/api/v2/**', (route) =>
      /whoami|events/.test(route.request().url()) ? route.fallback() : route.fulfill({ status: 503, json: {} }),
    );
    await page.clock.install({ time: Date.now() + 5 * 3_600_000 });
    await page.reload();
    await expect(page.getByTestId('actions-old')).toHaveText('As of 5 hours ago: it cannot be read now.');
    await expect(row(page, 5121)).toBeVisible();
    if (width > 700) await expect(page.getByTestId('actions-foot')).toContainText('updated 5h ago');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  });

/** Of each group the words the page has for the one who has the move, or for its author, and where they are. */
const PLACES: Record<string, [place: 'broken' | 'mine' | 'others' | 'waits', words: string]> = {
  main_red: ['broken', 'Fix the base'],
  draft_red: ['mine', 'Fix CI'],
  ready_red: ['mine', 'Fix CI'],
  ci_blocked: ['waits', 'an admin to approve the run'],
  no_ci: ['mine', 'Run CI'],
  draft_no_ci: ['mine', 'Run CI'],
  draft_green: ['mine', 'Mark ready'],
  dormant: ['mine', 'Pick up'],
  dnm: ['waits', 'nothing that is known here'],
  reviews_unread: ['waits', 'not known yet the reviews are being read'],
  retarget: ['mine', 'Retarget'],
  conflicts: ['mine', 'Rebase'],
  ci_only: ['waits', 'nothing that is known here'],
  approved_behind: ['mine', 'Update'],
  approved_merge: ['mine', 'Merge'],
  approved_blocked: ['mine', 'Unblock'],
  awaiting_author: ['mine', 'Answer'],
  no_reviewer: ['mine', 'Ask a reviewer'],
  reviewers_silent: ['mine', 'Remind'],
  awaiting_review: ['others', 'Review'],
  in_progress: ['waits', 'CI running'],
  parked: ['waits', 'nobody it is nobody’s move'],
};

test('of each group the page tells who has the move, by the button that does it', async ({ page }) => {
  test.slow();
  await anew(page);
  await set(page, 'alone', 'green');
  await page.request.post('/__fixture/rights?mode=pull');
  const all = judged.pulls as unknown as PullView[];
  expect(Object.keys(PLACES).sort()).toEqual([...judged.words.Group, 'parked'].sort());
  let one: PullView;
  await edit<PullList>(page, '**/api/v2/pulls?*', (l) =>
    Object.assign(l, { items: [one], nobody: one.orphan ? 1 : 0 }),
  );
  for (const [is, [place, words]] of Object.entries(PLACES)) {
    const p = all.find((p) => (is === 'parked' ? p.orphan === is : p.group === is && !p.orphan))!;
    // the page is that of who has the move, else of its author
    const who = (p.movers?.[0] ?? p.author)!.toLowerCase();
    one = JSON.parse(JSON.stringify(p), (_, v: unknown) =>
      typeof v === 'string' && v.toLowerCase() === who ? 'LaGrunge' : v,
    ) as PullView;
    const failed = { id: 5, name: 's', workflow: 'w', workflow_id: 1, status: 'failure' };
    const cause = { kind: 'mtr', title: 't', confidence: 'high' };
    Object.assign(one, { url: 'https://forge.example/1', source_branch: 'fix', target_branch: 'main' });
    if (one.bucket === 'fix_ci')
      one.head = { id: 1, number: 1, repo: one.repo, status: 'failure', failed_steps: [{ ...failed, cause }] } as never;
    await page.goto('/');
    const at = {
      broken: page.getByTestId('broken'),
      waits: page.getByTestId('waits-for').locator('h3', { hasText: words }),
    }[place as string];
    const shown = at ?? group(page, place).locator('.pr');
    await expect(shown, is).toHaveCount(1);
    if (place !== 'waits') await expect(shown.locator('.btn'), is).toHaveText(new RegExp(`^${words}( on the forge)?$`));
    // once, and nowhere else but for the reminder
    await expect(page.locator('.act-l :is(.pr, .broke)'), is).toHaveCount(place === 'waits' ? 0 : 1);
    await expect(page.getByTestId('of-nobody'), is).toHaveCount(is === 'parked' ? 1 : 0);
  }
});

test('a queue that could not be read is told, and read again', async ({ page }) => {
  let away = true;
  await page.route('**/api/v2/pulls?*', (route) =>
    away
      ? route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store is away' } } })
      : route.fallback(),
  );
  await page.goto('/');
  const alert = page.getByRole('alert').filter({ hasText: 'Your queue could not be read.' });
  await expect(alert).toBeVisible({ timeout: 15_000 });
  await expect(page.locator('.act')).not.toContainText('Nothing is waiting');
  await expect(said(page)).toHaveCount(0);
  // what is known is there: the branches, and the run to approve
  await expect(page.getByTestId('side-heads')).toContainText('stable-23.10');
  await expect(page.getByRole('link', { name: 'Approve the run' })).toBeVisible();
  away = false;
  await alert.getByRole('button', { name: 'Retry' }).click();
  await expect(row(page, 5121)).toBeVisible();
  await expect(alert).toHaveCount(0);
});

test('of reviews that are not read, or never will be, it is told what is missing', async ({ page }) => {
  await set(page, 'partial');
  await page.goto('/');
  await expect(page.getByTestId('reviews-unread')).toHaveText('Reviews of 4 more pull requests are still being read.');
  await set(page, 'ci', 'green');
  await page.reload();
  await expect(page.getByTestId('reviews-unsupported')).toHaveText(
    'This forge tells no reviews: only CI moves are shown.',
  );
  await expect(page.getByTestId('reviews-unread')).toHaveCount(0);
});

test('what is nobody’s move is told at the foot, and opens in Team', async ({ page }) => {
  await edit<PullList>(page, '**/api/v2/pulls*', (l) => {
    const p = l.items.find((p) => p.number === 5106);
    if (p) Object.assign(p, { author: undefined, movers: undefined, orphan: 'no_author' });
    l.nobody!++;
  });
  await page.goto('/');
  const link = page.getByTestId('of-nobody');
  // of a bot, marked as not to be merged, and of one who has no account any more
  await expect(link).toHaveText('3 are nobody’s move');
  await link.click();
  await expect(page).toHaveURL(/\/team\?view=people&open=nobody$/);
  const open = page.locator('.it[data-person="*nobody"]');
  await expect(open).toBeInViewport();
  await expect(page.locator('.dt .ln')).toHaveCount(3);
  await expect(page.locator('.dt .ln').last()).toBeInViewport({ ratio: 1 });
  await set(page, 'alone');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.goto('/');
  await expect(page.getByTestId('actions-foot')).toBeVisible();
  await expect(page.getByTestId('of-nobody')).toHaveCount(0);
});

test('Actions, Pull requests, Team and the menu tell the same of the same pull request', async ({ page }) => {
  await page.goto('/');
  const move = async (n: number) => (await row(page, n).locator('.btn').innerText()).trim();
  const age = async (n: number) => (await row(page, n).locator('.age').innerText()).trim();
  const numbers = [5121, 5109, 5113, 223, 221, 5104, 5126, 217];
  await expect(row(page, 5121)).toBeVisible();
  const here = new Map<number, [string, string]>();
  for (const n of numbers) here.set(n, [await move(n), await age(n)]);
  await expect(page.locator('.rail nav .n.mine')).toHaveText('10');

  await page.goto('/team');
  await page.locator('.it[data-person="lagrunge"] .xp').click();
  const lines = page.locator('.dt .ln:not(.w)');
  await expect(lines.first()).toBeVisible();
  for (const [n, [verb, since]] of here) {
    const line = lines.filter({ hasText: `#${n}` });
    await expect(line.locator('.vb'), `#${n}`).toHaveText(verb.replace(/\s+on the forge$/, ''));
    await expect(line.locator('.age'), `#${n}`).toHaveText(since);
  }
  // nothing there that is not on Actions, but for the base, which the card has
  await expect(lines).toHaveCount(numbers.length + 1);
  await expect(lines.filter({ hasText: 'Fix the base' })).toHaveCount(1);
  await expect(page.locator('.rail nav .n.mine')).toHaveText('10');

  await page.goto('/pulls');
  await expect(row(page, 5121)).toContainText('columnstore/basic.window_frames');
  await expect(row(page, 5121)).toContainText(here.get(5121)![1]);
  // of the user's own only the one to merge there is ready here
  for (const [n, [verb]] of here)
    await expect(row(page, n).getByTestId('ready'), `#${n}`).toHaveCount(verb.startsWith('Merge') ? 1 : 0);
  await expect(page.locator('.rail nav .n.mine')).toHaveText('10');
});

for (const theme of THEMES)
  test('each part can be read in ' + theme, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    for (const heads of ['red', 'once']) {
      await set(page, 'moves', heads);
      await page.goto('/');
      await expect(row(page, 5121)).toBeVisible();
      const parts = [
        ...['.broke .btn', '.broke .tt', '.broke .by', '.broke .cl', '.broke .why', '.broke .x .i2'],
        ...['.pr .btn', '.pr .id', '.pr .tt', '.pr .s', '.pr .s .also', '.bk .hint', '.bk .n', '.act-foot .nb'],
        ...['.age.long', '.age.over', '.pr .age:not(.long):not(.over)', '.who1 h3 .i3', '.wl .n', '.wl .more'],
      ];
      for (const part of parts)
        expect(await contrast(page.locator('.act ' + part).first()), `${heads} ${part}`).toBeGreaterThanOrEqual(4.5);
      for (const n of [5109, 221, 5104])
        expect(await contrast(row(page, n).locator('.btn')), `#${n}`).toBeGreaterThanOrEqual(4.5);
    }
  });

for (const width of [390, 360])
  test.describe(`a phone of ${width} px`, () => {
    test.use({ viewport: { width, height: 844 }, isMobile: true, hasTouch: true });

    test('three rows are in the first screen, whole, and a finger hits each move', async ({ page }) => {
      await page.goto('/');
      await expect(row(page, 5121)).toBeVisible();
      const bar = (await page.locator('.act').boundingBox())!;
      const third = group(page, 'mine').locator('.pr').nth(2);
      const box = (await third.boundingBox())!;
      expect(box.y + box.height).toBeLessThanOrEqual(bar.y + bar.height);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      const wrong = await page.locator('.act :is(.pr, .broke)').evaluateAll((rows) =>
        rows.flatMap((r) => {
          const box = (s: string) => r.querySelector(s)?.getBoundingClientRect();
          const row = r.getBoundingClientRect();
          const [btn, id, age, s] = ['.btn', '.id', '.age', '.s'].map(box);
          return [
            (btn!.height < 43.5 || btn!.width < 43.5) && 'a small button',
            btn!.right > row.right && 'over the edge',
            id &&
              Math.abs(id.top + id.height / 2 - (btn!.top + btn!.height / 2)) > 4 &&
              'its number is not beside the move',
            age &&
              Math.abs(age.top + age.height / 2 - (btn!.top + btn!.height / 2)) > 4 &&
              'its age is not beside the move',
            // what else stands in the way may have a second one
            s && s.height > (r.querySelector('.also') ? 48 : 24) && 'the reason has too many lines',
            [...r.querySelectorAll('.tt, .s > *')].some((e) => e.getBoundingClientRect().right > row.right) &&
              'a part over the edge',
          ]
            .filter(Boolean)
            .map((w) => `${w}: ${r.textContent}`);
        }),
      );
      expect(wrong).toEqual([]);
      // the card has the button and its title, then the cause
      expect((await page.getByTestId('broken').boundingBox())!.height).toBeLessThan(110);
    });

    test('three people and what else stands in the way have a place each, and whole names', async ({ page }) => {
      const three = ['ines-corte', 'oskar-lind', 'tomasz-bir'];
      await edit<PullList>(page, '**/api/v2/pulls?*', (l) => {
        for (const p of l.items) {
          const also = ['behind', 'open_threads'];
          if (p.number === 223) Object.assign(p, { also, unanswered: three.map((login) => ({ login })) });
          const owes = (login: string) => ({ login, team: false, requested: true, task: 'review' as const });
          if (p.number === 5126) Object.assign(p, { also, reviewers: ['LaGrunge', ...three].map(owes) });
        }
      });
      await page.goto('/');
      for (const n of [223, 5126]) {
        const s = row(page, n).locator('.s');
        await expect(s).toContainText('also behind, open threads');
        const parts = await s.locator('.nmi, .why, .also').evaluateAll((all) =>
          all.map((e) => {
            const { left, top, bottom } = e.getBoundingClientRect();
            // with what stands out of it: a name over the face beside it
            const all = [e, ...e.querySelectorAll('*')];
            const right = Math.max(...all.map((x) => x.getBoundingClientRect().right));
            return {
              left,
              right,
              top,
              bottom,
              cut: all.some((x) => x.scrollWidth > x.clientWidth + 1 && x.clientWidth),
            };
          }),
        );
        expect(parts.length).toBeGreaterThanOrEqual(5);
        const edge = await s.evaluate((e) => e.getBoundingClientRect().right);
        for (const [i, a] of parts.entries()) {
          expect(a.cut, `#${n}, part ${i}`).toBe(false);
          expect(a.right).toBeLessThanOrEqual(edge + 0.5);
          for (const b of parts.slice(i + 1))
            expect(a.right <= b.left + 0.5 || b.right <= a.left + 0.5 || a.bottom <= b.top + 0.5).toBe(true);
        }
      }
    });

    test('what is nobody’s is told at the end of the page, not over its first rows', async ({ page }) => {
      await page.goto('/');
      const link = page.getByTestId('of-nobody');
      await expect(link).not.toBeInViewport();
      await link.scrollIntoViewIfNeeded();
      const box = (await link.boundingBox())!;
      expect(box.height).toBeGreaterThanOrEqual(43.5);
      expect(box.y).toBeGreaterThan((await page.getByTestId('side-heads').boundingBox())!.y);
      await link.tap();
      await expect(page).toHaveURL(/open=nobody/);
      await expect(page.locator('.dt .ln')).toHaveCount(2);
      await expect(page.locator('.dt .ln').first()).toBeInViewport();
    });

    test('with nothing to do the button has its own line', async ({ page }) => {
      await set(page, 'calm', 'green');
      await page.goto('/');
      const all = page.getByTestId('actions-empty').getByRole('link', { name: 'All 17 pull requests' });
      const text = page.getByTestId('actions-empty').getByText('Nothing is waiting on you.');
      expect((await all.boundingBox())!.y).toBeGreaterThan((await text.boundingBox())!.y + 20);
      expect((await all.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
    });
  });

test('the lists of two moments: a base that is told of by a pull request alone is there all the same', async ({
  page,
}) => {
  await edit<HeadList>(page, '**/api/v2/heads*', (l) => {
    for (const h of l.items) h.break = null;
    l.moves = 1;
  });
  await page.goto('/');
  await expect(page.getByTestId('broken')).toContainText(/ is red/);
  await expect(page.getByTestId('broken').getByRole('link', { name: 'Fix the base' })).toHaveAttribute(
    'href',
    /\/main$/,
  );
});
