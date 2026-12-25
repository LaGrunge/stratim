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

// The tokens of the user in their settings: those of bots and agents, and
// their own.
import { test, expect, type ConsoleMessage, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const AT = '/settings/you/tokens';
const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const OWN = 'fixture-own-token';
/** of a bot token just made */
const VALUE = /stb_\w+_fixture-value-\d+/;

const fixture = (page: Page, given: string) => page.request.post('/__fixture/tokens?' + given);
const card = (page: Page) => page.getByTestId('tokens');
const row = (page: Page, id: number) => card(page).locator(`[data-id="${id}"]`);
const form = (page: Page) => page.getByRole('form', { name: 'Make a token' });
const button = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: true });
const made = (page: Page) => page.getByRole('region', { name: /^The value of/ });
const own = (page: Page) => page.locator('.own-token');

/** Copies the value that is shown, and is done with it. */
async function take(page: Page) {
  await made(page).getByRole('button', { name: 'Copy the token' }).click();
  await expect(made(page)).toContainText('It is copied.');
  await made(page).getByRole('button', { name: 'Done' }).click();
  await expect(made(page)).toHaveCount(0);
}
/** The changes wait until they are let go on. */
async function hold(page: Page) {
  let go = () => {};
  const held = new Promise<void>((ok) => (go = ok));
  await page.route(/\/api\/v2\/bot-tokens/, async (r) => {
    if (r.request().method() !== 'GET') await held;
    await r.fallback();
  });
  return () => go();
}
const leave = (page: Page) =>
  page
    .getByRole('navigation', { name: 'Sections' })
    .getByRole('link', { name: /^Secrets/ })
    .click();

/** What the page asks to have changed. */
function changes(page: Page) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (/^\/api\/(v2\/bot-tokens|user\/token)/.test(pathname) && r.method() !== 'GET')
      sent.push({ method: r.method(), path: pathname, body: r.postDataJSON() });
  });
  return sent;
}
/** All the browser keeps or tells of the page, but for what it shows. */
function traces(page: Page) {
  const told: string[] = [];
  page.on('console', (m: ConsoleMessage) => told.push(m.text()));
  page.on('request', (r) => told.push(r.url(), r.headers().referer ?? ''));
  page.on('framenavigated', (f) => told.push(f.url()));
  return async () =>
    [
      ...told,
      page.url(),
      await page.evaluate(() =>
        JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state, document.cookie]),
      ),
    ].join('\n');
}
async function open(page: Page, at = AT) {
  await page.goto(at);
  await card(page).waitFor();
}
/** The next change is done, and its answer is lost. */
const lose = (page: Page) =>
  page.route(/\/api\/v2\/bot-tokens/, async (r) => {
    if (r.request().method() === 'GET') return r.fallback();
    await r.fetch();
    await r.abort();
    await page.unroute(/\/api\/v2\/bot-tokens/);
  });

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('tells what each may do, where, till when and when it was used', async ({ page }) => {
  await open(page);
  const list = card(page).getByRole('list', { name: 'Tokens', exact: true }).locator('> li');
  await expect(list).toHaveCount(3);
  await expect(row(page, 5)).toContainText('read, restart');
  await expect(row(page, 5)).toContainText(REPO);
  await expect(row(page, 5)).toContainText('used 4m ago');
  await expect(row(page, 5)).toContainText('ends in 3 days');
  await expect(row(page, 3)).toContainText('never used');
  const nav = page.getByRole('navigation', { name: 'Sections' });
  await expect(nav.getByRole('link', { name: /^Tokens/ })).toContainText('1 ends soon');
  await button(page, 'Show 2 that ended or were revoked').click();
  await expect(row(page, 2)).toContainText('all your repositories');
  await expect(row(page, 2)).toContainText('ended');
  await expect(row(page, 1)).toContainText('revoked');
  await expect(row(page, 1).getByRole('button')).toHaveText(['Calls']);
  await page.goto(AT + '#1');
  await expect(row(page, 1)).toBeInViewport();
  await page.goto('/settings');
  await expect(page.getByRole('region', { name: 'You' })).toContainText('1 token ends soon');
});

test('is made with what is picked, shown once, and nowhere kept', async ({ page }) => {
  const sent = changes(page);
  const kept = traces(page);
  await open(page);
  await page.getByRole('link', { name: 'Make a token' }).click();
  await expect(page.getByLabel('Name', { exact: true })).toBeFocused();
  await button(page, 'Make it').click();
  await expect(form(page)).toContainText('It needs a name');
  await expect(form(page)).toContainText('has to name its repositories');
  await page.getByLabel('Name', { exact: true }).fill(' my agent ');
  await page.getByLabel('settings', { exact: true }).check();
  await page.getByLabel('read', { exact: true }).uncheck();
  await expect(page.getByLabel('settings', { exact: true })).not.toBeChecked();
  await page.getByLabel('settings', { exact: true }).check();
  await expect(page.getByLabel('read', { exact: true })).toBeChecked();
  await button(page, 'Add one').click();
  await button(page, REPO).click();
  await button(page, 'Done').click();
  await page.getByLabel('90 days').check();
  await button(page, 'Make it').click();
  await expect(made(page)).toContainText('my agent is made');
  await expect(made(page).getByRole('button', { name: 'Copy the token' })).toBeFocused();
  const value = VALUE.exec((await made(page).textContent())!)![0];
  // it is not in the example, that goes into the history of a shell
  await expect(made(page).locator('pre').nth(1)).toContainText('$STRATIM_BOT_TOKEN');
  expect(sent).toEqual([
    {
      method: 'POST',
      path: '/api/v2/bot-tokens',
      body: { name: 'my agent', scopes: ['read', 'settings'], repo_ids: [2], expires_in_days: 90 },
    },
  ]);
  await expect(page).toHaveURL(AT);
  // leaving without it is asked about
  await page
    .getByRole('navigation', { name: 'Sections' })
    .getByRole('link', { name: /^Secrets/ })
    .click();
  const asks = page.getByRole('group', { name: 'Leave without the token?' });
  await asks.getByRole('button', { name: 'Stay' }).click();
  await expect(made(page)).toContainText(value);
  await take(page);
  await expect(row(page, 6)).toContainText('my agent');
  expect(await page.content()).not.toContain(value);
  expect(await kept()).not.toContain(value);
  await page.goBack();
  await page.goForward();
  expect(await page.content()).not.toContain(value);
});

test('is renewed: the new one is shown, the old one works on for a day', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Renew claude-review').click();
  const asks = page.getByRole('group', { name: 'Renew claude-review?' });
  await expect(asks).toContainText('nothing stops meanwhile');
  await expect(asks.getByLabel('30 days')).toBeChecked();
  await asks.getByRole('button', { name: 'Renew' }).dblclick();
  await expect(made(page)).toContainText('claude-review is renewed');
  await expect(row(page, 5)).toContainText('renewed, ends in');
  await expect(row(page, 5).getByRole('button', { name: /^Renew/ })).toHaveCount(0);
  await expect(row(page, 6)).toContainText('read, restart');
  expect(sent).toEqual([{ method: 'POST', path: '/api/v2/bot-tokens/5/renew', body: { expires_in_days: 30 } }]);
  // a value that is shown is not taken by the next
  await expect(button(page, 'Renew birdwatcher')).toHaveAttribute('aria-disabled', 'true');
  await take(page);
  await expect(button(page, 'Renew birdwatcher')).toHaveAttribute('aria-disabled', 'false');
  // the renewed one does not end soon, nor does the old one matter any more
  await expect(page.getByRole('navigation', { name: 'Sections' })).not.toContainText('soon');
});

test('one that ended may be renewed; one for all repositories is not, by an admin of the server', async ({ page }) => {
  await open(page);
  await button(page, 'Show 2 that ended or were revoked').click();
  await button(page, 'Renew old-robot').click();
  await page.getByRole('group', { name: 'Renew old-robot?' }).getByRole('button', { name: 'Renew' }).click();
  await expect(card(page).getByRole('alert')).toContainText('has to name its repos');
  await page.request.post('/__fixture/settings?mode=repo-admin');
  await page.getByRole('group', { name: 'Renew old-robot?' }).getByRole('button', { name: 'Renew' }).click();
  await expect(made(page)).toContainText('old-robot is renewed');
});

test('is revoked after a question', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Revoke birdwatcher').click();
  const asks = page.getByRole('group', { name: 'Revoke birdwatcher?' });
  await expect(asks).toContainText('What uses it stops at once: it was used 3h ago.');
  await expect(asks.getByRole('button', { name: 'Keep' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(asks).toHaveCount(0);
  expect(sent).toEqual([]);
  await button(page, 'Revoke birdwatcher').click();
  await asks.getByRole('button', { name: 'Revoke' }).click();
  await expect(card(page).getByRole('status')).toHaveText('birdwatcher is revoked.');
  await expect(row(page, 4)).toHaveCount(0);
  expect(sent).toEqual([{ method: 'DELETE', path: '/api/v2/bot-tokens/4', body: null }]);
});

test('one whose value was lost on the way is told of', async ({ page }) => {
  const sent = changes(page);
  await open(page, AT);
  await button(page, 'Renew claude-review').click();
  await lose(page);
  await page.getByRole('group', { name: 'Renew claude-review?' }).getByRole('button', { name: 'Renew' }).click();
  await expect(page.locator('p[role=alert]')).toHaveText(
    'claude-review: The new token, stb_xxx6…, was made, but its value did not come. Renew it to get one that does.',
  );
  await expect(row(page, 6)).toBeVisible();
  expect(sent).toHaveLength(1);
  await button(page, 'Renew claude-review').click();
  await page.getByRole('group', { name: 'Renew claude-review?' }).getByRole('button', { name: 'Renew' }).click();
  await expect(made(page)).toContainText('claude-review is renewed');
  expect(sent.map((x) => x.path)).toEqual(['/api/v2/bot-tokens/5/renew', '/api/v2/bot-tokens/6/renew']);
});

test('the page is held while one is renewed, and nothing else is begun', async ({ page }) => {
  await open(page);
  const go = await hold(page);
  await button(page, 'Renew claude-review').click();
  await page.getByRole('group', { name: 'Renew claude-review?' }).getByRole('button', { name: 'Renew' }).click();
  await leave(page);
  const asks = page.getByRole('group', { name: 'Leave without the new token?' });
  await expect(asks).toContainText('would be lost');
  await expect(page).toHaveURL(AT);
  await expect(page.getByRole('link', { name: 'Make a token' })).toHaveAttribute('aria-disabled', 'true');
  await asks.getByRole('button', { name: 'Stay' }).click();
  // the address of a row leaves nothing
  await row(page, 4).getByRole('link', { name: 'birdwatcher' }).click();
  await expect(page).toHaveURL(AT + '#4');
  await expect(asks).toHaveCount(0);
  go();
  await expect(made(page)).toContainText(VALUE);
  await take(page);
  await leave(page);
  await expect(page).toHaveURL('/settings/you/secrets');
});

test('one that was made after a list that could not be read is not taken for an old one', async ({ page }) => {
  await fixture(page, 'mode=down');
  await page.goto(AT + '?new');
  await page.getByLabel('Name', { exact: true }).fill('birdwatcher');
  await button(page, 'Add one').click();
  await button(page, REPO).click();
  await page.route(/\/api\/v2\/bot-tokens$/, async (r) => {
    if (r.request().method() === 'GET') return r.fallback();
    await fixture(page, 'mode=few');
    await r.abort();
  });
  await button(page, 'Make it').click();
  await expect(form(page).getByRole('alert')).toContainText('It is not known whether it was made');
  await expect(form(page)).not.toContainText(/revoke|renew/i);
});

test('the first thing that is wrong has the focus', async ({ page }) => {
  await page.goto(AT + '?new');
  await button(page, 'Make it').click();
  await expect(page.getByLabel('Name', { exact: true })).toBeFocused();
  await expect(form(page).getByRole('alert')).toHaveCount(2);
  await page.getByLabel('Name', { exact: true }).fill('a');
  await page.getByLabel('read', { exact: true }).uncheck();
  await button(page, 'Make it').click();
  await expect(page.getByLabel('read', { exact: true })).toBeFocused();
  await page.keyboard.press('Space');
  await button(page, 'Make it').click();
  await expect(button(page, 'Add one')).toBeFocused();
  await expect(form(page).getByRole('alert')).toContainText('has to name its repositories');
});

test('a value that could not be copied is not let go of without a word', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', { value: undefined });
    document.execCommand = () => false;
  });
  await open(page);
  await button(page, 'Renew claude-review').click();
  await page.getByRole('group', { name: 'Renew claude-review?' }).getByRole('button', { name: 'Renew' }).click();
  await made(page).getByRole('button', { name: 'Copy the token' }).click();
  await expect(made(page).getByRole('alert')).toContainText('It could not be copied');
  const asks = made(page).getByRole('group', { name: 'Do you have the token?' });
  await button(page, 'Done').click();
  await asks.getByRole('button', { name: 'Back' }).click();
  await expect(button(page, 'Done')).toBeFocused();
  await expect(made(page)).toContainText(VALUE);
  await button(page, 'Done').click();
  await asks.getByRole('button', { name: 'I have it' }).click();
  await expect(made(page)).toHaveCount(0);
});

test('the form tells that who asks could not be read', async ({ page }) => {
  await page.route('**/api/v2/whoami', (r) => r.fulfill({ status: 503, json: { error: { code: 'unavailable' } } }));
  await page.goto(AT + '?new');
  await expect(page.getByRole('alert')).toContainText('Who you are could not be read.');
  await page.unroute('**/api/v2/whoami');
  await button(page, 'Try again').click();
  await expect(form(page)).toBeVisible();
});

test('its calls are told, the older ones when asked', async ({ page }) => {
  await open(page);
  await button(page, 'Calls claude-review').click();
  const calls = page.getByRole('group', { name: 'Calls of claude-review' });
  await expect(calls.getByRole('listitem')).toHaveCount(10);
  await expect(calls.getByRole('listitem').nth(3)).toContainText('403');
  await expect(calls.getByRole('listitem').nth(3)).toContainText('the repo is not one of the token');
  await calls.getByRole('button', { name: 'Show older ones' }).click();
  await calls.getByRole('button', { name: 'Show older ones' }).click();
  await expect(calls.getByRole('listitem')).toHaveCount(25);
  await expect(calls.getByRole('button')).toHaveCount(0);
  await button(page, 'Calls nightly-settings').click();
  await expect(card(page)).toContainText('No call is kept.');
});

test('none, all of many, and a server that does not answer', async ({ page }) => {
  await fixture(page, 'mode=none');
  await open(page);
  await expect(card(page)).toContainText('No tokens yet.');
  await fixture(page, 'mode=crowd');
  await page.reload();
  // more than the server gives at once
  await expect(button(page, 'Show 122 that ended or were revoked')).toBeVisible();
  await fixture(page, 'mode=down');
  await page.reload();
  await expect(page.getByRole('alert')).toContainText('The tokens could not be read.');
  await expect(own(page)).toBeVisible();
  await fixture(page, 'mode=few');
  await button(page, 'Try again').click();
  await expect(row(page, 5)).toBeVisible();
});

test('the own token is asked for only when it is to be seen, and kept nowhere', async ({ page }) => {
  const sent = changes(page);
  const kept = traces(page);
  await open(page);
  const origin = new URL(page.url()).origin;
  await expect(own(page)).toContainText(`woodpecker-cli setup --server ${origin}`);
  await expect(own(page).getByRole('link', { name: 'Download it' })).toHaveAttribute('href', /releases$/);
  await expect(own(page).getByRole('link', { name: 'What the API has' })).toHaveAttribute(
    'href',
    '/swagger/index.html',
  );
  expect(sent).toEqual([]);
  await button(page, 'Show the token').click();
  await expect(own(page)).toContainText(`export WOODPECKER_TOKEN="${OWN}"`);
  await button(page, 'Hide the token').click();
  expect(await page.content()).not.toContain(OWN);
  expect(await kept()).not.toContain(OWN);
  await fixture(page, 'docs=0');
  await page.reload();
  await expect(button(page, 'Show the token')).toBeVisible();
  await expect(own(page).getByRole('link', { name: 'What the API has' })).toHaveCount(0);
});

test('the own token is made anew after a question, and signs out', async ({ page }) => {
  const sent = changes(page);
  await page.route('**/logout', (r) => r.fulfill({ contentType: 'text/html', body: 'signed out' }));
  await open(page);
  await button(page, 'Make it anew…').click();
  const asks = page.getByRole('group', { name: 'Make your own token anew?' });
  await expect(asks).toContainText('3 tokens for bots and agents are revoked too');
  await asks.getByRole('button', { name: 'Keep' }).click();
  await expect(button(page, 'Make it anew…')).toBeFocused();
  expect(sent).toEqual([]);
  await button(page, 'Make it anew…').click();
  await page.route('**/api/user/token', (r) => r.fulfill({ status: 403, body: 'User not authorized' }));
  await asks.getByRole('button', { name: 'Make it anew' }).click();
  await expect(asks.getByRole('alert')).toContainText('It was not made anew.');
  await page.unroute('**/api/user/token');
  await page.route('**/api/user/token', (r) => r.abort());
  await asks.getByRole('button', { name: 'Make it anew' }).click();
  await expect(asks.getByRole('alert')).toContainText('It is not known whether it was made anew');
  await page.unroute('**/api/user/token');
  await asks.getByRole('button', { name: 'Make it anew' }).click();
  await expect(page).toHaveURL('/logout');
  expect(sent.map((s) => s.method)).toEqual(['DELETE', 'DELETE', 'DELETE']);
});

for (const width of [360, 390, 820, 1440])
  test(`all of it fits ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const fits = async (what: string) => {
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      expect(wide, what).toBeLessThanOrEqual(0);
      if (width >= 700) return;
      const small = await page
        .locator('.stg :is(button, a, input:not([type=radio], [type=checkbox])):visible, .stg label.ck:visible')
        .evaluateAll((all) =>
          all
            .filter((e) => e.getBoundingClientRect().height < 43.5 && !e.closest('.up, label.find'))
            .map((e) => `${e.textContent}: ${e.getBoundingClientRect().height}`),
        );
      expect(small, what).toEqual([]);
    };
    const act = async (name: string, what: string) => {
      if (width >= 1180) return button(page, `${what} ${name}`).click();
      await button(page, `More for ${name}`).click();
      await page.getByRole('menuitem', { name: what }).click();
    };
    await open(page);
    await fits('the list');
    await act('claude-review', 'Calls');
    await fits('the calls');
    await button(page, 'Show 2 that ended or were revoked').click();
    // as the rows above, not squeezed
    const tall = async (id: number) => (await row(page, id).boundingBox())!.height;
    expect(Math.abs((await tall(1)) - (await tall(4)))).toBeLessThan(2);
    await fits('those that ended');
    await act('birdwatcher', 'Renew');
    await fits('a question');
    await page.getByRole('group', { name: 'Renew birdwatcher?' }).getByRole('button', { name: 'Renew' }).click();
    await expect(made(page)).toBeVisible();
    await fits('the value');
    await made(page).getByRole('button', { name: 'Done' }).click();
    await fits('the question of the value');
    await made(page).getByRole('button', { name: 'I have it' }).click();
    await button(page, 'Show the token').click();
    await expect(own(page)).toContainText(OWN);
    await fits('the own token');
    await page.goto(AT + '?new');
    await button(page, 'Add one').click();
    await fits('the form');
  });

for (const theme of ['graphite', 'porcelain'])
  test(`what is quiet is still read in ${theme}`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await open(page);
    await button(page, 'Show 2 that ended or were revoked').click();
    await button(page, 'Calls claude-review').click();
    await expect(
      page.getByRole('group', { name: 'Calls of claude-review' }).getByRole('listitem').first(),
    ).toBeVisible();
    for (const css of [
      '.tk small.soon',
      '.tk.gone small',
      '.tk.gone .ab',
      '.cl small',
      '.cl .bad b',
      '.pt > p',
      '.ovr',
    ])
      expect(await contrast(page.locator(css).first()), css).toBeGreaterThanOrEqual(4.5);
  });
