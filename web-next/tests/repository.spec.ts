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

// A repository as a whole in its settings: how it stands with its forge, whose
// access is used, its badge, and what is done to all of it.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';
import { places, sections } from './places';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const AT = `/r/${REPO}/settings/repository`;

const fixture = (page: Page, given: string) => page.request.post('/__fixture/repository?' + given);
const as = (page: Page, mode: string) => page.request.post('/__fixture/settings?mode=' + mode);
const row = (page: Page, name: string | RegExp) => page.getByRole('group', { name, exact: true });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const said = (page: Page) => page.getByTestId('repository').getByRole('status').last();
const nav = (page: Page) => sections(page).getByRole('link', { name: /^Repository/ });
const CHANGE = /\/api\/repos(\/\d+(\/(repair|chown|move))?)?(\?|$)/;

function changes(page: Page) {
  const sent: string[] = [];
  page.on('request', (r) => {
    if (CHANGE.test(r.url()) && r.method() !== 'GET') sent.push(`${r.method()} ${r.url().replace(/^.*\/api\//, '')}`);
  });
  return sent;
}
/** done: it comes through, but its answer does not. */
async function loseAnswers(page: Page, done: boolean) {
  await page.route(CHANGE, async (r) => {
    if (r.request().method() === 'GET') return r.fallback();
    if (done) await r.fetch();
    return r.abort();
  });
}
async function slowly(page: Page, ms = 600) {
  await page.route(CHANGE, async (r) => {
    if (r.request().method() !== 'GET') await new Promise((ok) => setTimeout(ok, ms));
    return r.fallback();
  });
}
async function open(page: Page, at = AT) {
  await page.goto(at);
  await expect(row(page, 'Badge')).toBeVisible();
}

/** What opens once this one is deleted. */
const NEXT = '/r/LaGrunge/stratim/settings';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('tells what works, what the server put right, and what is for a person', async ({ page }) => {
  await open(page);
  await expect(row(page, /^GitHub connected, last event \d+m ago$/)).toContainText('start pipelines');
  await expect(button(page, 'Connect again')).toHaveCount(0);
  await expect(nav(page)).toHaveText('Repository');
  await fixture(page, 'state=restored');
  await page.reload();
  await expect(row(page, 'Restored by the server 2h ago')).toContainText('The webhook was missing.');
  await expect(button(page, 'Connect again')).toHaveCount(0);
  for (const [state, title, why] of [
    ['not_found', 'Not connected to GitHub', 'less than a day ago'],
    ['no_access', 'GitHub does not let the server in', 'sign in here again'],
    ['unsettled', 'Somebody has to decide', 'is to settle it'],
  ] as const) {
    await fixture(page, 'state=' + state);
    await page.reload();
    await expect(row(page, title)).toContainText(why);
    await expect(button(page, 'Connect again')).toBeVisible();
    await expect(nav(page)).toContainText('needs you');
  }
  await fixture(page, 'state=unchecked');
  await page.reload();
  await expect(row(page, 'Not known whether GitHub is connected')).toContainText('does not check');
  await expect(button(page, 'Connect again')).toBeVisible();
  await expect(nav(page)).toHaveText('Repository');
});

test('is connected again, once for two presses', async ({ page }) => {
  await fixture(page, 'state=not_found');
  const sent = changes(page);
  await slowly(page);
  await open(page);
  await button(page, 'Connect again').dblclick();
  await expect(button(page, 'Connecting…')).toBeVisible();
  await expect(said(page)).toHaveText(`${REPO} is connected to GitHub again.`);
  await expect(row(page, /^GitHub connected/)).toBeVisible();
  await expect(nav(page)).toHaveText('Repository');
  expect(sent).toEqual(['POST repos/2/repair']);
});

test('why it was not connected is told in its place, and it can be tried again', async ({ page }) => {
  await fixture(page, 'state=no_access');
  await open(page);
  await button(page, 'Connect again').click();
  await expect(page.getByRole('alert')).toContainText('It was not connected. The forge refused the access of alice');
  await expect(button(page, 'Connect again')).toBeVisible();
  // no answer, and the server has not looked since
  await loseAnswers(page, false);
  await button(page, 'Connect again').click();
  await expect(page.getByRole('alert')).toContainText(
    'It is not known whether it was connected. The server cannot be reached',
  );
});

test('the login is handed over, and connects what the other could not', async ({ page }) => {
  await fixture(page, 'state=no_access');
  const sent = changes(page);
  await open(page);
  const whose = row(page, 'Whose login the server uses');
  await expect(whose).toContainText('as alice: that access does not work any more, as of 12m ago.');
  await button(page, 'Use my login').click();
  await expect(whose).toContainText('as you:');
  await expect(row(page, /^GitHub connected/)).toBeVisible();
  await expect(button(page, 'Use my login')).toHaveCount(0);
  expect(sent).toEqual(['POST repos/2/chown', 'POST repos/2/repair']);
  // the login is, but nothing more
  await fixture(page, 'state=no_access');
  await page.route(/\/repair$/, (r) => r.fulfill({ status: 409, contentType: 'text/plain', body: 'Not you either.' }));
  await page.reload();
  await button(page, 'Use my login').click();
  await expect(page.getByRole('alert')).toHaveText(
    'Your login is used now, but the repository was not connected with it. Not you either.',
  );
  await expect(whose).toContainText('as you:');
  await fixture(page, 'state=no_access&as=LaGrunge');
  await page.reload();
  await expect(page.getByRole('link', { name: 'Log out to sign in again' })).toHaveAttribute('href', '/logout');
  await fixture(page, 'as=');
  await page.reload();
  await expect(whose).toContainText('is not here any more');
});

test('an answer that is lost is found out', async ({ page }) => {
  await open(page);
  await loseAnswers(page, true);
  await button(page, 'Use my login').click();
  await expect(said(page)).toHaveText('The server works with GitHub as you now.');
  await button(page, 'Turn off…').click();
  await heardAgain(page);
  await button(page, 'Turn off').click();
  await expect(said(page)).toHaveText(`${REPO} is turned off: nothing starts from now on.`);
  await page.unroute(CHANGE);
  await loseAnswers(page, false);
  await button(page, 'Turn on').click();
  await expect(page.getByRole('alert')).toContainText('It was not turned on. No answer came, and nothing has changed.');
});

test('is turned off and on', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Turn off…').click();
  await expect(button(page, 'Cancel')).toBeFocused();
  await expect(page.getByRole('group', { name: `Turn off ${REPO}?` })).toContainText('its crons stop');
  await page.keyboard.press('Escape');
  await expect(button(page, 'Turn off…')).toBeFocused();
  expect(sent).toEqual([]);
  await button(page, 'Turn off…').click();
  await heardAgain(page);
  await button(page, 'Turn off').click();
  await expect(said(page)).toBeInViewport();
  await expect(row(page, 'Turned off')).toBeVisible();
  await expect(row(page, /^GitHub/)).toHaveCount(0);
  await expect(button(page, 'Turn off…')).toHaveCount(0);
  await expect(nav(page)).toContainText('turned off');
  await page.reload();
  await button(page, 'Turn on').click();
  await expect(said(page)).toContainText('is turned on');
  await expect(row(page, /^GitHub connected/)).toBeVisible();
  expect(sent).toEqual(['DELETE repos/2?remove=false', 'POST repos?forge_remote_id=1002']);
});

test('one that was made anew is connected first, then turned on', async ({ page }) => {
  await fixture(page, 'off=1');
  const sent = changes(page);
  const refuse = (r: import('@playwright/test').Route) =>
    r.fulfill({ status: 500, contentType: 'text/plain', body: 'Could not fetch repository from forge.' });
  await page.route(/\/api\/repos\?forge/, refuse);
  await open(page);
  await button(page, 'Turn on').click();
  await expect(page.getByRole('alert')).toContainText('It was not turned on. Could not fetch repository from forge.');
  await page.unroute(/\/api\/repos\?forge/, refuse);
  await button(page, 'Connect it and turn it on').click();
  await expect(said(page)).toContainText('is turned on');
  expect(sent.slice(1)).toEqual(['POST repos/2/repair', 'POST repos?forge_remote_id=1002']);
});

test('follows a rename, to its own new page', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Rename…').click();
  const input = page.getByLabel('Its name on GitHub now');
  await expect(input).toBeFocused();
  await input.fill('columnstore');
  await button(page, 'Move it there').click();
  await expect(page.getByRole('alert')).toContainText('as owner/name');
  await expect(input).toBeFocused();
  expect(sent).toEqual([]);
  await input.fill('mariadb-corporation/nowhere');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert').filter({ hasText: 'not moved' })).toContainText('does not show it to LaGrunge');
  await expect(input).toHaveValue('mariadb-corporation/nowhere');
  await input.fill('https://github.com/mariadb-corporation/columnstore');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/r/mariadb-corporation/columnstore/settings/repository');
  await expect(said(page)).toHaveText('It is mariadb-corporation/columnstore now. All that was here came with it.');
  await page.reload();
  await expect(row(page, 'Badge')).toContainText('/r/mariadb-corporation/columnstore)');
  await expect(said(page)).toHaveText('');
  await page.goto('/settings');
  await expect(page).toHaveURL('/r/mariadb-corporation/columnstore/settings/repository');
  await expect(places(page).getByRole('link', { name: 'columnstore', exact: true })).toBeVisible();
});

for (const { open: ask, yes, over } of [
  { open: 'Turn off…', yes: 'Turn off', over: 'Turned off' },
  { open: 'Delete…', yes: 'Delete for good', over: undefined },
])
  test(`${yes}: not before its pipelines are over, which it can cancel`, async ({ page }) => {
    await fixture(page, 'running=2');
    const sent = changes(page);
    await open(page);
    await button(page, ask).click();
    const asked = page.getByRole('group', { name: new RegExp(`^${yes.split(' ')[0]!}.*\\?$`) });
    await expect(asked).toContainText('2 pipelines have not finished');
    await expect(button(page, yes)).toHaveCount(0);
    await heardAgain(page);
    if (!over) {
      await page.getByLabel('Type its name to delete it').fill(REPO);
      await page.keyboard.press('Enter');
    }
    await button(page, 'Cancel them').click();
    await expect(asked).toContainText('1 canceled pipeline is still to stop on its agent');
    await expect(asked.getByRole('status')).toBeFocused();
    await expect(button(page, yes)).toHaveCount(0);
    expect(sent).toEqual([]);
    // read again by itself
    await button(page, yes).click({ timeout: 10_000 });
    if (over) await expect(row(page, over)).toBeVisible();
    else await expect(page).toHaveURL(NEXT);
  });

test('one of its pipelines that is not canceled is named, while it is there', async ({ page }) => {
  await fixture(page, 'running=1&created=1');
  await open(page);
  await button(page, 'Turn off…').click();
  await heardAgain(page);
  await button(page, 'Cancel them').click();
  const not = page.getByRole('alert').filter({ hasText: 'not canceled' });
  await expect(not).toHaveText(/^#\d+ was not canceled\. The pipeline is created: only a pending, running or blocked/);
  // others began since
  await fixture(page, 'running=2');
  await expect(not).toHaveCount(0);
  await expect(button(page, 'Cancel them')).toBeVisible();
});

test('one whose pipelines began meanwhile is refused in words, then tells of them', async ({ page }) => {
  await open(page);
  await button(page, 'Turn off…').click();
  await heardAgain(page);
  await expect(button(page, 'Turn off')).toBeVisible();
  await fixture(page, 'running=1');
  await button(page, 'Turn off').click();
  await expect(page.getByRole('alert').filter({ hasText: 'not turned off' })).toContainText('have not finished');
  await expect(button(page, 'Cancel it')).toBeVisible();
});

test('one that has its new name but no webhook is told so on its new page; another one is not followed', async ({
  page,
}) => {
  await fixture(page, 'hook=stuck');
  await open(page);
  await button(page, 'Rename…').click();
  const input = page.getByLabel('Its name on GitHub now');
  await input.fill('mariadb-corporation/other');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert').filter({ hasText: 'not moved' })).toContainText('is another repository');
  await expect(page).toHaveURL(AT);
  await input.fill('mariadb-corporation/columnstore');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/r/mariadb-corporation/columnstore/settings/repository');
  await expect(said(page)).toContainText('is called mariadb-corporation/columnstore here now, but it is not connected');
  await expect(row(page, 'Not connected to GitHub')).toBeVisible();
  await expect(button(page, 'Connect again')).toBeVisible();
});

test('a deletion that went halfway, or left the webhook, is told', async ({ page }) => {
  await fixture(page, 'logs=down');
  await open(page);
  const remove = async () => {
    await page.getByLabel('Type its name to delete it').fill(REPO);
    await button(page, 'Delete for good').click();
  };
  await button(page, 'Delete…').click();
  await heardAgain(page);
  await remove();
  await expect(page.getByRole('alert').filter({ hasText: 'not deleted' })).toHaveText(
    'It was not deleted. It is turned off, and deleted only in part: the store of the logs failed. Delete it once more.',
  );
  await expect(row(page, 'Turned off')).toBeVisible();
  await fixture(page, 'hook=stuck');
  await remove();
  await expect(page).toHaveURL(NEXT);
  await expect(page.getByText(`${REPO} is deleted. Its webhook could not be taken off the forge`)).toBeVisible();
});

test('is deleted by its name, with the numbers of what is lost', async ({ page }) => {
  const sent = changes(page);
  await page.request.post('/__fixture/settings?mode=admin&timeout=90');
  await open(page);
  await button(page, 'Delete…').click();
  const asks = page.getByRole('group', { name: `Delete ${REPO}?` });
  await expect(asks).toContainText(
    '1,482 pipelines with their logs and files; 34 secrets, 3 registries and 8 crons made here; 1 setting set here.',
  );
  await expect(asks).toContainText('The repository on GitHub stays.');
  await expect(button(page, 'Cancel')).toBeFocused();
  await heardAgain(page);
  await button(page, 'Delete for good').click();
  await expect(asks.getByRole('alert')).toContainText('That is not its name');
  const input = page.getByLabel('Type its name to delete it');
  await expect(input).toBeFocused();
  expect(sent).toEqual([]);
  await input.fill(REPO);
  await slowly(page);
  await button(page, 'Delete for good').dblclick();
  await expect(page).toHaveURL(NEXT);
  await expect(page.getByText(`${REPO} is deleted.`)).toBeVisible();
  await expect(places(page).locator('a.row:not(.org) > b')).toHaveText(['Your settings', 'Server', 'stratim']);
  expect(sent).toEqual(['DELETE repos/2?remove=true']);
  // told till another page is opened, by whatever link
  await expect(page.locator('.stg [aria-busy=true]')).toHaveCount(0);
  await expect(page.getByText(`${REPO} is deleted.`)).toBeVisible();
  await sections(page).getByRole('link', { name: 'Builds' }).click();
  await expect(page.getByText(`${REPO} is deleted.`)).toHaveCount(0);
  await page.goto(AT);
  await expect(page.getByText('Not found')).toBeVisible();
});

test('numbers that do not come hold nobody up', async ({ page }) => {
  await page.route(/\/contents$/, (r) =>
    r.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store does not answer' } } }),
  );
  await open(page);
  await button(page, 'Delete…').click();
  const asks = page.getByRole('group', { name: `Delete ${REPO}?` });
  await expect(asks.getByRole('alert').first()).toContainText('The store does not answer.');
  await page.unroute(/\/contents$/);
  await asks.getByRole('button', { name: 'Try again' }).click();
  await expect(asks).toContainText('1,482 pipelines');
});

test('one that fails after the page was left is told over the next', async ({ page }) => {
  await fixture(page, 'state=no_access');
  await slowly(page, 900);
  await open(page);
  await button(page, 'Connect again').click();
  await sections(page)
    .getByRole('link', { name: /^Secrets/ })
    .click();
  const over = page.locator('.over-page').getByRole('alert');
  await expect(over).toContainText(`${REPO} was not connected to GitHub. The forge refused`);
  await over.getByRole('link', { name: 'Open it' }).click();
  await expect(page).toHaveURL(AT);
  await expect(over).toHaveCount(0);
  // one that is done leads nobody away from where they went
  await button(page, 'Delete…').click();
  await page.getByLabel('Type its name to delete it').fill(REPO);
  await button(page, 'Delete for good').click();
  await page.locator('.rail').getByRole('link', { name: 'Stats' }).click();
  await expect(page).toHaveURL(/\/stats/);
  await page.waitForTimeout(1200);
  await expect(page).toHaveURL(/\/stats/);
  await expect(over).toHaveCount(0);
});

test('who may not do it reads why, and has no buttons', async ({ page }) => {
  await as(page, 'reader');
  await open(page);
  const ro = page.locator('.ro');
  await expect(ro).toContainText('told to who may push');
  await expect(page.getByRole('heading', { name: 'Dangerous' })).toHaveCount(0);
  await expect(row(page, 'Whose login the server uses')).toHaveCount(0);
  await expect(button(page, 'Copy the badge')).toBeVisible();
  await as(page, 'writer');
  await page.reload();
  await expect(ro).toContainText('Only admins of the repository connect it, move it, turn it off or delete it.');
  await expect(row(page, 'Whose login the server uses')).toContainText('as alice:');
  await expect(button(page, 'Use my login')).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Dangerous' })).toHaveCount(0);
  await as(page, 'asking');
  await fixture(page, 'state=not_found');
  await page.reload();
  await expect(ro).toContainText('not known yet');
  await expect(row(page, 'Not connected to GitHub')).toContainText('An admin of the repository can connect it again.');
  await expect(button(page, 'Connect again')).toHaveCount(0);
});

test('what cannot be read is tried again', async ({ page }) => {
  const down = /\/api\/v2\/repos\?repo=/;
  await page.route(down, (r) =>
    r.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store does not answer' } } }),
  );
  await page.goto(AT);
  const unread = page.getByRole('alert');
  await expect(unread).toContainText('The repository could not be read. The store does not answer.');
  await page.unroute(down);
  await unread.getByRole('button', { name: 'Try again' }).click();
  await expect(row(page, 'Badge')).toBeVisible();
});

test('the badge of a branch is copied as Markdown, an address or HTML', async ({ page, browserName }) => {
  await open(page);
  const badge = row(page, 'Badge');
  const text = badge.getByLabel('What to copy');
  const root = new URL(page.url()).origin;
  await expect(text).toHaveText(`[![Pipelines](${root}/api/badges/2/status.svg)](${root}/r/${REPO})`);
  await expect(badge).not.toContainText('signed in');
  await badge.getByLabel('Branch').fill('develop');
  await badge.getByRole('radio', { name: 'Address' }).click();
  await expect(text).toHaveText(`${root}/api/badges/2/status.svg?branch=develop`);
  await badge.getByText('Other events, a workflow or a step').click();
  await badge.getByLabel('Cron').check();
  await badge.getByLabel('Step of it').fill('test');
  await expect(badge).toContainText('name that too');
  await badge.getByLabel('Workflow', { exact: true }).fill('mtr');
  const address = `${root}/api/badges/2/status.svg?branch=develop&events=${encodeURIComponent('push,cron')}&workflow=mtr&step=test`;
  await expect(text).toHaveText(address);
  await expect(badge.getByRole('img')).toHaveAttribute('src', address.slice(root.length));
  if (browserName === 'chromium') await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await button(page, 'Copy the badge').click();
  await expect(button(page, 'Copy the badge')).toHaveText('Copied');
  if (browserName === 'chromium') expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(address);
  // the kind is kept
  await page.reload();
  await expect(badge.getByRole('radio', { name: 'Address' })).toBeChecked();
  await fixture(page, 'private=1');
  await page.request.post(
    '/__fixture/settings?mode=admin&own=' + JSON.stringify({ repo: { 2: { visibility: 'private' } } }),
  );
  await page.reload();
  await expect(badge).toContainText('Only who is signed in here');
});

for (const width of [360, 390])
  test(`on a phone of ${width} px all of it fits, and is for a finger`, async ({ page }) => {
    await fixture(page, 'state=no_access');
    await page.setViewportSize({ width, height: 800 });
    await open(page);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('Repository');
    await button(page, 'Delete…').click();
    await expect(page.getByLabel('Type its name to delete it')).toBeVisible();
    const { over, small } = await page.evaluate(() => {
      const all = [
        ...document.querySelectorAll<HTMLElement>('.stg :is(button, summary, input:not([type=checkbox]), a)'),
      ];
      return {
        over: document.documentElement.scrollWidth - window.innerWidth,
        small: all.filter((e) => e.offsetParent && e.getBoundingClientRect().height < 43.5).map((e) => e.outerHTML),
      };
    });
    expect(over).toBeLessThanOrEqual(0);
    expect(small).toEqual([]);
  });

for (const theme of ['graphite', 'linen'])
  test(`what is wrong can be read in ${theme}`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await fixture(page, 'state=no_access');
    await open(page);
    await button(page, 'Connect again').click();
    await expect(page.getByRole('alert')).toBeVisible();
    for (const css of ['.rep h3.bad', '.rep .er', '.rep small', '.rep .rw > p'])
      expect(await contrast(page.locator(css).first()), css).toBeGreaterThanOrEqual(4.5);
  });
