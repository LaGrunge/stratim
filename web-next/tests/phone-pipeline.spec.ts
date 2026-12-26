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

// A pipeline on a phone: from a red run to the line of the log in one tap, the
// log under a finger, the steps in a sheet, what can be done at the thumb.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
const P4518 = REPO + 4518;
const P4519 = REPO + 4519;
const stepOf = (pipeline: number, workflow: number, step: number) => pipeline * 1000 + workflow * 36 + step;
/** rocky9-arm64 › mtr: columnstore/bugfixes, 4 200 000 lines */
const MTR = stepOf(9118, 1, 12);
const CAUSE = 4_196_452;
const UNIT = stepOf(9118, 0, 4);

test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

const log = (page: Page) => page.getByTestId('log');
const hit = (page: Page) => page.locator('.ln.hit');
/** Turns the wrapping of long lines on or off, in the menu of the step. */
async function wrap(page: Page, on: boolean) {
  await page.getByTestId('step-menu').tap();
  await page.getByTestId('wrap').tap();
  await expect(page.getByTestId('wrap')).toHaveAttribute('aria-checked', String(on));
  await page.getByRole('dialog', { name: 'Step menu' }).getByRole('button', { name: 'Close' }).tap();
  await expect(page.getByTestId('wrap')).toHaveCount(0);
}
const steps = (page: Page) => page.getByRole('dialog', { name: 'Steps' });

async function openStep(page: Page, at: string | number = MTR) {
  await page.goto(`${P4518}?step=${at}`);
  await hit(page).locator('.x').waitFor();
  // the core is told over the log a moment later, and takes a line of it
  await page.getByTestId('crash-files').waitFor();
}

/** Where a line is in the log, from its top. */
const topOf = (page: Page, n: number) =>
  page
    .locator(`.ln[data-n="${n}"]`)
    .evaluate((e) => Math.round(e.getBoundingClientRect().top - e.closest('.log')!.getBoundingClientRect().top));

/** The rows of the log, one under another, and the window filled. */
const rows = (page: Page) =>
  log(page).evaluate((el) => {
    const box = el.getBoundingClientRect();
    const all = [...el.querySelectorAll('.ln')].map((e) => ({
      n: Number((e as HTMLElement).dataset.n),
      top: e.getBoundingClientRect().top - box.top,
      height: e.getBoundingClientRect().height,
      wide: e.querySelector('.x')!.scrollWidth - e.querySelector('.x')!.clientWidth,
    }));
    const gaps = all.slice(1).map((r, i) => r.top - all[i]!.top - all[i]!.height);
    return {
      gap: Math.max(...gaps.map(Math.abs)),
      high: Math.max(...all.map((r) => r.height)),
      wide: Math.max(...all.map((r) => r.wide)),
      under: box.height - all.at(-1)!.top - all.at(-1)!.height,
      last: all.at(-1)!.n,
    };
  });

/** A finger over the log. Its way is told in points, the last is where it leaves. */
async function finger(page: Page, way: [number, number][], ms = 12) {
  const cdp = await page.context().newCDPSession(page);
  const send = (type: 'touchStart' | 'touchMove' | 'touchEnd', at?: [number, number]) =>
    cdp.send('Input.dispatchTouchEvent', { type, touchPoints: at ? [{ x: at[0], y: at[1] }] : [] });
  await send('touchStart', way[0]!);
  for (const at of way.slice(1)) {
    await page.waitForTimeout(ms);
    await send('touchMove', at);
  }
  return { leave: () => send('touchEnd') };
}
const line = (from: [number, number], to: [number, number], n = 8) =>
  Array.from({ length: n + 1 }, (_, i): [number, number] => [
    from[0] + ((to[0] - from[0]) * i) / n,
    from[1] + ((to[1] - from[1]) * i) / n,
  ]);

test('from the red run to the line that failed is one tap', async ({ page }) => {
  await page.goto(P4518);
  const open = page.getByRole('button', { name: 'Open log at cause' });
  await expect(open).toBeInViewport({ ratio: 1 });
  const bar = (await page.locator('.acts-bar').boundingBox())!;
  expect((await open.boundingBox())!.y + 44).toBeLessThan(bar.y);
  await open.tap();
  await expect(hit(page)).toHaveAttribute('data-n', String(CAUSE));
  await expect(hit(page)).toBeInViewport({ ratio: 1 });
  // the name of the step, whole; the log has more than half of the window
  await expect(page.locator('.ph h1')).toContainText('mtr: columnstore/bugfixes');
  expect((await log(page).boundingBox())!.height).toBeGreaterThan(422);
  await expect(page.getByRole('navigation', { name: 'Screens' })).toBeHidden();
});

test('what can be done is at the thumb, in one line, and nothing of the page is under it', async ({ page }) => {
  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(P4518);
    const bar = page.locator('.acts-bar');
    await expect(bar.getByTestId('restart')).toHaveText(/^Restart from failed/);
    // what the button does comes a moment later, and takes lines of the bar
    await expect(bar.getByTestId('plan-line')).toBeVisible();
    const { x, y, height, width: w } = (await bar.boundingBox())!;
    expect([x, w, y + height]).toEqual([0, width, 740]);
    // what it does is told over it
    expect(height).toBeLessThan(width < 360 ? 180 : 170);
    expect((await bar.locator('.r').boundingBox())!.height).toBeLessThan(50);
    for (const b of await bar.locator('.btn:visible').all())
      expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    const end = page.locator('.ppl .runs .row').last();
    await end.scrollIntoViewIfNeeded();
    await page.locator('.ppl').evaluate((e) => e.scrollTo(0, e.scrollHeight));
    expect((await end.boundingBox())!.y + (await end.boundingBox())!.height).toBeLessThanOrEqual(y);
  }
  await page.getByTestId('more').tap();
  const more = page.getByRole('dialog', { name: 'Pipeline menu' });
  await expect(more.getByRole('menuitem').first()).toHaveText('Run again…');
  await expect(more.getByRole('menuitem', { name: /^Pull request #3312/ })).toBeVisible();
  await expect(more.getByRole('menuitem', { name: /^Commit/ })).toHaveAttribute('href', /\/commit\//);
  await expect(more.getByRole('menuitem', { name: /^Repository on GitHub/ })).toHaveAttribute(
    'href',
    /^https:\/\/github\.com\/[^/]+\/[^/]+$/,
  );
});

test('the question before a cancel is in the bar, with who waits, and both answers are in reach', async ({ page }) => {
  await page.route('**/api/v2/pipelines/9119', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    p.workflows[0].variant = 'DISTRO=ubuntu24.04 ARCH=amd64';
    p.reused = [{ name: 'packages', variant: 'DISTRO=debian13', status: 'running', pipeline_number: 4517 }];
    p.waited_for_by = [{ id: 9120, number: 4520, workflows: [`${p.workflows[0].name} DISTRO=ubuntu24.04 ARCH=amd64`] }];
    await route.fulfill({ response: res, json: p });
  });
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(P4519);
    await page.getByTestId('cancel').tap();
    await expect(page.getByTestId('cancel-note')).toHaveText(
      /^#4520 waits for \S+ DISTRO=ubuntu24.04 ARCH=amd64 here and will not pass; packages DISTRO=debian13 runs on in #4517$/,
    );
    const box = (await page.getByTestId('cancel-confirm').boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    for (const b of [page.getByTestId('cancel-yes'), page.getByRole('button', { name: 'No', exact: true })]) {
      await expect(b).toBeInViewport({ ratio: 1 });
      expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    }
    // nothing of the note is cut
    expect(await page.getByTestId('cancel-note').evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
    await page.getByRole('button', { name: 'No', exact: true }).tap();
    await expect(page.getByTestId('cancel')).toBeVisible();
  }
});

/** The parts of a bar whose words do not fit in them, or that are over one another. */
const tight = (page: Page, bar: string) =>
  page.locator(bar).evaluate((el) => {
    const all = [...el.querySelectorAll<HTMLElement>('.btn, .seg button, .grep, .sel-bar > span')].filter(
      (e) => e.offsetWidth && getComputedStyle(e).display !== 'inline',
    );
    if (el.matches('.sel-bar')) all.push(...el.querySelectorAll<HTMLElement>(':scope > span:first-child'));
    const out = all.filter((e) => e.scrollWidth > e.clientWidth + 1 || e.getBoundingClientRect().right > innerWidth);
    const over = all.filter((e) =>
      all.some((o) => {
        const [a, b] = [e.getBoundingClientRect(), o.getBoundingClientRect()];
        return (
          o !== e &&
          !e.contains(o) &&
          a.left < b.right - 1 &&
          b.left < a.right - 1 &&
          a.top < b.bottom - 1 &&
          b.top < a.bottom - 1
        );
      }),
    );
    return [...out, ...over].map((e) => e.textContent || e.className);
  });

test('the words of the bar fit: without a pull request, with two actions, with larger text', async ({ page }) => {
  const bar = '.acts-bar';
  const one = async () => {
    expect(await tight(page, bar)).toEqual([]);
    expect((await page.locator(bar).locator('.r').boundingBox())!.height).toBeLessThan(50);
  };
  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 740 });
    // a push, whose commit is under More
    await page.goto(REPO + 4517);
    await expect(page.getByTestId('restart')).toHaveText(/^Restart from failed/);
    await one();
    await page.getByTestId('more').tap();
    await expect(page.getByRole('menuitem', { name: /^Commit/ })).toBeVisible();
  }
  await page.route('**/api/v2/pipelines/9119', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    p.workflows[0].status = 'failure';
    p.workflows[0].finished_at = p.started_at;
    for (const s of p.workflows[0].steps) s.status = 'failure';
    await route.fulfill({ response: res, json: p });
  });
  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(P4519);
    await expect(page.getByTestId('restart')).toHaveText(/^Restart from failed/);
    await expect(page.getByTestId('cancel')).toBeVisible();
    await one();
  }
  await page.goto(P4518);
  await page.getByTestId('restart').waitFor();
  await page.locator(bar).evaluate((el) => {
    for (const b of el.querySelectorAll<HTMLElement>('.btn'))
      b.style.fontSize = parseFloat(getComputedStyle(b).fontSize) * 2 + 'px';
  });
  expect(await tight(page, bar)).toEqual([]);
});

test('a refusal makes the bar higher, and the page ends over it all the same', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 740 });
  await page.route('**/api/**/restart*', (route) =>
    route.fulfill({ status: 403, json: { code: 'forbidden', message: 'not allowed to restart' } }),
  );
  await page.goto(P4518);
  await page.getByTestId('restart').tap();
  await expect(page.getByTestId('action-error')).toBeVisible();
  const end = page.locator('.ppl .runs .row').last();
  await expect
    .poll(async () => {
      await page.locator('.ppl').evaluate((e) => e.scrollTo(0, e.scrollHeight));
      const { y, height } = (await end.boundingBox())!;
      return y + height - (await page.locator('.acts-bar').boundingBox())!.y;
    })
    .toBeLessThanOrEqual(0);
});

test('two quick taps on Cancel ask, and cancel nothing', async ({ page }) => {
  let sent = 0;
  await page.route('**/cancel', (route) => {
    sent++;
    return route.abort();
  });
  for (const width of [430, 390, 320]) {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(P4519);
    const cancel = (await page.getByTestId('cancel').boundingBox())!;
    await page.getByTestId('cancel').tap();
    const yes = page.getByTestId('cancel-yes');
    const { x, y, width: w, height: h } = (await yes.boundingBox())!;
    // what of it lies where Cancel was
    const at = Math.min(cancel.x + cancel.width, x + w) - 2;
    await page.touchscreen.tap(at, y + h / 2);
    await page.waitForTimeout(100);
    expect([width, sent]).toEqual([width, 0]);
    await expect(yes).toBeEnabled();
  }
  await page.getByTestId('cancel-yes').tap();
  await expect.poll(() => sent).toBe(1);
});

test('long lines go on in the next row, unless told otherwise, and that is kept', async ({ page }) => {
  await openStep(page);
  const { wide, high, gap } = await rows(page);
  expect(wide).toBeLessThanOrEqual(0);
  expect(high).toBeGreaterThan(22);
  expect(gap).toBeLessThan(0.6);
  await wrap(page, false);
  expect((await rows(page)).high).toBe(22);
  await expect(hit(page)).toBeInViewport();
  await page.reload();
  await hit(page).waitFor();
  expect((await rows(page)).high).toBe(22);
  await wrap(page, true);
  expect((await rows(page)).high).toBeGreaterThan(22);
});

test('a line keeps its place while those over it turn out higher', async ({ page }) => {
  await openStep(page);
  const height = (await log(page).boundingBox())!.height;
  await expect.poll(() => topOf(page, CAUSE)).toBeCloseTo(Math.round(height / 4), -1);
  // the text of the pages comes late: rows of one line until then
  let hold: () => void = () => {};
  const held = new Promise<void>((done) => (hold = done));
  await page.route(/\/log\?/, async (route) => {
    await held;
    await route.continue();
  });
  await page.goto(`${P4518}?step=${MTR}&L=2000000`);
  const at = page.locator('.ln.sel');
  await at.waitFor();
  await page.getByTestId('crash-files').waitFor();
  // the core has taken of the height of the log: the line stands at a quarter of what is left
  const quarter = async () => Math.round((await log(page).boundingBox())!.height / 4);
  await expect.poll(async () => (await topOf(page, 2_000_000)) - (await quarter())).toBe(0);
  const before = await topOf(page, 2_000_000);
  hold();
  await expect(at.locator('.x')).not.toHaveText('·');
  await expect(page.locator('.ln.wait')).toHaveCount(0);
  expect(await topOf(page, 2_000_000)).toBe(before);
});

test.describe('under a finger', () => {
  test.skip(({ browserName }) => browserName !== 'chromium', 'only Chromium takes a finger that moves');

  test('the end of a log of lines of every height is at the bottom, and its start at the top, by the map', async ({
    page,
  }) => {
    await openStep(page);
    const map = (await page.getByTestId('minimap').boundingBox())!;
    const [x, y] = [map.x + 10, map.y + map.height / 2];
    await (await finger(page, line([x, y], [x, y + map.height]))).leave();
    await expect(page.locator('.ln[data-n="4200000"]')).toBeInViewport({ ratio: 1 });
    await expect(page.locator('.ln.wait')).toHaveCount(0);
    await expect.poll(async () => Math.round((await rows(page)).under)).toBe(6);
    await (await finger(page, line([x, y], [x, y - map.height]))).leave();
    await expect(page.locator('.ln[data-n="1"]')).toBeInViewport({ ratio: 1 });
    expect(await topOf(page, 1)).toBe(6);
  });

  test('the log goes with it, and glides on when let go', async ({ page }) => {
    await openStep(page);
    await expect(page.locator('.ln.wait')).toHaveCount(0);
    const from = await topOf(page, CAUSE);
    const f = await finger(page, line([200, 500], [200, 620]));
    // the first few pixels tell a drag from a tap
    await expect.poll(async () => Math.abs((await topOf(page, CAUSE)) - from - 120)).toBeLessThanOrEqual(1);
    await f.leave();
    // it had rested
    expect(Math.abs((await topOf(page, CAUSE)) - from - 120)).toBeLessThanOrEqual(1);
    await (await finger(page, line([200, 600], [200, 520]))).leave();
    await expect.poll(() => topOf(page, CAUSE).catch(() => -9999)).toBeLessThan(from);
  });

  test('rested before it leaves, it leaves the log where it is; a tap stops a glide and picks no line', async ({
    page,
  }) => {
    await openStep(page);
    const f = await finger(page, line([200, 500], [200, 560]));
    await page.waitForTimeout(150);
    const at = await topOf(page, CAUSE);
    await f.leave();
    await page.waitForTimeout(200);
    expect(await topOf(page, CAUSE)).toBe(at);
    await expect(page).not.toHaveURL(/[?&]L=/);

    await (await finger(page, line([200, 400], [200, 700]))).leave();
    await page.waitForTimeout(50);
    await page.touchscreen.tap(200, 450);
    const still = await page.getByTestId('first-line').textContent();
    await page.waitForTimeout(300);
    await expect(page.getByTestId('first-line')).toHaveText(still!);
    await expect(page).not.toHaveURL(/[?&]L=/);
    // the next one is a tap
    await page.touchscreen.tap(200, 450);
    await expect(page).toHaveURL(/[?&]L=\d+$/);
  });

  test('a header that folds ends the glide', async ({ page }) => {
    const step = 9118 * 1000 + 4;
    await page.request.post(`/__fixture/groups?step=${step}&log=big`);
    await page.goto(`${P4518}?step=${step}`);
    await hit(page).locator('.x').waitFor();
    await page.getByTestId('crash-files').waitFor();
    await (await finger(page, line([200, 400], [200, 700]))).leave();
    await page.waitForTimeout(50);
    // as the keyboard does it
    const n = await page.locator('.gh.up').evaluate((e: HTMLElement) => {
      e.querySelector<HTMLElement>('.gt')!.click();
      return Number(e.dataset.n);
    });
    await expect(page.locator(`.ln[data-n="${n}"] .gt`)).toHaveAttribute('aria-expanded', 'false');
    const at = await topOf(page, n);
    await page.waitForTimeout(300);
    expect(await topOf(page, n)).toBe(at);
  });

  test('what leads elsewhere ends the glide: Cause, Follow', async ({ page }) => {
    await openStep(page);
    for (const wait of [60, 300]) {
      await (await finger(page, line([200, 300], [200, 700], 5))).leave();
      await page.waitForTimeout(wait);
      await page.getByRole('button', { name: 'Cause', exact: true }).tap();
      await page.waitForTimeout(1000);
      await expect(hit(page)).toBeInViewport({ ratio: 1 });
    }
    await page.goto(`${P4519}?step=${stepOf(9119, 1, 35)}`);
    const follow = page.getByTestId('follow');
    await expect(follow).toHaveAttribute('aria-pressed', 'true');
    // there is nothing to move before its lines are there
    await log(page).locator('.ln').last().waitFor();
    await (await finger(page, line([200, 300], [200, 700], 5))).leave();
    await expect(follow).toHaveAttribute('aria-pressed', 'false');
    await follow.tap();
    await page.waitForTimeout(1000);
    await expect(follow).toHaveAttribute('aria-pressed', 'true');
  });

  test('of a window of any width moves the log', async ({ page }) => {
    await page.setViewportSize({ width: 1366, height: 900 });
    await openStep(page);
    const from = await topOf(page, CAUSE);
    const { x, y } = (await log(page).boundingBox())!;
    const f = await finger(page, line([x + 200, y + 100], [x + 200, y + 250]));
    await expect.poll(async () => Math.abs((await topOf(page, CAUSE)) - from - 150)).toBeLessThanOrEqual(1);
    await f.leave();
  });

  test('after a drag the first click of a mouse picks a line', async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 800 });
    await openStep(page);
    const { x, y } = (await log(page).boundingBox())!;
    const f = await finger(page, line([x + 200, y + 100], [x + 200, y + 160]));
    await page.waitForTimeout(150);
    await f.leave();
    await page.mouse.click(x + 30, y + 150);
    await expect(page).toHaveURL(/[?&]L=\d+$/);
  });

  test('sideways it shows the rest of the lines that do not wrap, as far as they go', async ({ page }) => {
    await openStep(page);
    await wrap(page, false);
    const x = page.locator('.ln.hit .x');
    const aside = () => x.evaluate((e) => parseFloat(getComputedStyle(e).textIndent));
    await (await finger(page, line([300, 500], [180, 505]))).leave();
    await expect.poll(aside).toBeLessThan(-100);
    for (let i = 0; i < 6; i++) await (await finger(page, line([350, 500], [30, 500], 4))).leave();
    const most = await aside();
    await (await finger(page, line([350, 500], [30, 500], 4))).leave();
    expect(await aside()).toBe(most);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    // back to whole lines and to cut ones again: from their start
    await wrap(page, true);
    await wrap(page, false);
    expect(await aside()).toBeCloseTo(0);
  });

  test('a second finger, and one the browser took away, move nothing', async ({ page }) => {
    await openStep(page);
    await expect(page.locator('.ln.wait')).toHaveCount(0);
    const at = await topOf(page, CAUSE);
    await log(page).evaluate((el) => {
      // of no real finger, to be captured
      el.setPointerCapture = () => {};
      const tell = (type: string, pointerId: number, isPrimary: boolean, clientY: number) =>
        el.dispatchEvent(
          new PointerEvent(type, { pointerId, isPrimary, clientX: 200, clientY, pointerType: 'touch', bubbles: true }),
        );
      tell('pointerdown', 71, true, 500);
      tell('pointerdown', 72, false, 400);
      for (let y = 410; y < 500; y += 10) tell('pointermove', 72, false, y);
      tell('pointerup', 72, false, 500);
      tell('pointercancel', 71, true, 500);
      for (let y = 510; y < 600; y += 10) tell('pointermove', 71, true, y);
    });
    await page.waitForTimeout(200);
    expect(await topOf(page, CAUSE)).toBe(at);
  });

  test('a long log under a finger is quick with lines that wrap', async ({ page }) => {
    await openStep(page);
    await page.evaluate(() => {
      const w = window as unknown as { __at: number[] };
      w.__at = [];
      const tick = (t: number) => {
        w.__at.push(t);
        requestAnimationFrame(tick);
      };
      requestAnimationFrame(tick);
    });
    for (let i = 0; i < 5; i++) await (await finger(page, line([200, 300], [200, 720], 14))).leave();
    await page.waitForTimeout(300);
    const steps = await page.evaluate(() => {
      const at = (window as unknown as { __at: number[] }).__at;
      return at
        .slice(1)
        .map((t, i) => t - at[i]!)
        .sort((a, b) => a - b);
    });
    expect(steps[Math.floor(steps.length * 0.9)]).toBeLessThan(34);
  });
});

test('a tap picks a line, Extend and another tap a range; both have a link', async ({ page }) => {
  await openStep(page);
  await page.locator(`.ln[data-n="${CAUSE - 2}"]`).tap();
  await expect(page).toHaveURL(new RegExp(`L=${CAUSE - 2}$`));
  const at = await topOf(page, CAUSE);
  await page.getByRole('button', { name: 'Extend' }).tap();
  await page.locator(`.ln[data-n="${CAUSE + 3}"]`).tap();
  await expect(page).toHaveURL(new RegExp(`L=${CAUSE - 2}-${CAUSE + 3}$`));
  await expect(page.locator('.ln.sel')).toHaveCount(6);
  expect(await topOf(page, CAUSE)).toBe(at);
  await page.reload();
  await expect(page.locator('.ln.sel').first()).toBeInViewport();
  await page.locator(`.ln[data-n="${CAUSE}"]`).tap();
  await page.getByRole('button', { name: 'Clear the selection' }).tap();
  await expect(page).not.toHaveURL(/L=/);
});

test('a line picked at the foot of the log stays in view, over the bar that comes with it', async ({ page }) => {
  await openStep(page);
  const { y, height } = (await log(page).boundingBox())!;
  await page.touchscreen.tap(200, y + height - 4);
  await expect(page.getByTestId('selection')).toBeVisible();
  await expect(page.locator('.ln.sel')).toBeInViewport({ ratio: 1 });
  const cut = await page
    .locator('.ln.sel')
    .evaluate((e) => e.getBoundingClientRect().bottom - e.closest('.log')!.getBoundingClientRect().bottom);
  expect(cut).toBeLessThanOrEqual(0.5);
});

test('Cause and the search lead through the log', async ({ page }) => {
  await openStep(page);
  const map = (await page.getByTestId('minimap').boundingBox())!;
  await page.touchscreen.tap(map.x + 9, map.y + map.height / 2);
  await expect(hit(page)).toHaveCount(0);
  await page.getByRole('button', { name: 'Cause', exact: true }).tap();
  await expect(hit(page)).toBeInViewport({ ratio: 1 });
  const field = page.getByTestId('grep');
  await field.tap();
  await field.fill('mcol-5512.reject');
  // the field has the bar, and what was found is over it
  await expect(page.getByRole('button', { name: 'Steps', exact: true })).toBeHidden();
  await field.press('Enter');
  await expect(page.locator(`.ln.sel[data-n="${CAUSE + 1}"]`)).toBeInViewport({ ratio: 1 });
  expect(Number(await field.evaluate((e) => parseFloat(getComputedStyle(e).fontSize)))).toBeGreaterThanOrEqual(16);
  await page.getByRole('button', { name: 'Close the search' }).tap();
  await expect(page.getByRole('button', { name: 'Steps', exact: true })).toBeVisible();
});

test('the search can be told to be a regex before a word is in it', async ({ page }) => {
  await openStep(page);
  await page.getByTestId('grep').tap();
  await page.getByTestId('regex-toggle').tap();
  await expect(page.getByTestId('regex-toggle')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByTestId('grep')).toBeFocused();
  await expect(page.getByRole('button', { name: 'Steps', exact: true })).toBeHidden();
});

test('Errors lead from one line that looks like an error to the next', async ({ page }) => {
  const at = async () => Number(/L=(\d+)$/.exec(page.url())?.[1]);
  await page.goto(`${P4518}?step=${MTR}&L=2000000`);
  await page.locator('.ln.sel').waitFor();
  await page.getByTestId('errors').tap();
  await expect.poll(at).toBeGreaterThan(2_000_000);
  const first = await at();
  await expect(page.locator(`.ln.sel[data-n="${first}"]`)).toBeInViewport({ ratio: 1 });
  await expect(page.getByTestId('log-note')).toContainText('error-like line');
  await page.getByTestId('next-match').tap();
  await expect.poll(at).toBeGreaterThan(first);
});

test('one who comes by a link to a line has the log, not the bar of the lines', async ({ page }) => {
  await page.goto(`${P4518}?step=${MTR}&L=${CAUSE - 2}`);
  await expect(page.locator('.ln.sel')).toBeInViewport();
  await page.getByTestId('crash-files').waitFor();
  await expect(page.getByTestId('selection')).toHaveCount(0);
  await page.touchscreen.tap(150, (await page.locator('.ln.sel').boundingBox())!.y + 40);
  await expect(page.getByTestId('selection')).toBeVisible();
});

test('the names of a matrix are told to their end', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  const name = 'matrix 0 DISTRO=ubuntu24.04 ARCH=arm64 COMPILER=clang-18';
  await page.route('**/api/v2/pipelines/9118', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    p.workflows[0].name = name;
    for (const s of p.workflows[0].steps) s.workflow = name;
    await route.fulfill({ response: res, json: p });
  });
  await page.goto(P4518);
  const nm = page.locator('.wf .nm').first();
  await expect(nm).toHaveText(name);
  expect(await nm.evaluate((e) => [e.scrollWidth - e.clientWidth, e.scrollHeight - e.clientHeight])).toEqual([0, 0]);
});

test('Errors are gone through in one line of tools, and left by the same button', async ({ page }) => {
  for (const [width, at] of [
    [320, `${P4518}?step=${MTR}`],
    [390, `${P4519}?step=${stepOf(9119, 1, 35)}`],
  ] as const) {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(at);
    await page.locator('.ln').first().waitFor();
    const errors = page.getByTestId('errors');
    const { height } = (await page.locator('.tb').boundingBox())!;
    await errors.tap();
    await expect(errors).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByTestId('next-match')).toBeInViewport({ ratio: 1 });
    expect((await page.locator('.tb').boundingBox())!.height).toBe(height);
    expect(await tight(page, '.tb')).toEqual([]);
    await errors.tap();
    await expect(errors).toHaveAttribute('aria-pressed', 'false');
    await expect(page.getByTestId('next-match')).toHaveCount(0);
  }
});

test('the lines picked are told whole', async ({ page }) => {
  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 740 });
    await openStep(page);
    await page.locator(`.ln[data-n="${CAUSE}"]`).tap();
    await page.getByRole('button', { name: 'Extend' }).tap();
    expect(await tight(page, '.sel-bar')).toEqual([]);
    await page.locator(`.ln[data-n="${CAUSE + 3}"]`).tap();
    await expect(page.getByTestId('selection')).toContainText('4 lines');
    expect(await tight(page, '.sel-bar')).toEqual([]);
  }
});

test('a step without lines, or without a log, says so', async ({ page }) => {
  await page.route('**/log/meta', (route) =>
    route.fulfill({ json: { step_id: UNIT, line_count: 0, bytes: 0, last_line_t_s: 0, step_status: 'success' } }),
  );
  const ok = `${REPO}4502?step=${stepOf(9102, 0, 3)}`;
  await page.goto(ok);
  await expect(page.getByText('The step wrote no lines.')).toBeVisible();
  await expect(page.getByTestId('first-line')).toHaveCount(0);
  await page.unroute('**/log/meta');
  await page.route('**/log/meta', (route) =>
    route.fulfill({ status: 404, json: { code: 'not_found', message: 'no log' } }),
  );
  await page.goto(ok);
  await expect(page.getByText('There is no log to show.')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('log-note')).toHaveText('no log');
});

test('on its side: the search has room, and the text of a line picks it', async ({ page }) => {
  await page.setViewportSize({ width: 844, height: 390 });
  await page.goto(`${P4519}?step=${stepOf(9119, 1, 35)}`);
  await expect(page.getByTestId('follow')).toBeVisible();
  expect((await page.getByTestId('grep').boundingBox())!.width).toBeGreaterThan(50);
  expect(await tight(page, '.tb')).toEqual([]);
  await openStep(page);
  const text = (await page.locator(`.ln[data-n="${CAUSE - 1}"] .x`).boundingBox())!;
  await page.touchscreen.tap(text.x + 60, text.y + 11);
  await expect(page).toHaveURL(new RegExp(`L=${CAUSE - 1}$`));
  // the tree has the little height there is
  await page.getByRole('button', { name: /bugfixes/ }).tap();
  await expect(steps(page).getByRole('button', { name: /^Needs attention/ })).toHaveAttribute('aria-expanded', 'false');
});

test('the keyboard covers nothing that is needed: the search stays over it, the log is lower', async ({ page }) => {
  await page.addInitScript(() => {
    let height: number | undefined;
    const real = Object.getOwnPropertyDescriptor(VisualViewport.prototype, 'height')!;
    Object.defineProperty(VisualViewport.prototype, 'height', {
      get(this: VisualViewport) {
        return height ?? (real.get!.call(this) as number);
      },
    });
    const scale = Object.getOwnPropertyDescriptor(VisualViewport.prototype, 'scale')!;
    Object.defineProperty(VisualViewport.prototype, 'scale', {
      get(this: VisualViewport) {
        return (window as unknown as { __scale?: number }).__scale ?? (scale.get!.call(this) as number);
      },
    });
    (window as unknown as { __keyboard: (h?: number) => void }).__keyboard = (h) => {
      height = h === undefined ? undefined : window.innerHeight - h;
      window.visualViewport!.dispatchEvent(new Event('resize'));
    };
  });
  await openStep(page);
  await page.getByTestId('grep').tap();
  const before = (await log(page).boundingBox())!.height;
  const keyboard = (h?: number) =>
    page.evaluate((h) => (window as unknown as { __keyboard: (h?: number) => void }).__keyboard(h), h);
  await keyboard(300);
  await expect.poll(async () => (await log(page).boundingBox())!.height).toBe(before - 300);
  const field = (await page.getByTestId('grep').boundingBox())!;
  expect(field.y + field.height).toBeLessThanOrEqual(544);
  await expect(hit(page)).toBeInViewport({ ratio: 1 });
  await keyboard();
  await expect.poll(async () => (await log(page).boundingBox())!.height).toBe(before);
  // zoomed in with two fingers, what is seen is lower too, and no keyboard is there
  await page.evaluate(() => ((window as unknown as { __scale: number }).__scale = 2));
  await keyboard(422);
  await page.waitForTimeout(100);
  expect((await log(page).boundingBox())!.height).toBe(before);
});

/** Lines come to the logs, as many as told of the state of their step. */
const lengthen = (page: Page, by: (status: string) => number) =>
  page.route('**/log/meta', async (route) => {
    const res = await route.fetch();
    const meta = await res.json();
    await route.fulfill({ response: res, json: { ...meta, line_count: meta.line_count + by(meta.step_status) } });
  });

test('a step that runs is followed to its last line, until the log is moved', async ({ page }) => {
  let more = 0;
  await lengthen(page, () => more);
  // it waits for a while yet
  await page.goto(`${P4519}?step=${stepOf(9119, 1, 35)}`);
  const follow = page.getByTestId('follow');
  await expect(follow).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(async () => Math.round((await rows(page)).under)).toBe(6);
  const { last } = await rows(page);
  const atEnd = (n: number) =>
    expect
      .poll(
        async () => {
          const r = await rows(page);
          return [r.last, Math.round(r.under)];
        },
        { timeout: 10_000 },
      )
      .toEqual([n, 6]);
  more = 7;
  await atEnd(last + 7);
  const map = (await page.getByTestId('minimap').boundingBox())!;
  await page.touchscreen.tap(map.x + 9, map.y + map.height / 2);
  await expect(follow).toHaveAttribute('aria-pressed', 'false');
  await follow.tap();
  await expect(follow).toHaveAttribute('aria-pressed', 'true');
  await atEnd(last + 7);
});

test('the lines that come with the end of a step that was followed are in view', async ({ page }) => {
  await lengthen(page, (status) => (status === 'running' ? 0 : 7));
  await page.goto(P4519);
  await page.getByText('Running now').locator('xpath=ancestor::section').locator('.row').first().tap();
  await expect(page.getByTestId('follow')).toHaveAttribute('aria-pressed', 'true');
  const { last } = await rows(page);
  await expect(page.getByTestId('follow')).toHaveCount(0, { timeout: 40_000 });
  await expect(page.locator(`.ln[data-n="${last + 7}"]`)).toBeInViewport({ ratio: 1 });
});

test('the steps are in a sheet, at the one that is open; a tap opens another', async ({ page }) => {
  await openStep(page);
  for (const open of [
    page.getByRole('button', { name: 'Steps', exact: true }),
    page.getByRole('button', { name: /bugfixes/ }),
  ]) {
    await open.tap();
    await expect(steps(page).locator('.ts.sel')).toBeInViewport({ ratio: 1 });
    await page.goBack();
    await expect(steps(page)).toHaveCount(0);
    await expect(page).toHaveURL(`${P4518}?step=${MTR}`);
    await page.waitForFunction(() => !history.state.sheet);
  }
  await page.getByRole('button', { name: 'Steps', exact: true }).tap();
  const tree = steps(page).getByRole('tree');
  await expect(tree.getByRole('treeitem', { name: /columnstore\/setup/ }).first()).toHaveAttribute('aria-level', '2');
  await steps(page).getByPlaceholder('Filter steps by name').fill('unit-tests');
  await steps(page).locator('.ts', { hasText: 'unit-tests' }).first().tap();
  await expect(steps(page)).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`step=${UNIT}`));
  await expect(page.locator('.ph h1')).toContainText('unit-tests');
});

test('Back from a step is the pipeline, however many steps were looked at, and then where one came from', async ({
  page,
}) => {
  await page.goto('/pipelines');
  await page.locator(`a.prow[href="${P4518}"]`).first().tap();
  await expect(page.getByRole('button', { name: 'Open log at cause' })).toBeVisible();
  // it may be where the row was: a tap at once would be the second one on the row
  await heardAgain(page);
  await page.getByRole('button', { name: 'Open log at cause' }).tap();
  await hit(page).waitFor();
  await page.getByRole('button', { name: 'Steps', exact: true }).tap();
  await steps(page).locator('.ts:not(.sel)').first().tap();
  await expect(steps(page)).toHaveCount(0);
  await page.getByRole('button', { name: 'Back to the pipeline' }).tap();
  await expect(page).toHaveURL(P4518);
  await expect(page.getByTestId('first-cause')).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL('/pipelines');
  // opened by its link there is no page before it: Back of the page leads up
  await openStep(page);
  await page.getByRole('button', { name: 'Back to the pipeline' }).tap();
  await expect(page).toHaveURL(P4518);
});

test('Back is the pipeline, then up, for one who came by a link to a step', async ({ page }) => {
  await openStep(page);
  await page.getByRole('button', { name: 'Back to the pipeline' }).tap();
  await expect(page).toHaveURL(P4518);
  await page.getByRole('button', { name: 'Back', exact: true }).tap();
  await expect(page).toHaveURL(/\/pull\/3312$/);
});

test('and for one who looked at others from there', async ({ page }) => {
  await openStep(page);
  for (const name of ['unit-tests', 'smoke']) {
    await page.getByRole('button', { name: 'Steps', exact: true }).tap();
    await steps(page).getByPlaceholder('Filter steps by name').fill(name);
    await steps(page).locator('.ts', { hasText: name }).first().tap();
    await expect(steps(page)).toHaveCount(0);
    await expect(page.locator('.ph h1')).toContainText(name);
  }
  await page.getByRole('button', { name: 'Back to the pipeline' }).tap();
  await expect(page).toHaveURL(P4518);
  await page.getByRole('button', { name: 'Back', exact: true }).tap();
  await expect(page).toHaveURL(/\/pull\/3312$/);
});

test('the choice to wrap is kept for the tab without a storage', async ({ page }) => {
  await page.addInitScript(() =>
    Object.defineProperty(window, 'localStorage', {
      get() {
        throw new Error('none');
      },
    }),
  );
  await openStep(page);
  await wrap(page, false);
  await page.getByRole('button', { name: 'Steps', exact: true }).tap();
  await steps(page).locator('.ts:not(.sel)').first().tap();
  await expect(steps(page)).toHaveCount(0);
  await page.getByTestId('step-menu').tap();
  await expect(page.getByTestId('wrap')).toHaveAttribute('aria-checked', 'false');
});

test('the tests of a step: the name, the runs and the log of a test fit', async ({ page }) => {
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(`${P4518}?step=${MTR}&tab=tests`);
    await page.locator('.tt-head').first().tap();
    await expect(page.locator('.tt-dots')).toBeVisible();
    const out = await page
      .locator('.tt')
      .evaluate((el) =>
        [...el.querySelectorAll('*')]
          .filter((e) => !e.closest('.tt-filters button, .tt-lines') && e.getBoundingClientRect().right > innerWidth)
          .map((e) => e.className),
      );
    expect(out).toEqual([]);
    await page.getByRole('button', { name: /^Open in log at line/ }).tap();
    await expect(page.getByRole('tab', { name: 'Log' })).toHaveAttribute('aria-selected', 'true');
    await expect(hit(page)).toBeInViewport();
  }
});

for (const theme of ['graphite', 'porcelain', 'linen'])
  test(`small words can be read in ${theme}`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto(P4518);
    for (const of of ['.meta .state', '.crumbs .tag', '.cause .lab .r'])
      expect(await contrast(page.locator(of).first()), of).toBeGreaterThanOrEqual(4.5);
    await openStep(page);
    expect(await contrast(page.locator('.ph .st-fail').first())).toBeGreaterThanOrEqual(4.5);
  });

test.describe('on its side', () => {
  test.use({ viewport: { width: 844, height: 390 } });

  test('the step has the window: six lines of its log and more, and its tools in one row', async ({ page }) => {
    await openStep(page);
    await expect(page.getByTestId('pipeline-header')).toBeHidden();
    expect((await log(page).boundingBox())!.height).toBeGreaterThan(6 * 22);
    expect((await page.locator('.ppl .tb').boundingBox())!.height).toBeLessThan(60);
    await expect(hit(page)).toBeInViewport({ ratio: 1 });
    await page.getByRole('button', { name: /bugfixes/ }).tap();
    await expect(steps(page).locator('.ts.sel')).toBeInViewport({ ratio: 1 });
    await page.goBack();
    // the log alone has the height of the tabs and of the cause too
    const before = (await log(page).boundingBox())!.height;
    await page.getByRole('button', { name: 'Show the log alone' }).tap();
    expect((await log(page).boundingBox())!.height).toBeGreaterThan(before + 40);
  });
});

test.describe('a narrow window of a computer', () => {
  test.use({ viewport: { width: 1000, height: 800 }, isMobile: false, hasTouch: false });

  test('the text of the log is selected with the mouse', async ({ page }) => {
    await openStep(page);
    const { x, y } = (await hit(page).locator('.x').boundingBox())!;
    await page.mouse.move(x + 4, y + 11);
    await page.mouse.down();
    await page.mouse.move(x + 200, y + 11, { steps: 4 });
    await page.mouse.up();
    expect((await page.evaluate(() => getSelection()!.toString())).length).toBeGreaterThan(10);
  });

  test('the keys of the tree work in its sheet', async ({ page }) => {
    await openStep(page);
    const tree = page.getByRole('button', { name: /bugfixes/ });
    await tree.click();
    await expect(steps(page).getByRole('tree')).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('k');
    await page.keyboard.press('k');
    await page.keyboard.press('Enter');
    await expect(steps(page)).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`step=${MTR - 1}$`));
    // Esc closes the sheet, not the step
    await tree.or(page.locator('button.ti')).first().click();
    await expect(steps(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(steps(page)).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`step=${MTR - 1}$`));
  });

  test('the sheet of the steps does not come back with the width', async ({ page }) => {
    await openStep(page);
    await page.getByRole('button', { name: /bugfixes/ }).click();
    await expect(steps(page)).toBeVisible();
    await page.setViewportSize({ width: 1300, height: 800 });
    await expect(page.getByRole('tree')).toBeVisible();
    await expect(steps(page)).toHaveCount(0);
    await page.setViewportSize({ width: 1000, height: 800 });
    await expect(page.locator('button.ti')).toBeVisible();
    await expect(steps(page)).toHaveCount(0);
  });
});
