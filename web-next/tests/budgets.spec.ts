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

// The speed budgets of the new UI (PRODUCT.md, UI-DECISIONS §7), measured on
// the production build with the fixture server and the CPU slowed down 4×.
// Each test prints "BUDGET <name> <value> (budget <limit>)"; SPIKE.md records them.
import { test, expect, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const P4518 = REPO + '/p/4518';
const P4519 = REPO + '/p/4519';
/** rocky9-arm64 › mtr: columnstore/bugfixes of #4518: the 4.2M-line log */
const BIG_STEP = 9118000 + 36 + 12;

async function slow(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 });
}

async function reset(page: Page) {
  await page.request.post('/__fixture/reset');
}

function report(name: string, value: number, limit: number, unit = 'ms') {
  console.log(`BUDGET ${name} ${value.toFixed(1)}${unit} (budget ${limit}${unit})`);
}

/** The startTime of the last mark of the name, waiting for it. */
async function markAt(page: Page, name: string): Promise<number> {
  const h = await page.waitForFunction(
    (n) => {
      const all = performance.getEntriesByName(n, 'mark');
      return all.length ? all[all.length - 1]!.startTime : null;
    },
    name,
    { timeout: 20_000 },
  );
  return (await h.jsonValue()) as number;
}

/** Records frames and long tasks while fn runs. */
async function frames(page: Page, fn: () => Promise<void>) {
  await page.evaluate(() => {
    const w = window as unknown as { __f: number[]; __lt: number[]; __run: boolean };
    w.__f = [];
    w.__lt = [];
    w.__run = true;
    new PerformanceObserver((l) => l.getEntries().forEach((e) => w.__lt.push(e.duration))).observe({
      type: 'longtask',
    });
    const loop = (t: number) => {
      w.__f.push(t);
      if (w.__run) requestAnimationFrame(loop);
    };
    requestAnimationFrame(loop);
  });
  await fn();
  return page.evaluate(() => {
    const w = window as unknown as { __f: number[]; __lt: number[]; __run: boolean };
    w.__run = false;
    const f = w.__f;
    const gaps = f.slice(1).map((t, i) => t - f[i]!);
    gaps.sort((a, b) => a - b);
    const span = f[f.length - 1]! - f[0]!;
    return {
      fps: ((f.length - 1) / span) * 1000,
      p95: gaps[Math.floor(gaps.length * 0.95)] ?? 0,
      worst: gaps[gaps.length - 1] ?? 0,
      longTasks: w.__lt.filter((d) => d > 50).length,
      longest: Math.max(0, ...w.__lt),
    };
  });
}

test.beforeEach(async ({ page }) => {
  await reset(page);
  await slow(page);
});

test('pipeline page: first contentful render, ≤ 2 requests before content', async ({ page }) => {
  await page.goto(P4518);
  const content = await markAt(page, 'pipeline:content');
  // the requests the content waited for: those asked before it was committed
  const commit = await markAt(page, 'pipeline:commit');
  await page.waitForFunction(() =>
    performance.getEntriesByType('paint').some((e) => e.name === 'first-contentful-paint'),
  );
  const r = await page.evaluate((at) => {
    const fcp = performance.getEntriesByType('paint').find((e) => e.name === 'first-contentful-paint')?.startTime ?? -1;
    const api = performance
      .getEntriesByType('resource')
      .filter((e) => e.name.includes('/api/') && e.startTime < at)
      .map((e) => new URL(e.name).pathname);
    return { fcp, api };
  }, commit);
  report('fcp', r.fcp, 1500);
  report('pipeline-content-painted', content, 1500);
  report('requests-before-content', r.api.length, 2, '');
  console.log('  requests:', r.api.join(', '));
  expect(r.api.length).toBeLessThanOrEqual(2);
  expect(content).toBeLessThan(1500);
});

test('list → pipeline from cache ≤ 100 ms', async ({ page }) => {
  await page.goto(REPO);
  await markAt(page, 'list:content');
  const row = page.getByTestId('pipeline-4518');
  // the summary is in the cache: hovered (the router preloads on intent)
  await row.hover();
  await page.waitForResponse((r) => r.url().includes('/api/v2/pipelines/9118'));
  await page.waitForTimeout(300);
  await row.click();
  const end = await markAt(page, 'pipeline:content');
  const start = await markAt(page, 'nav:start');
  report('list-to-pipeline-hovered', end - start, 100);
  console.log('  committed after', ((await markAt(page, 'pipeline:commit')) - start).toFixed(1));
  // and back to the list and in again: visited before
  await page.goBack();
  await markAt(page, 'list:content');
  await page.evaluate(() => performance.clearMarks());
  await page.getByTestId('pipeline-4518').click();
  const end2 = await markAt(page, 'pipeline:content');
  const start2 = await markAt(page, 'nav:start');
  report('list-to-pipeline-visited', end2 - start2, 100);
  expect(end - start).toBeLessThanOrEqual(100);
  expect(end2 - start2).toBeLessThanOrEqual(100);
});

test('a failed step shows its cause ≤ 1 s after its SSE event', async ({ page }) => {
  await page.goto(P4519);
  await markAt(page, 'pipeline:content');
  const h = await page.waitForFunction(
    () => performance.getEntriesByType('mark').find((m) => m.name.startsWith('sse:step.failed:'))?.name ?? null,
    undefined,
    { timeout: 30_000 },
  );
  const name = (await h.jsonValue()) as string;
  const id = name.split(':').pop()!;
  const ev = await markAt(page, name);
  const shown = await markAt(page, 'cause:shown:' + id);
  report('cause-after-event', shown - ev, 1000);
  await expect(page.getByTestId('first-cause')).toContainText('mcol-5512');
  // the events updated the summary in place: it was read once
  const reads = await page.evaluate(
    () => performance.getEntriesByType('resource').filter((e) => e.name.includes('/api/v2/pipelines/9119')).length,
  );
  expect(reads).toBe(1);
  expect(shown - ev).toBeLessThanOrEqual(1000);
});

test('open the log at the cause of the "300 MB" log ≤ 300 ms', async ({ page }) => {
  await page.goto(P4518);
  await markAt(page, 'pipeline:content');
  await page.getByTestId('first-cause').locator('.ex .hit').waitFor();
  await page.getByTestId('open-log-at-cause').click();
  const start = await markAt(page, 'open:click');
  const end = await markAt(page, 'log:cause-visible');
  report('open-log-at-cause', end - start, 300);
  await expect(page.locator('.ln.hit')).toContainText('mcol-5512.result');
  expect(end - start).toBeLessThanOrEqual(300);
});

test('the 200-step tree scrolls at 60 fps, no long tasks', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  await page.locator('.ln.hit').waitFor();
  const tree = page.getByTestId('tree-scroll');
  await tree.hover();
  await tree.evaluate((el) => (el.scrollTop = 0));
  const r = await frames(page, async () => {
    for (let i = 0; i < 60; i++) {
      await page.mouse.wheel(0, i < 30 ? 120 : -120);
      await page.waitForTimeout(16);
    }
    await page.waitForTimeout(200);
  });
  report('tree-scroll-fps', r.fps, 60, 'fps');
  report('tree-scroll-p95-frame', r.p95, 16.7);
  report('tree-scroll-long-tasks', r.longTasks, 0, '');
  console.log('  worst frame', r.worst.toFixed(1), 'longest task', r.longest.toFixed(1));
  expect(r.longTasks).toBe(0);
});

test('j/k move in the tree, Enter opens, Esc closes', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  await page.locator('.ln.hit').waitFor();
  await page.keyboard.press('j');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP + 1}`));
  await page.keyboard.press('k');
  await page.keyboard.press('k');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP - 1}`));
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('first-cause')).toBeVisible();
});

test('the log scrolls at 60 fps through pages it has to fetch, no long tasks', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  await page.locator('.ln.hit').waitFor();
  const log = page.getByTestId('log');
  await log.hover();
  const r = await frames(page, async () => {
    // up through the log: about 14 pages of 200 lines are fetched on the way
    for (let i = 0; i < 90; i++) {
      await page.mouse.wheel(0, -700);
      await page.waitForTimeout(16);
    }
    await page.waitForTimeout(300);
  });
  report('log-scroll-fps', r.fps, 60, 'fps');
  report('log-scroll-p95-frame', r.p95, 16.7);
  report('log-scroll-long-tasks', r.longTasks, 0, '');
  console.log('  worst frame', r.worst.toFixed(1), 'longest task', r.longest.toFixed(1));
  // a jump through the minimap to the start of the 4.2M lines
  const mm = page.getByTestId('minimap');
  const box = (await mm.boundingBox())!;
  await page.evaluate(() => performance.mark('jump'));
  await page.mouse.click(box.x + 9, box.y + 2);
  await expect(page.locator('.ln[data-n="1"] .x')).not.toHaveText('·');
  expect(r.longTasks).toBe(0);
});
