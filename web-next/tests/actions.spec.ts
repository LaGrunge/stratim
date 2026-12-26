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
import { expect, test, type Page } from '@playwright/test';
import type { HeadList, PipelinePage, PullList } from '../src/lib/api/types';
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
/** Changes the answer of an address. */
const edit = <T>(page: Page, at: string, how: (x: T) => void) =>
  page.route(at, async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as T;
    how(json);
    await route.fulfill({ response, json });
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
  await expect(page.getByRole('region', { name: 'stable-23.10 is red since #4517' })).toBeVisible();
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
        ...['.pr .btn', '.pr .id', '.pr .tt', '.pr .s', '.pr .s .also', '.bk .hint', '.bk .n'],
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
            s && s.height > 24 && 'the reason has two lines',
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
