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

// The code of the event stream comes after the first screen: what happens
// until it is there is told then, and "live" is said only when it is.
// cspell:ignore domcontentloaded
import { expect, test, type Page } from '@playwright/test';

const STR = 'LaGrunge/stratim';
const CODE = /\/tabLive-[^/]*\.js$/;
const live = (page: Page) => page.getByTestId('live');

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
});

async function create(page: Page) {
  const res = await page.request.post('/__fixture/create?repo=' + STR);
  return ((await res.json()) as { number: number }).number;
}

test('what happens before the code of the stream is there is told once it is', async ({ page }) => {
  let come = () => {};
  const held = new Promise<void>((done) => (come = done));
  await page.route(CODE, async (route) => {
    await held;
    await route.continue();
  });
  const streams: string[] = [];
  page.on('request', (r) => r.url().includes('/api/v2/events') && streams.push(r.url()));
  const code = page.waitForRequest(CODE);
  await page.goto('/pipelines?repo=' + STR);
  await expect(page.getByTestId(/^pipeline-\d+$/).first()).toBeVisible();
  await code;
  const n = await create(page);
  await expect(live(page)).toHaveText('connecting');
  await expect(page.getByTestId(`pipeline-${n}`)).toHaveCount(0);
  come();
  await expect(page.getByTestId(`pipeline-${n}`)).toBeVisible();
  await expect(live(page)).toHaveText('live');
  expect(streams).toHaveLength(1);
  expect(new URL(streams[0]!).searchParams.get('since')).toMatch(/^\d+$/);
});

const notice = (page: Page) => page.getByRole('alert').filter({ hasText: 'does not change by itself' });

test('code of the stream that did not come once is asked for again', async ({ page }) => {
  await page.route(CODE, (route) => route.abort(), { times: 1 });
  await page.goto('/pipelines?repo=' + STR);
  const n = await create(page);
  await expect(live(page)).toHaveText('live', { timeout: 15_000 });
  await expect(page.getByTestId(`pipeline-${n}`)).toBeVisible();
  await expect(notice(page)).toHaveCount(0);
});

/** What the page itself is answered with when it is looked up. */
async function served(page: Page, body?: string) {
  await page.route(/^https?:\/\/[^/]+\/pipelines\?/, (route) => {
    if (route.request().resourceType() !== 'fetch') return route.fallback();
    return body ? route.fulfill({ contentType: 'text/html', body }) : route.abort();
  });
}

test('while the server is away the page is offline, and goes on once it is back', async ({ page }) => {
  await page.route(CODE, (route) => route.abort());
  await served(page);
  await page.goto('/pipelines?repo=' + STR);
  await expect(live(page)).toHaveText('offline', { timeout: 15_000 });
  const n = await create(page);
  await expect(notice(page)).toHaveCount(0);
  await page.unrouteAll();
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await expect(live(page)).toHaveText('live', { timeout: 15_000 });
  await expect(page.getByTestId(`pipeline-${n}`)).toBeVisible();
});

for (const width of [1440, 390, 360])
  test(`of a new version the page tells, and loads it by the button only: ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 780 });
    let documents = 0;
    page.on('domcontentloaded', () => documents++);
    await page.route(CODE, (route) => route.fulfill({ status: 404, body: 'not found' }));
    await served(page, '<script type="module" data-page src="/assets/index-new.js"></script>');
    await page.goto('/pipelines?repo=' + STR);
    await expect(notice(page)).toContainText('There is a new version of the page.', { timeout: 15_000 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    if (width > 700) await expect(live(page)).toHaveText('not live');
    await page.waitForTimeout(1500);
    expect(documents).toBe(1);
    if (width === 360) {
      await notice(page).getByRole('button', { name: 'Close' }).click();
      return expect(notice(page)).toHaveCount(0);
    }
    await page.unroute(CODE);
    await notice(page).getByRole('button', { name: 'Load the page again' }).click();
    await expect(page.getByTestId(/^pipeline-\d+$/).first()).toBeVisible();
    await expect.poll(() => documents).toBe(2);
    await expect(notice(page)).toHaveCount(0);
  });

test('a pipeline that is followed has one stream, of its own events too', async ({ page }) => {
  const streams: string[] = [];
  page.on('request', (r) => r.url().includes('/api/v2/events') && streams.push(r.url()));
  await page.goto('/r/mariadb-corporation/mariadb-columnstore-engine/p/4519');
  await expect(live(page)).toHaveText('live');
  expect(streams).toHaveLength(1);
  expect(streams[0]).toContain('focus_pipeline=9119');
});

test('the times of what runs go on while nothing happens', async ({ page }) => {
  await page.goto('/r/mariadb-corporation/mariadb-columnstore-engine/p/4519');
  const time = page.getByTestId('running-now').locator('.d').first();
  const was = await time.innerText();
  await expect(time).not.toHaveText(was, { timeout: 4000 });
});
