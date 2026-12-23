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

// The map of Where the time goes: when its code is read, the ways in and out,
// the keyboard, what a cell tells, its motion in the built CSS, and that it
// fits and can be read, also in the window of a phone.
import { test, expect, type Page } from '@playwright/test';
import { LONG_NAME } from './text';
import type { StatsReport, StatsStep } from '../src/lib/api/generated';

const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'];
const map = (page: Page) => page.getByTestId('map');
const cells = (page: Page) => map(page).locator('.tm-c:not(.gone)');
const cell = (page: Page, key: string) => map(page).locator(`.tm-c[data-key="${key}"]`);
const smaller = (page: Page) => map(page).locator('.tm-c.rest:not(.gone)');
const crumb = (page: Page, name: string) => map(page).getByRole('button', { name, exact: true });
const ROW = '2/rocky9-arm64';

/** Opens Stats with the map chosen before. */
async function open(page: Page, at = '/stats', theme = 'graphite') {
  await page.addInitScript((t) => {
    localStorage.setItem('stratim.stats', 'map');
    localStorage.setItem('stratim.theme', t);
  }, theme);
  await page.goto(at);
  await cells(page).first().waitFor();
  await expect(map(page).locator('.tm-m')).not.toHaveClass(/still/);
}

/** The workflows of the answer made n, of these hours. */
const made = (page: Page, n: number, of: (i: number) => number, name = (i: number) => `job-${i}`) =>
  page.route(/\/api\/v2\/stats(\?|$)/, async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as StatsReport;
    const was = json.workflows!;
    json.workflows = Array.from({ length: n }, (_, i) => {
      const w = was[i % was.length]!;
      const by = (of(i) * 3600) / w.agent_s!.reduce((a, b) => a + b, 0);
      const times = (days: number[] | undefined) => days?.map((s) => s * by);
      return { ...w, name: name(i), agent_s: times(w.agent_s), superseded_s: times(w.superseded_s) };
    });
    await route.fulfill({ response, json });
  });

/** No cell over another or out of the map, none too small to hit, and nothing makes the page go sideways. */
async function fits(page: Page, least: number) {
  const faults = () =>
    map(page)
      .locator('.tm-m')
      .evaluate((m, least) => {
        const at = m.getBoundingClientRect();
        const all = [...m.querySelectorAll('.tm-c:not(.gone)')].map((c) => c.getBoundingClientRect());
        const faults = all.flatMap((a, i) => [
          ...(Math.min(a.width, a.height) < least ? [`cell ${i} is ${a.width} by ${a.height}`] : []),
          ...(a.left < at.left - 1 || a.right > at.right + 1 || a.bottom > at.bottom + 1
            ? [`cell ${i} sticks out: ${a.left} ${a.right} ${a.bottom} of ${at.left} ${at.right} ${at.bottom}`]
            : []),
          ...all
            .slice(i + 1)
            .filter((b) => Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0.5)
            .filter((b) => Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 0.5)
            .map(() => `a cell lies on cell ${i}`),
        ]);
        const page = document.querySelector('.rp-body')!;
        if (page.scrollWidth > page.clientWidth) faults.push('the page goes sideways');
        return faults;
      }, least);
  // a window that has just changed its size: the cells follow in the next frame
  await expect.poll(faults).toEqual([]);
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

test('the list is first and its page reads no code of the map; the choice is kept', async ({ page }) => {
  const code: string[] = [];
  page.on('request', (r) => {
    if (/TimeMap/.test(r.url())) code.push(r.url());
  });
  await page.goto('/stats');
  await expect(page.getByTestId('where')).toBeVisible();
  await page.waitForTimeout(500);
  expect(code).toEqual([]);
  await page.getByRole('radio', { name: 'Map' }).click();
  await expect(cells(page).first()).toBeVisible();
  expect(code.length).toBeGreaterThan(0);
  await expect(page.getByTestId('where')).toHaveCount(0);
  await page.reload();
  await expect(cells(page).first()).toBeVisible();
  // the key for it, and what was open in one is open in the other
  await cell(page, ROW).click();
  await expect(cell(page, 'build')).toBeVisible();
  await page.keyboard.press('v');
  await expect(page.getByTestId('steps')).toContainText('build');
  await page.reload();
  await expect(page.getByTestId('where')).toBeVisible();
});

test('without the code of the map the page stands, and the list is one press away', async ({ page }) => {
  await page.route('**/TimeMap-*.js', (r) => r.abort());
  await page.goto('/stats');
  await page.getByRole('radio', { name: 'Map' }).click();
  await expect(page.getByRole('alert')).toContainText('The list has the same numbers');
  await page.getByRole('radio', { name: 'List' }).click();
  await expect(page.getByTestId('where')).toBeVisible();
});

for (const again of ['a button', 'Map chosen again'])
  test(`code of the map that could not be read once is read again: ${again}`, async ({ page }) => {
    await page.route('**/TimeMap-*.js', (r) => r.abort());
    await page.goto('/stats');
    await page.getByRole('radio', { name: 'Map' }).click();
    const failed = page.getByRole('alert').filter({ hasText: 'could not be loaded' });
    await expect(failed).toBeVisible();
    await page.unroute('**/TimeMap-*.js');
    if (again === 'a button') await failed.getByRole('button', { name: 'Try again' }).click();
    else {
      await page.getByRole('radio', { name: 'List' }).click();
      await page.getByRole('radio', { name: 'Map' }).click();
    }
    await expect(cells(page).first()).toBeVisible();
    await expect(failed).toHaveCount(0);
  });

const DAYS_84 = async (page: Page) => {
  await page.locator('[data-filter=last]').click();
  await page.getByRole('menuitemradio', { name: /84 days/ }).click();
};
for (const way of ['the way above', 'Esc'])
  test(`what was chosen within a level stays on the way out: ${way}`, async ({ page }) => {
    const out = (name: string) =>
      way === 'Esc' ? page.keyboard.press('Escape') : crumb(page, name).click({ timeout: 5000 });
    await open(page);
    await cell(page, ROW).click();
    await expect(cell(page, 'build')).toBeVisible();
    await DAYS_84(page);
    await expect(map(page).locator('.tm-h')).toContainText('in 84 days');
    await page.getByRole('radio', { name: 'Superseded' }).click();
    await out('All workflows');
    await expect(map(page).getByRole('status')).toHaveText(/^\d+ workflows$/);
    await expect(map(page).locator('.tm-h')).toContainText('superseded in 84 days');
    await expect(page).toHaveURL(/\/stats\?(?=.*days=84)(?=.*mode=superseded)(?!.*open)/);
    await expect(cell(page, ROW)).toBeFocused();

    // two levels deep, one at a time
    await page.getByRole('radio', { name: 'Agent time' }).click();
    await smaller(page).click();
    await cells(page).first().click();
    await expect(crumb(page, 'Smaller ones')).toBeVisible();
    await page.locator('[data-filter=last]').click();
    await page.getByRole('menuitemradio', { name: /56 days/ }).click();
    await expect(map(page).locator('.tm-h')).toContainText('in 56 days');
    await out('Smaller ones');
    await expect(map(page).getByRole('status')).toHaveText(/smaller workflows/);
    await expect(map(page).locator('.tm-h')).toContainText('in 56 days');
    await out('All workflows');
    await expect(map(page).getByRole('status')).toHaveText('12 workflows');
    await expect(map(page).locator('.tm-h')).toContainText('in 56 days');
    await expect(page).toHaveURL(/\/stats\?days=56$/);
  });

test('the browser goes back to the address as it was, and a way out leads to what one sees', async ({ page }) => {
  await open(page);
  await cell(page, ROW).click();
  await expect(cell(page, 'build')).toBeVisible();
  await DAYS_84(page);
  await page.goBack();
  await expect(map(page).getByRole('status')).toHaveText('12 workflows');
  await expect(map(page).locator('.tm-h')).toContainText('in 28 days');
  // forward is to the steps of 84 days: out of them to the workflows of as many
  await page.goForward();
  await expect(map(page).locator('.tm-h')).toContainText('in 84 days');
  await crumb(page, 'All workflows').click();
  await expect(map(page).getByRole('status')).toHaveText('12 workflows');
  await expect(map(page).locator('.tm-h')).toContainText('in 84 days');
});

test('of fewer repositories one is at the top, and stays there when they are all shown again', async ({ page }) => {
  await open(page);
  await smaller(page).click();
  await expect(crumb(page, 'All workflows')).toBeVisible();
  const choose = async () => {
    await page.locator('button.scope').click();
    await page
      .getByRole('menuitemcheckbox', { name: /stratim/ })
      .first()
      .click();
    await page.keyboard.press('Escape');
  };
  await choose();
  await expect(crumb(page, 'All workflows')).toHaveCount(0);
  await expect(map(page).getByRole('status')).toHaveText(/^\d+ workflows$/);
  await choose();
  await expect(map(page).getByRole('status')).toHaveText(/^\d+ workflows$/);
});

test('where fewer are drawn, none of them too small, the ways out are those of what is drawn', async ({ page }) => {
  await page.route('**/stats/steps*', async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as { steps: StatsStep[] };
    // of the superseded ones three, all large
    json.steps.forEach((s, i) => (s.superseded_s = s.superseded_s?.map(() => (i < 3 ? 600 : 0))));
    await route.fulfill({ response, json });
  });
  await open(page);
  await cell(page, ROW).click();
  await expect(cell(page, 'build')).toBeVisible();
  await smaller(page).click();
  await expect(map(page).getByRole('status')).toHaveText(/smaller steps/);
  await page.getByRole('radio', { name: 'Superseded' }).click();
  await expect(map(page).getByRole('status')).toHaveText('rocky9-arm64: 3 steps');
  await expect(crumb(page, 'rocky9-arm64')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(map(page).getByRole('status')).toHaveText(/^\d+ workflows$/);
  await expect(page).toHaveURL(/\/stats\?mode=superseded$/);
});

test('steps that come late leave the focus where one has gone', async ({ page }) => {
  let read = () => {};
  const wait = new Promise<void>((done) => (read = done));
  await page.route('**/stats/steps*', async (r) => {
    await wait;
    await r.continue();
  });
  await open(page);
  await cell(page, ROW).click();
  await expect(map(page)).toContainText('Reading the steps');
  const gone = page.locator('[data-filter=last]');
  await gone.focus();
  read();
  await expect(cell(page, 'build')).toBeVisible();
  await expect(gone).toBeFocused();
});

test('v keeps the row that has the focus, in the map and in the list', async ({ page }) => {
  await page.goto('/stats');
  await expect(page.getByTestId('where')).toBeVisible();
  for (let i = 0; i < 3; i++) await page.keyboard.press('j');
  const row = page.locator('[data-row]:focus');
  const key = (await row.getAttribute('data-row'))!;
  expect(key).not.toBe(ROW);
  for (const view of ['map', 'where', 'map', 'where']) {
    await page.keyboard.press('v');
    await expect(page.getByTestId(view).locator('[data-row]:focus')).toHaveAttribute('data-row', key);
  }
});

test.describe('the numbers', () => {
  // [name, hours of the last 7 days, of the 7 before, of the 14 before those, a part superseded]: 200h in all
  const MADE = [
    ['large', 30, 20, 50, 0.25],
    ['middle', 10, 14, 30, 0],
    ['third', 9, 9, 18, 0.5],
    ['tiny-1', 0.8, 0.5, 1.1, 0],
    ['tiny-2', 0.5, 0.5, 1.2, 0],
    ['tiny-3', 0.5, 0.5, 1, 0],
    ['tiny-4', 0.4, 0.6, 0.8, 0],
    ['tiny-5', 0.2, 0.4, 1, 0],
  ] as const;
  const says = (page: Page, key: string, what: string | RegExp) =>
    expect(cell(page, key)).toHaveAccessibleName(what instanceof RegExp ? what : new RegExp(': ' + what));

  test('of a cell: its time, its share of all, this week and the one before', async ({ page }) => {
    await page.route(/\/api\/v2\/stats(\?|$)/, async (route) => {
      const response = await route.fetch();
      const json = (await response.json()) as StatsReport;
      const base = json.workflows![0]!;
      json.workflows = MADE.map(([name, now, before, first, part]) => {
        const agent_s = Array.from(
          { length: 28 },
          (_, d) => (d >= 21 ? now / 7 : d >= 14 ? before / 7 : first / 14) * 3600,
        );
        return { ...base, name, agent_s, superseded_s: agent_s.map((s) => s * part) };
      });
      await route.fulfill({ response, json });
    });
    await open(page);
    await expect(map(page).locator('.tm-h')).toContainText('200h in 28 days');
    await says(page, '2/large', 'Agent time 100h · 50%, Superseded 25h · 25%, .*Last 7 days 30h, was 20h,');
    await says(page, '2/middle', 'Agent time 54h · 27%, Superseded none, .*Last 7 days 10h, was 14h,');
    await says(page, '2/third', 'Agent time 36h · 18%, Superseded 18h · 50%, .*Last 7 days 9.0h, no change,');
    await expect(smaller(page)).toHaveAccessibleName(
      /^4 smaller workflows: Agent time 7.6h · 4%, Superseded none, .*Last 7 days 1.6h, was 2.0h/,
    );
    await smaller(page).click();
    // of all of it still, not of the smaller ones
    await expect(map(page).locator('.tm-h')).toContainText('7.6h in 28 days');
    await says(page, '2/tiny-2', 'Agent time 2.2h · 1%, .*Last 7 days 30m, no change,');
    await says(page, '2/tiny-5', 'Agent time 1.6h · 0.8%, .*Last 7 days 12m, was 24m,');
    await expect(cell(page, '2/tiny-5')).toContainText('0.8%');
    await page.keyboard.press('Escape');
    await page.getByRole('radio', { name: 'Superseded' }).click();
    await says(page, '2/large', 'Superseded 25h · 58%, Of its agent time 25%, .*Last 7 days 7.5h, was 5.0h');
    await says(page, '2/third', 'Superseded 18h · 42%, Of its agent time 50%, .*Last 7 days 4.5h, no change');
  });

  for (const [by, mode] of [
    ['workflow', ''],
    ['workflow', 'superseded'],
    ['event', ''],
    ['arch', ''],
  ])
    test(`are those of the list: by ${by} ${mode}`, async ({ page }) => {
      const at = `/stats?by=${by}${mode && '&mode=' + mode}`;
      await page.goto(at);
      const list = page.getByTestId('where');
      await expect(list).toBeVisible();
      const more = page.getByTestId('more-workflows');
      if (await more.count()) await more.click();
      const rows = await list.locator('.tr').evaluateAll((all) =>
        all.map((r) => {
          const text = (s: string) => r.querySelector(s)!.textContent!;
          return [(r as HTMLElement).dataset.row!, text('.r.h'), text('.r.m:not(.x)')] as const;
        }),
      );
      expect(rows.length).toBeGreaterThan(1);
      await page.getByRole('radio', { name: 'Map' }).click();
      await cells(page).first().waitFor();
      const seen = new Map<string, string>();
      for (;;) {
        for (const c of await cells(page).all())
          seen.set((await c.getAttribute('data-key'))!, (await c.getAttribute('aria-label'))!);
        if (!(await smaller(page).count())) break;
        const before = await map(page).getByRole('status').textContent();
        await smaller(page).click();
        await expect(map(page).getByRole('status')).not.toHaveText(before!);
      }
      for (const [key, time, part] of rows) {
        const [, hours, share] = /: (?:Agent time|Superseded) (\S+) · <?([\d.]+)%/.exec(seen.get(key)!)!;
        expect([key, hours]).toEqual([key, time]);
        // the list has a median in the place of the share of a workflow
        if (by !== 'workflow') expect([key, Math.round(Number(share)) + '%']).toEqual([key, part]);
        if (mode) expect(seen.get(key)).toContain(`Of its agent time ${part},`);
      }
    });
});

test('into the steps and the smaller ones, and out: Back, Esc and the ways above', async ({ page }) => {
  await open(page);
  await cell(page, ROW).click();
  await expect(cell(page, 'build')).toBeVisible();
  await expect(page).toHaveURL(/open=2\/rocky9-arm64/);
  await expect(page.locator('.ans .dc-lg')).toContainText('rocky9-arm64');
  await smaller(page).click();
  await expect(map(page).getByRole('status')).toHaveText(/rocky9-arm64: \d+ smaller steps/);
  await expect(cell(page, 'build')).toHaveCount(0);
  await page.goBack();
  await expect(cell(page, 'build')).toBeVisible();
  await page.goBack();
  await expect(cell(page, ROW)).toBeVisible();
  await expect(page).toHaveURL(/\/stats$/);

  // one level up each, the focus on the cell that led in
  await smaller(page).click();
  await expect(crumb(page, 'All workflows')).toBeVisible();
  await cells(page).first().click();
  await expect(crumb(page, 'Smaller ones')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(crumb(page, 'Smaller ones')).toHaveCount(0);
  await expect(cells(page).first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(crumb(page, 'All workflows')).toHaveCount(0);
  await expect(smaller(page)).toBeFocused();

  // all the way at once leaves no steps behind
  await cell(page, ROW).click();
  await smaller(page).click();
  await crumb(page, 'rocky9-arm64').click();
  await expect(cell(page, 'build')).toBeVisible();
  await smaller(page).click();
  await crumb(page, 'All workflows').click();
  await expect(cell(page, ROW)).toBeFocused();
  await expect(page).toHaveURL(/\/stats$/);
  expect(await page.evaluate(() => (history.state as { __TSR_index: number }).__TSR_index)).toBe(0);
});

test('from an address with a workflow open the ways out lead to all of them', async ({ page }) => {
  await open(page, '/stats?open=' + ROW);
  await expect(cell(page, 'build')).toBeVisible();
  await smaller(page).click();
  await expect(cell(page, 'build')).toHaveCount(0);
  await page.reload();
  await expect(map(page).getByRole('status')).toHaveText(/smaller steps/);
  await crumb(page, 'All workflows').click();
  await expect(cell(page, ROW)).toBeVisible();
  await expect(page).toHaveURL(/\/stats$/);
});

test('the keyboard: one stop of Tab, the arrows to the cell beside, j and k by size', async ({ page }) => {
  await open(page);
  await page.getByRole('radio', { name: 'Workflow' }).focus();
  await page.keyboard.press('Tab');
  await expect(cells(page).first()).toBeFocused();
  await expect(page.locator('.dc-tip')).toContainText('Agent time');
  await page.keyboard.press('ArrowRight');
  const second = page.locator('.tm-c:focus');
  await expect(second).not.toHaveAttribute('data-key', ROW);
  await page.keyboard.press('ArrowLeft');
  await expect(cell(page, ROW)).toBeFocused();
  await page.keyboard.press('End');
  await expect(smaller(page)).toBeFocused();
  await page.keyboard.press('k');
  await page.keyboard.press('j');
  await expect(smaller(page)).toBeFocused();
  await page.keyboard.press('Home');
  await page.keyboard.press('Enter');
  await expect(cell(page, 'build')).toBeFocused();
  // out of it with one more Tab
  await page.keyboard.press('Shift+Tab');
  await expect(crumb(page, 'All workflows')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(cell(page, ROW)).toBeFocused();
  await page.getByRole('radio', { name: 'Map' }).focus();
  await page.keyboard.press('j');
  await expect(page.locator('.tm-c:focus')).toHaveCount(1);
});

test('to a screen reader: what the map is, all of each cell, and where one is', async ({ page }) => {
  await open(page);
  const group = map(page).getByRole('group', {
    name: /^Agent time by workflow, a map: .* The list has the same numbers/,
  });
  await expect(group).toBeVisible();
  await expect(cell(page, ROW)).toHaveAccessibleName(
    /^mariadb-corporation\/mariadb-columnstore-engine rocky9-arm64: Agent time \d+h · \d+%, Superseded .*, Runs \d+, Last 7 days \d+h, was \d+h, Median run .*, grew\. Opens its steps$/,
  );
  await expect(smaller(page)).toHaveAccessibleName(/^\d+ smaller workflows: Agent time .*Opens them$/);
  await expect(map(page).getByRole('status')).toHaveText('12 workflows');
  await cell(page, ROW).click();
  await expect(map(page).getByRole('status')).toHaveText('rocky9-arm64: 18 steps');
});

test('the pointer has a cell tell all of it, and the steps read ahead', async ({ page }) => {
  await open(page);
  const ahead = page.waitForRequest(/stats\/steps/);
  await cell(page, ROW).hover();
  await expect(page.locator('.dc-tip')).toContainText(
    /rocky9-arm64.*Agent time.*Superseded.*Runs.*Last 7 days.*Median run/,
  );
  await ahead;
  // at the right edge it stays in the window
  await page.setViewportSize({ width: 1180, height: 800 });
  await expect(map(page).locator('.tm-m')).not.toHaveClass(/still/);
  const right = map(page).locator('.tm-c').last();
  await right.hover();
  const tip = (await page.locator('.dc-tip').boundingBox())!;
  expect(tip.x + tip.width).toBeLessThanOrEqual(1180);
  expect(tip.y + tip.height).toBeLessThanOrEqual(800);
});

test('steps that cannot be read: the workflows stand, the reason is told, and it is tried again', async ({ page }) => {
  await open(page);
  await page.request.post('/__fixture/stats?mode=error');
  await cell(page, ROW).click();
  await expect(map(page).getByRole('alert')).toContainText('The steps could not be read: The store does not answer.');
  await expect(cell(page, ROW)).toBeVisible();
  await page.request.post('/__fixture/stats?mode=whole');
  await map(page).getByRole('button', { name: 'Try again' }).click();
  await expect(cell(page, 'build')).toBeVisible();
});

test('an event is told apart in the chart, pressed again it is not; superseded has its own cells', async ({ page }) => {
  await open(page);
  await page.getByRole('radio', { name: 'Event' }).click();
  await cell(page, 'push').click();
  await expect(cell(page, 'push')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.ans .dc-lg')).toContainText('Pushes');
  await page.keyboard.press('Escape');
  await expect(cell(page, 'push')).toHaveAttribute('aria-pressed', 'false');
  await page.getByRole('radio', { name: 'Superseded' }).click();
  await expect(cell(page, 'cron')).toHaveCount(0);
  await expect(map(page).locator('.tm-h')).toContainText(/\d+h superseded in 28 days/);
});

test('nothing superseded, nothing at all, no week before: said in words', async ({ page }) => {
  await page.request.post('/__fixture/stats?mode=days');
  await open(page);
  await expect(map(page)).toContainText('no week before to compare with yet');
  await expect(map(page).locator('.grew')).toHaveCount(0);
  await page.request.post('/__fixture/stats?mode=empty');
  await page.reload();
  await expect(page.getByTestId('stats-empty')).toBeVisible();
});

test.describe('the motion, in the built CSS', () => {
  /** What glides now, as [the property, the ms]. */
  const gliding = (page: Page) =>
    page.evaluate(() =>
      document
        .getAnimations()
        .filter((a) => (a.effect as KeyframeEffect).target?.matches('.tm-c:not(.gone)'))
        .map((a) => [(a as CSSTransition).transitionProperty, a.effect!.getComputedTiming().duration]),
    );
  /** Does it, and reads what glides in the frame after. */
  const during = (page: Page, press: () => Promise<void>) =>
    page
      .evaluate(() => {
        const w = window as unknown as { seen: unknown };
        w.seen = new Promise((done) => {
          const look = () => {
            const all = document
              .getAnimations()
              .filter((a) => (a.effect as KeyframeEffect).target?.matches('.tm-c:not(.gone)'))
              .map((a) => (a as CSSTransition).transitionProperty);
            if (all.includes('left') || all.includes('width')) done([...new Set(all)]);
            else requestAnimationFrame(look);
          };
          look();
        });
      })
      .then(press)
      .then(() => page.evaluate(() => (window as unknown as { seen: Promise<string[]> }).seen));

  test('cells glide on another period, mode, level and set of repositories, and do not as the page opens', async ({
    page,
  }) => {
    await open(page);
    expect(await gliding(page)).toEqual([]);
    const id = await cell(page, ROW).getAttribute('data-id');
    const period = await during(page, async () => {
      await page.locator('[data-filter=last]').click();
      await page.getByRole('menuitemradio', { name: /84 days/ }).click();
    });
    expect(period).toContain('width');
    // the same element still: it has glided, not been drawn anew
    expect(await cell(page, ROW).getAttribute('data-id')).toBe(id);
    expect(await during(page, () => page.getByRole('radio', { name: 'Superseded' }).click())).toContain('width');
    await page.getByRole('radio', { name: 'Agent time' }).click();
    await expect.poll(() => gliding(page)).toEqual([]);
    expect(await during(page, () => cell(page, ROW).click())).toContain('height');
    // the words wait for their cell
    const words = await cell(page, 'build')
      .locator('.tm-l')
      .evaluate((l) => getComputedStyle(l).transitionDelay);
    expect(words).toBe('0.36s');
    await page.goBack();
    await expect.poll(() => gliding(page)).toEqual([]);
    const repos = await during(page, async () => {
      await page.locator('button.scope').click();
      await page
        .getByRole('menuitemcheckbox', { name: /stratim/ })
        .first()
        .click();
    });
    expect(repos).toContain('width');
  });

  test('of another period the steps glide too, with no way over all workflows', async ({ page }) => {
    await open(page, '/stats?open=' + ROW);
    await expect(cell(page, 'build')).toBeVisible();
    await page.route('**/stats/steps*', async (r) => {
      await new Promise((done) => setTimeout(done, 400));
      await r.continue();
    });
    const back = page.evaluate(
      () =>
        new Promise<boolean>((done) => {
          const o = new MutationObserver(() => document.querySelector('[data-key="2/rocky9-amd64"]') && done(true));
          o.observe(document.querySelector('.stats')!, { childList: true, subtree: true, attributes: true });
          setTimeout(() => done(false), 1500);
        }),
    );
    await page.locator('[data-filter=last]').click();
    await page.getByRole('menuitemradio', { name: /56 days/ }).click();
    await expect(map(page).locator('.tm-h')).toContainText('in 56 days');
    expect(await back).toBe(false);
  });

  test('with less motion asked for nothing glides, and all is there at once', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await open(page);
    await cell(page, ROW).click();
    await expect(cell(page, 'build')).toBeVisible();
    expect(await gliding(page)).toEqual([]);
    await expect(cell(page, 'build').locator('.tm-l')).toHaveCSS('opacity', '1');
  });
});

for (const theme of THEMES)
  test(`the words can be read, and what grew is seen without its color: ${theme}`, async ({ page }) => {
    await open(page, '/stats', theme);
    const low = await map(page).evaluate((m) => {
      const pen = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!;
      const light = () => {
        const [r, g, b] = [...pen.getImageData(0, 0, 1, 1).data].map((v) => {
          const c = v / 255;
          return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
      };
      const ratio = (el: Element) => {
        const chain: Element[] = [];
        for (let e: Element | null = el; e; e = e.parentElement) chain.unshift(e);
        for (const e of chain) {
          pen.fillStyle = getComputedStyle(e).backgroundColor;
          pen.fillRect(0, 0, 1, 1);
        }
        const under = light();
        pen.fillStyle = getComputedStyle(el).color;
        pen.fillRect(0, 0, 1, 1);
        const text = light();
        return (Math.max(under, text) + 0.05) / (Math.min(under, text) + 0.05);
      };
      return [...m.querySelectorAll('.tm-c b, .tm-c span, .tm-c .tag, .tm-h :is(b, .end, span), .tm-k span')]
        .filter((e) => [...e.childNodes].some((n) => n.nodeType === 3 && n.textContent!.trim()))
        .map((e) => [e.textContent, ratio(e)] as const)
        .filter(([, r]) => r < 4.5);
    });
    expect(low).toEqual([]);
    const grew = map(page).locator('.tm-c.grew');
    expect(await grew.count()).toBeGreaterThan(0);
    for (const c of await grew.all()) await expect(c.locator('.tm-g')).toHaveCount(1);
  });

const SETS: Record<string, [number, (i: number) => number]> = {
  'one workflow': [1, () => 40],
  'one giant and many tiny': [60, (i) => (i ? 0.2 : 900)],
  'a long tail': [40, (i) => 200 * 0.85 ** i],
  '200 of one size': [200, () => 3],
};
for (const [set, [n, of]] of Object.entries(SETS))
  test(`${set}: each cell can be hit, and tells its name`, async ({ page }) => {
    await made(page, n, of, (i) => (i ? `job-${i}` : LONG_NAME));
    await open(page);
    await fits(page, 22);
    await expect(map(page).locator(`.tm-c[data-key$="${LONG_NAME}"]`)).toHaveAccessibleName(new RegExp(LONG_NAME));
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(map(page).locator('.tm-m')).not.toHaveClass(/still/);
    await fits(page, 22);
  });

test('a name goes on in the next line after - _ : and / alone; a longer word is cut', async ({ page }) => {
  const NAMES = [
    'cpimportandexport',
    'mtr:columnstore/extraordinarily',
    'under_scored_suites',
    'windows-2025-packages',
  ];
  await made(
    page,
    40,
    (i) => 60 - i,
    (i) => NAMES[i % 4]! + (i > 3 ? '-' + i : ''),
  );
  await open(page);
  for (const width of [1920, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(map(page).locator('.tm-m')).not.toHaveClass(/still/);
    const broken = await map(page).evaluate((m) =>
      [...m.querySelectorAll('.tm-c:not(.gone) .tm-n b')].flatMap((b) =>
        [...b.childNodes].flatMap((n) => {
          const parts = [...(n.textContent ?? '').matchAll(/[^-_:/ ]+/g)];
          return parts.flatMap((p) => {
            const r = document.createRange();
            r.setStart(n, p.index);
            r.setEnd(n, p.index + p[0].length);
            return new Set([...r.getClientRects()].map((c) => Math.round(c.top))).size > 1 ? [p[0]] : [];
          });
        }),
      ),
    );
    expect(broken).toEqual([]);
  }
});

test('the names of steps that begin alike differ where there is little room', async ({ page }) => {
  await page.route('**/stats/steps*', async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as { steps: StatsStep[] };
    json.steps = json.steps.map((s, i) => ({ ...s, name: `mtr: columnstore/suite-${i}` }));
    await route.fulfill({ response, json });
  });
  await open(page, '/stats?open=' + ROW);
  await expect(cell(page, 'mtr: columnstore/suite-9')).toHaveText(/^\s*suite-9/);
  await expect(cell(page, 'mtr: columnstore/suite-0')).toContainText('mtr: columnstore/suite-0');
});
