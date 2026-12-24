// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// cspell:ignore domcontentloaded
// The page whose script or styles did not come: without its script it loads again by
// itself, once, and what does not help is told.
import { createServer, request } from 'node:http';
import type { AddressInfo } from 'node:net';
import { test as base, expect, type Page, type Route } from '@playwright/test';

/** How many times faster than for a user the timers of the page run here, and what these tests wait with them. */
const PACE = 5;
/** Has every timer of the page run that much faster: all its waits, in their order. */
const hasten = (pace: number) => {
  const { setTimeout, setInterval } = window;
  Object.assign(window, {
    setTimeout: (fn: TimerHandler, ms = 0, ...rest: unknown[]) => setTimeout(fn, ms / pace, ...rest),
    setInterval: (fn: TimerHandler, ms = 0, ...rest: unknown[]) => setInterval(fn, ms / pace, ...rest),
  });
};
const test = base.extend<{ pace: number }>({
  pace: [PACE, { option: true }],
  context: async ({ context, pace }, use) => {
    await context.addInitScript(hasten, pace);
    await use(context);
  },
});
/**
 * Has the page not ask again by itself each 10 s: only what the test does
 * brings what is missing, the button or the connection. Else it comes all the
 * same, here within the time that is waited for it.
 */
const noAskingEach10s = (page: Page) =>
  page.addInitScript(() => {
    const { setTimeout } = window;
    Object.assign(window, {
      setInterval: () => 0,
      setTimeout: (fn: TimerHandler, ms = 0, ...rest: unknown[]) => (ms === 10_000 ? 0 : setTimeout(fn, ms, ...rest)),
    });
  });
/** Waits as long as ms are in a page with PACE. */
const pause = (ms: number) => new Promise<void>((done) => setTimeout(done, ms / PACE));

const ENTRY = /\/assets\/index-[^/]*\.js$/;
const STYLES = /\/assets\/index-[^/]*\.css$/;

/** Fails the file for the first documents of the page; how many there were. */
async function fails(page: Page, file: RegExp, documents: number) {
  const loads = { n: 0 };
  // by the document: a browser may ask for a file twice
  page.on('domcontentloaded', () => loads.n++);
  // not the look whether the server has it, which a page takes before it loads again
  await page.route(file, (r) =>
    loads.n < documents && r.request().resourceType() !== 'fetch' ? r.abort() : r.fallback(),
  );
  return loads;
}
const told = (page: Page) => page.getByText('The page has not loaded.');
const drawn = (page: Page) => expect(page.getByRole('heading', { level: 1 })).toHaveText('Pipelines');
/** The style files the page has read. */
const sheetsOf = (page: Page) =>
  page.evaluate(() => {
    const read = (sheet: CSSStyleSheet) => {
      try {
        return sheet.cssRules.length > 0;
      } catch {
        return false; // one on its way, or that failed
      }
    };
    return [...document.styleSheets]
      .filter((sheet) => sheet.href && read(sheet))
      .map((sheet) => sheet.href!.split('/').pop()!)
      .sort();
  });

test('the script fails once: the page loads again by itself', async ({ page }) => {
  const loads = await fails(page, ENTRY, 1);
  await page.goto('/pipelines?branch=main');
  await drawn(page);
  expect(loads.n).toBe(2);
  await expect(page).toHaveURL(/\/pipelines\?branch=main$/);
  await expect(page.locator('#first')).toBeHidden();
});

test('the styles fail once: they are asked for again, the page stays', async ({ page }) => {
  let asked = 0;
  await page.route(STYLES, (r) => (++asked === 1 ? r.abort() : r.fallback()));
  let loads = 0;
  page.on('domcontentloaded', () => loads++);
  await page.goto('/pipelines');
  await expect(page.locator('body')).toHaveCSS('overflow', 'hidden');
  await drawn(page);
  await pause(1500);
  expect(loads).toBe(1);
});

for (const width of [1920, 390, 360])
  test(`it fails again: the page tells so, ${width} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 780 });
    const loads = await fails(page, ENTRY, 2);
    await page.goto('/pipelines');
    await expect(told(page)).toBeVisible();
    await pause(1500);
    expect(loads.n, 'once by itself').toBe(2);
    const again = page.getByRole('button', { name: 'Try again' });
    expect((await again.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    await again.click();
    await drawn(page);
    await expect(told(page)).toBeHidden();
  });

/** Counts the documents of the page. */
function documentsOf(page: Page) {
  const loads = { n: 0 };
  // one asked for by fetch is no document
  page.on('request', (r) => {
    if (r.isNavigationRequest() && r.frame() === page.mainFrame()) loads.n++;
  });
  return loads;
}
const NARROW = /\/assets\/ShellPhone-[^/]*\.css$/;
/** The page as the server gives it when a style file and a script of the installation are set. */
const customize = (page: Page) =>
  page.route('**/pipelines', async (r) => {
    if (r.request().resourceType() !== 'document') return r.fallback();
    const response = await r.fetch();
    const html = (await response.text())
      .replace('</head>', '<link rel="stylesheet" href="/assets/custom.css"></head>')
      .replace('</body>', '<script src="/assets/custom.js"></script></body>');
    await r.fulfill({ response, body: html });
  });
const foreign = `const s = document.createElement('script'); s.src = 'https://stats.example.com/a.js'; document.head.append(s);`;

const WAYS: [string, (r: Route) => Promise<void>][] = [
  ['aborted', (r) => r.abort()],
  ['404', (r) => r.fulfill({ status: 404, body: 'not found' })],
  ['503', (r) => r.fulfill({ status: 503, contentType: 'text/html', body: '<h1>503</h1>' })],
];
const FILES: [string, RegExp, number?][] = [
  ['the script', ENTRY],
  ['the script, though the server has it,', ENTRY, 2],
  ['the styles', STYLES],
  ['the styles of a phone', NARROW],
  ['custom.css', /\/assets\/custom\.css$/],
  ['the script custom.js adds', /stats\.example\.com/],
];
for (const [what, file, documents = 1] of FILES)
  test(`${what} never comes: no more than two documents in 10 s`, async ({ browser, baseURL }) => {
    // each way in a window of its own, all at once: they mostly wait
    const ways = WAYS.flatMap(([way, fail]) =>
      [0, 700].map((wait) => ({ way: `${way} after ${wait} ms`, fail, wait })),
    );
    await Promise.all(
      ways.map(async ({ way, fail, wait }) => {
        const page = await browser.newPage({ baseURL, viewport: { width: 390, height: 844 } });
        await page.addInitScript(hasten, PACE);
        await customize(page);
        await page.route(/\/assets\/custom\.css$/, (r) => r.fulfill({ contentType: 'text/css', body: 'b {}' }));
        await page.route(/\/assets\/custom\.js$/, (r) => r.fulfill({ contentType: 'text/javascript', body: foreign }));
        await page.route(/stats\.example\.com/, (r) => r.abort());
        await page.route(file, async (r) => {
          await pause(wait);
          if (documents === 2 && r.request().resourceType() === 'fetch') return r.fallback();
          await fail(r).catch(() => {}); // of a document that is gone
        });
        const loads = documentsOf(page);
        await page.goto('/pipelines');
        await pause(10_000);
        expect(loads.n, way).toBe(documents);
        const unstyled = file === STYLES || file === NARROW;
        await expect(told(page), way).toBeVisible({ visible: file === ENTRY });
        await expect(page.getByText('The page looks wrong'), way).toBeVisible({ visible: unstyled });
        if (file !== ENTRY) await expect(page.locator('#root'), way).not.toBeEmpty();
        if (unstyled) {
          const again = page.getByRole('button', { name: 'Load the page again' });
          expect((await again.boundingBox())!.height, way).toBeGreaterThanOrEqual(44);
          await page.unrouteAll({ behavior: 'ignoreErrors' });
          // it is asked for all the while: it may come, and take the notice away, before the press
          await again.click({ timeout: 2000 }).catch(() => {});
          await drawn(page);
          await expect(again, way).toBeHidden();
        }
        await page.close();
      }),
    );
  });

for (const [what, breaks] of [
  [
    'cannot be written',
    () =>
      (Storage.prototype.setItem = () => {
        throw new DOMException('full', 'QuotaExceededError');
      }),
  ],
  ['forgets', () => (Storage.prototype.setItem = () => {})],
  [
    'is denied',
    () =>
      Object.defineProperty(window, 'sessionStorage', {
        get: () => {
          throw new DOMException('no', 'SecurityError');
        },
      }),
  ],
] as const)
  test(`a storage that ${what}: the page does not load again by itself`, async ({ page }) => {
    await page.addInitScript(breaks);
    // the server has it, as the look before a reload finds
    await page.route(ENTRY, (r) => (r.request().resourceType() === 'fetch' ? r.fallback() : r.abort()));
    const loads = documentsOf(page);
    await page.goto('/pipelines');
    await expect(told(page)).toBeVisible();
    await pause(3000);
    expect(loads.n).toBe(1);
  });

test('a server that is down is not loaded over the page', async ({ page }) => {
  await page.route(ENTRY, (r) => r.abort());
  let up = true;
  await page.route('**/pipelines', (r) => (up ? r.fallback() : r.fulfill({ status: 502, body: '502 Bad Gateway' })));
  await page.goto('/pipelines');
  up = false;
  await expect(told(page)).toBeVisible();
  await expect(page.getByText('502')).toHaveCount(0);
  // back, the page comes by itself
  up = true;
  await page.unroute(ENTRY);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Pipelines', { timeout: 15_000 });
});

test('a script that throws is not a matter of the connection', async ({ page }) => {
  await page.route(ENTRY, (r) => r.fulfill({ contentType: 'text/javascript', body: 'throw new Error("broken")' }));
  const loads = documentsOf(page);
  await page.goto('/pipelines');
  await expect(page.getByText('The page could not start.')).toBeVisible();
  await expect(told(page)).toBeHidden();
  await pause(2000);
  expect(loads.n).toBe(1);
});

test('a page in use stays when the connection comes back', async ({ page }) => {
  await page.route(STYLES, (r) => r.abort());
  await page.goto('/pipelines');
  await expect(page.getByText('The page looks wrong')).toBeVisible();
  await expect(page.locator('#root')).not.toBeEmpty();
  await page.evaluate(() => {
    Object.assign(window, { same: true });
    dispatchEvent(new Event('online'));
  });
  await pause(1500);
  expect(await page.evaluate(() => 'same' in window)).toBe(true);
});

test('offline it waits for the connection', async ({ page, context }) => {
  await noAskingEach10s(page);
  await page.route(ENTRY, (r) => r.abort());
  const loads = documentsOf(page);
  await page.goto('/pipelines');
  await context.setOffline(true);
  await expect(told(page)).toBeVisible();
  expect(loads.n).toBe(1);
  await page.unroute(ENTRY);
  await context.setOffline(false);
  await drawn(page);
  expect(loads.n).toBe(2);
});

test('the frame of the page stands until the first screen is read', async ({ page }) => {
  let go = () => {};
  const wait = new Promise<void>((done) => (go = done));
  await page.route(/\/assets\/pipelines-[^/]*\.js$/, async (r) => {
    await wait;
    await r.fallback();
  });
  await page.goto('/pipelines', { waitUntil: 'commit' });
  await expect(page.locator('#first')).toBeVisible();
  await expect(page.locator('#root')).toBeEmpty();
  go();
  await drawn(page);
  await expect(page.locator('#first')).toBeHidden();
});

test('a part that fails later does not load the page again', async ({ page }) => {
  await page.goto('/pipelines');
  await drawn(page);
  await page.route(/\/assets\/(stats|flakes)-/, (r) => r.abort());
  await page.evaluate(() => Object.assign(window, { same: true }));
  await page.getByRole('link', { name: 'Stats' }).click();
  await expect(page.getByText('This page could not be opened.')).toBeVisible({ timeout: 10_000 });
  await pause(1500);
  expect(await page.evaluate(() => 'same' in window)).toBe(true);
});

for (const at of [
  '/',
  '/pulls',
  '/pipelines',
  '/main',
  '/flakes',
  '/stats',
  '/team',
  '/r/mariadb-corporation/mariadb-columnstore-engine/run',
  '/r/mariadb-corporation/mariadb-columnstore-engine/settings',
  '/r/mariadb-corporation/mariadb-columnstore-engine/settings/crons',
  '/settings',
  '/r/mariadb-corporation/mariadb-columnstore-engine/p/4502',
])
  for (const width of [1920, 390])
    test(`each first request of ${at} fails, ${width} px wide: the page comes all the same`, async ({
      page,
      browserName,
    }) => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(at);
      await expect(page.locator('main h1')).toBeVisible();
      const [title, sheets] = [await page.locator('main h1').textContent(), await sheetsOf(page)];
      const seen = new Set<string>();
      await page.route(/\/(assets|api)\//, (r) => {
        const url = r.request().url();
        if (seen.has(url)) return r.fallback();
        seen.add(url);
        return r.abort();
      });
      await page.goto('about:blank');
      await page.goto(at);
      const gone = page.getByText('This page could not be opened.');
      // Safari asks for a script that another one imports once in a document: there it takes the button
      if (browserName === 'webkit') {
        await expect(page.locator('main h1').or(gone)).toBeVisible({ timeout: 20_000 });
        if (await gone.isVisible()) await page.getByRole('button', { name: 'Try again' }).click();
      }
      await expect(page.locator('main h1')).toHaveText(title!, { timeout: 20_000 });
      await expect(gone).toHaveCount(0);
      await expect.poll(() => sheetsOf(page), 'with all of its styles').toEqual(expect.arrayContaining(sheets));
      expect(seen.size).toBeGreaterThan(5);
    });

test('a style file that fails twice is told, and comes with Try again', async ({ page }) => {
  await page.goto('/pipelines');
  await drawn(page);
  let up = false;
  await page.route(/\/assets\/stats-[^/]*\.css$/, (r) => (up ? r.fallback() : r.abort()));
  await page.getByRole('link', { name: 'Stats' }).click();
  await expect(page.getByText('This page could not be opened.')).toBeVisible({ timeout: 10_000 });
  up = true;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
  expect((await sheetsOf(page)).filter((name) => name.startsWith('stats-'))).toHaveLength(1);
});

const PARTS = { pulls: 'Pull requests', flakes: 'Flakes', stats: 'Stats', team: 'Team' };
/** Opens a screen by its link: in the rail, in the bar of a phone, or in the menu behind the bar. */
async function follow(page: Page, screen: string) {
  const link = page.locator(`a[href="/${screen}"]:visible`).first();
  if (!(await link.isVisible())) await page.getByRole('button', { name: 'More', exact: true }).click();
  await link.click();
}
for (const [screen, title] of Object.entries(PARTS))
  for (const width of [1920, 390])
    for (const way of ['each file once', 'all at one moment'])
      test(`the files of ${title} fail, ${way}: it opens by itself, ${width} px wide`, async ({ page }) => {
        await page.setViewportSize({ width, height: 844 });
        const loads = documentsOf(page);
        await page.goto('/pipelines');
        await drawn(page);
        const seen = new Set<string>();
        let from = 0;
        await page.route(/\/assets\//, (r) => {
          const url = r.request().url();
          from ||= Date.now();
          if (way === 'each file once' ? seen.has(url) : Date.now() - from > 400 / PACE) return r.fallback();
          seen.add(url);
          return r.abort();
        });
        await follow(page, screen);
        await expect(page.getByRole('heading', { level: 1 })).toHaveText(title, { timeout: 15_000 });
        expect(seen.size).toBeGreaterThan(0);
        await expect(page.getByText('could not be opened')).toHaveCount(0);
        expect(loads.n).toBe(1);
      });

test('a script that another imports does not come: Try again opens the page', async ({ page }) => {
  await page.goto('/pipelines');
  await drawn(page);
  let down = true;
  const failed = new Set<string>();
  await page.route(/\/assets\/[^/]*\.js$/, (r) => {
    const url = r.request().url();
    if (!down || /\/stats-/.test(url)) return r.fallback();
    failed.add(url);
    return r.abort();
  });
  await follow(page, 'stats');
  await expect(page.getByText('This page could not be opened.')).toBeVisible({ timeout: 10_000 });
  expect(failed.size).toBeGreaterThan(0);
  down = false;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
});

/** The page of a newer version, by its script. */
const NEW_PAGE = '<script type="module" data-page crossorigin src="/assets/index-new.js"></script>';
for (const helps of [true, false])
  test(`a new version under an open page: it loads again by itself, ${helps ? 'and opens' : 'once'}`, async ({
    page,
  }) => {
    const loads = documentsOf(page);
    await page.goto('/pipelines');
    await drawn(page);
    await page.route(/\/assets\/stats-[^/]*\.(js|css)$/, (r) =>
      helps && loads.n > 1 ? r.fallback() : r.fulfill({ status: 404, body: 'not found' }),
    );
    // the page of the new version has another script
    await page.route('**/stats', async (r) => {
      if (r.request().resourceType() !== 'fetch') return r.fallback();
      await r.fulfill({ contentType: 'text/html', body: NEW_PAGE });
    });
    await follow(page, 'stats');
    if (helps) await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
    else await expect(page.getByText('There is a new version of the page.')).toBeVisible();
    await pause(3000);
    expect(loads.n).toBe(2);
    if (!helps) await expect(page.getByText('There is a new version of the page.')).toBeVisible();
  });

test('the styles of a screen on a phone never come: the page tells so', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await page.route(/\/assets\/PipelinesPhone-[^/]*\.css$/, (r) => r.fulfill({ status: 503 }));
  const loads = documentsOf(page);
  await page.goto('/pipelines');
  await expect(page.getByText('The page looks wrong')).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  expect(loads.n).toBe(1);
});

test('a part that does not come is told, and comes with the connection', async ({ page }) => {
  const loads = documentsOf(page);
  await page.goto('/pipelines');
  await drawn(page);
  let asked = 0;
  await page.route(/\/assets\/stats-[^/]*\.js$/, (r) => {
    asked++;
    return r.abort();
  });
  await page.getByRole('link', { name: 'Stats' }).click();
  await expect(page.getByText('This page could not be opened.')).toBeVisible({ timeout: 10_000 });
  expect(asked).toBeGreaterThanOrEqual(3);
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
  // with a new page, as Safari does not ask for every script again
  expect(loads.n).toBe(2);
});

for (const width of [1920, 390])
  for (const is of ['a new version', 'the same version', 'no connection'])
    test(`Jump to does not come, ${is}: the form under it stays, ${width} px wide`, async ({ page, context }) => {
      await page.setViewportSize({ width, height: 844 });
      if (is === 'no connection') await noAskingEach10s(page);
      const loads = documentsOf(page);
      const run = '/r/mariadb-corporation/mariadb-columnstore-engine/run';
      // from the start: nothing may have read it before it is asked for
      const asked = { refused: 0, came: 0 };
      await page.route(/\/assets\/JumpTo-/, (r) => {
        asked.refused++;
        return r.fulfill({ status: 404, body: 'not found' });
      });
      page.on('response', (r) => void (r.url().includes('/assets/JumpTo-') && r.ok() && asked.came++));
      await page.goto(run);
      const message = page.getByLabel('Message');
      await message.fill('typed by hand');
      expect(asked).toEqual({ refused: 0, came: 0 });
      if (is === 'a new version')
        await page.route(`**${run}*`, (r) =>
          r.request().resourceType() === 'fetch'
            ? r.fulfill({ contentType: 'text/html', body: NEW_PAGE })
            : r.fallback(),
        );
      if (is === 'no connection') await context.setOffline(true);
      await page.keyboard.press('Control+k');
      const alert = page.getByRole('alert').filter({ hasText: 'Jump to could not be opened.' });
      // without a connection the browser does not get as far as to ask
      if (is !== 'no connection') await expect.poll(() => asked.refused).toBeGreaterThan(0);
      expect(asked.came).toBe(0);
      await expect(alert).toContainText(
        {
          'a new version': 'There is a new version',
          'the same version': 'A file of the page',
          'no connection': 'The server',
        }[is]!,
        { timeout: 10_000 },
      );
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      for (const button of await alert.getByRole('button').all())
        if (width === 390) expect((await button.boundingBox())!.height).toBeGreaterThanOrEqual(44);
      await expect(alert.getByRole('button').first()).toHaveText(
        is === 'no connection' ? 'Try again' : 'Load the page again',
      );
      await pause(1000);
      expect(loads.n).toBe(1);
      await alert.getByRole('button', { name: 'Close' }).click();
      await expect(alert).toBeHidden();
      await expect(message).toHaveValue('typed by hand');
      if (is === 'a new version') return;

      // opened again it is asked for again, or as the connection comes back
      if (is === 'no connection') {
        await page.keyboard.press('Control+k');
        await expect(alert).toBeVisible({ timeout: 10_000 });
      }
      await page.unrouteAll({ behavior: 'ignoreErrors' });
      if (is === 'no connection') await context.setOffline(false);
      else await page.keyboard.press('Control+k');
      await expect(page.getByRole('dialog', { name: 'Jump to' })).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(message).toHaveValue('typed by hand');
      expect(loads.n).toBe(1);
    });

test('a part of a page does not come: the rest of the page stays', async ({ page }) => {
  await page.route(/\/assets\/WhyItWaits-[^/]*\.js$/, (r) => r.fulfill({ status: 404, body: 'not found' }));
  const loads = documentsOf(page);
  await page.goto('/r/mariadb-corporation/mariadb-columnstore-engine/p/4524');
  const alert = page.getByRole('alert').filter({ hasText: 'Why it waits could not be shown.' });
  await expect(alert).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await alert.getByRole('button', { name: 'Load the page again' }).click();
  await expect.poll(() => loads.n).toBe(2);
});

const LOGIN_PAGE =
  '<!doctype html><title>Sign in</title><script src="/login.js"></script><h1>Welcome to the airport</h1>';
for (const width of [1440, 390])
  test(`another network answers for the server: the page does not go there, ${width} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await noAskingEach10s(page);
    const loads = documentsOf(page);
    await page.goto('/pipelines');
    await drawn(page);
    let elsewhere = true;
    await page.route('**/*', (r) =>
      elsewhere && r.request().resourceType() !== 'eventsource'
        ? r.fulfill({ contentType: 'text/html', body: LOGIN_PAGE })
        : r.fallback(),
    );
    await follow(page, 'stats');
    const away = page.getByText('This page could not be opened. The server cannot be reached.');
    await expect(away).toBeVisible({ timeout: 10_000 });
    await page.getByRole('button', { name: 'Try again' }).click();
    // it asks again, to no end
    await expect(away).toBeHidden();
    await expect(away).toBeVisible({ timeout: 10_000 });
    await pause(1000);
    expect(loads.n).toBe(1);
    elsewhere = false;
    await page.getByRole('button', { name: 'Try again' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
  });

test('another network answers for the script: the page waits for the server', async ({ page }) => {
  let elsewhere = true;
  await page.route(ENTRY, (r) =>
    elsewhere ? r.fulfill({ contentType: 'text/html', body: LOGIN_PAGE }) : r.fallback(),
  );
  const loads = documentsOf(page);
  await page.goto('/pipelines');
  await expect(told(page)).toBeVisible();
  await pause(1500);
  expect(loads.n).toBe(1);
  elsewhere = false;
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Pipelines', { timeout: 15_000 });
  expect(loads.n).toBe(2);
});

for (const screen of ['flakes', 'stats', 'team'])
  test(`the network is gone for 1 s as ${screen} opens on a phone: it has its styles, and the bar works`, async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto('/pipelines');
    await drawn(page);
    let until = 0;
    await page.route(/\/assets\//, (r) => {
      until ||= Date.now() + 1000 / PACE;
      return Date.now() < until ? r.abort() : r.fallback();
    });
    await follow(page, screen);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(PARTS[screen as keyof typeof PARTS], {
      timeout: 10_000,
    });
    await expect
      .poll(async () => (await sheetsOf(page)).some((name) => name.toLowerCase().startsWith(`${screen}phone-`)))
      .toBe(true);
    await expect(page.getByText('The page looks wrong')).toBeHidden();
    await page.getByRole('button', { name: 'More', exact: true }).click();
    await expect(page.getByRole('dialog', { name: 'Menu' })).toBeVisible();
  });

for (const width of [390, 360])
  test(`a style that stays away is told above the bar, and no more once it is there, ${width} px wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 780 });
    await noAskingEach10s(page);
    let up = false;
    await page.route(/\/assets\/PipelinesPhone-[^/]*\.css$/, (r) => (up ? r.fallback() : r.abort()));
    await page.goto('/pipelines');
    const notice = page.getByText('The page looks wrong');
    await expect(notice).toBeVisible({ timeout: 10_000 });
    const [over, bar] = [await page.locator('#unstyled').boundingBox(), await page.locator('.tabbar').boundingBox()];
    expect(over!.y + over!.height).toBeLessThanOrEqual(bar!.y);
    await page.getByRole('button', { name: 'More', exact: true }).click();
    await page.keyboard.press('Escape');
    up = true;
    await page.evaluate(() => dispatchEvent(new Event('online')));
    await expect(notice).toBeHidden();
    expect((await sheetsOf(page)).some((name) => name.startsWith('PipelinesPhone-'))).toBe(true);
  });

test('the notice of the styles is closed, and stays so', async ({ page }) => {
  await page.route(STYLES, (r) => r.abort());
  await page.goto('/pipelines');
  const notice = page.getByText('The page looks wrong');
  await expect(notice).toBeVisible({ timeout: 10_000 });
  await page.getByRole('button', { name: 'Close' }).click();
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await pause(1000);
  await expect(notice).toHaveCount(0);
});

test('the styles of a phone do not come to a wide window: nothing is told', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.route(/Phone-[^/]*\.css$/, (r) => r.abort());
  await page.goto('/pipelines');
  await drawn(page);
  await pause(4500);
  await expect(page.getByText('The page looks wrong')).toBeHidden();
});

test('a page drawn meanwhile is not loaded again', async ({ page }) => {
  let look = () => {};
  const looked = new Promise<void>((done) => (look = done));
  await page.route(ENTRY, async (r) => {
    if (r.request().resourceType() !== 'fetch') return r.abort();
    await page.evaluate(() => document.getElementById('root')!.append('drawn'));
    await r.fallback();
    look();
  });
  const loads = documentsOf(page);
  await page.goto('/pipelines');
  await looked;
  await pause(1000);
  expect(loads.n).toBe(1);
});

test('a script that throws is told as that, also after a while', async ({ page }) => {
  await page.clock.install();
  await page.route(ENTRY, (r) => r.fulfill({ contentType: 'text/javascript', body: 'throw new Error("broken")' }));
  await page.goto('/pipelines');
  await expect(page.getByText('The page could not start.')).toBeVisible();
  await page.clock.fastForward(20_000);
  await expect(page.getByText('The page could not start.')).toBeVisible();
  await expect(told(page)).toBeHidden();
});

test.describe('at the pace of a user', () => {
  test.use({ pace: 1 });

  test('a part is asked for a third time after 2 s, or as soon as the connection is back', async ({ page }) => {
    await page.goto('/pipelines');
    await drawn(page);
    let from = 0;
    await page.route(/\/assets\/stats-[^/]*\.js$/, (r) => {
      from ||= Date.now();
      return Date.now() - from < 1500 ? r.abort() : r.fallback();
    });
    await follow(page, 'stats');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats', { timeout: 10_000 });

    // without the waits, only the connection brings it
    await page.evaluate(() => {
      const later = window.setTimeout;
      window.setTimeout = ((fn: () => void, ms?: number) =>
        ms === 500 || ms === 2000 ? 0 : later(fn, ms)) as typeof setTimeout;
    });
    let up = false;
    let failed = 0;
    await page.route(/\/assets\/flakes-[^/]*\.js$/, (r) => {
      if (up) return r.fallback();
      failed++;
      return r.abort();
    });
    await follow(page, 'flakes');
    await expect.poll(() => failed).toBeGreaterThan(0);
    await page.waitForTimeout(1000);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
    up = true;
    await page.evaluate(() => dispatchEvent(new Event('online')));
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Flakes');
  });
});

test('a part that came and threw tells its own error', async ({ page }) => {
  await page.goto('/pipelines');
  await drawn(page);
  await page.route(/\/assets\/stats-[^/]*\.js$/, (r) =>
    r.fulfill({ contentType: 'text/javascript', body: 'throw new Error("no such thing")' }),
  );
  await follow(page, 'stats');
  await expect(page.getByText('This page could not be opened. No such thing.')).toBeVisible();
});

test('a style file of another server is not ours to ask for again', async ({ page }) => {
  let asked = 0;
  await page.route('https://fonts.example.com/**', (r) => {
    asked++;
    return r.abort();
  });
  await page.goto('/pipelines');
  await drawn(page);
  await page.evaluate(() => {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = 'https://fonts.example.com/a.css';
    document.head.append(link);
  });
  await pause(1500);
  expect(asked).toBe(1);
});

test('Jump to, closed after it failed, is read anew the next time', async ({ page }) => {
  await page.goto('/pipelines');
  await drawn(page);
  let up = false;
  await page.route(/\/assets\/JumpTo-/, (r) => (up ? r.fallback() : r.abort()));
  await page.keyboard.press('Control+k');
  const alert = page.getByRole('alert').filter({ hasText: 'Jump to could not be opened.' });
  await expect(alert).toBeVisible({ timeout: 10_000 });
  await page.keyboard.press('Escape');
  await expect(alert).toBeHidden();
  up = true;
  await page.keyboard.press('Control+k');
  await expect(page.getByRole('dialog', { name: 'Jump to' })).toBeVisible();
});

test('a tap on a run whose card does not come leads nowhere once another page was opened', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.route(/\/assets\/RunTip-/, (r) => r.fulfill({ status: 404, body: 'not found' }));
  await page.goto('/main');
  const tap = async () => {
    await page
      .locator('.strip')
      .first()
      .evaluate((strip) => {
        const { x, y } = strip.getBoundingClientRect();
        strip.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'touch' }));
        strip.dispatchEvent(
          new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1, clientX: x + 5, clientY: y + 5 }),
        );
      });
  };
  await tap();
  await expect(page).toHaveURL(/\/p\/\d+$/, { timeout: 10_000 });
  await page.goBack();
  await tap();
  await follow(page, 'pipelines');
  await pause(4000);
  await expect(page).toHaveURL(/\/pipelines$/);
});

/** A server between the browser and ours, which answers with its own page for what is foreign, and not at all for what is held. */
async function between(baseURL: string) {
  const to = { foreign: (_path: string) => false, held: (_path: string) => false };
  const server = createServer((req, res) => {
    if (to.held(req.url!)) return;
    if (to.foreign(req.url!)) return void res.writeHead(200, { 'content-type': 'text/html' }).end(LOGIN_PAGE);
    const ours = request(new URL(req.url!, baseURL), { method: req.method, headers: req.headers }, (answer) => {
      res.writeHead(answer.statusCode!, answer.headers);
      answer.pipe(res);
    });
    ours.on('error', () => res.destroy());
    res.on('close', () => ours.destroy());
    req.pipe(ours);
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const close = () => {
    server.closeAllConnections();
    server.close();
  };
  return { to, url, close };
}

test('what does not come at all is told, after a while', async ({ page, baseURL }) => {
  // a server that does not answer, not a route that does not: with that one Safari's reload hangs at times
  const { to, url, close } = await between(baseURL!);
  to.held = (path) => ENTRY.test(path);
  await page.goto(url + '/pipelines', { waitUntil: 'commit' });
  await expect(page.locator('#first')).toBeVisible();
  await expect(told(page)).toBeHidden();
  await expect(told(page)).toBeVisible();
  to.held = () => false;
  await page.evaluate(() => Object.assign(window, { same: true }));
  await page.getByRole('button', { name: 'Try again' }).click();
  await drawn(page);
  expect(await page.evaluate(() => 'same' in window)).toBe(false);
  // drawn, it stays when the connection comes and goes, and after that while
  await page.evaluate(() => {
    Object.assign(window, { same: true });
    dispatchEvent(new Event('online'));
  });
  await pause(16_000);
  expect(await page.evaluate(() => 'same' in window)).toBe(true);
  await expect(told(page)).toBeHidden();
  await page.close();
  close();
});

for (const how of ['by the button', 'by itself'])
  test(`a login of the network came in place of a screen: it opens ${how} after that`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const { to, url, close } = await between(baseURL!);
    if (how === 'by the button') await noAskingEach10s(page);
    await page.goto(url + '/pipelines');
    await drawn(page);
    to.foreign = () => true;
    await follow(page, 'flakes');
    await expect(page.getByText('This page could not be opened. The server cannot be reached.')).toBeVisible({
      timeout: 10_000,
    });
    to.foreign = () => false;
    if (how === 'by the button') await page.getByRole('button', { name: 'Try again' }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Flakes', { timeout: 20_000 });
    await page.close();
    close();
  });

test('another page in place of a style file is no style: it is told, and asked for again', async ({
  page,
  baseURL,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await noAskingEach10s(page);
  const { to, url, close } = await between(baseURL!);
  to.foreign = (path) => /PipelinesPhone-.*\.css$/.test(path);
  await page.goto(url + '/pipelines');
  const notice = page.getByText('The page looks wrong');
  await expect(notice).toBeVisible({ timeout: 10_000 });
  to.foreign = () => false;
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await expect(notice).toBeHidden();
  await expect.poll(async () => (await sheetsOf(page)).some((name) => name.startsWith('PipelinesPhone-'))).toBe(true);
  await page.close();
  close();
});

test('the notice of a style goes when the window is too wide to need it', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await noAskingEach10s(page);
  await page.route(/\/assets\/PipelinesPhone-[^/]*\.css$/, (r) => r.abort());
  await page.goto('/pipelines');
  const notice = page.getByText('The page looks wrong');
  await expect(notice).toBeVisible({ timeout: 10_000 });
  await page.setViewportSize({ width: 1440, height: 844 });
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await expect(notice).toBeHidden();
});

for (const [button, file, title] of [
  ['My repositories', 'ScopeList', 'The list could not be opened.'],
  ['Theme', 'ThemeList', 'The themes could not be opened.'],
] as const)
  test(`${file} does not come: it is told, closed by Escape, and read when it is opened again`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    let up = false;
    await page.route(new RegExp(`/assets/${file}-`), (r) => (up ? r.fallback() : r.abort()));
    await page.goto('/pipelines');
    await drawn(page);
    const opener = page.getByRole('button', { name: button });
    await opener.click();
    const alert = page.getByRole('alert').filter({ hasText: title });
    await expect(alert).toBeVisible({ timeout: 10_000 });
    await page.keyboard.press('Escape');
    await expect(alert).toBeHidden();
    up = true;
    await opener.click();
    await expect(page.locator('.pop.up button').first()).toBeVisible();
    await expect(alert).toHaveCount(0);
  });

test('what the frame opens is read before it is pressed: it is there with the press', async ({ page }) => {
  // whether it is there once the press has been handled, with nothing of the network between
  const pressed = (name: string, what: string) =>
    page.getByRole('button', { name }).evaluate(async (el: HTMLElement, what) => {
      el.click();
      await new Promise((done) => requestAnimationFrame(done));
      return !!document.querySelector(what);
    }, what);
  const came = (file: string) => page.waitForResponse((r) => r.url().includes(`/assets/${file}-`));
  await page.setViewportSize({ width: 1440, height: 900 });
  const list = came('ScopeList');
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Actions');
  await (await list).finished();
  const themes = came('ThemeList');
  await page.getByRole('button', { name: 'Theme' }).hover();
  await (await themes).finished();
  await page.waitForTimeout(200);
  expect(await pressed('Theme', '.pop.up.end')).toBe(true);
  await page.keyboard.press('Escape');
  expect(await pressed('My repositories', '.pop.up .pop-add')).toBe(true);

  await page.setViewportSize({ width: 390, height: 844 });
  const again = came('ThemeList');
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Actions');
  expect(await pressed('More', 'dialog.rail')).toBe(true);
  await (await again).finished();
  await page.waitForTimeout(200);
  expect(await pressed('Theme', 'dialog.rail dialog')).toBe(true);
});

test('the list of repositories that comes late keeps what is typed in it', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const later = (ms: number) => (r: Route) => pause(ms).then(() => r.fallback());
  await page.route(/\/assets\/ScopeList-/, later(1500));
  await page.route(/\/api\/v2\/repos(\?|$)/, later(3000));
  await page.goto('/pipelines');
  await drawn(page);
  await page.getByRole('button', { name: 'My repositories' }).click();
  const dialog = page.getByRole('dialog', { name: 'Repositories in scope' });
  const field = dialog.locator('input').first();
  await field.fill('maria');
  await pause(3500);
  await expect(field).toHaveValue('maria');
  await expect(field).toBeFocused();
});

test('who has left the page that did not open is not loaded a page', async ({ page }) => {
  const run = '/r/mariadb-corporation/mariadb-columnstore-engine/run';
  await page.goto(run);
  await page.getByLabel('Message').waitFor();
  const loads = documentsOf(page);
  await page.route(/\/assets\/stats-[^/]*\.js$/, (r) => r.abort());
  await follow(page, 'stats');
  await expect(page.getByText('This page could not be opened.')).toBeVisible({ timeout: 10_000 });
  // the look at the server takes a while
  let looks = 0;
  await page.route('**/stats', async (r) => {
    if (r.request().resourceType() !== 'fetch') return r.fallback();
    looks++;
    await pause(1500);
    await r.fallback();
  });
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect.poll(() => looks).toBe(1);
  await page.goBack();
  const message = page.getByLabel('Message');
  await message.fill('typed by hand');
  await pause(3000);
  expect(loads.n).toBe(0);
  await expect(message).toHaveValue('typed by hand');
});

test('a page and a part that failed both come back with the connection', async ({ page, context }) => {
  await noAskingEach10s(page);
  await page.goto('/pipelines');
  await drawn(page);
  await pause(500);
  await context.setOffline(true);
  await follow(page, 'stats');
  await page.keyboard.press('Control+k');
  await expect(page.getByText('This page could not be opened.')).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText('Jump to could not be opened.')).toBeVisible({ timeout: 10_000 });
  await context.setOffline(false);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Stats');
});
