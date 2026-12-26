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

// The list of the places that have settings, beside the page from 960 px of window up.
import { expect, test, type Page } from '@playwright/test';
import { contrast } from './contrast';
import { places, sections } from './places';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const AT = `/r/${REPO}/settings`;
const ORG = '/o/mariadb-corporation/settings';
const DESK = { width: 1440, height: 900 };
const REPOS = '**/api/v2/repos?limit=200';
const ORGS = '**/api/v2/orgs';

const fixture = (page: Page, what: string) => page.request.post('/__fixture/' + what);
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const place = (page: Page, name: string | RegExp) => places(page).locator('a.row').filter({ hasText: name });
const engine = (page: Page) => place(page, 'mariadb-columnstore-engine');
const rail = (page: Page) => page.getByRole('navigation', { name: 'Settings', exact: true }).getByRole('link');
/** It has come whole, with what it tells of the closed places. */
const whole = (page: Page) => expect(places(page).getByRole('link', { name: /^Turn on a/ })).toBeVisible();
const down = { status: 503, json: { error: { code: 'unavailable', message: 'the store does not answer' } } };

test.beforeEach(async ({ page }) => {
  await fixture(page, 'reset?live=0');
  await page.setViewportSize(DESK);
});

test('each place is a link, and the open one has its sections under it', async ({ page }) => {
  await page.goto(AT);
  await whole(page);
  await expect(places(page).locator('a.row > b')).toHaveText([
    'Your settings',
    'Server',
    'mariadb-corporation',
    'mariadb-columnstore-engine',
    'LaGrunge',
    'stratim',
  ]);
  await expect(h1(page)).toHaveText('mariadb-columnstore-engine');
  await expect(sections(page)).toHaveCount(1);
  await expect(sections(page).getByRole('link')).toHaveCount(8);
  await expect(places(page).locator('[aria-expanded]')).toHaveText(['mariadb-columnstore-engine']);
  await sections(page).getByRole('link', { name: 'Builds' }).click();
  await expect(page).toHaveURL(AT + '/builds');
  await expect(places(page).locator('[aria-current]')).toHaveText('Builds');
  await expect(page).toHaveTitle(/^Builds · mariadb-columnstore-engine · Settings/);

  await place(page, 'mariadb-corporation').first().click();
  await expect(page).toHaveURL(ORG);
  await expect(h1(page)).toHaveText('mariadb-corporation');
  await expect(sections(page)).toHaveCount(1);
  await expect(places(page).locator('[aria-expanded]')).toHaveText('mariadb-corporation');
  await place(page, 'Server').click();
  await expect(h1(page)).toHaveText('Server');
  await expect(sections(page).getByRole('link', { name: 'Users' })).toBeVisible();
  await place(page, 'Your settings').click();
  await expect(h1(page)).toHaveText('Your settings');
  // the focus stays where it was pressed
  await expect(place(page, 'Your settings')).toBeFocused();
  await expect(page.locator('.stg').getByRole('link', { name: 'Log out' })).toHaveAttribute('href', '/logout');
});

test('Settings opens the place and the section of the last visit, and Back leads out of them', async ({ page }) => {
  await page.goto(ORG + '/secrets');
  await expect(page.getByRole('heading', { name: 'Secrets' })).toBeVisible();
  // it is kept once its settings are there
  await expect(page.locator('.stg .sum')).toContainText('set here');
  await page.goto('/pulls');
  await rail(page).click();
  await expect(page).toHaveURL(ORG + '/secrets');
  await expect(sections(page).locator('.on')).toContainText('Secrets');
  await page.goBack();
  await expect(page).toHaveURL('/pulls');
});

test('the first visit opens the repository of the newest pipeline', async ({ page }) => {
  await page.goto('/settings');
  await expect(page).toHaveURL(AT);
  await expect(h1(page)).toHaveText('mariadb-columnstore-engine');
});

for (const kept of ['{', '{"level":"moon","name":""}', '{"level":"repo","name":"acme/gone","section":"builds"}'])
  test(`what was kept is no place any more: ${kept}`, async ({ page }) => {
    await page.addInitScript((k) => {
      if (!sessionStorage.getItem('told')) localStorage.setItem('stratim.settings', k);
      sessionStorage.setItem('told', '1');
    }, kept);
    await page.goto('/settings');
    await expect(page).toHaveURL(AT);
    await expect(h1(page)).toHaveText('mariadb-columnstore-engine');
    // one whose address is asked for is told missing all the same, beside the list
    await page.goto('/r/acme/gone/settings');
    await expect(page.getByText('Not found')).toBeVisible();
    await whole(page);
    await expect(sections(page)).toHaveCount(0);
  });

test('a closed place tells what is broken there, and is as high as before', async ({ page }) => {
  await fixture(page, 'crons?mode=many');
  let go = () => {};
  const held = new Promise<void>((ok) => (go = ok));
  for (const late of ['**/api/v2/repos/state*', '**/api/v2/bot-tokens*', '**/api/v2/queue'])
    await page.route(late, async (r) => {
      await held;
      if (!r.request().url().includes('/state')) return r.continue();
      const response = await r.fetch();
      const json = (await response.json()) as { items: { crons_red: number; crons_missed: number }[] };
      Object.assign(json.items[0]!, { crons_red: 2, crons_missed: 1 });
      await r.fulfill({ response, json });
    });
  await fixture(page, 'queue?paused=1');
  await page.goto(ORG);
  await whole(page);
  await expect(page.getByTestId('review-rule')).toBeVisible();
  const tops = () => places(page).evaluate((l) => [...l.querySelectorAll('a')].map((a) => a.getBoundingClientRect().y));
  const was = await tops();
  go();
  await expect(place(page, 'Your settings')).toContainText('1 ends soon');
  await expect(place(page, 'Server')).toContainText('paused');
  await expect(engine(page).locator('.g')).toBeVisible();
  await expect(engine(page)).toHaveAttribute('title', '2 crons red, 1 cron did not start');
  await expect(engine(page).locator('.vh')).toHaveText('2 crons red, 1 cron did not start');
  expect(await tops()).toEqual(was);
  // open, its sections tell it
  await engine(page).click();
  await expect(sections(page).getByRole('link', { name: 'Crons' })).toContainText('3 broken');
  await expect(engine(page).locator('.g')).toHaveCount(0);
});

test('to who may only read, there is no server and no section that is refused', async ({ page }) => {
  await fixture(page, 'settings?mode=reader');
  const refused: string[] = [];
  page.on('request', (r) => void (/\/(queue|users|forges)$/.test(new URL(r.url()).pathname) && refused.push(r.url())));
  await page.goto(AT);
  await whole(page);
  await expect(page.getByText('You can read these.')).toBeVisible();
  await expect(place(page, 'Server')).toHaveCount(0);
  await expect(sections(page).getByRole('link')).toHaveText([/^Pull requests/, 'Builds', /^Crons/, 'Repository']);
  await expect(place(page, 'Your settings')).toContainText('1 ends soon');
  expect(refused).toEqual([]);
  // asked for by its address, the server is not there, and the list stays
  await page.goto('/settings/server');
  await expect(page.getByText('Not found')).toBeVisible();
  await whole(page);
});

test('an organization the user is not in has no settings to open', async ({ page }) => {
  await fixture(page, 'many-repos');
  await page.goto(AT);
  await whole(page);
  await expect(places(page).locator('p.nl')).toHaveText('acme');
  await expect(places(page).getByRole('link', { name: 'acme', exact: true })).toHaveCount(0);
  await expect(places(page)).toContainText('These are the newest 200: another opens by its address.');
});

test("without a repository one's own settings open, and the list tells how to get one", async ({ page }) => {
  await page.route(REPOS, (r) => r.fulfill({ json: { items: [] } }));
  await page.route(ORGS, (r) => r.fulfill({ json: { items: [] } }));
  await page.goto('/settings');
  await expect(page).toHaveURL('/settings/you');
  await expect(places(page)).toContainText('None yet. Turn on one that you have on');
  await places(page).getByRole('link', { name: 'Turn on a repository…' }).click();
  await expect(page).toHaveURL('/settings/turn-on');
});

test('a list that cannot be read says so beside the open place, and is asked for again', async ({ page }) => {
  await page.route(REPOS, (r) => r.fulfill(down));
  await page.goto(AT);
  await expect(places(page).locator('.bars')).toBeVisible();
  const alert = places(page).getByRole('alert');
  await expect(alert).toContainText('The repositories could not be read. The store does not answer.', {
    timeout: 20_000,
  });
  await expect(page.getByTestId('review-rule')).toBeVisible();
  await expect(engine(page)).toHaveAttribute('aria-expanded', 'true');
  await expect(sections(page).getByRole('link', { name: 'Builds' })).toBeVisible();
  await expect(place(page, 'stratim')).toHaveCount(0);
  await page.unroute(REPOS);
  await alert.getByRole('button', { name: 'Try again' }).click();
  await expect(place(page, 'stratim')).toBeVisible();
  await expect(alert).toHaveCount(0);
});

test('an open repository that cannot be looked up is not asked for again and again', async ({ page }) => {
  let reads = 0;
  await page.route(/\/api\/v2\/repos(\/state)?(\?|$)/, (r) => {
    reads++;
    return r.fulfill(down);
  });
  await page.goto(AT);
  const alert = page.getByTestId('settings').getByRole('alert');
  await expect(alert).toContainText('The settings could not be read.');
  await expect(places(page).getByRole('alert')).toContainText('The repositories could not be read.');
  await expect(sections(page).getByRole('link', { name: 'Crons' })).toBeVisible();
  // what is tried again by itself is over
  await page.waitForTimeout(4000);
  const were = reads;
  await page.waitForTimeout(3000);
  expect(reads).toBe(were);
  await expect(alert).toBeVisible();
});

test('organizations that cannot be read leave the repositories, and are asked for again', async ({ page }) => {
  await page.route(ORGS, (r) => r.fulfill(down));
  await page.goto(AT);
  await expect(places(page)).toContainText('The organizations could not be read.', { timeout: 20_000 });
  await expect(engine(page)).toBeVisible();
  await expect(places(page).locator('p.nl')).toHaveText(['mariadb-corporation', 'LaGrunge']);
  await page.unroute(ORGS);
  await places(page).getByRole('button', { name: 'Try again' }).click();
  await expect(places(page).locator('.org')).toHaveCount(2);
  await expect(places(page)).not.toContainText('could not be read');
});

test('the list keeps its scroll as places are opened, and shows the one of an address', async ({ page }) => {
  await fixture(page, 'many-repos');
  await page.goto(AT);
  await whole(page);
  const scroll = () => places(page).evaluate((l) => l.scrollTop);
  await place(page, 'tool-100').scrollIntoViewIfNeeded();
  const was = await scroll();
  expect(was).toBeGreaterThan(500);
  await place(page, 'tool-100').click();
  await expect(h1(page).or(page.getByText('Not found')).first()).toBeVisible();
  // the sections that were over it are closed: it may be nearer the top by them, no further
  await expect.poll(async () => Math.abs((await scroll()) - was)).toBeLessThan(320);
  await expect(place(page, 'tool-100')).toBeInViewport();
  await place(page, 'mariadb-corporation').first().click();
  await expect(h1(page)).toHaveText('mariadb-corporation');
  await places(page).evaluate((l) => (l.scrollTop = 2000));
  await page.goto('/r/LaGrunge/stratim/settings/repository');
  await expect(sections(page).getByRole('link', { name: 'Repository' })).toBeInViewport();
});

test('who typed something is asked before another place opens, and stays where it is', async ({ page }) => {
  await page.goto(AT + '/builds');
  const field = page.getByRole('textbox', { name: 'Timeout', exact: true });
  await field.fill('90');
  await place(page, 'stratim').click();
  const asks = page.getByRole('group', { name: 'Leave without saving?' });
  await asks.getByRole('button', { name: 'Stay' }).click();
  await expect(page).toHaveURL(AT + '/builds');
  await expect(field).toHaveValue('90');
  // a window that gets narrow, and wide again, keeps it too
  await page.setViewportSize({ width: 900, height: 900 });
  await expect(places(page)).toHaveCount(0);
  await expect(field).toHaveValue('90');
  await page.setViewportSize(DESK);
  await whole(page);
  await expect(field).toHaveValue('90');
  await place(page, 'stratim').click();
  await asks.getByRole('button', { name: 'Leave' }).click();
  await expect(h1(page)).toHaveText('stratim');
});

test('nothing is read twice, and the page does not wait for what the closed places tell', async ({ page }) => {
  const read: string[] = [];
  page.on('request', (r) => {
    const { pathname, search } = new URL(r.url());
    if (pathname.startsWith('/api/')) read.push(pathname + search);
  });
  for (const late of ['**/api/v2/repos/state*', '**/api/v2/bot-tokens*', '**/api/v2/queue', ORGS])
    await page.route(late, () => {});
  await page.goto(AT);
  await expect(page.getByTestId('review-rule')).toBeVisible();
  await expect(engine(page)).toBeVisible();
  await expect.poll(() => read.some((r) => r.includes('bot-tokens'))).toBe(true);
  expect(read.filter((r, i) => read.indexOf(r) !== i)).toEqual([]);
  expect(read).not.toContain('/api/v2/repos');
});

test('the rail marks the user on their own settings, and Settings on the others', async ({ page }) => {
  await page.goto('/settings/you/secrets');
  const me = page.locator('.rail .me a');
  await expect(me).toHaveAttribute('aria-current', 'page');
  await expect(rail(page)).not.toHaveAttribute('aria-current', 'page');
  const bg = () => me.evaluate((a) => getComputedStyle(a).backgroundColor);
  const marked = await bg();
  await place(page, 'Server').click();
  await expect(rail(page)).toHaveAttribute('aria-current', 'page');
  await expect(me).not.toHaveAttribute('aria-current', 'page');
  expect(await bg()).not.toBe(marked);
});

for (const wide of [true, false])
  for (const width of [960, 1024, 1200, 1440, 1920])
    test(`the list and the page have their room: ${width}, the rail ${wide ? 'wide' : 'narrow'}`, async ({ page }) => {
      await page.addInitScript((r) => localStorage.setItem('stratim.rail', r), wide ? 'wide' : 'narrow');
      await fixture(page, 'settings?mode=admin&trackers=mixed&repo=not_required');
      await fixture(page, 'crons?mode=many');
      await page.setViewportSize({ width, height: 900 });
      for (const at of [AT, AT + '/crons', AT + '/secrets', ORG, '/settings/you', '/settings/server/agents']) {
        await page.goto(at);
        await whole(page);
        await expect(place(page, 'Your settings')).toBeVisible();
        await expect(page.locator('.stg [aria-busy=true]')).toHaveCount(0);
        const got = await page.locator('.places').evaluate((root, finger) => {
          const list = root.querySelector('nav')!;
          const page = root.querySelector('.stg')!;
          const faults: string[] = [];
          for (const e of [list, page])
            if (e.scrollWidth > e.clientWidth) faults.push(e.className + ' scrolls sideways');
          window.scrollTo(0, 99);
          if (window.scrollY) faults.push('the window scrolls');
          for (const a of list.querySelectorAll('a, button')) {
            const { height, right } = a.getBoundingClientRect();
            if (right > list.getBoundingClientRect().right) faults.push('over the edge: ' + a.textContent);
            if (height > 46) faults.push('wraps: ' + a.textContent);
            if (finger && height < 43.9) faults.push(`${height} high: ${a.textContent}`);
          }
          return { faults, list: list.offsetWidth };
        }, width < 1180);
        expect(got, at).toEqual({ faults: [], list: width < 1360 ? 264 : 304 });
      }
    });

test('a row has its buttons, or a menu, by the room of the page and not of the window', async ({ page }) => {
  const renew = page.locator('.stg').getByRole('button', { name: /^Renew/ });
  const more = page.locator('.stg').getByRole('button', { name: /^More for/ });
  for (const [width, rail, buttons] of [
    [1440, 'wide', true],
    [1300, 'wide', false],
    [1300, 'narrow', true],
    [1190, 'narrow', false],
    [1024, 'narrow', false],
  ] as const) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/pulls');
    await page.evaluate((r) => localStorage.setItem('stratim.rail', r), rail);
    await page.goto('/settings/you/tokens');
    await expect(buttons ? renew : more, `${width}, ${rail}`).toHaveCount(3);
    await expect(buttons ? more : renew, `${width}, ${rail}`).toHaveCount(0);
  }
});

test('its words can be read in each theme', async ({ page }) => {
  await fixture(page, 'crons?mode=many');
  await fixture(page, 'settings?mode=admin&repo=not_required');
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto(AT);
    await whole(page);
    await expect(place(page, 'Your settings')).toContainText('ends soon');
    for (const of of [
      '.row b',
      '.row .bad',
      '.lab',
      '.secs .on',
      '.secs .on .own',
      '.secs .n',
      '.secs .bad',
      '.acts .row',
    ])
      expect(await contrast(places(page).locator(of).first()), `${theme} ${of}`).toBeGreaterThanOrEqual(4.5);
  }
});
