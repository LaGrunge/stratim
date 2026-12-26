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

// The users, organizations and repositories in the settings of the server.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';
import { endsWhileAway, outNotice, session, signsInElsewhere } from './session.ts';
import { sections } from './places';

const USERS = '/settings/server/users';
const ORGS = '/settings/server/organizations';
const REPOS = '/settings/server/repositories';
const ACME = 'mariadb-corporation';

const fixture = (page: Page, given: string) => page.request.post('/__fixture/people?' + given);
const card = (page: Page) => page.locator('.card.server');
const row = (page: Page, id: number) => card(page).locator(`[data-id="${id}"]`);
const rows = (page: Page) => card(page).locator('.h-r');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const question = (page: Page) => card(page).locator('.h-q');
const hand = (page: Page) => card(page).locator('.p-h');
const said = (page: Page) => card(page).getByRole('status').last();

function changes(page: Page) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (r) => {
    const { pathname, search } = new URL(r.url());
    if (r.method() !== 'GET' && /^\/api\//.test(pathname))
      sent.push({ method: r.method(), path: pathname + search, body: r.postDataJSON() });
  });
  return sent;
}
async function open(page: Page, at: string) {
  await page.goto(at);
  await card(page).waitFor();
}
async function pick(page: Page, name: string, item: string) {
  await button(page, `More for ${name}`).click();
  await heardAgain(page);
  await page.getByRole('menuitem', { name: item, exact: true }).click();
  await heardAgain(page);
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});
test.afterAll(async ({ request }) => {
  await request.post('/__fixture/reset');
});

test('it is told who is an admin and why, and what hangs on each user', async ({ page }) => {
  await open(page, USERS);
  await expect(rows(page)).toHaveCount(7);
  await expect(card(page)).toContainText('7 users, 2 admins');
  await expect(row(page, 1)).toContainText('Admin, by the server’s configuration');
  await expect(row(page, 6)).toContainText('Was an admin; is one again after a restart');
  await expect(row(page, 3)).toContainText('bob@example.com');
  await expect(row(page, 3)).toContainText('4 repositories act as them');
  await expect(row(page, 4)).toContainText('The forge refuses their access');
  await expect(row(page, 7)).toContainText('has not signed in yet');
  await expect(row(page, 8)).toContainText('git.example.com');
  const nav = sections(page);
  await expect(nav.getByRole('link', { name: /^Users/ })).toHaveText('Users7');
  await expect(nav.getByRole('link', { name: /^Organizations/ })).toHaveText('Organizations3');
  await expect(nav.getByRole('link', { name: /^Repositories/ })).toHaveText('Repositories4 need you');
});

test('a long list is searched, and drawn by parts', async ({ page }) => {
  await fixture(page, 'mode=many');
  await open(page, USERS);
  await expect(rows(page)).toHaveCount(100);
  await button(page, 'Show 57 more').click();
  await expect(rows(page)).toHaveCount(157);
  const find = page.getByRole('textbox', { name: 'Find a user' });
  await find.fill('person-149');
  await expect(rows(page)).toHaveCount(1);
  await find.fill('nobody');
  await expect(card(page)).toContainText('None has “nobody”.');
  await find.press('Escape');
  await expect(find).toHaveValue('');
});

test('a user is added once, with what is wrong told at the field', async ({ page }) => {
  const sent = changes(page);
  await open(page, USERS);
  await button(page, 'Add a user').click();
  await heardAgain(page);
  const login = page.getByLabel('Login on the forge');
  await expect(login).toBeFocused();
  await button(page, 'Save').click();
  await expect(page.getByText('Whom?')).toBeVisible();
  await expect(login).toBeFocused();
  await login.fill('Bob');
  await expect(page.getByText('They are here already.')).toBeVisible();
  // of another forge it is somebody else
  await page.getByLabel('Forge', { exact: true }).selectOption('git.example.com');
  await expect(page.getByText('They are here already.')).toHaveCount(0);
  await page.getByRole('checkbox').check();
  await fixture(page, 'answers=slow');
  await button(page, 'Save').dblclick();
  await expect(said(page)).toContainText('Bob is added, and may sign in now.');
  await expect(rows(page)).toHaveCount(8);
  expect(sent).toEqual([{ method: 'POST', path: '/api/users', body: { login: 'Bob', forge_id: 2, admin: true } }]);
});

test('an answer that is lost is not told as a failure that is known', async ({ page }) => {
  await open(page, USERS);
  await button(page, 'Add a user').click();
  await heardAgain(page);
  await page.getByLabel('Login on the forge').fill('dan');
  await fixture(page, 'answers=lost');
  await button(page, 'Save').click();
  await expect(page.getByRole('alert')).toContainText('It is not known whether dan was added.');
  await button(page, 'Cancel').click();
  // what became of a user that is deleted the list tells
  await fixture(page, 'answers=lost');
  await pick(page, 'carol', 'Delete…');
  await button(page, 'Delete').click();
  await expect(said(page)).toContainText('carol is deleted.');
  await fixture(page, 'answers=away');
  await pick(page, 'lena', 'Delete…');
  await button(page, 'Delete').click();
  await expect(question(page).getByRole('alert')).toContainText('It is not known whether it was deleted.');
  await button(page, 'Keep').click();
  // whether a token is another one, nothing tells
  await fixture(page, 'answers=lost');
  await pick(page, 'lena', 'Reset the tokens…');
  await button(page, 'Reset').click();
  await expect(question(page).getByRole('alert')).toContainText('It is not known whether it was reset.');
});

test('the rights of an admin are changed, and nothing else of them', async ({ page }) => {
  const sent = changes(page);
  await open(page, USERS);
  await pick(page, 'carol', 'Make an admin…');
  await expect(question(page)).toContainText('sees and changes everything');
  await fixture(page, 'email=new@example.com');
  await button(page, 'Make an admin').click();
  await expect(said(page)).toContainText('carol is an admin now.');
  await expect(row(page, 5)).toContainText('new@example.com');
  await expect(button(page, 'More for carol')).toBeFocused();
  expect(sent).toEqual([
    {
      method: 'PATCH',
      path: '/api/users/carol',
      body: { forge_id: 1, forge_remote_id: '1005', admin: true },
    },
  ]);
  // of oneself, whom the configuration names
  await pick(page, 'LaGrunge', 'No admin any more…');
  await expect(question(page)).toContainText('It is you');
  await expect(question(page)).toContainText('they are an admin again after a restart');
  await page.keyboard.press('Escape');
  await expect(question(page)).toHaveCount(0);
  await expect(button(page, 'More for LaGrunge')).toBeFocused();
});

test('what is lost with a user is told before, and what stays can be handed over first', async ({ page }) => {
  const sent = changes(page);
  await open(page, USERS);
  await pick(page, 'bob', 'Delete…');
  await expect(question(page)).toContainText('Their organization LaGrunge is deleted with them: 2 repositories, 824');
  await expect(question(page)).toContainText('3 other repositories act as them on the forge: no pipelines start there');
  await expect(question(page)).toContainText('Its repositories stay on the forge, and their webhooks there too.');
  await expect(question(page)).toContainText('They may sign in again');
  await button(page, 'Hand over first').click();
  await heardAgain(page);
  await expect(hand(page).getByRole('listitem')).toHaveCount(4);
  await button(page, 'Close').click();
  await fixture(page, 'open=0');
  await page.reload();
  await pick(page, 'gone-away', 'Delete…');
  await expect(question(page)).toContainText('1 token for bots of theirs stops to work.');
  await expect(question(page)).toContainText('They cannot sign in again till they are added here.');
  await button(page, 'Delete').click();
  await expect(row(page, 4)).toHaveCount(0);
  await expect(said(page)).toContainText('gone-away is deleted.');
  expect(sent).toEqual([
    { method: 'DELETE', path: '/api/users/gone-away?forge_id=1&forge_remote_id=1004', body: null },
  ]);
});

test('what hangs on one who left is handed over, and what the forge refuses is told of each', async ({ page }) => {
  const sent = changes(page);
  await open(page, USERS);
  await button(page, 'Hand over what gone-away holds').click();
  await heardAgain(page);
  await button(page, 'Hand over 2 repositories').click();
  await expect(hand(page)).toContainText('Whom to?');
  const to = page.getByLabel('To', { exact: true });
  await expect(to).toBeFocused();
  // of another forge, or without an access there, nobody
  await expect(to.getByRole('option')).toHaveText(['Pick a user', 'bob', 'carol', 'LaGrunge', 'lena']);
  await to.selectOption('carol');
  await fixture(page, 'refuses=902');
  await button(page, 'Hand over 2 repositories').dblclick();
  await expect(hand(page).getByRole('alert')).toContainText('1 repository not handed over.');
  await expect(hand(page).getByRole('listitem').nth(0)).toContainText('Handed over');
  await expect(hand(page).getByRole('listitem').nth(1)).toContainText(
    `Carol does not administer ${ACME}/charts on the forge.`,
  );
  await expect(row(page, 5)).toContainText('1 repository acts as them');
  await to.selectOption('bob');
  await fixture(page, 'refuses=');
  await button(page, 'Hand over 1 repository').click();
  await expect(said(page)).toContainText('1 repository handed over to bob.');
  await button(page, 'Close').click();
  await expect(row(page, 4)).not.toContainText('refuses');
  expect(sent.map((s) => [s.method, s.path, s.body])).toEqual([
    ['PUT', '/api/v2/repos/901/acts-as', { user_id: 5 }],
    ['PUT', '/api/v2/repos/902/acts-as', { user_id: 5 }],
    ['PUT', '/api/v2/repos/902/acts-as', { user_id: 3 }],
  ]);
});

test('a page that is left stops the hand over, and how far it went is told elsewhere', async ({ page }) => {
  const sent = changes(page);
  await open(page, USERS);
  await pick(page, 'bob', 'Hand over…');
  await page.getByLabel('To', { exact: true }).selectOption('carol');
  await fixture(page, 'answers=slow');
  await button(page, 'Hand over 4 repositories').click();
  await sections(page).getByRole('link', { name: 'Secrets' }).click();
  await expect(page.getByRole('alert')).toContainText('The page was left: 1 of 4 repositories handed over to carol, 3');
  expect(sent).toHaveLength(1);
});

test('one that somebody else deleted meanwhile is not asked about any more', async ({ page }) => {
  await open(page, USERS);
  await pick(page, 'carol', 'Make an admin…');
  await fixture(page, 'gone=5');
  await button(page, 'Make an admin').click();
  await expect(said(page)).toContainText('It was deleted meanwhile.');
  await expect(row(page, 5)).toHaveCount(0);
});

for (const of of [
  { path: ORGS, name: ACME, word: 'it' },
  { path: USERS, name: 'bob', word: 'bob' },
])
  test(`${of.name} is not deleted before the pipelines are over, which can be canceled`, async ({ page }) => {
    const sent = changes(page);
    await fixture(page, 'running=2');
    await open(page, of.path);
    await pick(page, of.name, 'Delete…');
    await expect(question(page)).toContainText(
      `2 pipelines have not finished: ${of.word} can be deleted once they are over.`,
    );
    await expect(button(page, 'Delete')).toHaveCount(0);
    const name = page.getByLabel(`Type ${ACME} to delete it`);
    if (of.path === ORGS) {
      await name.fill(ACME);
      await page.keyboard.press('Enter');
    }
    await button(page, 'Cancel them').click();
    await expect(question(page)).toContainText('1 canceled pipeline is still to stop on its agent');
    await expect(button(page, 'Delete')).toHaveCount(0);
    expect(sent.filter((s) => s.method === 'DELETE')).toEqual([]);
    // read again by itself; what began meanwhile is refused in words, then told
    await expect(button(page, 'Delete')).toBeVisible({ timeout: 10_000 });
    await fixture(page, 'running=1');
    await button(page, 'Delete').click();
    await expect(question(page).getByRole('alert').filter({ hasText: 'not deleted' })).toContainText(
      '1 pipeline has not finished',
    );
    await expect(button(page, 'Cancel it')).toBeVisible();
  });

for (const of of [
  { path: ORGS, name: ACME },
  { path: USERS, name: 'bob' },
])
  test(`${of.name} is told whose pipelines were not canceled`, async ({ page }) => {
    await fixture(page, 'running=2&created=1');
    await open(page, of.path);
    await pick(page, of.name, 'Delete…');
    await button(page, 'Cancel them').click();
    await expect(question(page).getByRole('alert').filter({ hasText: 'not canceled' })).toHaveText(
      /^notes #412, attic #412 were not canceled\. The pipeline is created/,
    );
  });

test('a deletion that went halfway is told, and goes on once more', async ({ page }) => {
  await open(page, ORGS);
  await pick(page, ACME, 'Delete…');
  await page.getByLabel(`Type ${ACME} to delete it`).fill(ACME);
  await fixture(page, 'answers=part');
  await button(page, 'Delete').click();
  await expect(question(page).getByRole('alert').filter({ hasText: 'not deleted' })).toHaveText(
    'It was not deleted. Its repositories are turned off, and deleted only in part: the store of the logs failed. Delete it once more.',
  );
  await button(page, 'Delete').click();
  await expect(said(page)).toContainText(`${ACME} is deleted.`);
});

test('an organization is deleted once its name is typed, with what is lost told', async ({ page }) => {
  const sent = changes(page);
  await open(page, ORGS);
  await expect(row(page, 1)).toContainText('6 repositories, 1 turned off');
  await expect(row(page, 9)).toContainText('No repositories');
  await pick(page, ACME, 'Delete…');
  await expect(question(page)).toContainText(
    '7 repositories, 2884 pipelines with their logs, 4 secrets, 1 registry and 3 agents, for good.',
  );
  const name = page.getByLabel(`Type ${ACME} to delete it`);
  await button(page, 'Delete').click();
  await expect(question(page).getByRole('alert')).toContainText('That is not its name.');
  await expect(name).toBeFocused();
  expect(sent).toEqual([]);
  await name.fill(ACME);
  await button(page, 'Delete').click();
  await expect(said(page)).toContainText(`${ACME} is deleted.`);
  await expect(rows(page)).toHaveCount(2);
  expect(sent).toEqual([{ method: 'DELETE', path: '/api/orgs/1', body: null }]);
});

test('the settings of any organization open to an admin of the server', async ({ page }) => {
  await open(page, ORGS);
  await page.getByRole('link', { name: `Settings of ${ACME}`, exact: true }).click();
  await expect(page).toHaveURL(`/o/${ACME}/settings`);
});

test('of two of one name on two forges the settings of the one that is meant open, and stay open', async ({ page }) => {
  const read: string[] = [];
  page.on('request', (r) => read.push(new URL(r.url()).pathname));
  await open(page, ORGS);
  await page.getByRole('link', { name: `Settings of ${ACME} of git.example.com` }).click();
  await expect(page).toHaveURL(`/o/${ACME}/settings?forge=2`);
  await sections(page).getByRole('link', { name: 'Secrets' }).click();
  await expect(page).toHaveURL(`/o/${ACME}/settings/secrets?forge=2`);
  await expect.poll(() => read).toContain('/api/v2/orgs/9/settings');
  await page.reload();
  await expect(page.getByTestId('settings')).toContainText(ACME);
  expect(read).not.toContain('/api/v2/orgs/1/settings');
  // to who may not see it there is none, also when theirs has the name
  await page.request.post('/__fixture/settings?mode=reader');
  await page.reload();
  await expect(page.getByText('Not found')).toBeVisible();
});

test('one of another forge opens as such though the organizations of the user were read before', async ({ page }) => {
  const read: string[] = [];
  page.on('request', (r) => read.push(new URL(r.url()).pathname));
  await page.goto('/settings');
  await expect(page.getByRole('link', { name: new RegExp(ACME) }).first()).toBeVisible();
  await expect.poll(() => read).toContain('/api/v2/orgs');
  await page.locator('a[href="/settings/server"]').first().click();
  await sections(page)
    .getByRole('link', { name: /^Organizations/ })
    .click();
  await page.getByRole('link', { name: `Settings of ${ACME} of git.example.com` }).click();
  await expect(page).toHaveURL(`/o/${ACME}/settings?forge=2`);
  await sections(page).getByRole('link', { name: 'Secrets' }).click();
  await expect(page).toHaveURL(`/o/${ACME}/settings/secrets?forge=2`);
  const ofOne = (id: number) => read.filter((path) => new RegExp(`/orgs/${id}(/|$)`).test(path));
  await expect.poll(() => ofOne(9).some((path) => path.endsWith('/settings'))).toBe(true);
  await expect.poll(() => ofOne(9).some((path) => path.endsWith('/secrets'))).toBe(true);
  expect(ofOne(1)).toEqual([]);
});

test('the only admin is told beforehand to make somebody else one', async ({ page }) => {
  const sent = changes(page);
  // one who was added and has not signed in yet does not count
  await fixture(page, 'gone=3&admin=7');
  await open(page, USERS);
  for (const [item, yes] of [
    ['No admin any more…', 'Take them away'],
    ['Delete…', 'Delete'],
  ] as const) {
    await pick(page, 'LaGrunge', item);
    await expect(question(page)).toContainText('No other admin has signed in here');
    await expect(button(page, yes)).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(question(page)).toHaveCount(0);
  }
  expect(sent).toEqual([]);
});

test('that it is oneself goes by the id: of another forge one has the login too', async ({ page }) => {
  await fixture(page, 'twin=1');
  await open(page, USERS);
  await row(page, 9).getByRole('button', { name: 'More for LaGrunge' }).click();
  await heardAgain(page);
  await page.getByRole('menuitem', { name: 'Reset the tokens…' }).click();
  await expect(question(page)).toContainText('they are signed out');
});

test('the repositories that need a person are first, with why and whom they act as', async ({ page }) => {
  await open(page, REPOS);
  await expect(rows(page)).toHaveCount(9);
  await expect(card(page)).toContainText('8 repositories, 1 turned off');
  await expect(row(page, 901)).toContainText('The forge refuses');
  await expect(row(page, 901)).toContainText('somebody who administers it is to take it over');
  await expect(row(page, 905)).toContainText('Acts as nobody');
  await expect(row(page, 904)).toContainText('The webhook was turned off: it is turned on again.');
  await expect(row(page, 903)).toContainText('last webhook 5 min ago');
  await expect(rows(page).last()).toContainText('Turned off');
  await button(page, '4 need you').click();
  await expect(rows(page)).toHaveCount(4);
  await page.getByRole('textbox', { name: 'Find a repository' }).fill('gone-away');
  await expect(rows(page)).toHaveCount(2);
  await row(page, 901).getByRole('link', { name: 'gone-away' }).click();
  await expect(page).toHaveURL(USERS + '#4');
  await expect(row(page, 4)).toHaveClass(/aim/);
  await expect(button(page, 'Hand over what gone-away holds')).toBeInViewport();
});

test('a repository that acts as nobody is handed over from its row', async ({ page }) => {
  const sent = changes(page);
  await open(page, REPOS);
  await button(page, `Hand over ${ACME}/docs`).click();
  await heardAgain(page);
  await expect(page.getByLabel('To', { exact: true }).getByRole('option')).toHaveCount(6);
  await page.getByLabel('To', { exact: true }).selectOption('bob');
  await button(page, 'Hand over 1 repository').click();
  await expect(said(page)).toContainText('1 repository handed over to bob.');
  await button(page, 'Close').click();
  await expect(row(page, 905)).toContainText('acts as bob');
  expect(sent.map((s) => [s.path, s.body])).toEqual([['/api/v2/repos/905/acts-as', { user_id: 3 }]]);
});

for (const [at, what] of [
  [USERS, 'users'],
  [ORGS, 'organizations'],
  [REPOS, 'repositories'],
] as const)
  test(`the ${what} that could not be read are read again`, async ({ page }) => {
    await fixture(page, 'mode=down');
    await page.goto(at);
    await expect(page.getByRole('alert')).toContainText(`The ${what} could not be read.`);
    await fixture(page, 'mode=some');
    await button(page, 'Try again').click();
    await expect(rows(page).first()).toBeVisible();
  });

test('nobody but an admin of the server sees them', async ({ page }) => {
  await page.request.post('/__fixture/settings?mode=reader');
  for (const at of [USERS, ORGS, REPOS]) {
    await page.goto(at);
    await expect(page.getByTestId('settings')).toHaveCount(0);
    await expect(card(page)).toHaveCount(0);
  }
});

for (const width of [360, 390])
  test(`on a phone of ${width} all of it is in view and under a finger`, async ({ page }) => {
    await page.setViewportSize({ width, height: 780 });
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);
    const big = async () => {
      for (const b of await card(page).locator('.dos .btn:visible, .h-q .btn, .p-h .btn, .p-h select').all()) {
        const box = (await b.boundingBox())!;
        expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
      }
    };
    await open(page, USERS);
    expect(await fits()).toBe(true);
    await big();
    await button(page, 'Hand over what gone-away holds').click();
    await expect(hand(page).getByRole('listitem')).toHaveCount(2);
    expect(await fits()).toBe(true);
    await big();
    await button(page, 'Close').click();
    await button(page, 'Add a user').click();
    await expect(page.getByRole('dialog').getByLabel('Login on the forge')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    // it goes back in the history as it closes
    await page.waitForFunction(() => !history.state?.sheet);
    await open(page, ORGS);
    await pick(page, ACME, 'Delete…');
    await expect(page.getByLabel(`Type ${ACME} to delete it`)).toBeVisible();
    expect(await fits()).toBe(true);
    await big();
    await open(page, REPOS);
    expect(await fits()).toBe(true);
    await big();
  });

for (const theme of ['graphite', 'porcelain'])
  test(`the words are read well in ${theme}`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim-theme', t), theme);
    await open(page, USERS);
    await button(page, 'Hand over what gone-away holds').click();
    await expect(hand(page).getByRole('listitem')).toHaveCount(2);
    for (const what of [
      row(page, 4).locator('.st b'),
      hand(page).locator('.no').first(),
      row(page, 3).locator('.st small').first(),
    ])
      expect(await contrast(what)).toBeGreaterThanOrEqual(4.5);
  });

test('who is typed in stays when the session ends, and is added by nobody else', async ({ page }) => {
  await session(page);
  const sent = changes(page);
  await open(page, USERS);
  await button(page, 'Add a user').click();
  await heardAgain(page);
  const login = page.getByLabel('Login on the forge');
  await login.fill('dan');
  await endsWhileAway(page);
  await expect(login).toHaveValue('dan');
  await button(page, 'Save').click();
  await expect(card(page).getByRole('alert')).toContainText('You are signed out');
  await expect(card(page).getByRole('link', { name: 'sign in again in another tab' })).toBeVisible();
  await expect(outNotice(page)).toBeHidden();
  // the server refused it
  expect(sent.splice(0)).toHaveLength(1);
  // somebody else signed in in the other tab
  await page.request.post('/__fixture/tokens?as=bob');
  await session(page, 'csrf=of-bob');
  await button(page, 'Save').click();
  await expect(card(page).getByRole('alert')).toContainText('Now bob is signed in');
  expect(sent).toEqual([]);
  await expect(login).toHaveValue('dan');
  await page.request.post('/__fixture/tokens?as=');
  await signsInElsewhere(page);
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('dan is added, and may sign in now.');
  expect(sent).toHaveLength(1);
});

test('the name typed to delete an organization holds the page too', async ({ page }) => {
  await session(page);
  await open(page, ORGS);
  await pick(page, ACME, 'Delete…');
  const name = question(page).getByRole('textbox');
  await name.fill('mariadb');
  await endsWhileAway(page);
  await expect(name).toHaveValue('mariadb');
});

test('with nothing typed the end of the session leads to the login, and back', async ({ page }) => {
  await session(page);
  await open(page, USERS);
  await session(page, 'out=1');
  await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
  await page.waitForURL((u) => u.pathname === '/login' && u.searchParams.get('return_to') === USERS);
});

for (const width of [700, 760, 820, 959, 960, 999, 1024, 1179, 1200, 1440])
  test(`the lists of the server have their room, nothing goes over the edge: ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    for (const at of [USERS, ORGS, REPOS]) {
      await open(page, at);
      await expect(rows(page).first()).toBeVisible();
      if (at !== ORGS) await expect(card(page).getByRole('button', { name: /Hand/ }).first()).toBeVisible();
      const faults = await card(page).evaluate((of) => {
        const out: string[] = [];
        const root = of.closest('.stg')!;
        if (root.scrollWidth > root.clientWidth) out.push('the page scrolls sideways');
        const edge = of.getBoundingClientRect().right;
        for (const row of of.querySelectorAll('.h-r')) {
          const shown = [...row.querySelectorAll('.nm, .st, .dos .btn')].map(
            (e) => [e, e.getBoundingClientRect()] as const,
          );
          for (const [e, b] of shown) if (b.right > edge) out.push('over the edge: ' + e.textContent);
          // the text over a button: not the box, which may reach under it
          const st = row.querySelector('.st');
          const ask = row.querySelector('.ask-h')?.getBoundingClientRect();
          if (!st?.textContent || !ask) continue;
          const range = document.createRange();
          range.selectNodeContents(st);
          const text = range.getBoundingClientRect();
          if (text.left > ask.left + 1) out.push('beside its button, not over it: ' + st.textContent);
          if (text.bottom > ask.top + 1 && text.top < ask.bottom && text.right > ask.left && text.left < ask.right)
            out.push('over its button: ' + st.textContent);
        }
        return out;
      });
      expect(faults, at).toEqual([]);
    }
  });
