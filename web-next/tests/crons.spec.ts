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

// The crons of a repository in its settings: the broken first with why, what
// may be done with one, that nothing moves under the reader, and the list in
// the window of a phone.
// cspell:ignore tsan ubsan Offno oncenot
import { test, expect, type Page } from '@playwright/test';
import { session, signsInElsewhere } from './session.ts';
import { contrast } from './contrast.ts';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const AT = `/r/${REPO}/settings/crons`;
const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'];
const DESK = { width: 1440, height: 900 };

const row = (page: Page, name: string) => page.getByTestId('cron-' + name);
const names = (page: Page) => page.locator('.crons .cr-r .nm').allTextContents();
const tops = (page: Page) =>
  page.locator('.crons .cr-r').evaluateAll((all) => all.map((e) => Math.round(e.getBoundingClientRect().top)));

const fixture = (page: Page, mode: string) => page.request.post('/__fixture/crons?mode=' + mode);

async function open(page: Page, search = '', mode = 'many') {
  await fixture(page, mode);
  await page.goto(AT + search);
  // the rows themselves: what stands there while they load has their class
  await page.locator('.crons [role=listitem], .crons .cr-n').first().waitFor();
}

/** An event of a pipeline, on which the page reads the rows again. */
async function told(page: Page) {
  const read = page.waitForResponse((r) => r.url().includes('/api/v2/heads'));
  await page.request.post('/__fixture/create');
  await read;
}

/** What the page tells of an action; the list beside it has its own. */
const says = (page: Page) => page.getByTestId('settings').getByRole('status');

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
});

for (const width of [320, 360, 390, 700, 1280]) {
  for (const [mode, says] of [
    ['many', 'They can be run and changed now.'],
    ['reader', 'To run or change them you need push access.'],
    ['down', 'They cannot be run or changed from here now.'],
  ] as const) {
    test(`settings that come late move nothing: ${mode}, ${width}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      let answer = () => {};
      const come = new Promise<void>((ok) => (answer = ok));
      await page.route(/\/api\/repos\/\d+\/cron\?/, async (r) => {
        await come;
        await r.continue();
      });
      // the words of a time that take the most room, whatever the hour of the test
      await page.route('**/api/v2/heads*', async (r) => {
        const res = await r.fetch();
        const body = await res.json();
        for (const h of body.items) if (h.next_at) h.next_at = new Date(Date.now() + 52.5 * 60_000).toISOString();
        await r.fulfill({ response: res, json: body });
      });
      await open(page, '', mode);
      expect(await names(page)).toHaveLength(20);
      // what cannot be done yet is no button, for nobody
      await expect(
        page.locator('.crons [role=listitem] :is(button:not(.tgl, .lnk), a[href*="/settings/crons/"])'),
      ).toHaveCount(0);
      await expect(page.locator('.crons').getByText('New cron')).toBeHidden();
      const places = await tops(page);
      answer();
      await expect(page.getByText(says)).toBeVisible();
      await expect(page.getByTestId('new-cron')).toHaveCount(mode === 'many' ? 1 : 0);
      expect(await tops(page)).toEqual(places);
      // in the next view it is as if they had come at once
      if (mode === 'down') return;
      await page.getByRole('radio', { name: /^Broken/ }).click();
      await expect(page.locator('.cr-u')).toHaveCount(0);
      await expect(page.locator('.hh').getByText('you need push access')).toHaveCount(mode === 'reader' ? 1 : 0);
    });
  }
}

test('a row is as high as its text once the window is another', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await open(page);
  await expect(page.getByTestId('new-cron')).toBeVisible();
  const spare = () =>
    page.locator('.crons [role=listitem]').evaluateAll((all) =>
      (all as HTMLElement[]).map((e) => {
        const held = e.getBoundingClientRect().height;
        const min = e.style.minHeight;
        e.style.minHeight = '';
        const own = e.getBoundingClientRect().height;
        e.style.minHeight = min;
        return Math.round(held - own);
      }),
    );
  for (const width of [680, 360, 720, 1000]) {
    await page.setViewportSize({ width, height: 780 });
    await expect.poll(async () => Math.max(...(await spare()))).toBe(0);
  }
});

test.describe('in a wide window', () => {
  test.use({ viewport: DESK });

  test('the broken come first, each with why, then the running; the off last', async ({ page }) => {
    await open(page);
    const all = await names(page);
    expect(all).toHaveLength(20);
    expect(all.slice(0, 3).sort()).toEqual(['mtr/tsan', 'old-branches', 'release-10.11']);
    expect(all[3]).toBe('fuzz-parser');
    expect(all.at(-1)).toBe('mtr/valgrind');

    const why = (name: string) => row(page, name).getByTestId('why');
    await expect(why('mtr/tsan')).toContainText(/Red 6 times in a row, since \d+ \w{3}\. The last: mtr › rocky9-amd64/);
    await expect(why('mtr/tsan').getByRole('link', { name: /^Open #\d+$/ })).toHaveAttribute('href', /\/p\/\d+$/);
    await expect(why('mtr/tsan').getByRole('link', { name: 'What changed' })).toHaveAttribute('href', /\/compare\//);
    await expect(why('release-10.11')).toContainText('no branch 10.11');
    await expect(why('release-10.11').getByRole('link', { name: 'Pick a branch' })).toHaveAttribute(
      'href',
      AT + '/102',
    );
    await expect(why('old-branches')).toContainText('No workflow runs on it.');
    await expect(page.getByTestId('why')).toHaveCount(3);

    // of a file, and made by hand; the zone only where it is not UTC
    await expect(row(page, 'mtr/asan')).toContainText('In the file of mtr');
    await expect(row(page, 'release-11.4')).toContainText('Made here · branch 11.4');
    await expect(row(page, 'ask-reviews')).toContainText('Weekdays at 10:00 Berlin');
    await expect(row(page, 'ask-reviews').locator('.x')).toContainText('10:00 Berlin');
  });

  test('the filters have their addresses, and count what is there', async ({ page }) => {
    await open(page, '?show=broken');
    expect((await names(page)).sort()).toEqual(['mtr/tsan', 'old-branches', 'release-10.11']);
    await page.getByRole('radio', { name: 'Made here 8' }).click();
    await expect(page).toHaveURL(AT + '?show=here');
    expect(await names(page)).toHaveLength(8);
    await page.keyboard.press('ArrowLeft');
    await expect(page).toHaveURL(AT + '?show=files');
    expect((await names(page)).every((n) => n.includes('/'))).toBe(true);
    await page.keyboard.press('f');
    await page.keyboard.type('mtr 02');
    await expect(page).toHaveURL(/show=files&q=mtr/);
    expect((await names(page)).sort()).toEqual(['mtr/asan', 'mtr/tsan']);
    await page.keyboard.type('nothing');
    await page.getByTestId('no-match').getByRole('button', { name: 'Show all' }).click();
    await expect(page).toHaveURL(AT);
    expect(await names(page)).toHaveLength(20);
  });

  test('one is run now, and its run is told and linked', async ({ page }) => {
    await open(page);
    // the next to run stand higher: its place is of the hour the test runs at
    const place = (await names(page)).indexOf('warm-cache');
    await row(page, 'warm-cache').getByRole('button', { name: 'Run warm-cache now' }).click();
    await expect(says(page)).toContainText('warm-cache started as #4600.');
    await expect(row(page, 'warm-cache').locator('.l a')).toHaveAttribute('href', /\/p\/4600$/);
    await expect(row(page, 'warm-cache').locator('.l')).toContainText('Runs, ');
    await expect(row(page, 'warm-cache').getByRole('button', { name: 'Run warm-cache now' })).toBeFocused();
    // it was not running when the list was laid out: it is where it was
    expect((await names(page)).indexOf('warm-cache')).toBe(place);
  });

  test('a run that starts nothing, and one that fails, say why', async ({ page }) => {
    await open(page);
    await row(page, 'old-branches').getByRole('button', { name: 'Run old-branches now' }).click();
    await expect(row(page, 'old-branches').getByRole('alert')).toContainText('no workflow runs on this cron');
    await row(page, 'release-10.11').getByRole('button', { name: 'Run release-10.11 now' }).click();
    const alert = row(page, 'release-10.11').getByRole('alert');
    await expect(alert).toContainText('for cron "release-10.11". the forge has no such branch');
    await alert.getByRole('button', { name: 'Close' }).click();
    await expect(alert).toHaveCount(0);
    await expect(row(page, 'release-10.11').getByRole('button', { name: 'Run release-10.11 now' })).toBeFocused();
  });

  test('a run whose answer is lost is not known, and asked for again it starts once', async ({ page }) => {
    await open(page);
    let asked = 0;
    await page.route('**/api/repos/2/cron/108', async (route) => {
      if (asked++) return route.continue();
      await route.fetch();
      await route.abort();
    });
    const run = row(page, 'warm-cache').getByRole('button', { name: 'Run warm-cache now' });
    await run.click();
    await expect(row(page, 'warm-cache').getByRole('alert')).toContainText('It is not known whether it started');
    // it is among its runs
    await expect(row(page, 'warm-cache').locator('.l a')).toHaveAttribute('href', /\/p\/4600$/);
    await run.click();
    await expect(says(page)).toContainText('warm-cache started as #4600.');
    expect(asked).toBe(2);
  });

  for (const width of [1440, 360])
    test(`after a reload it is the same run, and still told, at ${width}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 });
      await open(page);
      const seen: (string | undefined)[] = [];
      await page.route('**/api/repos/2/cron/108', async (route) => {
        seen.push(route.request().headers()['idempotency-key']);
        if (seen.length > 1) return route.continue();
        await route.fetch();
        await route.abort();
      });
      const it = row(page, 'warm-cache');
      const run = async () => {
        if (width > 700) return it.getByRole('button', { name: 'Run warm-cache now' }).click();
        await it.getByRole('button', { name: 'More for warm-cache' }).click();
        await page.getByRole('menuitem', { name: 'Run now' }).click();
      };
      if (width < 700) await it.getByRole('button', { name: /^warm-cache/ }).click();
      await run();
      await expect(it.getByRole('alert')).toContainText('It is not known whether it started');
      await page.reload();
      await expect(it.getByRole('alert')).toContainText('It is not known whether it started');
      await run();
      await expect(says(page)).toContainText('warm-cache started as #4600.');
      await expect(it.getByRole('alert')).toHaveCount(0);
      expect(seen).toEqual([seen[0], seen[0]]);
    });

  test('once its note is closed, a run is another one', async ({ page }) => {
    await open(page);
    const seen: (string | undefined)[] = [];
    await page.route('**/api/repos/2/cron/108', (route) => {
      seen.push(route.request().headers()['idempotency-key']);
      return seen.length > 1 ? route.continue() : route.abort();
    });
    const it = row(page, 'warm-cache');
    const run = it.getByRole('button', { name: 'Run warm-cache now' });
    await run.click();
    await it.getByRole('alert').getByRole('button', { name: 'Close' }).click();
    await expect(it.getByRole('alert')).toHaveCount(0);
    await run.click();
    await expect(says(page)).toContainText('warm-cache started as');
    expect(seen).toHaveLength(2);
    expect(seen[1]).not.toBe(seen[0]);
  });

  test('one is turned off and on from the keyboard, in its place', async ({ page }) => {
    await open(page);
    const before = await names(page);
    const more = row(page, 'mtr/asan').getByRole('button', { name: 'More for mtr/asan' });
    await more.focus();
    await page.keyboard.press('Enter');
    // of a file: nothing to edit or delete here
    await expect(page.getByRole('menuitem')).toHaveText(['Turn off', 'What it runs', 'Copy']);
    await page.keyboard.press('ArrowDown');
    await expect(page.getByRole('menuitem', { name: 'Turn off' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(row(page, 'mtr/asan').locator('.x')).toHaveText('Offno next run');
    await expect(more).toBeFocused();
    expect(await names(page)).toEqual(before);
    await more.click();
    await page.getByRole('menuitem', { name: 'Turn on' }).click();
    await expect(row(page, 'mtr/asan').locator('.x')).toContainText('in ');
    await expect(more).toBeFocused();
    await more.click();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toHaveCount(0);
    await expect(more).toBeFocused();
  });

  test('one made by hand is deleted once that is confirmed', async ({ page }) => {
    await open(page);
    const more = page.getByRole('button', { name: 'More for warm-cache' });
    const remove = async () => {
      await more.click();
      await page.getByRole('menuitem', { name: 'Delete…' }).click();
      await expect(page.getByTestId('delete-cron').getByRole('button', { name: 'Keep' })).toBeFocused();
    };
    await remove();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('delete-cron')).toHaveCount(0);
    await expect(more).toBeFocused();
    await remove();
    await page.getByTestId('delete-cron').getByRole('button', { name: 'Delete' }).click();
    await expect(row(page, 'warm-cache')).toHaveCount(0);
    await expect(says(page)).toContainText('warm-cache is deleted.');
    await expect(page.getByTestId('crons')).toBeFocused();
    await expect(page.getByRole('radio', { name: 'All 19' })).toBeVisible();
  });

  test('one that is broken is kept, or deleted, from where why is told', async ({ page }) => {
    await open(page);
    const box = row(page, 'old-branches').getByTestId('why').getByRole('button', { name: 'Delete' });
    const question = page.getByTestId('delete-cron');
    await box.click();
    await question.getByRole('button', { name: 'Keep' }).click();
    await expect(box).toBeFocused();
    let answer = () => {};
    const come = new Promise<void>((ok) => (answer = ok));
    await page.route(/\/api\/repos\/\d+\/cron\/\d+$/, async (r) => {
      await come;
      await r.continue();
    });
    // the rows are read late: it goes at once all the same
    await page.route(/\/api\/v2\/heads/, () => {});
    await box.click();
    await question.getByRole('button', { name: 'Delete' }).click();
    await expect(question.getByRole('button', { name: 'Deleting…' })).toBeFocused();
    answer();
    await expect(row(page, 'old-branches')).toHaveCount(0);
    await expect(page.getByTestId('crons')).toBeFocused();
  });

  test('an update moves nothing; back in the tab, the broken are first again', async ({ page }) => {
    await open(page);
    await page.getByTestId('live').and(page.locator('.live.live')).waitFor();
    const [order, places] = [await names(page), await tops(page)];
    await page.request.post('/__fixture/crons?mode=many&red=warm-cache');
    await told(page);
    await expect(row(page, 'warm-cache').locator('.l')).toContainText('Red 4 times');
    await expect(page.getByRole('radio', { name: 'Broken 4' })).toBeVisible();
    expect(await names(page)).toEqual(order);
    expect(await tops(page)).toEqual(places);
    // why is told when it is asked for
    await expect(row(page, 'warm-cache').getByTestId('why')).toHaveCount(0);
    await row(page, 'warm-cache').getByRole('button', { name: 'Why' }).click();
    await expect(row(page, 'warm-cache').getByTestId('why')).toContainText('Red 4 times in a row');
    await expect(row(page, 'warm-cache').getByTestId('why')).toBeFocused();
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await expect.poll(async () => (await names(page)).slice(0, 4)).toContain('warm-cache');
    await expect(row(page, 'warm-cache').getByTestId('why')).toBeVisible();
  });

  test('back in the tab, what is read then is laid out too', async ({ page }) => {
    await page.clock.install();
    await open(page);
    const away = (is: boolean) =>
      page.evaluate((is) => {
        Object.defineProperty(document, 'visibilityState', { value: is ? 'hidden' : 'visible', configurable: true });
        document.dispatchEvent(new Event('visibilitychange'));
      }, is);
    await away(true);
    await page.clock.runFor(20_000);
    await page.request.post('/__fixture/crons?mode=many&red=warm-cache');
    await away(false);
    await page.clock.runFor(1000);
    await expect.poll(async () => (await names(page)).indexOf('warm-cache')).toBeLessThan(4);
    await expect(row(page, 'warm-cache').getByTestId('why')).toBeVisible();
    // from then on it stays
    const order = await names(page);
    await page.request.post('/__fixture/crons?mode=many&red=mtr/asan');
    await page.clock.runFor(61_000);
    await expect(row(page, 'mtr/asan').locator('.l')).toContainText('Red 4 times');
    expect(await names(page)).toEqual(order);
  });

  test('one that did not start makes no event, and is told within a minute or so', async ({ page }) => {
    await page.clock.install();
    await open(page);
    await page.request.post('/__fixture/crons?mode=many&missed=warm-cache');
    await expect(row(page, 'warm-cache').locator('.l')).toContainText('Green');
    await page.clock.runFor(61_000);
    await expect(row(page, 'warm-cache').locator('.l')).toContainText('Did not start');
    await row(page, 'warm-cache').getByRole('button', { name: 'Why' }).click();
    await expect(row(page, 'warm-cache').getByTestId('why')).toContainText('The forge did not answer as it should.');
  });

  test('one deleted elsewhere goes once it is acted on, and that is told', async ({ page }) => {
    await open(page);
    await page.request.post('/__fixture/crons?mode=many&gone=warm-cache');
    await row(page, 'warm-cache').getByRole('button', { name: 'Run warm-cache now' }).click();
    await expect(row(page, 'warm-cache')).toHaveCount(0);
    await expect(says(page)).toHaveText('warm-cache is gone: somebody has deleted it.');
    await expect(says(page)).toBeInViewport();
    await expect(page.getByTestId('crons')).toBeFocused();
  });

  test('what is told of one that is gone covers no button for long', async ({ page }) => {
    await page.clock.install();
    await open(page);
    const note = page.getByText('is gone: somebody has deleted it.');
    const lose = async (name: string) => {
      await page.request.post('/__fixture/crons?mode=many&gone=' + name);
      await row(page, name).getByRole('button', { name: /^Run/ }).click();
      await expect(note).toBeInViewport();
    };
    await lose('warm-cache');
    await page.locator('.stg').evaluate((e) => e.scrollTo(0, e.scrollHeight));
    // it stays in the corner of the window, though the page is a container
    await expect(note).toBeInViewport();
    await page.locator('.cr-g').getByRole('button', { name: 'Close' }).click();
    await expect(page.locator('.cr-g')).toHaveCount(0);
    await expect(page.getByTestId('crons')).toBeFocused();
    await page.getByRole('button', { name: 'More for mtr/valgrind' }).click({ timeout: 2000 });
    await page.keyboard.press('Escape');
    // by itself
    await lose('mtr/asan');
    await page.clock.runFor(15_000);
    await expect(page.locator('.cr-g')).toHaveCount(0);
    // and in another view
    await lose('mtr/valgrind');
    await page.getByRole('radio', { name: /^Made here/ }).click();
    await expect(page.locator('.cr-g')).toHaveCount(0);
  });

  test('who may not push any more loses the buttons, and reads why', async ({ page }) => {
    await open(page);
    const run = row(page, 'warm-cache').getByRole('button', { name: 'Run warm-cache now' });
    await run.waitFor();
    await fixture(page, 'reader');
    await run.click();
    await expect(row(page, 'warm-cache').getByRole('alert')).toContainText('you need push access');
    await expect(page.getByRole('button', { name: /^(Run|More for) / })).toHaveCount(0);
    await expect(page.getByTestId('crons')).toBeFocused();
  });

  test('turned off, one is read again once', async ({ page }) => {
    await open(page);
    await expect(row(page, 'warm-cache').getByRole('button', { name: /^Run/ })).toBeVisible();
    const asked: string[] = [];
    page.on('request', (r) => {
      if (/\/cron|\/heads/.test(r.url())) asked.push(`${r.method()} ${r.url().replace(/^.*\/api\//, '')}`);
    });
    await page.getByRole('button', { name: 'More for warm-cache' }).click();
    await page.getByRole('menuitem', { name: 'Turn off' }).click();
    await expect(row(page, 'warm-cache').locator('.x')).toHaveText('Offno next run');
    await page.waitForTimeout(500);
    // the rows, those the rail counts, and the settings: each once
    expect(asked.sort()).toEqual([
      'GET repos/2/cron?page=1&perPage=50',
      'GET v2/heads',
      `GET v2/heads?repo=${encodeURIComponent(REPO)}`,
      expect.stringMatching(/^PATCH repos\/2\/cron\/\d+$/),
    ]);
  });

  test('of one that is off, the run started by hand is told', async ({ page }) => {
    await open(page);
    await row(page, 'mtr/valgrind').getByRole('button', { name: 'Run mtr/valgrind now' }).click();
    await expect(row(page, 'mtr/valgrind').locator('.l a')).toHaveAttribute('href', /\/p\/4600$/);
    await expect(row(page, 'mtr/valgrind').locator('.l')).toContainText('Runs, ');
  });

  test('one that is broken stays so while it runs again', async ({ page }) => {
    await open(page);
    await row(page, 'mtr/tsan').getByRole('button', { name: 'Run mtr/tsan now' }).click();
    await expect(row(page, 'mtr/tsan').locator('.l')).toContainText('Runs, ');
    await expect(row(page, 'mtr/tsan').getByTestId('why')).toContainText('Red 6 times in a row');
    await expect(page.getByRole('radio', { name: 'Broken 3' })).toBeVisible();
  });

  test('who may not push sees the runs, and no button that would fail', async ({ page }) => {
    await open(page, '', 'reader');
    await expect(page.getByText('To run or change them you need push access.')).toBeVisible();
    await expect(row(page, 'mtr/tsan').getByTestId('why').getByRole('link')).toHaveCount(2);
    await expect(page.locator('.crons').getByRole('button')).toHaveCount(0);
    await expect(page.getByTestId('new-cron')).toHaveCount(0);
    await expect(page.locator('.crons a[href*="/settings/crons/"]')).toHaveCount(0);
  });

  test('without their settings the crons are told, and read again when asked', async ({ page }) => {
    await open(page, '', 'down');
    await expect(page.getByRole('alert')).toContainText('the store does not answer');
    expect(await names(page)).toHaveLength(20);
    // while they are asked for again nothing goes
    let answer = () => {};
    const asked = new Promise<void>((ok) => (answer = ok));
    await page.route(/\/api\/repos\/\d+\/cron\?/, async (r) => {
      await asked;
      await r.continue();
    });
    await fixture(page, 'many');
    const again = page.getByRole('button', { name: 'Try again' });
    await again.click();
    await expect(again).toHaveAttribute('aria-disabled', 'true');
    await expect(again).toBeFocused();
    expect(await names(page)).toHaveLength(20);
    answer();
    await expect(page.getByRole('button', { name: 'Run warm-cache now' })).toBeVisible();
    await expect(page.getByRole('alert')).toHaveCount(0);
    await expect(page.getByTestId('crons')).toBeFocused();
  });

  test('one that broke since and runs again is told red, with its run', async ({ page }) => {
    await open(page);
    await page.getByTestId('live').and(page.locator('.live.live')).waitFor();
    const places = await tops(page);
    await page.request.post('/__fixture/crons?mode=many&red=warm-cache');
    await told(page);
    const last = row(page, 'warm-cache').locator('.l');
    await expect(last).toContainText('Red 4 times');
    await row(page, 'warm-cache').getByRole('button', { name: 'Run warm-cache now' }).click();
    await expect(last).toHaveText('Red 4 times#4600 runs · Why');
    await expect(last.getByRole('link')).toHaveAttribute('href', /\/p\/4600$/);
    await page.locator('.stg').evaluate((e) => e.scrollTo(0, 0));
    expect(await tops(page)).toEqual(places);
    await last.getByRole('button', { name: 'Why' }).click();
    await expect(row(page, 'warm-cache').getByTestId('why')).toBeFocused();
    await expect(last).toHaveText('Red 4 times#4600 runs');
  });

  test('without crons it says what they are for', async ({ page }) => {
    await open(page, '', 'none');
    await expect(page.getByTestId('no-crons')).toContainText('No crons yet.');
    await expect(page.getByTestId('new-cron')).toHaveAttribute('href', AT + '/new');
  });

  test('what was changed elsewhere is read again, though the rows are of a moment ago', async ({ page }) => {
    await open(page);
    await fixture(page, 'none');
    await page.reload();
    await expect(page.getByTestId('no-crons')).toBeVisible();
  });

  test('a repository one may not see is not found', async ({ page }) => {
    await page.goto('/r/nobody/nothing/settings/crons');
    await expect(page.locator('.lost')).toBeVisible();
  });

  test('it tells of a cron what Main tells: red, red once, not started', async ({ page }) => {
    await fixture(page, 'many');
    await page.goto('/main');
    const main = (name: string) => page.getByTestId(`head-${REPO}/cron/${name}`).locator('.st');
    await expect(main('mtr/tsan')).toContainText(/Red since #\d+.*6 nights/);
    await expect(main('mtr/ubsan')).toContainText(/Red once, #\d+.*not confirmed/);
    for (const name of ['release-10.11', 'old-branches']) await expect(main(name)).toContainText('Did not start');
    await open(page);
    const here = (name: string) => row(page, name).locator('.l');
    await expect(here('mtr/tsan')).toContainText('Red 6 times');
    await expect(here('mtr/ubsan')).toHaveText('Red oncenot confirmed');
    for (const name of ['release-10.11', 'old-branches']) await expect(here(name)).toHaveText('Did not start');
  });

  test('a cron of Main leads to it here', async ({ page }) => {
    await fixture(page, 'many');
    await page.goto('/main');
    await page.locator('.mn .hr').getByRole('link', { name: 'licenses/monthly' }).click();
    await expect(page).toHaveURL(AT + '?cron=licenses/monthly');
    await expect(row(page, 'licenses/monthly')).toHaveAttribute('aria-current', 'true');
    await expect(row(page, 'licenses/monthly')).toBeInViewport({ ratio: 1 });
    await expect(page.locator('.rail nav [aria-current]')).toHaveText('Settings');
    await page.keyboard.press('k');
    // which one is above it depends on the day and the hour
    const all = await names(page);
    await expect(row(page, all[all.indexOf('licenses/monthly') - 1]!)).toHaveClass(/(^| )sel( |$)/);
  });

  for (const theme of THEMES)
    test(`its words can be read in ${theme}`, async ({ page }) => {
      await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
      await open(page);
      for (const of of ['.nm', '.s', '.l .red', '.l a', '.ex', '.o b', '.x'])
        expect(await contrast(page.locator('.crons .cr-r ' + of).first()), of).toBeGreaterThanOrEqual(4.5);
    });
});

for (const width of [700, 820, 1000, 1180, 1440])
  test(`nothing is cut or lies over anything in a window of ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await open(page);
    expect(await faults(page)).toEqual([]);
  });

test('the runs go to a line of their own by the room of the page, not of the window', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  const under = () =>
    row(page, 'warm-cache').evaluate((r) => {
      const [name, runs] = ['.n', '.st'].map((of) => r.querySelector(of)!.getBoundingClientRect());
      return runs!.top >= name!.bottom;
    });
  await expect.poll(under).toBe(false);
  await page.locator('.stg').evaluate((e) => (e.style.marginLeft = '260px'));
  await expect.poll(under).toBe(true);
  expect(await faults(page)).toEqual([]);
});

/** What is wider than its place, or lies over another part of its row. */
const faults = (page: Page) =>
  page.evaluate(() => {
    const out: string[] = [];
    for (const e of document.querySelectorAll('html, main, .stg, .stg *'))
      if (
        e.scrollWidth > e.clientWidth + 1 &&
        getComputedStyle(e).display !== 'inline' &&
        !e.matches('.vh, input, .crumbs a, .lnk')
      )
        out.push(`wide: ${e.className} ${e.textContent?.slice(0, 40)}`);
    for (const row of document.querySelectorAll('.crons .cr-r')) {
      const boxes = [...row.children].map((e) => [e, e.getBoundingClientRect()] as const);
      boxes.forEach(([a, x], i) =>
        boxes.slice(i + 1).forEach(([b, y]) => {
          const over = Math.min(x.right, y.right) - Math.max(x.left, y.left) > 1;
          if (over && Math.min(x.bottom, y.bottom) - Math.max(x.top, y.top) > 1)
            out.push(`over: ${row.getAttribute('data-testid')} ${a.className} ${b.className}`);
        }),
      );
    }
    return out;
  });

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

  test('the calm ones are folded; a tap opens one', async ({ page }) => {
    await open(page);
    for (const name of ['mtr/tsan', 'release-10.11', 'fuzz-parser', 'mtr/ubsan'])
      await expect(row(page, name).locator('.l')).toBeVisible();
    const calm = row(page, 'warm-cache');
    await expect(calm.locator('.strip, .a')).toHaveCount(0);
    const fold = calm.getByRole('button', { expanded: false });
    await expect(fold).toContainText('Every day at 00:45');
    await fold.tap();
    await expect(calm.locator('.strip')).toBeVisible();
    await expect(calm.locator('.l')).toContainText('Green');
    await calm.getByRole('button', { expanded: true }).first().tap();
    await expect(calm.locator('.strip')).toHaveCount(0);
  });

  test('its menu is a sheet, with the run now', async ({ page }) => {
    await open(page);
    await row(page, 'fuzz-parser').getByRole('button', { name: 'More for fuzz-parser' }).tap();
    const sheet = page.getByRole('dialog', { name: 'fuzz-parser' });
    await expect(sheet.getByRole('menuitem')).toHaveText(['Run now', 'Turn off', 'Edit', 'Copy', 'Delete…']);
    await page.goBack();
    await expect(sheet).toHaveCount(0);
    await expect(page).toHaveURL(AT);
    await row(page, 'fuzz-parser').getByRole('button', { name: 'More for fuzz-parser' }).tap();
    await sheet.getByRole('menuitem', { name: 'Run now' }).tap();
    await expect(sheet).toHaveCount(0);
    await expect(says(page)).toContainText('fuzz-parser started as #4600.');
    await expect(row(page, 'fuzz-parser').getByRole('button', { name: 'More for fuzz-parser' })).toBeFocused();
  });

  test('nothing moves when a trouble ends or begins', async ({ page }) => {
    await open(page);
    await row(page, 'warm-cache').getByRole('button').tap();
    await expect(row(page, 'warm-cache').locator('.strip')).toBeVisible();
    const places = await tops(page);
    for (const [change, name, says] of [
      ['green', 'mtr/tsan', 'Green'],
      ['green', 'release-10.11', 'Green'],
      ['red', 'warm-cache', 'Red 4 times'],
      ['missed', 'mtr/ubsan', 'Did not start'],
    ] as const) {
      await page.request.post(`/__fixture/crons?mode=many&${change}=${name}`);
      await told(page);
      await expect(row(page, name).locator('.l')).toContainText(says);
      expect(await tops(page), `${name} is ${change}`).toEqual(places);
    }
    await expect(row(page, 'mtr/tsan').getByTestId('why')).toContainText('Green again in #');
  });

  test('one that breaks stays folded where it is, and says so', async ({ page }) => {
    await open(page);
    const places = await tops(page);
    await page.request.post('/__fixture/crons?mode=many&red=warm-cache');
    await told(page);
    await expect(row(page, 'warm-cache')).toContainText('Red 4 times');
    expect(await tops(page)).toEqual(places);
  });

  for (const width of [320, 360, 390])
    test(`it fits a window of ${width}, and a finger`, async ({ page }) => {
      await page.setViewportSize({ width, height: 780 });
      await open(page);
      // of one that runs, on one line however near its next start is
      const line = row(page, 'fuzz-parser').locator('.l');
      for (const next of ['in 5 h', 'in 59 min']) {
        await row(page, 'fuzz-parser')
          .locator('.x')
          .evaluate((e, next) => (e.firstChild!.textContent = next), next);
        expect((await line.boundingBox())!.height, next).toBeLessThan(24);
      }
      await row(page, 'warm-cache').getByRole('button').tap();
      await row(page, 'release-10.11').getByRole('button', { name: 'Delete' }).tap();
      expect(await faults(page)).toEqual([]);
      const small = await page.locator('.crons :is(a, button)').evaluateAll((all) =>
        all
          .filter((e) => !e.closest('.strip'))
          .flatMap((e) => {
            const { width: w, height: h } = e.getBoundingClientRect();
            const more = getComputedStyle(e, '::after').position === 'absolute' ? 24 : 0;
            return h + more < 43.5 || w + more < 43.5 ? [`${e.textContent} ${w}x${h}`] : [];
          }),
      );
      expect(small).toEqual([]);
      expect(await page.locator('.crons .strip').evaluateAll((all) => all.every((e) => e.clientHeight >= 44))).toBe(
        true,
      );
    });
});

test('a session that ended: one is turned off after a login, with nothing to close before', async ({ page }) => {
  const who = page.waitForResponse(/whoami$/);
  await open(page);
  await who;
  const cron = row(page, 'warm-cache');
  const off = async () => {
    await cron.getByRole('button', { name: 'More for warm-cache' }).click();
    await page.getByRole('menuitem', { name: 'Turn off' }).click();
  };
  // what the page reads by itself would lead to the login before the click
  const ended = /\/api\/(v2\/whoami|repos\/\d+\/cron\/\d+)$/;
  await page.route(ended, (r) => r.fulfill({ status: 401, body: 'User not authorized' }));
  await off();
  await expect(cron).toContainText('Sign in to turn it off.');
  await page.unroute(ended);
  try {
    await signsInElsewhere(page);
    await off();
    await expect(cron.locator('.x')).toHaveText('Offno next run');
    await expect(cron).not.toContainText('Sign in to');
  } finally {
    await session(page);
  }
});
