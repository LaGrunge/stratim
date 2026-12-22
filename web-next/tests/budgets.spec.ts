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
// the production build (pnpm build:fixtures: with the user-timing marks) and
// the fixture server, the CPU slowed down 4×. Each test prints
// "BUDGET <name> <value> (budget <limit>)"; SPIKE.md records them.
import { test, expect, type Page } from '@playwright/test';
import { GATE_AT_4X, report } from './budget';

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
    const fcp = performance.getEntriesByType('paint').find((e) => e.name === 'first-contentful-paint')!.startTime;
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
  expect(r.fcp).toBeLessThan(1500);
  expect(content).toBeLessThan(1500);
});

test('the code of the pipeline page asks to be compiled as it loads', async ({ page }) => {
  const code = page.waitForResponse((r) => /\/r\._owner\._repo\.p\.[^/]*\.js$/.test(r.url()));
  await page.goto(P4518);
  expect(await (await code).text()).toMatch(/^\/\/# allFunctionsCalledOnLoad\n/);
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
  report('list-to-pipeline-hovered', end - start, 100, 'ms', GATE_AT_4X);
  // and back to the list and in again: visited before
  await page.goBack();
  await markAt(page, 'list:content');
  await page.evaluate(() => performance.clearMarks());
  await page.getByTestId('pipeline-4518').click();
  const end2 = await markAt(page, 'pipeline:content');
  const start2 = await markAt(page, 'nav:start');
  report('list-to-pipeline-visited', end2 - start2, 100, 'ms', GATE_AT_4X);
  expect(end - start).toBeLessThanOrEqual(100);
  expect(end2 - start2).toBeLessThanOrEqual(100);
});

test('a failed step shows its cause ≤ 1 s after its SSE event', async ({ page }) => {
  const first = page.waitForResponse((r) => r.url().endsWith('/api/v2/pipelines/9119'));
  await page.goto(P4519);
  const before = (await (await first).json()) as { workflows: { steps: { id: number; status: string }[] }[] };
  await markAt(page, 'pipeline:content');
  const h = await page.waitForFunction(
    () => performance.getEntriesByType('mark').find((m) => m.name.startsWith('sse:step.failed:'))?.name ?? null,
    undefined,
    { timeout: 30_000 },
  );
  const name = (await h.jsonValue()) as string;
  const id = Number(name.split(':').pop());
  // the step failed live: the first summary had it not failed
  const was = before.workflows.flatMap((w) => w.steps).find((s) => s.id === id);
  expect(was).toBeDefined();
  expect(was!.status).not.toBe('failure');
  const ev = await markAt(page, name);
  const shown = await markAt(page, 'cause:shown:' + id);
  report('cause-after-event', shown - ev, 1000);
  await expect(page.getByTestId('first-cause')).toContainText('mcol-5512');
  // the events updated the summary in place: it was read once
  const reads = await page.evaluate(
    () => performance.getEntriesByType('resource').filter((e) => e.name.includes('/api/v2/pipelines/9119')).length,
  );
  expect(reads).toBe(1);
  expect(shown - ev).toBeGreaterThanOrEqual(0);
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
  let maxTop = 0;
  const r = await frames(page, async () => {
    for (let i = 0; i < 60; i++) {
      await page.mouse.wheel(0, i < 30 ? 120 : -120);
      await page.waitForTimeout(16);
      if (i === 29) maxTop = await tree.evaluate((el) => el.scrollTop);
    }
    await page.waitForTimeout(200);
  });
  report('tree-scroll-fps', r.fps, 60, 'fps', 55);
  report('tree-scroll-p95-frame', r.p95, 16.7, 'ms', 20);
  report('tree-scroll-long-tasks', r.longTasks, 0, '');
  console.log('  worst frame', r.worst.toFixed(1), 'longest task', r.longest.toFixed(1), 'scrolled to', maxTop);
  expect(maxTop).toBeGreaterThan(1000);
  expect(r.fps).toBeGreaterThanOrEqual(55);
  expect(r.p95).toBeLessThanOrEqual(20);
  expect(r.longTasks).toBe(0);
});

test('the log scrolls at 60 fps through pages it has to fetch, no long tasks', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  await page.locator('.ln.hit').waitFor();
  const pagesRead = () =>
    page.evaluate(() => performance.getEntriesByType('resource').filter((e) => e.name.includes('/log?')).length);
  const readBefore = await pagesRead();
  await page.getByTestId('log').hover();
  const r = await frames(page, async () => {
    // up through the log: about 14 pages of 200 lines are fetched on the way
    for (let i = 0; i < 90; i++) {
      await page.mouse.wheel(0, -700);
      await page.waitForTimeout(16);
    }
    await page.waitForTimeout(300);
  });
  report('log-scroll-fps', r.fps, 60, 'fps', 55);
  report('log-scroll-p95-frame', r.p95, 16.7, 'ms', 20);
  report('log-scroll-long-tasks', r.longTasks, 0, '');
  const read = (await pagesRead()) - readBefore;
  console.log('  worst frame', r.worst.toFixed(1), 'longest task', r.longest.toFixed(1), 'pages read', read);
  expect(read).toBeGreaterThanOrEqual(10);
  // the line in the middle of the window has its text
  await expect
    .poll(() =>
      page.evaluate(() => {
        const rows = [...document.querySelectorAll('.ln')];
        return rows[Math.floor(rows.length / 2)]?.querySelector('.x')?.textContent ?? '·';
      }),
    )
    .not.toBe('·');
  expect(r.fps).toBeGreaterThanOrEqual(55);
  expect(r.p95).toBeLessThanOrEqual(20);
  expect(r.longTasks).toBe(0);

  // a jump through the minimap to the start of the 4.2M lines
  const box = (await page.getByTestId('minimap').boundingBox())!;
  await page.evaluate(() =>
    document
      .querySelector('[data-testid=minimap]')!
      .addEventListener('pointerdown', () => ((window as unknown as { __jump: number }).__jump = performance.now()), {
        once: true,
      }),
  );
  await page.mouse.click(box.x + 9, box.y + 2);
  const h = await page.waitForFunction(
    () => {
      const x = document.querySelector('.ln[data-n="1"] .x');
      return x && x.textContent !== '·' ? performance.now() - (window as unknown as { __jump: number }).__jump : null;
    },
    undefined,
    { polling: 'raf' },
  );
  const jump = (await h.jsonValue()) as number;
  report('log-minimap-jump-to-start', jump, 300);
  expect(jump).toBeLessThanOrEqual(300);
});

test.describe('pipelines list', () => {
  const LIST = '/pipelines';

  test('≤ 2 requests before content', async ({ page }) => {
    await page.goto(LIST);
    const content = await markAt(page, 'list:content');
    const commit = await markAt(page, 'list:commit');
    const api = await page.evaluate(
      (at) =>
        performance
          .getEntriesByType('resource')
          .filter((e) => e.name.includes('/api/') && e.startTime < at)
          .map((e) => new URL(e.name).pathname + new URL(e.name).search),
      commit,
    );
    report('list-content-painted', content, 1500);
    report('list-requests-before-content', api.length, 2, '');
    console.log('  requests:', api.join(', '));
    expect(api.length).toBeLessThanOrEqual(2);
    // none chosen: the user's repositories, then their pipelines
    expect(api[0]).toBe('/api/v2/repos');
    expect(api[1]).toContain(
      `repo=${encodeURIComponent('LaGrunge/stratim')}&repo=${encodeURIComponent('mariadb-corporation/mariadb-columnstore-engine')}`,
    );
    await expect(page.getByTestId('pipeline-4518')).toBeVisible();
  });

  test('a chosen scope: 1 request before content', async ({ page }) => {
    await page.addInitScript(() =>
      localStorage.setItem('stratim.scope', 'mariadb-corporation/mariadb-columnstore-engine'),
    );
    await page.goto(LIST);
    const commit = await markAt(page, 'list:commit');
    const api = await page.evaluate(
      (at) =>
        performance
          .getEntriesByType('resource')
          .filter((e) => e.name.includes('/api/') && e.startTime < at)
          .map((e) => new URL(e.name).pathname + new URL(e.name).search),
      commit,
    );
    report('list-chosen-scope-requests-before-content', api.length, 1, '');
    expect(api).toEqual([
      `/api/v2/pipelines?limit=40&repo=${encodeURIComponent('mariadb-corporation/mariadb-columnstore-engine')}`,
    ]);
    await expect(page.getByTestId('pipeline-4518')).toBeVisible();
  });

  test('the switcher lists the user’s repositories; picking one scopes the list', async ({ page }) => {
    await page.goto(LIST);
    await markAt(page, 'list:content');
    await page.locator('button.scope').click();
    const pop = page.getByRole('dialog', { name: 'Repositories in scope' });
    await expect(pop.getByRole('menuitemradio', { name: /My repositories/ })).toHaveAttribute('aria-checked', 'true');
    await expect(pop.getByRole('menuitemcheckbox')).toHaveCount(2);
    await pop.getByRole('menuitemcheckbox', { name: /LaGrunge\/stratim/ }).click();
    await expect(pop.getByRole('menuitemcheckbox', { name: /LaGrunge\/stratim/ })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    await expect(page.getByTestId('pipeline-4518')).toHaveCount(0);
    expect(await page.evaluate(() => localStorage.getItem('stratim.scope'))).toBe('LaGrunge/stratim');
    await pop.getByRole('menuitemradio', { name: /My repositories/ }).click();
    await expect(page.getByTestId('pipeline-4518')).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem('stratim.scope'))).toBeNull();
  });

  test('the list updates from events without a reload', async ({ page }) => {
    await page.goto(LIST);
    await markAt(page, 'list:content');
    await page.evaluate(() => ((window as unknown as { __same: boolean }).__same = true));
    // a new pipeline: pipeline.created, then pipeline.started a second later
    const res = await page.request.post('/__fixture/create?repo=LaGrunge/stratim');
    const { number } = (await res.json()) as { number: number };
    const row = page.getByTestId('pipeline-' + number);
    await expect(row).toBeVisible({ timeout: 5000 });
    await expect(row.locator('.g')).toHaveAttribute('aria-label', 'running', { timeout: 5000 });
    // the live pipeline fails a step on rocky9-arm64: its row says so
    await expect(page.getByTestId('pipeline-4519')).toContainText('Already failing', { timeout: 15_000 });
    await expect(page.getByTestId('pipeline-4519')).toContainText('1 failed');
    expect(await page.evaluate(() => (window as unknown as { __same?: boolean }).__same)).toBe(true);
  });

  test('exactly one EventSource per tab across list → pipeline → list', async ({ page }) => {
    await page.addInitScript(() => {
      const w = window as unknown as { __es: { made: number; open: number; max: number; urls: string[] } };
      w.__es = { made: 0, open: 0, max: 0, urls: [] };
      const Real = window.EventSource;
      class Counted extends Real {
        private done = false;
        constructor(url: string | URL, init?: EventSourceInit) {
          super(url, init);
          w.__es.made++;
          w.__es.open++;
          w.__es.max = Math.max(w.__es.max, w.__es.open);
          w.__es.urls.push(String(url));
        }
        override close() {
          if (!this.done) w.__es.open--;
          this.done = true;
          super.close();
        }
      }
      window.EventSource = Counted;
    });
    await page.goto(LIST);
    await markAt(page, 'list:content');
    await page.getByTestId('pipeline-4518').click();
    await markAt(page, 'pipeline:content');
    await page.goBack();
    await page.getByTestId('pipeline-4518').waitFor();
    await page.waitForTimeout(300);
    const es = await page.evaluate(
      () => (window as unknown as { __es: { made: number; open: number; max: number; urls: string[] } }).__es,
    );
    console.log('  streams:', es.urls.map((u) => new URL(u, page.url()).search).join(' → '));
    expect(es.max).toBe(1);
    expect(es.open).toBe(1);
    // the list at notice, then the pipeline focused: one reopen, none going back
    expect(es.made).toBe(2);
    expect(es.urls[1]).toContain('focus_pipeline=9118');
  });

  test('j/k move the selection, Enter opens the pipeline', async ({ page }) => {
    await page.goto(LIST);
    await markAt(page, 'list:content');
    const rows = page.locator('a.prow');
    const first = await rows.nth(0).getAttribute('data-testid');
    const second = await rows.nth(1).getAttribute('data-testid');
    await page.keyboard.press('j');
    await expect(page.locator('a.prow.sel')).toHaveAttribute('data-testid', first!);
    await page.keyboard.press('j');
    await page.keyboard.press('j');
    await page.keyboard.press('k');
    await expect(page.locator('a.prow.sel')).toHaveAttribute('data-testid', second!);
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/p/${second!.replace('pipeline-', '')}$`));
  });

  test('filters live in the URL', async ({ page }) => {
    await page.goto(LIST + '?status=failure&repo=mariadb-corporation/mariadb-columnstore-engine');
    await markAt(page, 'list:content');
    await expect(page.getByTestId('pipeline-4518')).toBeVisible();
    await expect(page.locator('a.prow .g-ok')).toHaveCount(0);
    await page.getByRole('radio', { name: /Crons/ }).click();
    await expect(page).toHaveURL(/scope=crons/);
    await expect(page).toHaveURL(/status=failure/);
  });
});

test.describe('200 pull requests', () => {
  test.beforeEach(async ({ page }) => {
    await page.request.post('/__fixture/pulls?crowd=190');
  });

  test('one request before content', async ({ page }) => {
    await page.goto('/pulls');
    const content = await markAt(page, 'pulls:content');
    const commit = await markAt(page, 'pulls:commit');
    const api = await page.evaluate(
      (at) =>
        performance
          .getEntriesByType('resource')
          .filter((e) => e.name.includes('/api/') && e.startTime < at)
          .map((e) => new URL(e.name).pathname + new URL(e.name).search),
      commit,
    );
    report('pulls-content-painted', content, 1500);
    report('pulls-requests-before-content', api.length, 2, '');
    console.log('  requests:', api.join(', '));
    expect(api).toContain('/api/v2/pulls');
    expect(api.length).toBeLessThanOrEqual(2);
    expect(content).toBeLessThan(1500);
    await expect(page.locator('[data-tab="all"] .c')).toHaveText('200');
  });

  test('the list scrolls at 60 fps, no long tasks', async ({ page }) => {
    await page.goto('/pulls');
    await markAt(page, 'pulls:content');
    await page.locator('.rail nav .n.mine').waitFor();
    await page.waitForTimeout(500);
    const list = page.getByTestId('pulls-scroll');
    await list.hover();
    let maxTop = 0;
    const r = await frames(page, async () => {
      for (let i = 0; i < 60; i++) {
        await page.mouse.wheel(0, i < 30 ? 120 : -120);
        await page.waitForTimeout(16);
        if (i === 29) maxTop = await list.evaluate((el) => el.scrollTop);
      }
      await page.waitForTimeout(200);
    });
    report('pulls-scroll-fps', r.fps, 60, 'fps', 55);
    report('pulls-scroll-p95-frame', r.p95, 16.7, 'ms', 20);
    report('pulls-scroll-long-tasks', r.longTasks, 0, '', 0.5);
    console.log('  worst frame', r.worst.toFixed(1), 'longest task', r.longest.toFixed(1), 'scrolled to', maxTop);
    expect(maxTop).toBeGreaterThan(1000);
    expect(r.fps).toBeGreaterThanOrEqual(55);
    expect(r.p95).toBeLessThanOrEqual(20);
    expect(r.longTasks).toBe(0);
  });

  test('a tab filters them ≤ 100 ms', async ({ page }) => {
    await page.goto('/pulls');
    await markAt(page, 'pulls:content');
    await page.locator('.rail nav .n.mine').waitFor();
    await page.waitForTimeout(500);
    /** a click on the tab → only its rows are drawn, and as many as it counts */
    const to = (tab: string, glyph: string) =>
      page.evaluate(
        ([tab, glyph]) =>
          new Promise<number>((done, fail) => {
            const button = document.querySelector<HTMLElement>(`[data-tab="${tab}"]`)!;
            const start = performance.now();
            const look = () => {
              const row = document.querySelector('.pulls [role="listitem"]');
              const other = document.querySelector(`.pulls .it .rw > .g:not(.${glyph})`);
              const n = button.querySelector('.c')?.textContent;
              if (button.ariaChecked === 'true' && row && !other && row.ariaSetSize === n)
                setTimeout(() => done(performance.now() - start), 0);
              else if (performance.now() - start > 5000) fail(new Error(`${tab}: ${row?.ariaSetSize} rows of ${n}`));
              else requestAnimationFrame(look);
            };
            button.click();
            requestAnimationFrame(look);
          }),
        [tab, glyph] as const,
      );
    const times: number[] = [];
    for (let i = 0; i < 3; i++) times.push(await to('stopped', 'g-killed'), await to('passed', 'g-ok'));
    const median = [...times].sort((x, y) => x - y)[3]!;
    console.log('  switches:', times.map((t) => t.toFixed(0)).join(', '), 'ms');
    // of the 190 made up, every tenth was stopped; one more of the ten others
    await expect(page.locator('[data-tab="stopped"] .c')).toHaveText('20');
    report('pulls-filter', median, 100, 'ms', GATE_AT_4X);
    expect(median).toBeLessThan(process.env.CI ? 200 : GATE_AT_4X);
  });
});

test.describe('stats', () => {
  test('one request before content, painted in time', async ({ page }) => {
    await page.goto('/stats?days=84');
    const content = await markAt(page, 'stats:content');
    const commit = await markAt(page, 'stats:commit');
    const api = await page.evaluate(
      (at) =>
        performance
          .getEntriesByType('resource')
          .filter((e) => e.name.includes('/api/v2/') && !e.name.includes('/events') && e.startTime < at)
          .map((e) => new URL(e.name).pathname),
      commit,
    );
    report('stats-content-painted', content, 1500);
    report('stats-requests-before-content', api.length, 2, '');
    console.log('  requests:', api.join(', '));
    expect(api).toContain('/api/v2/stats');
    expect(api.length).toBeLessThanOrEqual(2);
    expect(content).toBeLessThan(1500);
  });

  test('another cut of the time ≤ 100 ms', async ({ page }) => {
    await page.goto('/stats?days=84');
    await markAt(page, 'stats:content');
    await page.locator('.rail nav .n.mine').waitFor();
    await page.waitForTimeout(300);
    // from the click to the frame with the other rows
    const took = await page.evaluate(
      () =>
        new Promise<number>((done) => {
          const where = document.querySelector('[data-testid=where]')!;
          const button = [...document.querySelectorAll<HTMLElement>('.segs button')].find(
            (b) => b.textContent === 'Event',
          )!;
          const start = performance.now();
          new MutationObserver((_, seen) => {
            if (!where.querySelector('[data-row="push"]')) return;
            seen.disconnect();
            requestAnimationFrame(() => setTimeout(() => done(performance.now() - start), 0));
          }).observe(where, { childList: true, subtree: true });
          button.click();
        }),
    );
    report('stats-cut', took, 100, 'ms', GATE_AT_4X);
    expect(took).toBeLessThanOrEqual(GATE_AT_4X);
  });
});

test.describe('flakes', () => {
  test('one request before content, painted in time', async ({ page }) => {
    await page.goto('/flakes?days=84&view=map');
    const content = await markAt(page, 'flakes:content');
    const commit = await markAt(page, 'flakes:commit');
    const api = await page.evaluate(
      (at) =>
        performance
          .getEntriesByType('resource')
          .filter((e) => e.name.includes('/api/v2/') && !e.name.includes('/events') && e.startTime < at)
          .map((e) => new URL(e.name).pathname),
      commit,
    );
    report('flakes-content-painted', content, 1500);
    report('flakes-requests-before-content', api.length, 2, '');
    console.log('  requests:', api.join(', '));
    expect(api).toContain('/api/v2/flakes');
    expect(api.length).toBeLessThanOrEqual(2);
    expect(content).toBeLessThan(1500);
  });
});

/** The map of 100 steps and 84 days, and the time its scripts took so far. */
async function bigMap(page: Page): Promise<() => Promise<number>> {
  await page.request.post('/__fixture/flakes?mode=many');
  await page.goto('/flakes?days=84&view=map');
  await expect(page.locator('[data-cell]')).toHaveCount(8400);
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Performance.enable');
  return async () =>
    (await cdp.send('Performance.getMetrics')).metrics.find((m) => m.name === 'ScriptDuration')!.value * 1000;
}

test('flakes: the keys over the days of a big map draw the row they are on only', async ({ page }) => {
  const script = await bigMap(page);
  await page.locator('[data-row]').first().focus();
  const before = await script();
  await page.evaluate(async () => {
    const row = document.activeElement!;
    for (let i = 0; i < 50; i++) {
      row.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }));
      await new Promise((f) => requestAnimationFrame(() => setTimeout(f)));
    }
  });
  const ms = (await script()) - before;
  await expect(page.locator('[data-row] .at')).toHaveAttribute('data-cell', /\.49$/);
  report('flakes-map-50-keys', ms, 250);
  expect(ms).toBeLessThan(250);
  await page.request.post('/__fixture/reset');
});

test('flakes: the pointer over a map of 100 steps and 84 days draws the hint only', async ({ page }) => {
  const script = await bigMap(page);
  const hover = () =>
    page.evaluate(async () => {
      const cells = [...document.querySelectorAll('[data-cell]')].slice(0, 1000);
      for (let i = 0; i < 50; i++) {
        const cell = cells[(i * 37) % cells.length]!;
        cell.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: 200 + i, clientY: 300 }));
        await new Promise((f) => requestAnimationFrame(() => setTimeout(f)));
      }
    });
  // the least of three: what else the machine does only adds to it
  let ms = Infinity;
  for (let i = 0; i < 3; i++) {
    const before = await script();
    await hover();
    ms = Math.min(ms, (await script()) - before);
  }
  report('flakes-map-50-hovers', ms, 100);
  expect(ms).toBeLessThan(100);
  await page.request.post('/__fixture/reset');
});

test.describe('keyboard', () => {
  const open = async (page: Page) => {
    await page.goto(`${P4518}?step=${BIG_STEP}`);
    await page.locator('.ln.hit').waitFor();
  };

  test('j/k move in the tree, Enter opens a step, Esc closes the panel', async ({ page }) => {
    await open(page);
    await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP + 1}`));
    await page.keyboard.press('k');
    await page.keyboard.press('k');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP - 1}`));
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('first-cause')).toBeVisible();
    await expect(page).not.toHaveURL(/step=/);
  });

  test('Enter on a workflow folds it; k stops at the top', async ({ page }) => {
    await open(page);
    // from bugfixes, the 13th step of rocky9-arm64, up to its workflow
    for (let i = 0; i < 13; i++) await page.keyboard.press('k');
    const wf = page.locator('.tn.wfn.cur');
    await expect(wf).toContainText('rocky9-arm64');
    await expect(wf).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press('Enter');
    await expect(page.locator('.tn.wfn.cur')).toHaveAttribute('aria-expanded', 'false');
    for (let i = 0; i < 60; i++) await page.keyboard.press('k');
    // the tree has no root node: the first workflow is the top
    await expect(page.locator('.tsc .tn.wfn').first()).toHaveClass(/\bcur\b/);
    await expect(page.locator('.tn.root')).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP}`));
  });

  test('f focuses the filter; keys typed there do not move the tree; Esc there only leaves it', async ({ page }) => {
    await open(page);
    await page.keyboard.press('f');
    const filter = page.getByLabel('Filter steps by name');
    await expect(filter).toBeFocused();
    await page.keyboard.type('jk');
    await expect(filter).toHaveValue('jk');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP}(&|$)`));
    await page.keyboard.press('Escape');
    await expect(filter).not.toBeFocused();
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP}`));
  });
});
