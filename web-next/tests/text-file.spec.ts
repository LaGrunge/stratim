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

// A text file of an output read in place, against the fixture server: from its
// start and its end, by a search, at the line of a link, and on a phone.
import { test, expect, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
const P4518 = REPO + 4518;
const stepOf = (pipeline: number, workflow: number, step: number) => pipeline * 1000 + workflow * 36 + step;
/** rocky9-arm64 › mtr: columnstore/bugfixes */
const MTR = stepOf(9118, 1, 12);
const ODD = stepOf(9109, 4, 5);
/** 2,1 MB, so its lines are counted: 18 351 of them. */
const NINJA = `${P4518}?step=${stepOf(9118, 1, 3)}&tab=files`;
const NINJA_LINES = 18_351;
const top = (page: Page) => page.getByTestId('top-line');
const nbsp = (s: string) => new RegExp(s.replaceAll(' ', '\\s'));

const file = (page: Page) => page.getByTestId('text-file');
const box = (page: Page) => page.getByTestId('text-lines');
const row = (page: Page, n: number) => box(page).locator(`[data-n="${n}"]`);
const start = (page: Page) => page.getByRole('button', { name: 'Start', exact: true });
const end = (page: Page) => page.getByRole('button', { name: 'End', exact: true });
const rows = (page: Page) =>
  box(page)
    .locator('li')
    .evaluateAll((all) => all.map((e) => Number((e as HTMLElement).dataset.n)));

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test('a file opens from the list, is read on as it is scrolled, and Back is the list as it was', async ({ page }) => {
  await page.goto(NINJA);
  const asked: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/text/')) asked.push(r.url());
  });
  const out = page.getByTestId('files-tab').locator('.of-o', { hasText: 'build-log' });
  await out.getByRole('button', { name: 'Open' }).click();
  await expect(page).toHaveURL(`${NINJA}&file=1${encodeURIComponent(':')}build-log/build/ninja.log`);
  await expect(row(page, 1)).toBeInViewport();
  await expect(file(page)).toContainText(/build-log › build\/ninja\.log · 2\.\d.MB/);
  await expect(top(page)).toHaveText(nbsp('line 1 of 18 351'));
  // the text of a file is only text
  await expect(row(page, 7)).toContainText('<script>alert(1)</script> <b>is a line as any</b>');
  // no more than what is near
  expect(asked.length).toBeLessThanOrEqual(2);
  for (let i = 0; i < 6; i++) {
    await box(page).evaluate((e) => (e.scrollTop = e.scrollHeight));
    await expect.poll(async () => (await rows(page)).at(-1)).toBeGreaterThan(200 * (i + 2) - 1);
  }
  const all = await rows(page);
  expect(all).toEqual(all.map((_, i) => all[0]! + i));
  // Start and End lead there from wherever one is, though the first windows are not drawn any more
  await start(page).click();
  await expect(top(page)).toHaveText(nbsp('line 1 of 18 351'));
  for (let i = 0; (await rows(page))[0] === 1; i++) {
    expect(i).toBeLessThan(40);
    const last = (await rows(page)).at(-1)!;
    await box(page).evaluate((e) => (e.scrollTop = e.scrollHeight));
    await expect.poll(async () => (await rows(page)).at(-1)).toBeGreaterThan(last);
  }
  for (let i = 0; i < 2; i++) {
    await end(page).click();
    await expect(row(page, NINJA_LINES)).toBeInViewport();
    await box(page).evaluate((e) => (e.scrollTop = 900));
    await expect(row(page, NINJA_LINES)).not.toBeInViewport();
    await end(page).click();
    await expect(row(page, NINJA_LINES)).toBeInViewport();
    await start(page).click();
    await expect(row(page, 1)).toBeInViewport();
  }
  await box(page).evaluate((e) => (e.scrollTop = 1500));
  await start(page).click();
  await expect(row(page, 1)).toBeInViewport();
  for (let i = 0; i < 6; i++) {
    await box(page).evaluate((e) => (e.scrollTop = e.scrollHeight));
    await expect.poll(async () => (await rows(page)).at(-1)).toBeGreaterThan(200 * (i + 2) - 1);
  }
  await row(page, 1200).locator('.n').click();
  await expect(page).toHaveURL(/&L=1200$/);
  await page.getByRole('button', { name: 'Back to the files' }).click();
  await expect(page).toHaveURL(NINJA);
  await expect(out).toBeVisible();
  await page.goForward();
  await expect(row(page, 1200)).toBeInViewport();
});

test('the end of a large file is numbered from there, and read back without a jump', async ({ page }) => {
  await page.goto(`${P4518}?step=${MTR}&tab=files`);
  const logs = page.getByTestId('files-tab').locator('.of-o', { hasText: 'test-logs' });
  await logs.locator('.of-tg').click();
  await logs.getByRole('button', { name: 'Largest' }).click();
  await logs.locator('.of-fn').first().click();
  await expect(row(page, 1)).toBeInViewport();
  await end(page).click();
  await expect(row(page, -1)).toBeInViewport();
  await expect(file(page)).toContainText(/line \d+ from the end/);
  await expect(top(page)).not.toContainText(' of ');
  await expect(box(page)).toContainText('The end of the file');
  await row(page, -5).locator('.n').click();
  await expect(page).toHaveURL(/&L=-5$/);
  await expect(file(page)).toContainText('Copy link to line 5 from the end');

  // what is in view stays where it is as the lines before it come
  const at = async (n: number) => (await row(page, n).boundingBox())!.y;
  const first = (await rows(page))[0]!;
  await box(page).evaluate((e) => (e.scrollTop = 700));
  const seen = await box(page).evaluate((e) => {
    const top = e.getBoundingClientRect().top;
    const l = [...e.querySelectorAll<HTMLElement>('li')].find((l) => l.getBoundingClientRect().top >= top)!;
    return { n: Number(l.dataset.n), y: l.getBoundingClientRect().top };
  });
  await expect.poll(async () => (await rows(page))[0]).toBeLessThan(first);
  expect(Math.abs((await at(seen.n)) - seen.y)).toBeLessThan(2);
});

test('a search tells how many lines match, how far it came, and leads to the place', async ({ page }) => {
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log`);
  await row(page, 1).waitFor();
  await page.keyboard.press('/');
  await page.keyboard.type('[error]');
  await page.keyboard.press('Enter');
  // 97, 194, … 18333: the server stops once, and is asked again
  await expect(row(page, 97).locator('mark')).toHaveText('[ERROR]');
  await expect(box(page).locator('li')).toHaveCount(Math.floor(NINJA_LINES / 97));
  await expect(file(page)).toContainText('189 lines match');
  await row(page, 9700).locator('.n').click();
  await expect(page).toHaveURL(/&L=9700$/);
  await expect(row(page, 9701)).toBeInViewport();
  await expect(row(page, 9700)).toHaveClass(/(^| )sel( |$)/);
  await expect(row(page, 9699)).toBeInViewport();
  // what was searched is marked there too, and the place is told beside the link
  await expect(row(page, 9700).locator('mark')).toBeInViewport();
  await expect(top(page)).toHaveText(nbsp('line \\d \\d{3} of 18 351'));
  await expect(file(page)).toContainText(nbsp('Copy link to line 9 700'));
  // back at what was found, where it was left
  await page.getByRole('button', { name: 'Found' }).click();
  await expect(file(page)).toContainText('189 lines match');
  await expect(row(page, 9700)).toBeInViewport();
  await expect(row(page, 97)).not.toBeInViewport();

  await page.getByLabel('Find lines in the file').fill('no such');
  await page.keyboard.press('Enter');
  await expect(file(page)).toContainText(nbsp('no line of 18 351 matches'));
  await page.getByRole('button', { name: 'Clear the search' }).click();
  await expect(row(page, 1)).toBeInViewport();
  await expect(row(page, 97).locator('mark')).toHaveCount(0);
});

test('a match past the edge comes into view with its line, and the place is told as one scrolls', async ({ page }) => {
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log`);
  await box(page).evaluate((e) => (e.scrollTop = 22 * 100));
  await expect(top(page)).toHaveText(nbsp('line 10\\d of 18 351'));
  // the match is far to the right in its line
  const long = { n: 194, text: 'x'.repeat(400) + 'needle' };
  await page.route('**/text/**', async (route) => {
    const body = await (await route.fetch()).json();
    if (route.request().url().includes('grep='))
      Object.assign(body, {
        lines: [{ ...long, match: true }],
        eof: true,
        next_from: undefined,
        stopped_by: undefined,
      });
    else body.lines = body.lines.map((l: { n: number }) => (l.n === long.n ? long : l));
    await route.fulfill({ json: body });
  });
  await page.getByLabel('Find lines in the file').fill('needle');
  await page.keyboard.press('Enter');
  await expect(file(page)).toContainText('1 line matches');
  await row(page, 194).locator('.n').click();
  await expect(row(page, 195)).toBeInViewport();
  await expect(row(page, 194).locator('mark')).toBeInViewport({ ratio: 1 });
});

test('a search that stopped tells where, and goes on at the end of what it found', async ({ page }) => {
  let go = false;
  await page.route('**/text/**', async (route) => {
    const from = Number(new URL(route.request().url()).searchParams.get('from'));
    if (from > 20_000 && !go)
      return route.fulfill({ status: 504, json: { error: { code: 'timeout', message: 'it took too long' } } });
    await route.continue();
  });
  await page.goto(`${P4518}?step=${MTR}&tab=files`);
  const logs = page.getByTestId('files-tab').locator('.of-o', { hasText: 'test-logs' });
  await logs.locator('.of-tg').click();
  await logs.getByRole('button', { name: 'Largest' }).click();
  await logs.locator('.of-fn').first().click();
  await row(page, 1).waitFor();
  await page.getByLabel('Find lines in the file').fill('ERROR');
  await page.keyboard.press('Enter');
  await expect(file(page)).toContainText(nbsp('206 lines match up to line 20 000'));
  await box(page).evaluate((e) => (e.scrollTop = e.scrollHeight));
  await expect(page.getByRole('alert')).toContainText('it took too long', { timeout: 20_000 });
  go = true;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect.poll(() => box(page).locator('li').count()).toBeGreaterThan(206);
  await expect(row(page, 97)).toHaveCount(1);
});

test('lines before that cannot be read are asked for once, and again by the button', async ({ page }) => {
  let fail = true;
  const before: string[] = [];
  await page.route('**/text/**', async (route) => {
    const from = new URL(route.request().url()).searchParams.get('from');
    // the window around the line has none, the one after it is from 9100 on
    if (from && Number(from) < 9000) {
      before.push(from);
      if (fail) return route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'it is gone' } } });
    }
    await route.continue();
  });
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=9000`);
  await expect(row(page, 9000)).toBeInViewport();
  await box(page).evaluate((e) => (e.scrollTop = 0));
  await expect(page.getByRole('alert')).toContainText('it is gone');
  await expect(page.getByRole('alert')).toBeInViewport();
  await page.waitForTimeout(1000);
  expect(before).toHaveLength(1);
  fail = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await expect.poll(async () => (await rows(page))[0]).toBeLessThan(8800);
});

test('the lines before wait for those after that failed, and it is told where they would come', async ({ page }) => {
  let fail = true;
  await page.route('**/text/**', async (route) => {
    const from = Number(new URL(route.request().url()).searchParams.get('from'));
    if (from > 9000 && fail)
      return route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'it is gone' } } });
    await route.continue();
  });
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=9000`);
  await expect(row(page, 9000)).toBeInViewport();
  await box(page).evaluate((e) => (e.scrollTop = e.scrollHeight));
  await expect(page.getByRole('alert')).toBeInViewport();
  const told = box(page).locator('.at-start');
  await expect(told).not.toBeInViewport();
  await box(page).evaluate((e) => (e.scrollTop = 0));
  await expect(told).toBeInViewport();
  await expect(told).toContainText('it is gone');
  const first = (await rows(page))[0]!;
  fail = false;
  await told.getByRole('button', { name: 'Try again' }).click();
  await expect(told).toHaveCount(0);
  await expect.poll(async () => (await rows(page))[0]).toBeLessThan(first);
});

test('a line after the end leads to the end', async ({ page }) => {
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=900000`);
  await expect(row(page, NINJA_LINES)).toBeInViewport();
  await expect(page).not.toHaveURL(/&L=/);
  await expect(file(page)).not.toContainText('Copy link');
  // near enough for some lines before it
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=${NINJA_LINES + 20}`);
  await expect(row(page, NINJA_LINES)).toBeInViewport();
  await expect(file(page)).not.toContainText('Copy link');
});

test('a file that is being sent, or is deleted, says so, also while it is read', async ({ page }) => {
  let now: object = { state: 'pending', file_count: 0, size: 0, path: undefined, expires_at: undefined };
  await page.route('**/pipelines/*/outputs', async (route) => {
    const body = await (await route.fetch()).json();
    body.outputs = body.outputs.map((o: { name: string }) => (o.name === 'build-log' ? { ...o, ...now } : o));
    await route.fulfill({ json: body });
  });
  const url = `${NINJA}&file=1:build-log/build/ninja.log`;
  await page.goto(url);
  const tab = page.getByTestId('files-tab');
  await expect(tab.locator('p[role=status]')).toHaveText(/^build-log\/build\/ninja\.log: Being sent\. The step ended/);
  await expect(tab.getByRole('alert')).toHaveCount(0);
  now = { state: 'expired', expires_at: new Date(Date.now() - 1000).toISOString() };
  await page.goto(url);
  await expect(tab.getByRole('alert')).toHaveText(/ninja\.log: Expired .*Restart the pipeline to get it again\.$/);
  now = { expires_at: new Date(Date.now() + 6000).toISOString() };
  await page.goto(url);
  await expect(row(page, 1)).toBeInViewport();
  await expect(tab.getByRole('alert')).toContainText('Expired', { timeout: 10_000 });
  await expect(file(page)).toHaveCount(0);
});

test('a link opens the file at its line, also of an earlier attempt', async ({ page }) => {
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=9000`);
  await expect(row(page, 9000)).toBeInViewport();
  await expect(row(page, 9000)).toHaveClass(/(^| )sel( |$)/);
  await expect(file(page).getByRole('link', { name: 'Download ninja.log' })).toHaveAttribute(
    'href',
    /\/outputs\/build-log\/files\/build\/ninja\.log\?attempt=1$/,
  );
  // there is no list to go back to: it is made
  await page.getByRole('button', { name: 'Back to the files' }).click();
  await expect(page).toHaveURL(NINJA);
  await expect(page.getByTestId('files-tab')).toBeVisible();
  await expect(file(page)).toHaveCount(0);
  // of a step that was tried twice, the first try is told as such
  await page.goto(`${P4518}?step=${stepOf(9118, 2, 10)}&tab=files`);
  await page.getByRole('button', { name: 'Attempt 1 kept 40 files' }).click();
  const earlier = page.getByTestId('files-tab').locator('.of-o').nth(1);
  await earlier.locator('.of-tg').click();
  await earlier.getByRole('button', { name: 'Largest' }).click();
  await earlier.locator('.of-fn.text').first().click();
  await expect(file(page)).toContainText('· attempt 1 of 2');
  await expect(page).toHaveURL(/&file=1/);
  await page.goto(page.url().replace('&file=1', '&file=2'));
  await expect(top(page)).toContainText('line 1');
  await expect(file(page)).not.toContainText('attempt');
  // the log has its own line
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=9000`);
  await page.getByRole('tab', { name: 'Log', exact: true }).click();
  await expect(page.getByTestId('selection')).toHaveCount(0);
});

test('what is no text, a gzip that is cut off, and a file that is not there', async ({ page }) => {
  await page.goto(`${REPO}4509?step=${ODD}&tab=files&file=1:odd-names/odd/server.log.gz`);
  await expect(file(page)).toContainText('unpacked');
  await end(page).click();
  await expect(box(page)).toContainText('The gzip is cut off or damaged here.');

  const reject = 'test-logs/worker-3/eng-5512_window_range/eng-5512.reject';
  await page.route('**/text/**', async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), kind: 'binary', lines: [] } });
  });
  await page.goto(`${NINJA}&file=1:build-log/build/ninja.log`);
  await expect(file(page)).toContainText('This file is not a text. Download it to open it.');
  await expect(file(page).getByRole('link', { name: 'Download ninja.log' })).toHaveCount(2);
  await page.unroute('**/text/**');

  for (const none of [
    `1:test-logs/${reject}x`,
    '1:no-such/a.log',
    '2:test-logs/' + reject,
    '1:test-logs/../../a',
    '1:test-logs/./' + reject,
    '1:../test-logs/a',
    `1:test-logs/\u001b${reject}`,
    'x',
  ]) {
    const asked: string[] = [];
    page.on('request', (r) => {
      if (/\/text\//.test(r.url())) asked.push(r.url());
    });
    await page.goto(`${P4518}?step=${MTR}&tab=files&file=${encodeURIComponent(none)}`);
    await expect(page.getByTestId('files-tab').getByRole('alert')).toContainText('No such file');
    await expect(page.getByTestId('files-tab').locator('.of-o', { hasText: 'test-logs' })).toBeVisible();
    await expect(file(page)).toHaveCount(0);
    expect(asked).toEqual([]);
  }
});

test('the list of all files opens one at its step', async ({ page }) => {
  await page.goto(P4518 + '?view=files');
  await page.getByTestId('all-files').getByRole('button', { name: 'Open' }).first().click();
  await expect(page).toHaveURL(/\?step=\d+&tab=files&file=/);
  await expect(row(page, 1)).toBeInViewport();
});

for (const width of [360, 390])
  test.describe(`in a window of ${width}px`, () => {
    test.use({ viewport: { width, height: 740 }, isMobile: true, hasTouch: true });

    test('nothing goes sideways, and a finger hits everything', async ({ page }) => {
      await page.goto(`${NINJA}&file=1:build-log/build/ninja.log&L=9000`);
      await expect(row(page, 9000)).toBeInViewport();
      const faults = () =>
        page.evaluate(() => {
          const out: string[] = [];
          if (document.documentElement.scrollWidth > innerWidth) out.push('the page');
          for (const el of document.querySelectorAll('.txf, .txf *')) {
            const r = el.getBoundingClientRect();
            if (!r.width || el.closest('svg')) continue;
            if (r.right > innerWidth + 0.5) out.push(`${el.className || el.tagName} ends at ${r.right}`);
            if (el.matches('.txf-h :is(a, button), .txf-b :is(a, button):not(.seg *)') && r.height < 39.5)
              out.push(`${el.className || el.textContent} is ${r.height} high`);
          }
          return [...new Set(out)];
        });
      // long lines are wrapped on a phone, unless it was chosen otherwise
      expect(await faults()).toEqual([]);
      expect((await box(page).boundingBox())!.height).toBeGreaterThan(330);
      await expect(row(page, 9000).locator('.no')).toHaveText('9000');
      await expect(top(page)).toHaveText(nbsp('8 9\\d\\d of 18 351'));
      await end(page).tap();
      await expect(row(page, NINJA_LINES)).toBeInViewport();
      await start(page).tap();
      await expect(row(page, 1)).toBeInViewport();
      await page.getByLabel('Find lines in the file').fill('error');
      await page.keyboard.press('Enter');
      await expect(file(page)).toContainText('189 lines match');
      await expect(row(page, 194).locator('.no')).toHaveText('194');
      expect(await faults()).toEqual([]);
      await row(page, 194).tap();
      await expect(page).toHaveURL(/&L=194$/);
      await expect(row(page, 194)).toBeInViewport();
      await expect(row(page, 195)).toBeInViewport();
      // the tools stay in two rows
      expect((await box(page).boundingBox())!.height).toBeGreaterThan(330);
      expect(await faults()).toEqual([]);
    });
  });
