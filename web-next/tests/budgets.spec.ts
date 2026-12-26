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
// "BUDGET <name> <value> (budget <limit>)"; SPIKE.md records them. CI runs them
// in the perf workflow only, which looks at the measures and not at what a test
// expects: what is not timed has its place in another file.
// cspell:ignore goran petk
import { test, expect, type Locator, type Page } from '@playwright/test';
import { GATE_AT_4X, LIMIT_AT_4X, limitHere, markAt, report, slowness } from './budget';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const P4518 = REPO + '/p/4518';
const P4519 = REPO + '/p/4519';
/** rocky9-arm64 › mtr: columnstore/bugfixes of #4518: the 4.2M-line log */
const BIG_STEP = 9118000 + 36 + 12;
/** The most a scroll may add to a frame of 16.7 ms with the CPU 4× slower: what the page at rest leaves of it. */
const SCROLL_AT_4X = 14;

async function slow(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 });
}

async function reset(page: Page) {
  await page.request.post('/__fixture/reset');
}

/** The frames and the long tasks while fn runs. */
async function frames(page: Page, fn: () => Promise<void>) {
  const seen = await page.evaluateHandle(() => {
    const all = { at: [] as number[], tasks: [] as number[], on: true };
    new PerformanceObserver((l) => l.getEntries().forEach((e) => all.tasks.push(e.duration))).observe({
      type: 'longtask',
    });
    const loop = (t: number) => {
      if (!all.on) return;
      all.at.push(t);
      requestAnimationFrame(loop);
    };
    requestAnimationFrame(loop);
    return all;
  });
  await fn();
  return seen.evaluate((all, frame) => {
    all.on = false;
    const n = all.at.length - 1;
    const span = all.at[n]! - all.at[0]!;
    return {
      n,
      fps: (n / span) * 1000,
      dropped: Math.max(0, Math.round(span / frame) - n),
      worst: Math.max(...all.at.slice(1).map((t, i) => t - all.at[i]!)),
      longTasks: all.tasks.filter((d) => d > 50).length,
    };
  }, 1000 / 60);
}

/**
 * What the scroll of a list costs, each turn of the wheel waiting for its
 * frame: the CPU time that the main thread spends in a frame, over that of the
 * page at rest. Frames come every 16.7 ms or not at all, and a busy machine
 * drops some of any page's: this time is held to a budget, the frames a second
 * to main's alone, which tell of what is not the main thread's.
 */
async function scroll(page: Page, name: string, turns: readonly number[], onTurn?: (i: number) => Promise<void>) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Performance.enable', { timeDomain: 'threadTicks' });
  const spent = async () =>
    (await cdp.send('Performance.getMetrics')).metrics.find((m) => m.name === 'TaskDuration')!.value * 1000;
  const frame = () => page.evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => setTimeout(r, 0))));
  const during = async (fn: (i: number) => Promise<void>, times: number) => {
    let work = 0;
    const f = await frames(page, async () => {
      const before = await spent();
      for (let i = 0; i < times; i++) await fn(i);
      work = (await spent()) - before;
    });
    return { ...f, work: work / f.n };
  };
  const rest = await during(frame, 60);
  const r = await during(async (i) => {
    await page.mouse.wheel(0, turns[i]!);
    await frame();
    await onTurn?.(i);
  }, turns.length);
  await cdp.detach();
  const work = r.work - rest.work;
  report(`${name}-work`, work, SCROLL_AT_4X);
  report(`${name}-fps`, r.fps, 60, 'fps', 0);
  report(`${name}-long-tasks`, r.longTasks, 0, '', 0.5);
  console.log(
    `  at rest ${rest.work.toFixed(1)} ms; dropped ${r.dropped} of ${r.n + r.dropped}, worst ${r.worst.toFixed(1)}`,
  );
  return { work, longTasks: r.longTasks };
}

/** The list goes down for 30 turns of the wheel and back: how far down it was. */
async function downAndUp(page: Page, name: string, list: Locator) {
  let top = 0;
  const turns = Array.from({ length: 60 }, (_, i) => (i < 30 ? 120 : -120));
  const r = await scroll(page, name, turns, async (i) => {
    if (i === 29) top = await list.evaluate((el) => el.scrollTop);
  });
  expect(top).toBeGreaterThan(1000);
  expect(r.work).toBeLessThanOrEqual(SCROLL_AT_4X);
  expect(r.longTasks).toBe(0);
}

test.beforeEach(async ({ page }) => {
  await reset(page);
  await slow(page);
});

/**
 * Actions, painted from the kept answer on a reload. What else runs on the
 * machine slows some of the loads, two or three in a row, and none is faster for
 * it; a page that is slower is so in each. So the lower quarter of fifteen is held
 * to the limit, each for the machine as it was then.
 */
test('Actions: a reload paints from the kept answer ≤ 100 ms', async ({ page }) => {
  await page.goto('/');
  await markAt(page, 'actions:content');
  // what the page keeps is written once its answers are in
  await page.waitForFunction(
    () => Object.keys(sessionStorage).filter((k) => k.startsWith('stratim.snap.')).length >= 3,
  );
  const times: number[] = [];
  const here: number[] = [];
  for (let i = 0; i < 15; i++) {
    await page.reload();
    const start = await markAt(page, 'app:start');
    times.push((await markAt(page, 'actions:content')) - start);
    here.push(times[i]! / (await slowness(page)));
  }
  const sorted = (all: number[]) => [...all].sort((x, y) => x - y);
  console.log('  app start → content painted:', times.map((t) => t.toFixed(0)).join(', '), 'ms');
  report('actions-from-snapshot-app-to-content-cpu4x', sorted(times)[7]!, 100, 'ms', GATE_AT_4X);
  // the quarter stands about 7 ms under the median the limit is for
  expect(sorted(here)[3]!).toBeLessThan(LIMIT_AT_4X - 7);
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
  const limit = await limitHere(page, 100);
  expect(end - start).toBeLessThanOrEqual(limit);
  expect(end2 - start2).toBeLessThanOrEqual(limit);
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
    () => performance.getEntriesByType('resource').filter((e) => e.name.endsWith('/api/v2/pipelines/9119')).length,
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
  await downAndUp(page, 'tree-scroll', tree);
});

test('the log scrolls at 60 fps through pages it has to fetch, no long tasks', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  await page.locator('.ln.hit').waitFor();
  const pagesRead = () =>
    page.evaluate(() => performance.getEntriesByType('resource').filter((e) => e.name.includes('/log?')).length);
  const readBefore = await pagesRead();
  await page.getByTestId('log').hover();
  // up through the log: about 14 pages of 200 lines are fetched on the way
  const r = await scroll(page, 'log-scroll', Array<number>(90).fill(-700));
  const read = (await pagesRead()) - readBefore;
  console.log('  pages read', read);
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
  // soft: the jump is measured all the same, as the gate wants each measure of each run
  expect.soft(r.work).toBeLessThanOrEqual(SCROLL_AT_4X);
  expect.soft(r.longTasks).toBe(0);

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

// 300,000 lines, all but the cause under 2,000 headers; in a group each, none of which ends; and with no group at all
for (const log of ['big', 'endless', 'big-flat'])
  test(`a log with groups opens at its cause and scrolls as fast as one without: ${log}`, async ({ page }) => {
    const step = 9118004;
    await page.request.post(`/__fixture/groups?step=${step}&log=${log}`);
    await page.goto(P4518);
    await markAt(page, 'pipeline:content');
    await page.getByRole('button', { name: /no such column/ }).evaluate((el: HTMLElement) => {
      performance.mark('open:group-log');
      el.click();
    });
    const start = await markAt(page, 'open:group-log');
    const end = await markAt(page, 'log:cause-visible');
    report(`open-${log}`, end - start, 300);
    // the scroll is measured all the same
    expect.soft(end - start).toBeLessThanOrEqual(300);
    await page.getByTestId('log').hover();
    const r = await scroll(page, `scroll-${log}`, Array<number>(60).fill(-700));
    expect(r.work).toBeLessThanOrEqual(SCROLL_AT_4X);
    expect(r.longTasks).toBe(0);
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
    await downAndUp(page, 'pulls-scroll', list);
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
    expect(median).toBeLessThan(await limitHere(page, LIMIT_AT_4X));
  });
});

test.describe('Team of 25 people with 600 pull requests', () => {
  test.beforeEach(async ({ page }) => {
    await page.request.post('/__fixture/team?mode=dense');
    // as many of each as make 600
    await page.route(/\/api\/v2\/pulls(\?|$)/, async (r) => {
      const response = await r.fetch();
      const json = (await response.json()) as { items: { number: number }[] };
      const all = Array.from({ length: 600 }, (_, i) => ({ ...json.items[i % json.items.length]!, number: 9000 + i }));
      await r.fulfill({ response, json: { ...json, items: all } });
    });
  });

  test('two requests before content, painted in time', async ({ page }) => {
    await page.goto('/team?view=people');
    const content = await markAt(page, 'team:content');
    const commit = await markAt(page, 'team:commit');
    const api = await page.evaluate(
      (at) =>
        performance
          .getEntriesByType('resource')
          .filter((e) => e.name.includes('/api/') && e.startTime < at)
          .map((e) => new URL(e.name).pathname),
      commit,
    );
    report('team-content-painted', content, 1500);
    console.log('  requests:', api.join(', '));
    // and who the user is, whose row is the first: only without a login of the last visit it is waited for
    expect(api.filter((a) => !a.endsWith('/whoami')).sort()).toEqual(['/api/v2/people', '/api/v2/pulls']);
    expect(content).toBeLessThan(1500);
  });

  test('the other view, and a person opened, ≤ 100 ms', async ({ page }) => {
    await page.goto('/team?view=people');
    await markAt(page, 'team:content');
    await page.locator('.phd p', { hasText: '25 people' }).waitFor();
    await page.waitForTimeout(500);
    /** a click → what it brings is drawn */
    const to = (click: string, brings: string) =>
      page.evaluate(
        ([click, brings]) =>
          new Promise<number>((done, fail) => {
            const start = performance.now();
            const look = () => {
              if (document.querySelector(brings)) setTimeout(() => done(performance.now() - start), 0);
              else if (performance.now() - start > 5000) fail(new Error(`no ${brings}`));
              else requestAnimationFrame(look);
            };
            document.querySelector<HTMLElement>(click)!.click();
            requestAnimationFrame(look);
          }),
        [click, brings] as const,
      );
    const [views, opens]: number[][] = [[], []];
    for (let i = 0; i < 3; i++) {
      opens!.push(await to('[data-person="goran-petk"] .xp', '.team .it.open .dt'));
      await to('[data-person="goran-petk"] .xp', '.team .tbl:not(:has(.dt))');
      views!.push(await to('.phd [role="radio"]:not([aria-checked="true"])', '.team .map'));
      views!.push(await to('.phd [role="radio"]:not([aria-checked="true"])', '.team .tbl'));
    }
    const median = (all: number[]) => [...all].sort((x, y) => x - y)[Math.floor(all.length / 2)]!;
    for (const [name, all] of [
      ['team-view', views!],
      ['team-open', opens!],
    ] as const) {
      console.log(`  ${name}:`, all.map((t) => t.toFixed(0)).join(', '), 'ms');
      report(name, median(all), 100, 'ms', GATE_AT_4X);
    }
    // both told before one can fail
    const limit = await limitHere(page, LIMIT_AT_4X);
    expect(median(views!)).toBeLessThan(limit);
    expect(median(opens!)).toBeLessThan(limit);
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
    expect(took).toBeLessThanOrEqual(await limitHere(page, LIMIT_AT_4X));
  });
});

test.describe('the map of time', () => {
  test('into the steps of a workflow ≤ 100 ms, and the cells glide', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('stratim.stats', 'map'));
    await page.goto('/stats?days=84');
    const cell = page.locator('[data-key="2/rocky9-arm64"]');
    const read = page.waitForResponse((r) => r.url().includes('/api/v2/stats/steps'));
    await cell.hover();
    await read;
    await page.waitForTimeout(500);
    // from the click to the frame with the cells on their way
    const took = await cell.evaluate(
      (el) =>
        new Promise<number>((done) => {
          const start = performance.now();
          const look = () =>
            document.querySelector('[data-key="build"]')
              ? setTimeout(() => done(performance.now() - start), 0)
              : requestAnimationFrame(look);
          (el as HTMLElement).click();
          requestAnimationFrame(look);
        }),
    );
    report('stats-map-in', took, 100, 'ms', GATE_AT_4X);
    const back = await frames(page, async () => {
      await page.goBack();
      await page.waitForTimeout(600);
    });
    console.log(
      `  gliding: dropped ${back.dropped} of ${back.n + back.dropped} frames, the longest ${back.worst.toFixed(0)} ms`,
    );
    expect(took).toBeLessThanOrEqual(await limitHere(page, LIMIT_AT_4X));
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
