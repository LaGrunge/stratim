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

// The forges in the settings of the server.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';

const AT = '/settings/server/forges';
const GITEA = 'git.example.com';
const DC = 'bitbucket.example.com:7990';

const fixture = (page: Page, given: string) => page.request.post('/__fixture/forges?' + given);
const card = (page: Page) => page.getByTestId('forges');
const row = (page: Page, id: number) => card(page).locator(`[data-forge="${id}"]`);
const form = (page: Page) => page.getByRole('form');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true });
const kind = (page: Page, name: string) => page.getByRole('radio', { name, exact: true });
const said = (page: Page) => card(page).getByRole('status').last();

/** The changes the page asks for. */
function changes(page: Page) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (pathname.startsWith('/api/forges') && r.method() !== 'GET')
      sent.push({ method: r.method(), path: pathname, body: r.postDataJSON() });
  });
  return sent;
}
async function open(page: Page, at = AT) {
  await page.goto(at);
  await card(page).waitFor();
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('tells each forge, what is of it, where it is set and what it lacks', async ({ page }) => {
  await open(page);
  const nav = page.getByRole('navigation', { name: 'Sections' });
  await expect(nav.getByRole('link', { name: /^Forges/ })).toHaveText('Forges4');
  await expect(page.locator('a[href*="/legacy/admin/forges"]')).toHaveCount(0);
  await expect(row(page, 1)).toContainText('github.com');
  await expect(row(page, 1)).toContainText('11 repositories and 25 users');
  await expect(row(page, 1)).toContainText('By the environment');
  await expect(row(page, 1).getByRole('button')).toHaveText(['Open']);
  await expect(row(page, 2)).toContainText('Gitea');
  await expect(row(page, 2)).toContainText('Set here');
  await expect(row(page, 3)).toContainText('nothing is of it yet');
  await expect(row(page, 4)).toContainText('nobody can log in: no client secret');
  await open(page, AT + '#2');
  await expect(row(page, 2)).toHaveClass(/aim/);
  await page.goto('about:blank');
  await open(page, AT + '#99');
  await expect(said(page)).toContainText('is not here');
});

test('one of the environment is told, and only its organizations are set here', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Open github.com').click();
  await expect(form(page)).toContainText('It is set by the environment of the server, not here.');
  await expect(form(page)).toContainText('WOODPECKER_GITHUB_');
  await expect(form(page)).toContainText('Iv1.8a61f9b3a7aba766');
  await expect(form(page)).toContainText('set, never shown');
  await expect(form(page).locator('input')).toHaveCount(1);
  await field(page, 'Organizations whose members may log in').fill('acme, tools');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('github.com is saved');
  expect(sent).toEqual([
    {
      method: 'PATCH',
      path: '/api/forges/1',
      body: {
        type: 'github',
        url: 'https://github.com',
        client: 'Iv1.8a61f9b3a7aba766',
        oauth_host: '',
        skip_verify: false,
        orgs: ['acme', 'tools'],
        additional_options: { 'merge-ref': true, 'public-only': false },
      },
    },
  ]);
});

test('has the fields of its kind, and the callback to copy', async ({ page, context, browserName }) => {
  if (browserName === 'chromium') await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await open(page);
  await button(page, 'Add a forge').click();
  const labels = async () => form(page).locator('label:not(.ck)').allTextContents();
  const orgs = 'Organizations whose members may log in';
  await button(page, 'Rarely needed').click();
  const last = 'Another address for logins';
  const app = ['Client ID', 'Client secret'];
  await expect(field(page, 'Address')).toHaveValue('https://github.com');
  await expect(form(page)).toContainText('https://ci.example.com/authorize');
  await expect(form(page).getByRole('link')).toHaveAttribute('href', 'https://github.com/settings/applications/new');
  await expect(kind(page, 'GitHub')).toBeChecked();
  for (const [name, address, own, checks] of [
    ['GitHub', ['Address'], [...app, orgs, last], 3],
    ['GitLab', ['Address'], [...app, orgs, last], 1],
    ['Gitea', ['Address'], [...app, orgs, last], 1],
    ['Forgejo', ['Address'], [...app, orgs, last], 1],
    ['Bitbucket', [], [...app, orgs], 0],
    ['Bitbucket Data Center', ['Address'], [...app, 'Login for git', 'Password for git', orgs, last], 1],
    ['Addon', ['Address'], ['Program', orgs], 0],
  ] as const) {
    await kind(page, name).check();
    expect(await labels(), name).toEqual([...address, ...own]);
    await expect(form(page).getByRole('checkbox'), name).toHaveCount(checks);
  }
  await kind(page, 'GitLab').check();
  await expect(field(page, 'Address')).toHaveValue('https://gitlab.com');
  await field(page, 'Address').fill('gitlab.example.org/');
  await kind(page, 'Gitea').check();
  await expect(field(page, 'Address')).toHaveValue('gitlab.example.org/');
  await expect(form(page).getByRole('link')).toHaveAttribute(
    'href',
    'https://gitlab.example.org/user/settings/applications',
  );
  await button(page, 'Copy').click();
  await expect(button(page, 'Copied')).toBeVisible();
  if (browserName === 'chromium')
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('https://ci.example.com/authorize');
});

test('is added, changed without its secrets, and deleted', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Add a forge').click();
  await kind(page, 'Bitbucket Data Center').check();
  await button(page, 'Save').click();
  for (const text of ['an address', 'client ID', 'client secret', 'needs a login', 'the password'])
    await expect(form(page)).toContainText(text);
  await expect(field(page, 'Address')).toBeFocused();
  await field(page, 'Address').fill('stash.example.com/');
  await field(page, 'Client ID').fill('new-id');
  await field(page, 'Client secret').fill('typed-secret-1');
  await field(page, 'Login for git').fill('robot');
  await field(page, 'Password for git').fill('typed-secret-2');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('stash.example.com is added.');
  await expect(row(page, 5)).toHaveClass(/aim/);
  await button(page, 'Edit stash.example.com').click();
  await expect(field(page, 'New client secret')).toHaveValue('');
  await expect(field(page, 'New password for git')).toHaveValue('');
  expect(await page.content()).not.toContain('typed-secret');
  await field(page, 'Login for git').fill('other');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('stash.example.com is saved');
  await button(page, 'Delete stash.example.com').click();
  await expect(card(page).getByRole('group')).toContainText('No repository and no user is of it.');
  await button(page, 'Delete').click();
  await expect(said(page)).toHaveText('stash.example.com is deleted.');
  const same = {
    type: 'bitbucket-dc',
    url: 'https://stash.example.com',
    client: 'new-id',
    oauth_host: '',
    skip_verify: false,
  };
  const scope = { 'oauth-enable-project-admin-scope': false };
  expect(sent).toEqual([
    {
      method: 'POST',
      path: '/api/forges',
      body: {
        ...same,
        orgs: [],
        oauth_client_secret: 'typed-secret-1',
        additional_options: { 'git-username': 'robot', 'git-password': 'typed-secret-2', ...scope },
      },
    },
    {
      method: 'PATCH',
      path: '/api/forges/5',
      body: { ...same, orgs: [], additional_options: { 'git-username': 'other', ...scope } },
    },
    { method: 'DELETE', path: '/api/forges/5', body: null },
  ]);
});

test('one that repositories are of is deleted only once its address is typed', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Delete ' + GITEA).click();
  const ask = card(page).getByRole('group');
  await expect(ask).toContainText('Its user logged in with it, and loses access. Its 3 repositories stop working.');
  await expect(ask).toContainText('added again does not bring them back');
  await expect(button(page, 'Keep')).toBeFocused();
  await expect(button(page, 'Delete')).toHaveCount(0);
  await page.getByLabel(`To delete it, type ${GITEA}`).fill('github.com');
  await expect(button(page, 'Delete')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(ask).toHaveCount(0);
  await expect(button(page, 'Edit ' + GITEA)).toBeFocused();
  expect(sent).toEqual([]);
  await button(page, 'Delete ' + GITEA).click();
  await page.getByLabel(`To delete it, type ${GITEA}`).fill(GITEA);
  await button(page, 'Delete').click();
  await expect(row(page, 2)).toHaveCount(0);
  expect(sent.map((s) => s.method + s.path)).toEqual(['DELETE/api/forges/2']);
});

test('another kind or address is of the same forge only if that is said', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Edit ' + GITEA).click();
  const same = page.getByRole('checkbox', { name: 'The same forge has moved' });
  await expect(same).toHaveCount(0);
  await field(page, 'Address').fill('Code.example.com/');
  await expect(form(page)).toContainText('The 3 repositories and 1 user of it stay with it');
  await expect(form(page)).toContainText('Its user has to log in again.');
  await field(page, 'New client secret').fill('typed');
  await button(page, 'Save').click();
  await expect(same).toBeFocused();
  await expect(form(page).getByRole('alert')).toContainText('Tick this if it is the same forge.');
  expect(sent).toEqual([]);
  await same.check();
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  await expect(row(page, 2)).toContainText('code.example.com');
  expect(sent).toHaveLength(1);
  expect(sent[0]!.body).toMatchObject({ url: 'https://code.example.com', moved: true, oauth_client_secret: 'typed' });
});

test('another forge typed over one is added beside it', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Edit ' + GITEA).click();
  await kind(page, 'Forgejo').check();
  await field(page, 'Address').fill('code.example.com');
  await field(page, 'New client secret').fill('typed');
  await button(page, 'Add it as another forge').click();
  await expect(page.getByRole('form', { name: 'Add a forge' })).toBeVisible();
  await expect(row(page, 2)).toBeVisible();
  await expect(kind(page, 'Forgejo')).toBeChecked();
  await expect(field(page, 'Address')).toHaveValue('code.example.com');
  await expect(field(page, 'Client secret')).toHaveValue('typed');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('code.example.com is added.');
  await expect(row(page, 2)).toContainText(GITEA);
  expect(sent.map((s) => s.method + s.path)).toEqual(['POST/api/forges']);
  expect(sent[0]!.body).not.toHaveProperty('moved');
});

test('an address is taken as the server takes it', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Add a forge').click();
  await field(page, 'Client ID').fill('id');
  await field(page, 'Client secret').fill('typed');
  for (const [typed, why] of [
    ['ftp://git.example.com', 'It is not an address'],
    ['https://https://github.com', 'It is not an address'],
    ['github.com/acme', 'github.com/acme is a page of the forge: its address is https://github.com.'],
  ] as const) {
    await field(page, 'Address').fill(typed);
    await button(page, 'Save').click();
    await expect(form(page), typed).toContainText(why);
    await expect(field(page, 'Address')).toBeFocused();
  }
  expect(sent).toEqual([]);
  await field(page, 'Address').fill('http://www.GitHub.com/');
  await button(page, 'Save').click();
  await expect(row(page, 5)).toContainText('github.com');
  expect(sent[0]!.body).toMatchObject({ url: 'https://github.com' });
});

test('the one the reader signed in with is not deleted', async ({ page }) => {
  await fixture(page, 'mine=3');
  await open(page);
  await button(page, 'Delete ' + DC).click();
  await button(page, 'Delete').click();
  await expect(card(page).getByRole('alert')).toContainText('It was not deleted. You signed in with this forge');
  await expect(row(page, 3)).toBeVisible();
});

test('the stored secrets are asked for again at once when the forge they are for is another', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  const again = form(page).getByRole('status').filter({ hasText: 'again.' });
  await button(page, 'Edit ' + DC).click();
  await field(page, 'Client ID').fill('other');
  await expect(again).toHaveCount(0);
  await field(page, 'Address').fill('https://moved.example.com');
  await expect(again).toHaveText(
    'Type the client secret and the password for git again. With this change they are not kept.',
  );
  await button(page, 'Save').click();
  await expect(form(page).getByText('Type it again:')).toHaveCount(2);
  expect(sent).toEqual([]);
  await button(page, 'Cancel').click();

  await button(page, 'Edit ' + GITEA).click();
  await button(page, 'Rarely needed').click();
  await field(page, 'Another address for logins').fill('https://login.example.com');
  await expect(again).toHaveText(
    'Type the client secret again. With this change it is not kept. Its user has to log in again. Until then the repositories that work in their name do not.',
  );
  await field(page, 'Another address for logins').fill('');
  await expect(again).toHaveCount(0);
  await page.getByRole('checkbox', { name: 'Do not check the certificate' }).check();
  await expect(again).toHaveCount(1);
  await button(page, 'Save').click();
  await expect(field(page, 'New client secret')).toBeFocused();
  expect(sent).toEqual([]);
  await field(page, 'New client secret').fill('typed-secret');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  expect(sent).toHaveLength(1);
  expect(sent[0]!.body).toMatchObject({ skip_verify: true, oauth_client_secret: 'typed-secret' });
});

test('what somebody else did meanwhile is told', async ({ page }) => {
  await open(page);
  await button(page, 'Edit ' + GITEA).click();
  await field(page, 'Client ID').fill('mine');
  await fixture(page, 'client=2=theirs');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('the client ID is “theirs” now');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  // of two fields each has the one of who changed it
  await button(page, 'Edit ' + GITEA).click();
  await field(page, 'Client ID').fill('mine again');
  await fixture(page, 'orgs=2=theirs');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  await button(page, 'Edit ' + GITEA).click();
  await expect(field(page, 'Client ID')).toHaveValue('mine again');
  await expect(field(page, 'Organizations whose members may log in')).toHaveValue('theirs');
  // and what is read while the form is open is in it at once
  await field(page, 'Client ID').fill('mine at last');
  await fixture(page, 'orgs=2=later');
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
  await expect(field(page, 'Organizations whose members may log in')).toHaveValue('later');
  await expect(field(page, 'Client ID')).toHaveValue('mine at last');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  await button(page, 'Edit ' + DC).click();
  await field(page, 'Client ID').fill('mine');
  await fixture(page, 'gone=3');
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('Somebody else deleted it meanwhile.');
  await expect(button(page, 'Save')).toHaveCount(0);
  await button(page, 'Cancel').click();
  await expect(form(page)).toHaveCount(0);
});

test('a refusal and a lost answer are told, and what is typed is kept', async ({ page }) => {
  await open(page);
  await button(page, 'Edit ' + GITEA).click();
  await field(page, 'New client secret').fill('typed');
  await page.request.post('/__fixture/settings?mode=refused');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('Only an admin of the server may do that.');
  await page.request.post('/__fixture/settings?mode=admin');
  await page.route('**/api/forges/2', (r) => r.abort(), { times: 1 });
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('It is not known whether it was saved.');
  await expect(field(page, 'New client secret')).toHaveValue('typed');
  await page
    .getByRole('navigation', { name: 'Sections' })
    .getByRole('link', { name: /^Secrets/ })
    .click();
  await expect(card(page)).toContainText('Leave without saving?');
  await button(page, 'Stay').click();
  await heardAgain(page);
  await field(page, 'New client secret').press('Escape');
  await expect(card(page)).toContainText('git.example.com is not saved.');
  await button(page, 'Go on').click();
  await expect(field(page, 'New client secret')).toHaveValue('typed');
});

test('after a lost answer only the own change is looked for', async ({ page }) => {
  await open(page);
  await button(page, 'Edit ' + GITEA).click();
  await field(page, 'Client ID').fill('mine');
  await page.route(
    '**/api/forges/2',
    async (r) => {
      await r.fetch();
      await fixture(page, 'orgs=2=theirs');
      await r.abort();
    },
    { times: 1 },
  );
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
});

test('two clicks at one place save once', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await page.route('**/api/forges/2', async (r) => {
    await new Promise((ok) => setTimeout(ok, 300));
    await r.continue();
  });
  await button(page, 'Edit ' + GITEA).click();
  await field(page, 'Client ID').fill('x');
  await button(page, 'Save').scrollIntoViewIfNeeded();
  const b = (await button(page, 'Save').boundingBox())!;
  for (let i = 0; i < 2; i++) await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
  await expect(said(page)).toContainText('is saved');
  await page.waitForTimeout(400);
  expect(sent).toHaveLength(1);
});

test('is of admins of the server only; unread is told', async ({ page }) => {
  await fixture(page, 'mode=down');
  await page.goto(AT);
  await expect(page.getByRole('alert')).toContainText('The forges could not be read.');
  await fixture(page, 'mode=env');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(card(page).getByRole('listitem')).toHaveCount(1);
  await page.request.post('/__fixture/settings?mode=reader');
  await page.goto(AT);
  await expect(page.getByText('Not found')).toBeVisible();
});

for (const width of [360, 390, 820, 1440])
  test(`has room for all of it at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const wide = () => page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    /** Of what a finger aims at, what is lower than it needs. */
    const low = (of: string) =>
      page.locator(of).evaluateAll((all) =>
        all
          .filter((e) => e.checkVisibility())
          .map((e) => ({
            what: e.textContent,
            h: Math.max(
              (e.closest('label') ?? e).getBoundingClientRect().height,
              parseFloat(getComputedStyle(e, '::after').height) || 0,
            ),
          }))
          .filter((e) => e.h < 44),
      );
    await page.goto(AT + '?new');
    await kind(page, 'Bitbucket Data Center').check();
    await button(page, 'Rarely needed').click();
    await button(page, 'Save').click();
    expect(await wide()).toBeLessThanOrEqual(0);
    if (width < 1180) expect(await low('form :is(button, input, a)')).toEqual([]);
    await button(page, 'Cancel').click();
    await expect(card(page)).toBeVisible();
    expect(await wide()).toBeLessThanOrEqual(0);
    await button(page, 'Open github.com').click();
    await expect(form(page)).toBeVisible();
    expect(await wide()).toBeLessThanOrEqual(0);
    await button(page, 'Cancel').click();
    if (width >= 1180) return;
    await button(page, 'More for ' + GITEA).click();
    await page.getByRole('menuitem', { name: 'Edit' }).click();
    await field(page, 'Address').fill('code.example.com');
    await button(page, 'Save').click();
    expect(await wide()).toBeLessThanOrEqual(0);
    expect(await low('form :is(button, input, a)')).toEqual([]);
    await button(page, 'Cancel').click();
    expect(await low('.held :is(button, a)')).toEqual([]);
    await button(page, 'More for ' + GITEA).click();
    await page.getByRole('menuitem', { name: 'Edit' }).click();
    await field(page, 'Client ID').fill('of a phone');
    await button(page, 'Save').click();
    await expect(said(page)).toContainText('is saved');
    await heardAgain(page);
    await button(page, 'More for ' + GITEA).click();
    await page.getByRole('menuitem', { name: 'Delete…' }).click();
    await page.getByLabel(`To delete it, type ${GITEA}`).fill(GITEA);
    expect(await wide()).toBeLessThanOrEqual(0);
    await button(page, 'Delete').click();
    await expect(row(page, 2)).toHaveCount(0);
  });

test('the words can be read in each theme', async ({ page }) => {
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto('about:blank');
    await open(page);
    await button(page, 'Open github.com').click();
    for (const of of ['.h-r small', '.h-r small.no', '.fv dt', '.fv dd', '.fm .hp', '.fm .hp .lnk', '.cb code'])
      expect(await contrast(page.locator('.stg ' + of).first()), `${theme} ${of}`).toBeGreaterThanOrEqual(4.5);
  }
});
