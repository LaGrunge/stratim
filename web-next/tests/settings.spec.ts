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

// The settings: whose to set, the frame of each level with its sections, and
// the rule of the review before a merge, which holds at once.
import { test, expect, type Page, type Route } from '@playwright/test';
import { contrast } from './contrast.ts';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const AT = `/r/${REPO}/settings`;
const ORG = '/o/mariadb-corporation/settings';
const PULLS = AT + '/pull-requests';
const DESK = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };

const fixture = (page: Page, given = 'mode=admin') => page.request.post('/__fixture/settings?' + given);
const rule = (page: Page) => page.getByTestId('review-rule');
const pick = (page: Page, name: string) => rule(page).getByRole('radio', { name, exact: true });
const sections = (page: Page) => page.getByRole('navigation', { name: 'Sections' });
const SETTINGS = '**/api/v2/repos/*/settings';
/** By the links of the page: what it has read is kept. */
const toAll = (page: Page) => page.getByRole('navigation', { name: 'Settings', exact: true }).getByRole('link').click();
const summary = (page: Page) => page.locator('.stg .sum');

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize(DESK);
});

test('a pick holds at once, is told in the summary, and is undone', async ({ page }) => {
  await page.goto(AT);
  await expect(summary(page)).toHaveText('Nothing is set here. Everything is inherited.');
  await expect(rule(page)).toContainText('The server’s default');
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now, for the open pull requests too.');
  await expect(summary(page)).toHaveText('1 setting differs from what is inherited: review is not required.');
  await expect(sections(page)).toContainText('1 set here');
  await rule(page).getByRole('button', { name: 'Undo' }).click();
  await expect(rule(page)).toContainText('The server’s default');
  await expect(pick(page, 'Required')).toBeChecked();
  // the button is gone: the keyboard goes on from the choice
  await expect(pick(page, 'Required')).toBeFocused();
  await page.reload();
  await expect(pick(page, 'Required')).toBeChecked();
});

test('a repository goes back to what its organization sets', async ({ page }) => {
  await fixture(page, 'org=not_required&repo=required');
  await page.goto(PULLS);
  await expect(rule(page)).toContainText('Set here, inherited is Not required');
  await rule(page).getByRole('button', { name: 'Reset to inherited' }).click();
  await expect(pick(page, 'Not required')).toBeChecked();
  await expect(rule(page)).toContainText('Holds now');
  await page.reload();
  await expect(rule(page)).toContainText('From mariadb-corporation');
  await rule(page).getByRole('link', { name: 'mariadb-corporation' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Settings of the organization');
  await expect(summary(page)).toContainText('1 setting is set here. It holds for every repository');
});

test('what an organization sets is inherited at once', async ({ page }) => {
  await page.goto(AT);
  await expect(pick(page, 'Required')).toBeChecked();
  await page.goto(ORG);
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now in every repository that sets nothing itself.');
  await page.getByRole('navigation', { name: 'Settings', exact: true }).getByRole('link').click();
  await page.getByRole('link', { name: new RegExp(REPO) }).click();
  await expect(rule(page)).toContainText('From mariadb-corporation');
});

test('of picks made faster than the server answers, the last one holds', async ({ page }) => {
  const sent: string[] = [];
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route('**/api/v2/repos/*/settings', async (route) => {
    if (route.request().method() === 'PATCH') {
      sent.push(route.request().postData()!);
      if (sent.length === 1) await held;
    }
    await route.continue();
  });
  await page.goto(AT);
  await pick(page, 'Not required').click();
  await pick(page, 'Required').click();
  await pick(page, 'Not required').click();
  await pick(page, 'Required').click();
  await expect(pick(page, 'Required')).toBeChecked();
  answer();
  await expect.poll(() => sent.length).toBe(2);
  await expect(rule(page)).toContainText('Holds now');
  await expect(pick(page, 'Required')).toBeChecked();
  expect(sent[1]).toContain('"required"');
  await rule(page).getByRole('button', { name: 'Undo' }).click();
  await expect(rule(page)).toContainText('The server’s default');
});

test('a refused change tells why, and what holds stays', async ({ page }) => {
  await page.goto(AT);
  await expect(pick(page, 'Required')).toBeChecked();
  await fixture(page, 'mode=refused');
  await pick(page, 'Not required').click();
  await expect(rule(page).getByRole('alert')).toContainText('It was not changed. Only an admin changes the settings.');
  await expect(pick(page, 'Required')).toBeChecked();
  await fixture(page);
  await rule(page).getByRole('button', { name: 'Try again' }).click();
  await expect(rule(page)).toContainText('Holds now');
  await expect(pick(page, 'Not required')).toBeChecked();
});

test('a change whose answer was lost holds, and is told so', async ({ page }) => {
  await page.goto(AT);
  await page.route(SETTINGS, async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue();
    await route.fetch();
    await route.abort();
  });
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now');
  await expect(pick(page, 'Not required')).toBeChecked();
});

test('a change whose answer was lost is looked up anew, not in a read from before it', async ({ page }) => {
  await page.goto(AT);
  await expect(pick(page, 'Required')).toBeChecked();
  await toAll(page);
  await page.getByRole('region', { name: 'Organizations' }).getByRole('link', { name: 'mariadb-corporation' }).click();
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now');
  await toAll(page);
  let reads = 0;
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route(SETTINGS, async (route) => {
    if (route.request().method() === 'PATCH') {
      await route.fetch();
      return route.abort();
    }
    if (reads++) return route.continue();
    const was = await route.fetch();
    await held;
    await route.fulfill({ response: was }).catch(() => {});
  });
  await page.getByRole('link', { name: new RegExp(REPO) }).click();
  await expect.poll(() => reads).toBe(1);
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now');
  answer();
  await expect(sections(page)).toContainText('1 set here');
});

test('what became of a change is not known until the settings are read again', async ({ page }) => {
  await page.goto(AT);
  await expect(pick(page, 'Required')).toBeChecked();
  await page.route(SETTINGS, (route) => route.abort());
  await pick(page, 'Not required').click();
  await expect(rule(page).getByRole('alert')).toContainText(
    'It is not known whether it was changed. The server cannot be reached.',
  );
  await page.unroute(SETTINGS);
  await rule(page).getByRole('button', { name: 'Try again' }).click();
  await expect(rule(page)).toContainText('Holds now');
  await expect(pick(page, 'Not required')).toBeFocused();
});

test('of two picks the second is refused: the first holds, and is undone', async ({ page }) => {
  await page.goto(AT);
  let n = 0;
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route(SETTINGS, async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue();
    n++;
    if (n === 1) await held;
    if (n === 2) return route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'try later' } } });
    await route.continue();
  });
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Saving…');
  await pick(page, 'Required').click();
  answer();
  await expect(rule(page).getByRole('alert')).toContainText(
    'The last change was not taken, the one before it holds. Try later.',
  );
  await expect(pick(page, 'Not required')).toBeChecked();
  await rule(page).getByRole('button', { name: 'Undo' }).click();
  await expect(rule(page)).toContainText('The server’s default');
});

for (const width of [390, 1440])
  test(`a repository that cannot be read is told, and its crons are there: ${width}`, async ({ page }) => {
    await page.request.post('/__fixture/crons?mode=many');
    await page.setViewportSize({ width, height: 844 });
    const down = (route: Route) =>
      route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store does not answer' } } });
    const REPOS = /\/api\/v2\/repos(\/state)?(\?|$)/;
    await page.route(REPOS, down);
    for (const at of [PULLS, AT, AT + '/crons']) {
      await page.goto(at);
      // the crons of a phone are a page with nothing of the settings on it
      const told = width > 700 || !at.endsWith('/crons');
      if (told) await expect(page.getByRole('alert')).toContainText('The settings could not be read.');
      else await expect(page.getByRole('radio', { name: 'Broken 3' })).toBeVisible();
      await expect(page.getByRole('alert')).toHaveCount(told ? 1 : 0);
      await expect(page.locator('.stg [aria-busy=true]')).toHaveCount(0);
      if (width > 700 || at === AT) await expect(sections(page).getByRole('link', { name: 'Crons' })).toBeVisible();
    }
    await expect(page.getByRole('radio', { name: 'Broken 3' })).toBeVisible();
    await page.goto(PULLS);
    await expect(page.getByRole('alert')).toBeVisible();
    await page.unroute(REPOS);
    await page.getByRole('button', { name: 'Try again' }).click();
    await expect(rule(page)).toBeVisible();
  });

test('undo brings back what the repository had set itself', async ({ page }) => {
  await fixture(page, 'org=not_required&repo=required');
  await page.goto(AT);
  await rule(page).getByRole('button', { name: 'Reset to inherited' }).click();
  await expect(pick(page, 'Not required')).toBeChecked();
  await rule(page).getByRole('button', { name: 'Undo' }).click();
  await expect(rule(page)).toContainText('Set here, inherited is Not required');
  await page.reload();
  await expect(rule(page)).toContainText('Set here, inherited is Not required');
  await expect(pick(page, 'Required')).toBeChecked();
});

test('who lost the right meanwhile is told, and offered nothing that would fail', async ({ page }) => {
  await page.goto(AT);
  await expect(pick(page, 'Required')).toBeChecked();
  await fixture(page, 'mode=reader');
  await page.route(SETTINGS, (route) =>
    route.request().method() === 'PATCH'
      ? route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'only an admin changes them' } } })
      : route.continue(),
  );
  await pick(page, 'Not required').click();
  await expect(rule(page).getByRole('alert')).toContainText('It was not changed. Only an admin changes them.');
  await expect(page.getByText('You can read these.')).toBeVisible();
  await expect(rule(page).getByRole('button')).toHaveCount(0);
});

test('a change is known at the other levels and in Pull requests at once', async ({ page }) => {
  let pulls = 0;
  page.on('request', (r) => void (/\/api\/v2\/pulls\?/.test(r.url()) && pulls++));
  const toPulls = () =>
    page
      .getByRole('link', { name: /^Pull requests/ })
      .first()
      .click();
  await page.goto(AT);
  await expect(rule(page)).toContainText('The server’s default');
  await toPulls();
  await expect(page.locator('.pulls .it').first()).toBeVisible();
  await toAll(page);
  await page.getByRole('region', { name: 'Organizations' }).getByRole('link', { name: 'mariadb-corporation' }).click();
  const before = pulls;
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now');
  await toAll(page);
  await page.getByRole('link', { name: new RegExp(REPO) }).click();
  await expect(rule(page)).toContainText('From mariadb-corporation');
  await toPulls();
  await expect.poll(() => pulls).toBeGreaterThan(before);
});

test('a read that began before the change does not bring back what was', async ({ page }) => {
  await page.goto(AT);
  await expect(pick(page, 'Required')).toBeChecked();
  await toAll(page);
  // a change there has it read again here
  await page.getByRole('region', { name: 'Organizations' }).getByRole('link', { name: 'mariadb-corporation' }).click();
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now');
  await toAll(page);
  let answer = () => {};
  let late = false;
  const held = new Promise<void>((done) => (answer = done));
  await page.route(SETTINGS, async (route) => {
    if (route.request().method() === 'PATCH' || late) return route.continue();
    late = true;
    const was = await route.fetch();
    await held;
    await route.fulfill({ response: was }).catch(() => {});
  });
  await page.getByRole('link', { name: new RegExp(REPO) }).click();
  await expect.poll(() => late).toBe(true);
  await pick(page, 'Not required').click();
  await expect(rule(page)).toContainText('Holds now');
  answer();
  await page.waitForTimeout(300);
  await expect(sections(page)).toContainText('1 set here');
});

test('an organization one is not in is named, and is no link', async ({ page }) => {
  await fixture(page, 'org=not_required');
  await page.route('**/api/v2/orgs', (route) => route.fulfill({ json: { items: [] } }));
  await page.goto(AT);
  await expect(rule(page)).toContainText('From mariadb-corporation');
  await expect(rule(page).getByRole('link')).toHaveCount(0);
});

test('settings that are told not to be there are not found', async ({ page }) => {
  await page.route(SETTINGS, (route) => route.fulfill({ status: 404, json: { error: { code: 'not_found' } } }));
  await page.goto(AT);
  await expect(page.getByText('Not found')).toBeVisible();
});

test('who may push has the crons, and is not told that they only read', async ({ page }) => {
  await page.request.post('/__fixture/crons?mode=many');
  await fixture(page, 'mode=reader');
  await page.request.post('/__fixture/rights?mode=push');
  await page.goto(AT + '/crons');
  await expect(page.getByTestId('new-cron')).toBeVisible();
  await expect(page.getByText('You can read these.')).toHaveCount(0);
});

test('the page of the server is for its admins, once it is known who asks', async ({ page }) => {
  const WHO = '**/api/v2/whoami';
  await page.route(WHO, (route) =>
    route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store does not answer' } } }),
  );
  await page.goto('/settings/server');
  await expect(page.getByRole('alert')).toContainText('Who you are could not be read.', { timeout: 20_000 });
  await expect(page.getByRole('link', { name: 'Queue' })).toHaveCount(0);
  await page.unroute(WHO);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('link', { name: 'Queue' })).toBeVisible();
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await fixture(page, 'mode=reader');
  await page.route(WHO, async (route) => {
    await held;
    await route.continue();
  });
  await page.goto('/settings/server');
  await expect(page.locator('main [aria-busy=true]')).toHaveCount(1);
  await expect(page.getByRole('link', { name: 'Queue' })).toHaveCount(0);
  answer();
  await expect(page.getByText('Not found')).toBeVisible();
});

test('agents of an organization are listed where the server lets it have them', async ({ page }) => {
  const agents = page.locator('.stg').getByRole('link', { name: 'Agents' });
  for (const at of [ORG, '/settings/you']) {
    await fixture(page);
    await page.goto(at);
    await expect(agents, at).toBeVisible();
    await fixture(page, 'agents=0');
    const schema = page.waitForResponse('**/api/v2/settings/schema');
    await page.goto(at);
    await schema;
    await expect(page.getByRole('link', { name: 'Registries' }), at).toBeVisible();
    await expect(agents, at).toHaveCount(0);
  }
  await page.goto('/settings/server');
  await expect(agents).toBeVisible();
});

test('a repository turned off is told, and to log out forgets what the tab kept', async ({ page }) => {
  await page.route(/\/api\/v2\/repos\?/, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    json.items[0].active = false;
    await route.fulfill({ response, json });
  });
  await page.goto('/pulls');
  await expect(page.locator('.pulls .it').first()).toBeVisible();
  await toAll(page);
  await expect(page.getByRole('region', { name: 'Repositories' })).toContainText('turned off');
  const kept = () =>
    page.evaluate(() => Object.keys(sessionStorage).filter((k) => k.startsWith('stratim.snap.')).length);
  expect(await kept()).toBeGreaterThan(0);
  await page.route('**/logout', (route) => route.fulfill({ contentType: 'text/html', body: 'bye' }));
  await page.getByRole('link', { name: 'Log out' }).click();
  await expect(page.getByText('bye')).toBeVisible();
  expect(await kept()).toBe(0);
});

test('who may not change them sees the values, and who may', async ({ page }) => {
  await fixture(page, 'mode=reader&repo=not_required');
  await page.goto(AT);
  await expect(page.getByText('You can read these. Only admins of the repository change them.')).toBeVisible();
  await expect(rule(page).locator('.val')).toHaveText('Not required');
  await expect(rule(page)).toContainText('Set by the repository, inherited is Required');
  await expect(rule(page).getByRole('radio')).toHaveCount(0);
  await expect(rule(page).getByRole('button')).toHaveCount(0);
  // the old UI lets them in nowhere
  await expect(page.getByText('Still in the old UI')).toBeHidden();
  await page.goto('/settings');
  await expect(page.getByRole('region', { name: 'Organizations' })).toContainText('mariadb-corporation');
  await expect(page.getByRole('region', { name: 'Server' })).toHaveCount(0);
  await page.goto('/settings/server');
  await expect(page.getByText('Not found')).toBeVisible();
});

test('rights not known yet are asked for, and then the settings can be changed', async ({ page }) => {
  await fixture(page, 'mode=asking&repo=not_required&timeout=240');
  await page.goto(AT);
  await expect(page.getByText('Your rights here are not known yet')).toBeVisible();
  await expect(rule(page).locator('.val')).toHaveText('Not required');
  await expect(pick(page, 'Not required')).toBeChecked({ timeout: 15_000 });
  await expect(page.getByText('Your rights here')).toHaveCount(0);
  await expect(summary(page)).toHaveText(
    '2 settings differ from what is inherited: review is not required, and 1 more.',
  );
});

test('settings that cannot be read are told, and asked for again', async ({ page }) => {
  await fixture(page, 'mode=down');
  await page.goto(AT);
  await expect(page.getByRole('alert')).toContainText('The settings could not be read. The store does not answer.', {
    timeout: 20_000,
  });
  await fixture(page);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(rule(page)).toBeVisible();
});

test('what is not there is not found', async ({ page }) => {
  for (const at of [
    AT + '/nothing',
    '/r/acme/secret/settings',
    '/o/acme/settings',
    '/o/acme/settings/x',
    '/settings/x',
  ]) {
    await page.goto(at);
    await expect(page.getByText('Not found'), at).toBeVisible();
  }
});

test('the page of all settings leads to each level', async ({ page }) => {
  await page.request.post('/__fixture/crons?mode=many');
  await page.goto('/');
  await page.getByRole('navigation', { name: 'Settings', exact: true }).getByRole('link').click();
  await expect(page).toHaveURL('/settings');
  await expect(page.getByRole('region', { name: 'Repositories' }).getByRole('link')).toHaveCount(3);
  const mine = page.getByRole('region', { name: 'You' });
  await expect(mine.getByRole('link', { name: 'Log out' })).toHaveAttribute('href', '/logout');
  await mine.getByRole('link', { name: 'Tokens' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Your settings');
  await expect(page.getByRole('link', { name: 'Your own token' })).toHaveAttribute('href', '/legacy/user/cli-and-api');
  await page.goBack();
  await page.getByRole('region', { name: 'Server' }).getByRole('link').click();
  await expect(page.getByRole('link', { name: 'Queue' })).toHaveAttribute('href', '/legacy/admin/queue');
  await expect(page.locator('.rail a.on')).toHaveText('Settings');
});

test('the sections of a repository, those of the old UI too', async ({ page }) => {
  await page.request.post('/__fixture/crons?mode=many');
  await page.goto(AT);
  await expect(sections(page).getByRole('link', { name: 'Secrets' })).toHaveAttribute(
    'href',
    '/legacy/repos/2/settings/secrets',
  );
  const crons = sections(page).getByRole('link', { name: 'Crons' });
  await expect(crons).toContainText('3 broken');
  await crons.click();
  await expect(page.getByRole('radio', { name: 'Broken 3' })).toBeVisible();
  await expect(crons).toHaveAttribute('aria-current', 'page');
  await sections(page).getByRole('link', { name: 'Pull requests' }).click();
  await expect(rule(page)).toBeVisible();
});

test('the pages of a repository lead to its settings', async ({ page }) => {
  await page.goto(`/r/${REPO}/run`);
  await page.getByRole('link', { name: `Settings of ${REPO}` }).click();
  await expect(rule(page)).toBeVisible();
  await page.goto('/main');
  await page
    .getByRole('link', { name: `Settings of ${REPO}` })
    .first()
    .click();
  await expect(rule(page)).toBeVisible();
  await page.goto(AT + '/crons/new');
  await page.locator('.crumbs').getByRole('link', { name: 'Settings' }).click();
  await expect(rule(page)).toBeVisible();
});

test('on a phone the sections are a page, and each opens as one', async ({ page }) => {
  await page.setViewportSize(PHONE);
  await page.goto('/');
  await page.getByRole('navigation', { name: 'Screens' }).getByRole('button', { name: 'More' }).click();
  await page.getByRole('dialog').getByRole('link', { name: 'Settings' }).click();
  await page.getByRole('link', { name: new RegExp(REPO) }).click();
  await expect(sections(page)).toBeVisible();
  await expect(rule(page)).toHaveCount(0);
  await sections(page).getByRole('link', { name: 'Pull requests' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Pull requests');
  await expect(sections(page)).toHaveCount(0);
  await pick(page, 'Not required').click();
  await page.locator('.stg .up').getByRole('link', { name: 'Settings' }).click();
  await expect(sections(page)).toContainText('1 set here');
  await expect(page.getByRole('button', { name: 'More' })).toHaveClass('on');
});

for (const width of [360, 390, 1440])
  test(`the choice stays under the finger, whichever is picked: ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto(PULLS);
    const y = async () => (await pick(page, 'Required').boundingBox())!.y;
    await expect(pick(page, 'Required')).toBeChecked();
    const was = await y();
    await pick(page, 'Not required').click();
    await expect(rule(page)).toContainText('Holds now');
    expect(await y()).toBe(was);
  });

for (const width of [320, 360, 390, 768, 1180, 1360])
  test(`nothing goes over the edge, a finger has its room: ${width}`, async ({ page }) => {
    await fixture(page, 'repo=not_required');
    await page.setViewportSize({ width, height: 844 });
    for (const at of ['/settings', '/settings/you', '/settings/server', AT, PULLS, AT + '/crons', ORG]) {
      await page.goto(at);
      await expect(page.locator('.stg :is(a, button)').nth(1)).toBeVisible();
      await expect(page.locator('.stg [aria-busy=true]')).toHaveCount(0);
      const faults = await page.locator('.stg').evaluate((root, narrow) => {
        const out = root.scrollWidth > root.clientWidth ? ['the page scrolls sideways'] : [];
        for (const e of root.querySelectorAll('a, button')) {
          const { height, right } = e.getBoundingClientRect();
          if (right > innerWidth) out.push('over the edge: ' + e.textContent);
          if (narrow && height < 44 && !e.closest('.crumbs, .crons') && !e.matches('.lnk'))
            out.push(`${height} high: ${e.textContent}`);
        }
        return out;
      }, width < 1180);
      expect(faults, at).toEqual([]);
    }
  });

test('the words can be read in each theme', async ({ page }) => {
  await fixture(page, 'repo=not_required');
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto(AT);
    await expect(rule(page)).toBeVisible();
    for (const of of ['.sn .on', '.sn .own', '.sn p', '.hh p', '.one p', '.foot .here', '.foot .btn'])
      expect(await contrast(page.locator('.stg ' + of).first()), `${theme} ${of}`).toBeGreaterThanOrEqual(4.5);
  }
});
