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

// cspell:ignore bsel poolallocator
// The groups of a log: its commands, what a tool marked, and the after of the step.
import { test, expect, type Page } from '@playwright/test';
import type { GroupsMode } from '../fixtures/groups.ts';
import { contrast } from './contrast.ts';

const STEP = 9118 * 1000 + 4;
/** One of a pipeline that runs, whose page counts the time. */
const LIVE = 9119 * 1000 + 4;
const urlOf = (step: number) =>
  `/r/mariadb-corporation/mariadb-columnstore-engine/p/${step === LIVE ? 4519 : 4518}?step=${step}`;
const stepOf = (log: GroupsMode) => (log.startsWith('running') ? LIVE : STEP);

const give = (page: Page, log: GroupsMode, pending = 0, more = '') =>
  page.request.post(`/__fixture/groups?step=${stepOf(log)}&log=${log}&pending=${pending}${more}`);
/** Moves are drawn with the next frame. */
const drawn = (page: Page) =>
  page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => requestAnimationFrame(() => r()))));

async function open(
  page: Page,
  log: GroupsMode,
  { width = 1440, height = 900, pending = 0, more = '', how = '' } = {},
) {
  await page.setViewportSize({ width, height });
  await page.request.post('/__fixture/reset?live=0');
  await give(page, log, pending, how);
  await page.goto(urlOf(stepOf(log)) + more);
  await expect(rowsOf(page).first()).toBeVisible();
}

const rowsOf = (page: Page) => page.getByTestId('log').locator('.ln');
const head = (page: Page, name: string | RegExp) =>
  page.getByTestId('log').getByRole('button', { name, expanded: undefined });
const line = (page: Page, n: number) => page.getByTestId('log').locator(`.ln[data-n="${n}"]`);

/** The rows as they are read down the window: "+" folded, "-" open, "=" at its top, else the number of the line. */
const read = (page: Page) =>
  page.getByTestId('log').evaluate((log) => {
    const box = log.getBoundingClientRect();
    return [...log.querySelectorAll('.ln:not(.under)')]
      .map((row) => ({ row, r: row.getBoundingClientRect() }))
      .filter(({ r }) => r.bottom > box.top && r.top < box.bottom)
      .sort((a, b) => a.r.top - b.r.top || Number(b.row.matches('.up')) - Number(a.row.matches('.up')))
      .map(({ row, r }) => {
        const b = row.querySelector('.gt');
        const sign = !b ? '' : row.matches('.up') ? '=' : b.getAttribute('aria-expanded') === 'true' ? '-' : '+';
        const name = b
          ? b.querySelector('.gn')!.textContent!.split(' ').slice(0, 2).join(' ')
          : row.getAttribute('data-n')!;
        return { is: sign + name, top: r.top - box.top, bottom: r.bottom - box.top, height: box.height };
      });
  });
const names = async (page: Page) => (await read(page)).map((r) => r.is);
const topOf = async (page: Page, is: string) => (await read(page)).find((r) => r.is.replace(/^[-+=]/, '') === is)?.top;

const FOLDED = [
  '+apt-get update',
  '+apt-get install',
  '+cmake -S',
  '+cmake --build',
  '+touch build/done',
  '+ctest --test-dir',
];

/** Every line is whole or under the header that stands at the top: none is cut by it. */
async function expectWhole(page: Page) {
  const rows = await read(page);
  const up = rows.find((r) => r.is.startsWith('='));
  if (!up) return false;
  expect(up.top).toBe(0);
  const cut = rows.filter(
    (r) => r !== up && r.top < up.bottom && r.bottom > up.bottom && r.is !== up.is.replace('=', '-'),
  );
  // a line that wraps may be cut between its rows, a header not
  expect(cut.filter((r) => /^[-+]/.test(r.is) || (up.bottom - r.top) % 22 !== 0)).toEqual([]);
  return true;
}

for (const width of [1440, 390, 360])
  test(`a step that passed is a table of contents, ${width} px wide`, async ({ page }) => {
    const windows: string[] = [];
    page.on('request', (r) => r.url().includes('/log?') && windows.push(r.url()));
    await open(page, 'passed', { width });
    expect(await names(page)).toEqual(FOLDED);
    expect(windows, 'no line is asked for').toEqual([]);
    const build = head(page, /cmake --build/);
    await expect(build).toHaveAttribute('aria-expanded', 'false');
    await expect(build).toContainText('39m 52s');
    if (width === 1440) await expect(build).toContainText('402 lines');
    else
      for (const b of await page.locator('.gh .gt').all())
        expect((await b.boundingBox())!.height, 'for a finger').toBeGreaterThanOrEqual(44);

    const was = await read(page);
    await build.click();
    await expect(line(page, 61).locator('.x')).toContainText('unit_001');
    const now = await read(page);
    expect(
      now.slice(0, 4).map((r) => r.top),
      'nothing over it moves',
    ).toEqual(was.slice(0, 4).map((r) => r.top));
    expect(now.slice(3, 6).map((r) => r.is)).toEqual(['-cmake --build', '61', '62']);
    await build.click();
    expect(await read(page)).toEqual(was);
    const over = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(over).toBeLessThanOrEqual(0);
  });

for (const width of [1440, 390])
  test(`a step that failed opens at its cause, the rest is folded, ${width} px wide`, async ({ page }) => {
    await open(page, 'failed', { width });
    await expect(line(page, 505)).toBeInViewport({ ratio: 1 });
    await expect(line(page, 505)).toHaveClass(/\bhit\b/);
    const rows = await names(page);
    expect(rows[0]).toBe('=poolallocator --gtest_color=yes');
    await expect(page.locator('.gh.up')).toHaveClass(/\bbad\b/);
    await expectWhole(page);

    // the lines go by whole under the header, and it goes as its own place comes
    await page.getByTestId('log').hover();
    let stuck = 0;
    for (let i = 0; i < 60; i++) {
      await page.mouse.wheel(0, -37);
      await drawn(page);
      if (await expectWhole(page)) stuck++;
    }
    expect(stuck).toBeGreaterThan(5);
    expect((await names(page)).slice(0, 5)).toEqual([...FOLDED.slice(0, 4), '-poolallocator --gtest_color=yes']);
  });

test('from the header at the top the group folds, and that is where it was', async ({ page }) => {
  await open(page, 'big');
  await expect(line(page, 200_100)).toBeInViewport();
  await page.locator('.gh.up .gt').click();
  const rows = await read(page);
  expect(rows[0]).toMatchObject({ is: '+cmake --build', top: 0 });
  await expect(line(page, 199_951)).toHaveClass(/\bhit\b/);
  await expect(line(page, 199_951)).toContainText('First cause');
});

for (const width of [1440, 390])
  test(`near the end of a log a group folds in its place too, ${width} px wide`, async ({ page }) => {
    await open(page, 'big', { width });
    await page.getByTestId('log').focus();
    await page.keyboard.press('End');
    const last = line(page, 299_551).locator('.gt'); // the third before the last
    await expect(last).toBeVisible();
    await last.click();
    await expect(last).toHaveAttribute('aria-expanded', 'true');
    // to where its lines end, a bit under the middle
    const { height } = (await page.getByTestId('log').boundingBox())!;
    await page.getByTestId('log').hover();
    const top = (await page.getByTestId('log').boundingBox())!.y;
    for (let i = 0; i < 80 && (await last.boundingBox())!.y - top > height * 0.7; i++) {
      await page.mouse.wheel(0, 22);
      await drawn(page);
    }
    const at = (await last.boundingBox())!.y;
    await last.click();
    await expect(last).toHaveAttribute('aria-expanded', 'false');
    expect((await last.boundingBox())!.y).toBe(at);
    expect((await names(page)).at(-1)).toBe('+cmake --build');
    // the blank goes as one moves up, and does not come back
    await page.mouse.wheel(0, -400);
    await drawn(page);
    await page.mouse.wheel(0, 4000);
    await drawn(page);
    const end = (await read(page)).at(-1)!;
    expect(end.height - end.bottom).toBeLessThanOrEqual(6);
  });

test('the keyboard folds and opens, and keeps its place', async ({ page }) => {
  await open(page, 'passed', { height: 1700 });
  const cmake = head(page, /cmake -S/);
  await cmake.focus();
  for (const key of ['Enter', ' ', 'Enter', ' ']) {
    await page.keyboard.press(key);
    await expect(cmake).toBeFocused();
  }
  await expect(cmake).toHaveAttribute('aria-expanded', 'false');
  await page.keyboard.press('Enter');
  await head(page, /cmake --build/).press('Enter');
  await cmake.focus();
  // it goes on as the header at the top, and once it is gone the log has the focus
  for (let i = 0; i < 10; i++) await page.keyboard.press('ArrowDown');
  await expect(page.locator('.gh.up')).toContainText('cmake -S');
  await expect(cmake).toBeFocused();
  await page.keyboard.press('PageDown');
  await page.keyboard.press('PageDown');
  await expect(page.getByTestId('log')).toBeFocused();
});

for (const width of [1440, 390])
  test(`the after of a step and groups in a group, ${width} px wide`, async ({ page }) => {
    await open(page, 'nested', { width });
    const want = ['-bootstrap_mcs.sh --install', '2', '+Configure', '+Build', '+Test', '144', '+after:'];
    expect(await names(page)).toEqual(want);
    await expect(page.getByTestId('after-bar')).toHaveCount(0);
    const after = head(page, /after:/);
    await expect(after).toContainText('exit 0');
    await expect(after).toContainText('21s');
    await after.click();
    expect((await names(page)).slice(-3)).toEqual(['-after:', '+tail -n', '+echo copied']);
    await head(page, /^Build/).click();
    expect((await names(page)).slice(3, 6)).toEqual(['-Build', '51', '52']);
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/groups-nested-${width}.png` });
  });

test('one command has no header', async ({ page }) => {
  await open(page, 'single');
  expect((await names(page)).slice(0, 3)).toEqual(['1', '2', '3']);
  await expect(page.locator('.gh')).toHaveCount(0);
});

for (const width of [1440, 390])
  test(`a search tells what is folded and opens it, ${width} px wide`, async ({ page }) => {
    await open(page, 'passed', { width });
    if (width < 500) await page.getByTestId('grep').click();
    await page.getByTestId('grep').fill('Linking');
    await page.keyboard.press('Enter');
    await expect(line(page, 461)).toBeInViewport();
    await expect(line(page, 461).locator('mark')).toHaveText('Linking');
    await expect(head(page, /cmake --build/)).toHaveAttribute('aria-expanded', 'true');
    await head(page, /cmake --build/).click();
    await expect(head(page, /cmake --build/)).toContainText('1 found');
    await expect(head(page, /ctest/)).not.toContainText('found');
    // a line picked in it is told of too
    if (width > 500) await expect(line(page, 60)).toHaveClass(/\bsel\b/);
  });

test('a link opens the group of its lines, and what is folded is copied too', async ({
  page,
  context,
  browserName,
}) => {
  await open(page, 'passed', { more: '&L=55-470' });
  await expect(line(page, 55)).toBeInViewport();
  await expect(line(page, 60)).toHaveClass(/\bsel\b/);
  expect(await names(page)).toContain('+cmake --build');
  await expect(line(page, 465)).toHaveClass(/\bsel\b/);
  if (browserName !== 'chromium') return;
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.getByTestId('copy-lines').click();
  await expect(page.getByTestId('copy-lines')).toContainText('Copied');
  const text = await page.evaluate(() => navigator.clipboard.readText());
  expect(text.trimEnd().split('\n')).toHaveLength(416);
});

for (const width of [1440, 390])
  test(`groups that come late fold nothing and move nothing, ${width} px wide`, async ({ page }) => {
    // the asks of the first 300 ms, and the one after 3 s
    await open(page, 'nested', { width, pending: 4 });
    await expect(line(page, 144)).toBeInViewport();
    const was = (await read(page)).map(({ top, bottom }) => ({ top, bottom }));
    const lines = await names(page);
    await expect(line(page, 145).locator('.gt')).toBeVisible({ timeout: 8000 });
    expect((await read(page)).map(({ top, bottom }) => ({ top, bottom }))).toEqual(was);
    expect(lines).toContain('145');
    expect(await names(page)).toContain('-tail -n');
    // each of them folds then
    const at = await topOf(page, 'tail -n');
    if (width < 500) {
      // under a finger it is as high as another
      const box = (await line(page, 145).locator('.gt').boundingBox())!;
      await page.mouse.click(box.x + 50, box.y - 8);
    } else await head(page, /^tail/).click();
    expect(await names(page)).toContain('+tail -n');
    const rows = await read(page);
    const blank = rows[0]!.height - rows.at(-1)!.bottom;
    // it stays, unless too much of the window would be blank
    if (Math.abs(blank - 0.4 * rows[0]!.height) > 22) expect(await topOf(page, 'tail -n')).toBe(at);
    else expect(await topOf(page, 'tail -n')).toBeGreaterThanOrEqual(at!);
  });

test('groups that come at the second ask are in time', async ({ page }) => {
  await open(page, 'passed', { pending: 2 });
  expect(await names(page)).toEqual(FOLDED);
});

test('in a log that runs new groups come below, and what was open stays', async ({ page }) => {
  await open(page, 'running');
  await expect(line(page, 300)).toBeInViewport();
  const build = head(page, /cmake --build/);
  await expect(build).toHaveAttribute('aria-expanded', 'true');
  const time = await build.locator('.of').first().textContent();
  await expect.poll(() => build.locator('.of').first().textContent(), 'its time goes on').not.toBe(time);
  await page.getByTestId('follow').click();
  const was = await read(page);
  await give(page, 'running-on');
  await expect(page.getByTestId('log-note')).toContainText('480 lines', { timeout: 8000 });
  expect((await read(page)).slice(0, was.length), 'more lines come below').toEqual(was);
  await page.getByTestId('follow').click();
  await expect(line(page, 480)).toBeInViewport();
  const rows = await names(page);
  expect(rows).toContain('-touch build/done');
  expect(rows).toContain('462');
});

test('groups that the server finds anew stay as they are', async ({ page }) => {
  await open(page, 'running');
  await page.getByTestId('follow').click();
  await page.getByTestId('log').press('Home');
  const was = await names(page);
  expect(was[0]).toBe('+apt-get update');
  const asks: number[] = [];
  page.on('response', (r) => r.url().endsWith('/log/meta') && asks.push(Date.now()));
  await give(page, 'running', 2);
  await page.evaluate(() => {
    const w = window as unknown as { least: number };
    w.least = Infinity;
    const look = () => {
      w.least = Math.min(w.least, document.querySelectorAll('[data-testid=log] .gh').length);
      requestAnimationFrame(look);
    };
    look();
  });
  const heads = await page.locator('[data-testid=log] .gh').count();
  await expect.poll(() => asks.length, { timeout: 8000 }).toBeGreaterThanOrEqual(3);
  expect(asks[2]! - asks[0]!, 'asked again at once').toBeLessThan(1500);
  expect(await page.evaluate(() => (window as unknown as { least: number }).least)).toBe(heads);
  expect(await names(page)).toEqual(was);
});

/** By its row in the tree. */
async function toStep(page: Page, id: number) {
  await page.locator(`[data-step="${id}"]`).first().click();
  await expect(page).toHaveURL(new RegExp(`step=${id}\\b`));
}

test('back on a step that runs, the commands that ended meanwhile are folded', async ({ page }) => {
  await open(page, 'running');
  await expect(line(page, 300)).toBeInViewport();
  await toStep(page, LIVE + 1);
  await give(page, 'running-on');
  // the answer of now is waited for, and not what is known from before
  await page.route('**/log/meta', async (route) => {
    await new Promise((r) => setTimeout(r, 100));
    await route.continue();
  });
  await toStep(page, LIVE);
  await expect(page.getByTestId('log-note')).toContainText('480 lines');
  await page.getByTestId('follow').click();
  await page.getByTestId('log').press('Home');
  expect((await names(page)).slice(0, 5)).toEqual(FOLDED.slice(0, 5));
});

test('a step that ended while another was open is read again', async ({ page }) => {
  await open(page, 'running');
  await expect(line(page, 300)).toBeInViewport();
  await toStep(page, LIVE + 1);
  await page.request.post(`/__fixture/groups?step=${LIVE}&log=passed`);
  await page.request.post(`/__fixture/after?step=${LIVE}`);
  await page.waitForTimeout(500);
  await toStep(page, LIVE);
  await expect(page.getByTestId('log-note')).toContainText('527 lines');
  expect(await names(page)).toEqual(FOLDED);
  // the page of lines that had not all of them
  await head(page, /ctest/).click();
  await page.getByTestId('log').press('End');
  await expect(line(page, 527).locator('.x')).not.toHaveText(/^·?$/);
});

/** The text that "Copy lines" gives. */
async function copied(page: Page) {
  await page.getByTestId('copy-lines').click();
  return page.evaluate(() => (window as unknown as { copied: string }).copied.trimEnd().split('\n'));
}
const keepCopies = (page: Page) =>
  page.addInitScript(() =>
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: async (t: string) => void ((window as unknown as { copied: string }).copied = t) },
    }),
  );

test('a folded header stands for all its lines where a range ends, begins, or is it', async ({ page }) => {
  await keepCopies(page);
  await open(page, 'nested');
  await page.getByTestId('log').press('Home');
  const number = (n: number) => line(page, n).locator('.n');
  const range = page.locator('.sel-bar');
  await number(2).click();
  await number(97).click({ modifiers: ['Shift'] });
  await expect(range).toContainText('2–143');
  const all = await copied(page);
  expect(all).toHaveLength(142);
  expect(all.at(-2)).toBe('Test: line 45 of the part');
  // begins at one
  await number(50).click();
  await expect(range).toContainText('50–96');
  expect(await copied(page)).toHaveLength(47);
  await number(2).click({ modifiers: ['Shift'] });
  await expect(range).toContainText('2–96');
  await number(144).click({ modifiers: ['Shift'] });
  await expect(range).toContainText('50–144');
  // is one, and is let go of by the same click
  await number(97).click();
  await expect(range).toContainText('97–143');
  await number(97).click();
  await expect(range).toHaveCount(0);
  // all of it stays in the range, also once it is open
  await number(97).click();
  await head(page, 'Test').click();
  await number(2).click({ modifiers: ['Shift'] });
  await expect(range).toContainText('2–143');
});

test('on a phone the header that is tapped ends the range', async ({ page }) => {
  await keepCopies(page);
  await open(page, 'nested', { width: 390 });
  await page.getByTestId('log').press('Home');
  await line(page, 2).click();
  await page.getByRole('button', { name: 'Extend' }).click();
  await head(page, 'Build').click();
  await expect(head(page, 'Build')).toHaveAttribute('aria-expanded', 'false');
  await expect(page).toHaveURL(/[?&]L=2-96$/);
  expect(await copied(page)).toHaveLength(95);
  // and then it opens again
  await head(page, 'Build').click();
  await expect(head(page, 'Build')).toHaveAttribute('aria-expanded', 'true');
});

for (const at of [100, 98, 60, 52])
  test(`on a phone no header is cut by the one over it, at line ${at}`, async ({ page }) => {
    await open(page, 'nested', { width: 390, height: 844, more: `&L=${at}` });
    await expect(line(page, at)).toBeInViewport();
    expect(await expectWhole(page)).toBe(true);
    for (let i = 0; i < 12; i++) {
      await page.getByTestId('log').press(at === 100 ? 'ArrowUp' : 'ArrowDown');
      await drawn(page);
      await expectWhole(page);
    }
  });

test('text selected over headers has their names alone', async ({ page }) => {
  await open(page, 'nested');
  await page.getByTestId('log').press('Home');
  const from = (await line(page, 2).locator('.x').boundingBox())!;
  const to = (await line(page, 144).locator('.x').boundingBox())!;
  await page.mouse.move(from.x + 2, from.y + 11);
  await page.mouse.down();
  await page.mouse.move(to.x + 100, to.y + 11, { steps: 5 });
  await page.mouse.up();
  const text = await page.evaluate(() => getSelection()!.toString());
  expect(text).toContain('Build');
  expect(text).not.toMatch(/[▶▼]|\ds|lines/);
});

for (const width of [1440, 390])
  test(`an after that failed is open and red, wherever the cause is, ${width} px wide`, async ({ page }) => {
    await open(page, 'nested', { width, how: '&exit=7' });
    await page.getByTestId('log').press('End');
    const after = head(page, /^after:/);
    await expect(after).toHaveAttribute('aria-expanded', 'true');
    await expect(head(page, /^echo copied/)).toHaveAttribute('aria-expanded', 'true');
    await expect(head(page, /^tail/)).toHaveAttribute('aria-expanded', 'false');
    await expect(page.locator('.gh.bad .gn')).toContainText(['after:', 'echo copied 3 files']);
    const red = await head(page, /^echo copied/)
      .locator('.gn')
      .evaluate((e) => getComputedStyle(e).color);
    await expect(after.getByText('exit 7')).toHaveCSS('color', red);
    // and the cause
    await page.getByTestId('log').press('Home');
    await expect(head(page, /^bootstrap/)).toHaveAttribute('aria-expanded', 'true');
  });

test('without a known cause the last that failed is open; one known later opens its group', async ({ page }) => {
  await open(page, 'failed', { how: '&cause=none' });
  expect((await names(page)).slice(0, 5)).toEqual([...FOLDED.slice(0, 4), '-poolallocator --gtest_color=yes']);

  // in the commands, and what failed last is the after
  let tell = () => {};
  const asked = new Promise<void>((r) => (tell = r));
  await page.route(`**/steps/${STEP}/explain`, async (route) => {
    await asked;
    await route.continue();
  });
  await open(page, 'nested', { how: '&cause=late&exit=7' });
  await expect(head(page, /^bootstrap/)).toHaveAttribute('aria-expanded', 'false');
  await expect(head(page, /^echo copied/)).toHaveAttribute('aria-expanded', 'true');
  tell();
  await expect(head(page, /^bootstrap/)).toHaveAttribute('aria-expanded', 'true');
});

test('the times are one under another, and the field ends with the list', async ({ page }) => {
  await open(page, 'passed');
  const ends = await page
    .locator('.gh .of')
    .evaluateAll((all) => all.map((e) => Math.round(e.getBoundingClientRect().right)));
  expect(ends).toHaveLength(6);
  expect(new Set(ends).size).toBe(1);
  const field = async () => (await page.getByTestId('log').boundingBox())!.height;
  expect(await field()).toBeLessThan(6 * 22 + 20);
  await head(page, /cmake --build/).click();
  expect(await field()).toBeGreaterThan(500);
  await expect(line(page, 75)).toBeInViewport();
});

test('what matches is counted beside the search, with the place in it', async ({ page }) => {
  await open(page, 'passed');
  const note = page.getByTestId('log-note');
  await page.getByTestId('grep').fill('Test #1');
  await page.keyboard.press('Enter');
  // #1, #10 to #19
  await expect(note).toHaveText('match at line 466 · 1 of 11');
  await page.keyboard.press('Enter');
  await expect(note).toHaveText('match at line 475 · 2 of 11');
  await page.keyboard.press('Shift+Enter');
  await expect(note).toHaveText('match at line 466 · 1 of 11');
  await page.keyboard.press('Shift+Enter');
  await expect(note).toHaveText('11 matches, none above');
});

test('what matches is counted once the search has its answer', async ({ page }) => {
  await open(page, 'passed');
  const asks: string[] = [];
  let answer = () => {};
  const asked = new Promise<void>((r) => (answer = r));
  await page.route(/\/log\?.*grep=/, async (route) => {
    const count = route.request().url().includes('lines=500');
    asks.push(count ? 'count' : 'search');
    if (!count) await asked;
    await route.continue();
  });
  await page.getByTestId('grep').fill('Test #1');
  await page.keyboard.press('Enter');
  await expect.poll(() => asks).toEqual(['search']);
  await page.waitForTimeout(200);
  expect(asks).toEqual(['search']);
  answer();
  await expect(page.getByTestId('log-note')).toHaveText('match at line 466 · 1 of 11');
  expect(asks).toEqual(['search', 'count']);
});

test('a group gone through in part tells so', async ({ page }) => {
  await open(page, 'big');
  await page.getByTestId('grep').fill('Building');
  await page.keyboard.press('Enter');
  // beyond what is counted
  await expect(page.getByTestId('log-note')).toHaveText(/^match at line 200\s\d+ · 2\s000\+$/);
  await page.getByTestId('log').press('Home');
  await expect(head(page, /--target t0$|--target t0 /)).toContainText('149 found');
  await expect(head(page, /--target t13/)).toContainText('63+ found');
});

test('a header that is folded ends Follow', async ({ page }) => {
  await open(page, 'running');
  await expect(page.getByTestId('follow')).toHaveText('Following');
  await head(page, /cmake --build/).click();
  await expect(page.getByTestId('follow')).toHaveText('Follow');
});

test('of a log that runs a page with all its lines is read once', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('stratim.fold', 'off'));
  const asks: string[] = [];
  page.on('request', (r) => r.url().includes('/log?') && asks.push(new URL(r.url()).searchParams.get('from')!));
  await open(page, 'running-on');
  const log = page.getByTestId('log');
  for (let i = 0; i < 3; i++) {
    await log.press('Home');
    await expect(line(page, 2).locator('.x')).not.toHaveText('·');
    await log.press('End');
    await expect(line(page, 480).locator('.x')).not.toHaveText('·');
    await page.waitForTimeout(100);
  }
  expect(asks.filter((from) => from === '1')).toHaveLength(1);
  expect(asks.filter((from) => from === '201')).toHaveLength(1);
});

test('a page that is not the last any more gets the rest of its lines', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('stratim.fold', 'off'));
  await open(page, 'running');
  await expect(line(page, 300)).toBeInViewport();
  await give(page, 'running-on');
  await expect(line(page, 480)).toBeInViewport({ timeout: 8000 });
  const log = page.getByTestId('log');
  while (!(await line(page, 395).isVisible())) await log.press('PageUp');
  await expect(line(page, 395).locator('.x')).toContainText('Building', { timeout: 8000 });
});

test('a search up goes through what is folded', async ({ page }) => {
  await open(page, 'passed');
  await page.getByTestId('grep').fill('Test #60');
  await page.keyboard.press('Shift+Enter');
  await expect(line(page, 525).locator('mark')).toHaveText('Test #60');
  await expect(head(page, /ctest/)).toHaveAttribute('aria-expanded', 'true');
});

test('what a search found is counted on in a log that grows', async ({ page }) => {
  await open(page, 'running');
  await page.getByTestId('grep').fill('Building');
  await page.keyboard.press('Enter');
  const build = head(page, /cmake --build/);
  await build.click();
  const found = async () => Number(/(\d+)\+? found/.exec((await build.textContent()) ?? '')?.[1]);
  await expect.poll(found).toBeGreaterThan(0);
  const was = await found();
  const asks: string[] = [];
  page.on('request', (r) => /log\?.*lines=500/.test(r.url()) && asks.push(r.url()));
  await give(page, 'running-on');
  await expect.poll(found, { timeout: 8000 }).toBeGreaterThan(was);
  expect(asks.length).toBe(1);
  expect(asks[0], 'only what is new').toContain('from=301');
});

for (const width of [1440, 390])
  test(`the menu of the step folds them all, or none by itself, ${width} px wide`, async ({ page }) => {
    await open(page, 'failed', { width });
    const pick = async (role: 'menuitem' | 'menuitemcheckbox', name: string) => {
      await page.getByTestId('step-menu').click();
      await page.getByRole(role, { name, exact: true }).click();
    };
    await pick('menuitem', 'Fold all');
    const all = [...FOLDED.slice(0, 4), '+poolallocator --gtest_color=yes'];
    expect(await names(page)).toEqual(all);
    await expect(page.getByRole('menu')).toHaveCount(0);
    await pick('menuitem', 'Unfold all');
    expect((await names(page)).slice(0, 3)).toEqual(['-apt-get update', '2', '3']);

    await pick('menuitem', 'Fold all');
    await pick('menuitemcheckbox', 'Fold commands');
    await expect(page.getByRole('menuitemcheckbox', { name: 'Fold commands' })).toHaveAttribute(
      'aria-checked',
      'false',
    );
    await page.keyboard.press('Escape');
    expect((await names(page)).slice(0, 3)).toEqual(['-apt-get update', '2', '3']);
    // the sheet of a phone goes back in the history as it closes
    await page.waitForFunction(() => !history.state?.sheet);
    await page.reload();
    await expect(line(page, 505)).toBeInViewport();
    await page.getByTestId('log').press('Home');
    expect((await names(page)).slice(0, 3)).toEqual(['-apt-get update', '2', '3']);
    // and on again: where the cause is stays open
    await pick('menuitemcheckbox', 'Fold commands');
    await page.keyboard.press('Escape');
    expect((await names(page)).slice(0, 5)).toEqual([...FOLDED.slice(0, 4), '-poolallocator --gtest_color=yes']);
  });

test('a log without groups has nothing to fold in the menu', async ({ page }) => {
  await open(page, 'single');
  await page.getByTestId('step-menu').click();
  await expect(page.getByRole('menuitem', { name: 'Download log' })).toBeVisible();
  await expect(page.getByRole('menuitemcheckbox', { name: 'Fold commands' })).toHaveCount(0);
});

test('a viewer who folds nothing has the headers between the lines', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('stratim.fold', 'off'));
  await open(page, 'passed');
  expect((await names(page)).slice(0, 6)).toEqual(['-apt-get update', '2', '3', '4', '-apt-get install', '6']);
});

test('groups that never end leave room for their names', async ({ page }) => {
  await open(page, 'endless');
  await expect(line(page, 200_100)).toBeInViewport();
  const name = (await page.locator('.gh.up .gn').boundingBox())!;
  expect(name.width).toBeGreaterThan(200);
});

for (const width of [1440, 390])
  test(`a header is read in every theme, ${width} px wide`, async ({ page }) => {
    await open(page, 'failed', { width });
    await page.locator('.gh.up .gt').click();
    await expect(page.locator('.gh.hit.bad')).toBeVisible();
    for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
      await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
      for (const row of ['.gh.hit', '.gh:not(.hit)'])
        for (const part of ['.gn', '.gt > i', '.gm .of', '.gc', '.n']) {
          const it = page.locator(row).first().locator(part).first();
          if (await it.isVisible())
            expect.soft(await contrast(it), `${theme}, ${row} ${part}`).toBeGreaterThanOrEqual(4.5);
        }
      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/groups-${theme}-${width}.png` });
    }
  });

for (const [width, height] of [
  [1600, 900],
  [390, 844],
  [390, 568],
] as const)
  for (const [when, wait, at] of [
    ['in time', 150, 505],
    ['late', 900, 505],
    // in the last window of the log
    ['late', 900, 520],
    ['late', 900, 540],
    ['late', 900, 546],
  ] as const)
    test(`the card of the cause at line ${at} does not move the log, told ${when}, ${width} × ${height}`, async ({
      page,
    }) => {
      await page.route(/\/outputs$|\/explain$/, async (route) => {
        await new Promise((r) => setTimeout(r, wait));
        await route.continue();
      });
      // where the cause is on the screen, and how high the card is, in every frame
      await page.addInitScript(() => {
        const seen = ((window as unknown as { seen: string[] }).seen = []) as string[];
        const look = () => {
          const row = document.querySelector('[data-testid=log] .hit');
          const card = document.querySelector<HTMLElement>('.pc');
          if (row) seen.push(`${Math.round(row.getBoundingClientRect().top)} ${card!.offsetHeight}`);
          requestAnimationFrame(look);
        };
        look();
      });
      await open(page, 'failed', { width, height, how: `&line=${at}` });
      await expect(page.getByTestId('crash-files')).toBeVisible();
      await drawn(page);
      const seen = [...new Set(await page.evaluate(() => (window as unknown as { seen: string[] }).seen))];
      expect(new Set(seen.map((s) => s.split(' ')[0])).size, seen.join(', ')).toBe(1);
      expect(seen, 'drawn with the card whole, or before it').toHaveLength(when === 'late' ? 2 : 1);
      if (when === 'in time') expect((await names(page))[0]).toBe('=poolallocator --gtest_color=yes');
      // and it is moved on as ever
      await page.getByTestId('log').press('ArrowUp');
      await drawn(page);
      expect(await expectWhole(page)).toBe(true);
    });

for (const [name, at, size, then] of [
  ['a window made smaller', 540, [1600, 900], [1300, 760]],
  ['a phone made narrower', 505, [390, 844], [360, 740]],
  ['a log at its end', 540, [1600, 900], undefined],
  ['a log at its end on a phone', 505, [390, 844], undefined],
] as const)
  test(`the card of the cause told late does not move ${name}`, async ({ page }) => {
    let answer = () => {};
    const asked = new Promise<void>((r) => (answer = r));
    // the files alone: the first that is drawn after the window has its size is the card grown
    await page.route(/\/outputs$/, async (route) => {
      await asked;
      await route.continue();
    });
    await open(page, 'failed', { width: size[0], height: size[1], how: `&line=${at}` });
    // when nothing is drawn any more
    await page.waitForTimeout(1500);
    if (then) await page.setViewportSize({ width: then[0], height: then[1] });
    else await page.getByTestId('log').press('End');
    await drawn(page);
    await drawn(page);
    // the line in every frame from here on, and how high the card is
    const n = then ? at : 546;
    await expect(line(page, n)).toBeInViewport();
    await page.evaluate((n) => {
      const seen = ((window as unknown as { seen: string[] }).seen = []) as string[];
      const look = () => {
        const row = document.querySelector(`[data-testid=log] .ln[data-n="${n}"]`);
        const card = document.querySelector<HTMLElement>('.pc')!;
        seen.push(`${row && Math.round(row.getBoundingClientRect().top)} ${card.offsetHeight}`);
        requestAnimationFrame(look);
      };
      look();
    }, n);
    answer();
    await expect(page.getByTestId('crash-files')).toBeVisible();
    await drawn(page);
    const seen = [...new Set(await page.evaluate(() => (window as unknown as { seen: string[] }).seen))];
    const tops = [...new Set(seen.map((s) => Number(s.split(' ')[0])))];
    if (then) expect(tops, seen.join(', ')).toHaveLength(1);
    else {
      // at once to its new end, which under a header at the top is by whole lines
      expect(tops.length, seen.join(', ')).toBeLessThanOrEqual(2);
      expect(Math.abs(tops.at(-1)! - tops[0]!), seen.join(', ')).toBeLessThan(19);
    }
    expect(seen.length, 'the card grew').toBeGreaterThan(1);
  });

test('the log of a step that passed waits for no answer but its own', async ({ page }) => {
  let answer = () => {};
  const asked = new Promise<void>((r) => (answer = r));
  await page.route(/\/outputs$/, async (route) => {
    await asked;
    await route.continue();
  });
  // the wait of 300 ms never ends here
  await page.addInitScript(() => {
    const after = window.setTimeout;
    window.setTimeout = ((f: TimerHandler, ms?: number) => (ms === 300 ? 0 : after(f, ms))) as typeof setTimeout;
  });
  await open(page, 'passed');
  expect(await names(page)).toEqual(FOLDED);
  answer();
});
