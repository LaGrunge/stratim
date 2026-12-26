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

// What tells the screens apart: each row begins with what its screen is about
// (a move, a person, a branch, a time), the sign of the screen is before its
// title and in the rail; and nothing lies over anything, however long the
// names are and however wide the window.
import { clashes } from './text';
import { test, expect, type Locator, type Page } from '@playwright/test';
import { places } from './places';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const REPO = '/r/' + COL;
const DASHED = 'pr-ubuntu26.04-11.8/nightly-with-every-suite';
const SOLID = 'nightly_columnstore_regression_every_suite_ubuntu26_04_enterprise_asan';
const LOGIN = 'mariadb-columnstore-release-automation';

const SCREENS = [
  { at: '/', name: 'Actions', row: '.act .pr' },
  { at: '/pulls', name: 'Pull requests', row: '.pulls .it .rw' },
  { at: '/main', name: 'Main', row: '.mn .hr' },
  { at: '/pipelines', name: 'Pipelines', row: '.prow' },
] as const;

type Json = Record<string, unknown>;

/** Has the answers of a path with what fn makes of each of their items. */
const change = (page: Page, path: RegExp, fn: (item: Json, i: number) => void) =>
  page.route(path, async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as { items: Json[] };
    json.items.forEach(fn);
    await route.fulfill({ response, json });
  });

/** Long names for all that is a name, by turns with dashes and without. */
async function longNames(page: Page) {
  const name = (i: number) => (i % 2 ? SOLID : DASHED);
  await change(page, /\/api\/v2\/heads(\?|$)/, (h, i) => {
    h.name = name(i) + i;
    const runs = h.runs as { number: number }[];
    for (const r of runs) r.number += 40_000;
  });
  await change(page, /\/api\/v2\/pulls(\?|$)/, (p, i) => {
    p.title = i % 2 ? SOLID : `MCOL-5512 ${DASHED} ${DASHED}`;
    p.source_branch = name(i);
    if (page.url().includes('/pulls')) p.author = LOGIN + i;
  });
  await change(page, /\/api\/v2\/pipelines(\?|$)/, (p, i) => {
    p.title = i % 2 ? SOLID : `MCOL-5512 ${DASHED} ${DASHED}`;
    p.branch = p.source_branch = name(i);
    p.author = LOGIN;
  });
}

/** The left edge of the letters of the first text in it. */
const inkLeft = (l: Locator) =>
  l.evaluate((e) => {
    const n = document.createTreeWalker(e, NodeFilter.SHOW_TEXT).nextNode()!;
    const range = document.createRange();
    range.selectNodeContents(n);
    return range.getBoundingClientRect().left;
  });
const box = async (l: Locator) => (await l.boundingBox())!;

async function open(page: Page, s: (typeof SCREENS)[number]) {
  await page.goto(s.at);
  await page.locator(s.row).first().waitFor();
  await page.evaluate(() => document.fonts.ready);
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

test.describe('a row begins with what the screen is about', () => {
  test('Actions: the move, then the state and the title', async ({ page }) => {
    await open(page, SCREENS[0]);
    const row = page.getByTestId('pull-3312');
    const move = row.getByTestId('open-cause');
    expect((await box(move)).x - (await box(row)).x).toBeLessThan(16);
    expect((await box(move)).x + (await box(move)).width).toBeLessThan((await box(row.locator('> .g'))).x);
    // of what it is a move: the title comes after it
    await expect(move).toHaveAccessibleDescription(/for outer joins/);
    // the row opens it wherever it is clicked
    await row.locator('> .g').click();
    await expect(page).toHaveURL(new RegExp(REPO + '/pull/3312$'));
  });

  test('Pull requests: the person, then the state; the time it is ordered by is under the name', async ({ page }) => {
    await open(page, SCREENS[1]);
    const row = page.getByTestId('pull-3312').locator('.rw');
    const [face, name, state] = [
      await box(row.locator('.au > .av')),
      await box(row.getByText('LaGrunge', { exact: true })),
      await box(row.locator('> .g')),
    ];
    expect(face.width).toBe(28);
    expect(face.x - (await box(row)).x).toBeLessThan(20);
    expect(name.x).toBeGreaterThan(face.x + face.width);
    expect(state.x).toBeGreaterThan(name.x);
    // the names of the columns are over them
    const cols = page.locator('.pulls .cols');
    const over = { Number: '.id', 'Pull request': '.m .a', 'Waits for': '.tn', Checks: '.ck' };
    const isOver = async (of: Record<string, string>) => {
      for (const [head, cell] of Object.entries(of))
        expect((await box(cols.getByText(head, { exact: true }))).x, head).toBeCloseTo(
          (await box(row.locator(cell).first())).x,
          0,
        );
    };
    await isOver({ 'Author · reviewers': '.av', ...over });
    // what it waits for has taken the place of the branch, which comes back where there is room for both
    await expect(cols.getByText('Branch')).toBeHidden();
    await page.setViewportSize({ width: 1700, height: 900 });
    await isOver({ 'Author · reviewers': '.av', ...over, Branch: '.br' });

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/pulls?sort=updated');
    const [under, at] = [await box(row.getByText('LaGrunge', { exact: true })), await box(row.locator('.wo .ag'))];
    expect(at.x).toBe(under.x);
    expect(at.y).toBeGreaterThan(under.y);
    await expect(cols.getByText('Updated')).toBeHidden();
    // no room for the name: the time is a column
    await page.setViewportSize({ width: 1180, height: 900 });
    await expect(cols.getByText('Updated')).toBeVisible();
    await expect(row.locator('> .ag')).toBeVisible();
    await expect(row.locator('.wo .nm')).toBeHidden();
    await expect(row.locator('.wo .ag')).toBeHidden();
  });

  test('Main: the branch, whole, its repository under it, and a strip that takes what room there is', async ({
    page,
  }) => {
    await longNames(page);
    await open(page, SCREENS[2]);
    const row = page.locator('.mn .hr', { hasText: SOLID }).first();
    const name = row.locator('b');
    expect(await name.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
    expect((await box(name)).height).toBeGreaterThan(40);
    expect((await box(row.locator('.tag'))).y).toBeGreaterThan((await box(name)).y + (await box(name)).height - 1);
    const strip = page.locator('.mn .hr .strip', { has: page.locator('.sb:nth-child(30)') }).first();
    const at1440 = await box(strip);
    expect(at1440.width).toBeGreaterThan(420);
    expect(at1440.height).toBe(40);
    // thirty of them fill it
    const first = await box(strip.locator('.sb').first());
    expect(first.x - at1440.x).toBeLessThan(3);
    await page.setViewportSize({ width: 1700, height: 900 });
    expect((await box(strip)).width - at1440.width).toBeCloseTo(260, 0);
  });

  test('Pipelines: when it began, under the name of its group', async ({ page }) => {
    await open(page, SCREENS[3]);
    const row = page.getByTestId('pipeline-4518');
    const when = row.locator('.wh');
    await expect(when).toHaveText(/^\d\d:\d\d/);
    expect(await inkLeft(when)).toBeCloseTo(await inkLeft(page.locator('.pls .grp b').first()), 0);
    expect((await box(when)).x).toBeLessThan((await box(row.locator('> .g'))).x);
    // no picture; the name is in the second line
    await expect(row.locator('.av')).toHaveCount(0);
    await expect(row.locator('.s')).toContainText('LaGrunge');
  });

  test('the short lists of runs too', async ({ page }) => {
    const first = async (row: Locator) => {
      await expect(row.locator('> :first-child')).toHaveText(/^(\d\d:\d\d|\d+[mhd]|now)$/);
    };
    await page.goto(REPO + '/p/4518');
    await first(page.getByTestId('run-4518'));
    await first(page.getByTestId('run-4502'));
    await page.goto(REPO + '/pull/3312');
    await first(page.getByTestId('pipelines').locator('.pl').first());
  });
});

test('Pipelines: a long branch gives way before the name of the author does', async ({ page }) => {
  await change(page, /\/api\/v2\/pipelines(\?|$)/, (p) => {
    p.branch = p.source_branch = SOLID;
    p.author = 'mariadb-columnstore-ci';
  });
  for (const width of [1180, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await open(page, SCREENS[3]);
    const cut = await page.locator('.prow .s').evaluateAll((lines) =>
      lines.map((s) => {
        const name = [...s.children].at(-1)!;
        const range = document.createRange();
        range.selectNodeContents(name);
        const r = range.getBoundingClientRect().right;
        return Math.max(r - name.getBoundingClientRect().right, r - s.getBoundingClientRect().right);
      }),
    );
    expect(Math.max(...cut), `at ${width}`).toBeLessThanOrEqual(0.5);
  }
});

for (const width of [700, 844, 999, 1000, 1100, 1179, 1180, 1280, 1360, 1361, 1440, 1700, 1701, 1799, 1800, 1920])
  test(`nothing lies over anything, and nothing is wider than its place, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1000 });
    for (const s of SCREENS) {
      await test.step(s.name, async () => {
        for (const long of [false, true]) {
          if (long) {
            await longNames(page);
            // not the answers kept of the page as it is
            await page.evaluate(() => sessionStorage.clear());
          }
          await open(page, s);
          const rows = page.locator(s.row);
          if (long) await expect(rows.filter({ hasText: SOLID }).first()).toBeVisible();
          expect(await clashes(rows), `${s.name}, ${long ? 'long names' : 'as it is'}`).toEqual([]);
          if (s.at === '/') expect(await clashes(page.locator('.side .br, .side .lt'))).toEqual([]);
          expect(await clashes(page.locator('.phd, .pulls .cols'))).toEqual([]);
          const wide = await page
            .locator('main.page, .cols2, .cols2 > *, [data-testid$="scroll"], .filter-bar, .card, .list')
            .evaluateAll((l) => l.filter((e) => e.scrollWidth > e.clientWidth + 1).map((e) => e.className));
          expect(wide).toEqual([]);
        }
        await page.unrouteAll({ behavior: 'wait' });
      });
    }
  });

test.describe('Tab goes as the eye does', () => {
  /** Where the focus is, by its name, its place and its row. */
  const focused = (page: Page) =>
    page.evaluate(() => {
      const e = document.activeElement!;
      const { x, y } = e.getBoundingClientRect();
      const row = e.closest('[data-pull], .prow');
      return { name: e.getAttribute('aria-label') ?? e.textContent!, x, y, row: row?.getAttribute('data-testid') };
    });

  test('Actions: the move, the title, the next row', async ({ page }) => {
    await open(page, SCREENS[0]);
    await page.getByTestId('pull-33').getByTestId('open-cause').focus();
    const seen = [await focused(page)];
    for (let i = 0; i < 3; i++) {
      await page.keyboard.press('Tab');
      seen.push(await focused(page));
    }
    expect(seen.map((f) => f.row)).toEqual(['pull-33', 'pull-33', 'pull-3312', 'pull-3312']);
    expect(seen[0]!.name).toBe('Fix CI');
    expect(seen[1]!.name).toContain('replay from the cursor');
    expect(seen[2]!.name).toBe('Fix CI');
    expect(seen[1]!.x).toBeGreaterThan(seen[0]!.x);
    // the keys of the list do what they did
    await page.keyboard.press('j');
    await page.keyboard.press('j');
    await expect(page.getByTestId('pull-3312')).toHaveAttribute('aria-current', 'true');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(REPO + '/pull/3312$'));
  });

  test('Pull requests: the title, the details, the next row', async ({ page }) => {
    await open(page, SCREENS[1]);
    await page.getByTestId('pull-3312').locator('.tt').focus();
    await page.keyboard.press('Tab');
    expect(await focused(page)).toMatchObject({ name: 'Details of #3312', row: 'pull-3312' });
    await page.keyboard.press('Tab');
    expect((await focused(page)).row).not.toBe('pull-3312');
  });

  // what a row reads as: its parts in the order they are seen, line by line
  for (const s of SCREENS)
    test(`${s.name}: the markup is in the order of the columns`, async ({ page }) => {
      for (const width of [1180, 1920]) {
        await page.setViewportSize({ width, height: 900 });
        await open(page, s);
        // each part is right of the one before, or on a line under it
        const back = await page.locator(s.row).evaluateAll((rows) =>
          rows.flatMap((r) => {
            const parts = [...r.children].filter((c) => c.getClientRects().length && !c.matches('.cz'));
            const at = parts.map((c) => c.getBoundingClientRect());
            return parts
              .filter(
                (_, i) => i && Math.round(at[i]!.left) < Math.round(at[i - 1]!.left) && at[i]!.top < at[i - 1]!.bottom,
              )
              .map((c) => c.className);
          }),
        );
        expect(back).toEqual([]);
      }
    });
});

test.describe('where one is', () => {
  for (const rail of ['wide', 'narrow'])
    test(`the item of the screen is outlined in the ${rail} rail, the others are not`, async ({ page }) => {
      await page.addInitScript((r) => localStorage.setItem('stratim.rail', r), rail);
      for (const theme of ['graphite', 'porcelain']) {
        await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
        for (const [at, name] of [
          ['/pulls', 'Pull requests'],
          ['/pipelines', 'Pipelines'],
          [REPO + '/p/4518', 'Pipelines'],
          [REPO + '/pull/3312', 'Pull requests'],
        ] as const) {
          await page.goto(at);
          const items = page.locator('.rail nav a');
          const on = page.locator('.rail nav a[aria-current="page"]');
          await expect(on).toHaveAccessibleName(new RegExp(name));
          const look = (l: Locator) =>
            l.evaluateAll((all) =>
              all.map((e) => {
                const accent = document.createElement('i');
                accent.style.color = 'var(--accent)';
                e.append(accent);
                const color = getComputedStyle(accent).color;
                accent.remove();
                const { boxShadow, backgroundColor } = getComputedStyle(e);
                return { outlined: boxShadow.includes(color) && boxShadow.includes('inset'), backgroundColor };
              }),
            );
          const [it] = await look(on);
          expect(it!.outlined).toBe(true);
          expect((await look(items)).filter((x) => x.outlined)).toHaveLength(1);
          expect(it!.backgroundColor).not.toBe((await look(items)).find((x) => !x.outlined)!.backgroundColor);
          const { width, height } = await box(on);
          expect(height).toBe(38);
          if (rail === 'narrow') expect(width).toBe(40);
        }
      }
    });

  test('the user in the rail leads to their own settings, wide or narrow', async ({ page }) => {
    await page.goto('/pipelines');
    const wide = page.locator('.rail').getByRole('link', { name: 'LaGrunge' });
    // the name is whole
    expect(await wide.locator('.login').evaluate((e) => e.scrollWidth - e.clientWidth)).toBe(0);
    await wide.click();
    await expect(page).toHaveURL('/settings/you');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();

    await page.goto('/pipelines');
    await page.getByTestId('rail-toggle').click();
    const user = page.locator('.rail').getByRole('link', { name: 'LaGrunge' });
    await expect(user.locator('.login')).toBeHidden();
    await user.click();
    await expect(page).toHaveURL('/settings/you');
  });

  test('a long login gives way to the buttons beside it, and one not known is no link', async ({ page }) => {
    await page.route('**/api/v2/whoami', (r) => r.fulfill({ json: { user: { id: 1, login: LOGIN } } }));
    await page.goto('/pipelines');
    const rail = page.locator('.rail');
    await expect(rail.getByRole('link', { name: LOGIN })).toBeVisible();
    const end = async () => {
      const [toggle, all] = [await page.getByTestId('rail-toggle').boundingBox(), await rail.boundingBox()];
      return all!.x + all!.width - (toggle!.x + toggle!.width);
    };
    const known = await end();
    expect(known).toBeGreaterThan(0);

    await page.route('**/api/v2/whoami', (r) => r.fulfill({ json: { user: { id: 1 } } }));
    await page.evaluate(() => localStorage.clear());
    await page.reload();
    await expect(page.locator('.prow').first()).toBeVisible();
    await expect(rail.locator('.me a')).toHaveCount(0);
    expect(await end()).toBe(known);
  });

  test('every screen has its sign, which a screen reader does not read', async ({ page }) => {
    for (const [at, name] of [
      ...SCREENS.map((s) => [s.at, s.name] as const),
      ['/stats', 'Stats'] as const,
      ['/team', 'Team'] as const,
    ]) {
      await page.goto(at);
      const title = page.getByRole('heading', { level: 1, name, exact: true });
      const [sign, h1] = [await box(title.locator('.sign')), await box(title)];
      expect([sign.width, sign.height]).toEqual([32, 32]);
      expect(sign.x).toBe(h1.x);
      const icon = (l: Locator) => l.locator('.ic use').getAttribute('href');
      expect(await icon(title.locator('.sign'))).toBe(await icon(page.locator('.rail nav a[aria-current="page"]')));
    }
    for (const at of [REPO + '/p/4518', REPO + '/pull/3312']) {
      await page.goto(at);
      const sign = await box(page.locator('.crumbs > .sign:first-child'));
      expect([sign.width, sign.height]).toEqual([24, 24]);
    }
    // the settings in a window without the list of places
    await page.setViewportSize({ width: 900, height: 900 });
    await page.goto('/settings');
    const all = page.getByRole('heading', { level: 1, name: 'Settings', exact: true });
    const [of, title] = [await box(all.locator('.sign')), await box(all)];
    expect([of.width, of.height, of.x]).toEqual([32, 32, title.x]);
    await page.goto(REPO + '/settings');
    const small = await box(page.locator('.crumbs > .sign:first-child'));
    expect([small.width, small.height]).toEqual([24, 24]);
    // with it, it stands over that
    await page.setViewportSize({ width: 1440, height: 900 });
    const sign = places(page).locator('.ttl .sign');
    const { width, height } = await box(sign);
    expect([width, height]).toEqual([32, 32]);
    const icon = (l: Locator) => l.locator('.ic use').getAttribute('href');
    expect(await icon(sign)).toBe(await icon(page.locator('.rail nav a[aria-current="page"]')));
  });
});

test('until the answer is in, bars stand where the rows will begin', async ({ page }) => {
  for (const [s, api, first] of [
    [SCREENS[0], /\/api\/v2\/pulls\?/, '.act .pr .btn'],
    [SCREENS[1], /\/api\/v2\/pulls\?/, '.pulls .it .av'],
    [SCREENS[2], /\/api\/v2\/heads\?/, '.mn .hr > .g'],
    [SCREENS[3], /\/api\/v2\/pipelines\?/, '.prow .wh'],
  ] as const) {
    await open(page, s);
    const place = await box(page.locator(first).first());
    let go = () => {};
    const held = new Promise<void>((done) => (go = done));
    await page.route(api, async (route) => {
      await held;
      await route.continue();
    });
    // another scope is asked for on the page as it stands
    await page.locator('button.scope').click();
    await page.getByRole('menuitemcheckbox', { name: /mariadb-columnstore-engine/ }).click();
    const bar = page.locator('.sk i:not(.bk i)').first();
    await expect(bar, s.name).toBeVisible();
    expect((await box(bar)).x, s.name).toBeCloseTo(place.x, 0);
    go();
    await expect(page.locator(first).first()).toBeVisible();
    await expect(page.locator('.sk')).toHaveCount(0);
    await page.unrouteAll({ behavior: 'wait' });
    await page.evaluate(() => localStorage.removeItem('stratim.scope'));
  }
});

test.describe('Pipelines: the first cell of a row', () => {
  const day = (d: number, h: number, m: number) => new Date(2026, 11, d, h, m);
  const NOW = day(22, 14, 30);
  /** The cell of #4518, with these times and this status, at half past two of a Tuesday. */
  async function cell(page: Page, status: string, times: { created: Date; started?: Date; finished?: Date }) {
    await page.clock.setFixedTime(NOW);
    // it alone: a row of another day is further down than the list draws
    await page.route(/\/api\/v2\/pipelines(\?|$)/, async (route) => {
      const response = await route.fetch();
      const json = (await response.json()) as { items: Json[] };
      const p = json.items.find((x) => x.number === 4518)!;
      const [created_at, started_at, finished_at] = [times.created, times.started, times.finished].map((t) =>
        t?.toISOString(),
      );
      await route.fulfill({
        response,
        json: { ...json, next_cursor: undefined, items: [{ ...p, status, created_at, started_at, finished_at }] },
      });
    });
    await page.route('**/api/v2/approvals*', (route) =>
      route.fulfill({ json: { items: [], total: 0, asking: [], event_id: 0 } }),
    );
    await page.goto('/pipelines');
    const when = page.getByTestId('pipeline-4518').locator('.wh');
    await when.waitFor();
    // whatever it says has room there
    expect(await when.evaluate((e) => e.scrollWidth - e.clientWidth), await when.innerText()).toBeLessThanOrEqual(0);
    return when;
  }

  test('one that waits: when it was queued, and its place in line', async ({ page }) => {
    const when = await cell(page, 'pending', { created: day(22, 14, 10) });
    await expect(when).toHaveText(/^14:10#\d+ in line$/);
    await expect(when).toHaveAttribute('title', 'queued 14:10, 20 min ago');
  });

  test('one that waits for days: for how long, not a time of no day', async ({ page }) => {
    const when = await cell(page, 'blocked', { created: day(20, 9, 5) });
    await expect(when).toHaveText(/^waits 2d ?for approval$/);
    await expect(when).toHaveAttribute('title', 'waits since 09:05, 2d ago');
  });

  test('one that waits since yesterday, though not for a day', async ({ page }) => {
    const when = await cell(page, 'pending', { created: day(21, 14, 40) });
    await expect(when).toHaveText(/^queued 23h#\d+ in line$/);
    await expect(when).toHaveAttribute('title', 'queued 14:40, 23h 50m ago');
  });

  test('one that was killed before it began: when it was created', async ({ page }) => {
    const when = await cell(page, 'killed', { created: day(22, 13, 0), finished: day(22, 13, 30) });
    await expect(when).toHaveText('13:001h ago');
    await expect(when).toHaveAttribute('title', 'finished 1h 00m ago');
  });

  test('one that began on another day than its group: the time of the group, the start under it', async ({ page }) => {
    const when = await cell(page, 'success', {
      created: day(20, 23, 50),
      started: day(21, 15, 0),
      finished: day(22, 12, 30),
    });
    await expect(when).toHaveText('23:50started 23h');
    await expect(when).toHaveAttribute(
      'title',
      'queued 23:50, 1d ago; started 15:00, 23h 30m ago; finished 2h 00m ago',
    );
    await expect(page.locator('.pls .grp b')).toHaveText('Sunday');
  });

  test('one that finished on another day than it began: when it began', async ({ page }) => {
    const when = await cell(page, 'success', {
      created: day(21, 22, 0),
      started: day(21, 22, 1),
      finished: day(22, 1, 0),
    });
    await expect(when).toHaveText('22:0116h ago');
    await expect(when).toHaveAttribute('title', 'finished 13h 30m ago');
  });
});

test('Pipelines: while other repositories are read the keys work and the selection stays', async ({ page }) => {
  await open(page, SCREENS[3]);
  // one of a repository that is chosen below
  for (let i = 0; i < 3; i++) await page.keyboard.press('j');
  const chosen = page.locator('.prow[aria-current="true"]');
  const id = await chosen.getAttribute('data-id');
  let go = () => {};
  const held = new Promise<void>((done) => (go = done));
  await page.route(/\/api\/v2\/pipelines\?/, async (route) => {
    await held;
    await route.continue();
  });
  await page.locator('button.scope').click();
  await page.getByRole('menuitemcheckbox', { name: /mariadb-columnstore-engine/ }).click();
  await page.keyboard.press('Escape');
  await expect(page.locator('.sk')).toBeVisible();
  // a move has nowhere to go yet, and loses nothing
  await page.locator('h1').click();
  await page.keyboard.press('j');
  await page.keyboard.press('f');
  await expect(page.locator('.filter-bar button').first()).toBeFocused();
  go();
  await expect(chosen).toHaveAttribute('data-id', id!);
  await page.keyboard.press('j');
  await expect(chosen).not.toHaveAttribute('data-id', id!);
});

test('two repositories with one tag have their names beside it', async ({ page }) => {
  const OTHER = 'mariadb-corporation/columnstore-regression-tests-of-the-enterprise-server';
  const name = OTHER.split('/')[1]!;
  await change(page, /\/api\/v2\/(heads|pulls)(\?|$)/, (x, i) => {
    x.repo = i % 2 ? OTHER : COL;
    x.name = 'main' + i;
  });
  for (const width of [1180, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    for (const [at, rows] of [
      ['/main', '.mn .hr'],
      ['/', '.act .pr[data-testid^="pull-"]'],
      ['/', '.side .br'],
    ] as const) {
      await page.goto(at);
      const row = page.locator(rows).nth(1);
      const label = row.locator('.repo-n');
      await expect(label).toHaveText(name);
      await expect(label).toHaveAttribute('title', OTHER);
      await expect(page.locator(rows).first().locator('.repo-n')).toHaveText('mariadb-columnstore-engine');
      // on the second line, in what room is left there
      if (at === '/') expect((await box(label)).y).toBeGreaterThan((await box(row.locator('.tag'))).y + 16);
      else expect((await box(label)).y).toBeGreaterThan((await box(row.locator('.nm b'))).y + 20);
      expect(await label.evaluate((e) => getComputedStyle(e).textOverflow)).toBe('ellipsis');
      expect((await box(label)).width, `${rows} at ${width}`).toBeGreaterThan(70);
      expect(await clashes(page.locator(rows))).toEqual([]);
    }
  }
  // one repository, or others told apart by their tags, have the tag alone
  await page.unrouteAll({ behavior: 'wait' });
  await page.evaluate(() => sessionStorage.clear());
  await page.goto('/main');
  await expect(page.locator('.mn .hr').first()).toBeVisible();
  await expect(page.locator('.repo-n')).toHaveCount(0);
});

test('Actions: a very long cron takes two lines beside the pull requests, whole in its hint', async ({ page }) => {
  const long = SOLID + '_' + SOLID + '_' + SOLID;
  await change(page, /\/api\/v2\/heads(\?|$)/, (h) => (h.name = long));
  for (const width of [1180, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/');
    const name = page.locator('.side .br .n').first();
    await expect(name).toHaveAttribute('title', long);
    expect((await box(name)).height).toBe(40);
    expect(await name.evaluate((e) => e.scrollHeight > e.clientHeight)).toBe(true);
  }
});

test('the items of the narrow rail are named with their counts', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('stratim.rail', 'narrow'));
  await page.goto('/main');
  const names = () => page.locator('.rail nav a').evaluateAll((all) => all.map((a) => a.getAttribute('aria-label')));
  await expect
    .poll(names)
    .toEqual(['Actions 5', 'Pull requests 10', 'Main 1', 'Pipelines', 'Flakes', 'Stats', 'Team', 'Settings']);
  for (const name of (await names()) as string[])
    await expect(page.getByRole('link', { name, exact: true })).toHaveCount(1);
});

test('at 1180: how many more causes there are is not cut, and the switches of Stats keep to their card', async ({
  page,
}) => {
  const right = (e: Element) => e.getBoundingClientRect().right;
  await page.setViewportSize({ width: 1180, height: 900 });
  await page.goto('/pipelines');
  const more = page.locator('.prow .cz .more');
  await more.first().waitFor();
  for (const m of await more.all())
    expect(await m.evaluate(right)).toBeLessThanOrEqual((await m.locator('..').evaluate(right)) + 0.5);
  await page.goto('/stats');
  const head = page.locator('.sec-h', { hasText: 'Where the time goes' });
  expect((await head.locator('h2').boundingBox())!.height).toBeLessThan(30);
  expect(await head.locator('.end').evaluate(right)).toBeLessThanOrEqual((await head.evaluate(right)) + 0.5);
});

test('two repositories with one tag have their names in the rows of Pipelines and Pull requests', async ({ page }) => {
  // an event tells a row with the repository it really has
  await page.route('**/api/v2/events?*', (r) => r.abort());
  const OTHER = 'mariadb-corporation/columnstore-regression-tests-of-the-enterprise-server';
  await change(page, /\/api\/v2\/(pipelines|pulls)(\?|$)/, (x, i) => (x.repo = i % 2 ? OTHER : COL));
  for (const width of [1180, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    for (const [at, rows] of [
      ['/pipelines', '.prow'],
      ['/pulls', '.pulls .it'],
    ] as const) {
      await page.goto(at);
      for (const repo of [OTHER, COL])
        await expect(page.locator(rows).locator(`.repo-n[title="${repo}"]`).first()).toHaveText(repo.split('/')[1]!);
      // all rows at one time: the list draws more or fewer of them as they change their height
      const wrong = await page.locator(rows).evaluateAll((all) =>
        all.flatMap((row) => {
          const line = row.querySelector('.m .s')!;
          const { right, height } = line.getBoundingClientRect();
          const over = (e: Element) => e.getBoundingClientRect().right > right + 0.5;
          const who = line.querySelector('.who');
          return [
            row.querySelectorAll('.repo-n').length !== 1 && 'no name, or two',
            height >= 24 && 'two lines',
            // what does not fit ends in dots, not in half a letter
            [...line.querySelectorAll(':scope > span:not(.pb, .d)')].some(over) && 'a part is cut',
            // the author of a pipeline stays in the line
            who && (over(who) || who.getBoundingClientRect().width <= 20) && 'the author is cut',
          ]
            .filter(Boolean)
            .map((what) => `${what}: ${row.textContent}`);
        }),
      );
      expect(wrong, `${at} at ${width}`).toEqual([]);
    }
  }
});
