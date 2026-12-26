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

// The secrets in the settings of each level: which holds and where it is from,
// who asks for it, its form, and what goes wrong as it is saved or deleted.
import { test, expect, type Locator, type Page, type Request } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const ORG = 'mariadb-corporation';
const AT = `/r/${REPO}/settings/secrets`;
const DESK = { width: 1440, height: 900 };
const ONE = 'COVERITY_TOKEN';

const fixture = (page: Page, given: string) => page.request.post('/__fixture/secrets?' + given);
const card = (page: Page) => page.getByTestId('held');
const row = (page: Page, name: string) => card(page).locator(`[data-name="${name}"]`);
const form = (page: Page) => page.getByRole('form');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const edit = (page: Page, name = ONE) => button(page, 'Edit ' + name).click();
const said = (page: Page) => card(page).getByRole('status');
const value = (page: Page) => page.getByLabel('New value', { exact: true });
const events = (page: Page, name: string) => form(page).getByRole('checkbox', { name, exact: true });
const isV1 = (r: Request) => /\/api\/(repos\/\d+\/|orgs\/\d+\/)?secrets/.test(new URL(r.url()).pathname);

/** The changes the page asks for. */
function changes(page: Page) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (r) => {
    if (isV1(r) && r.method() !== 'GET')
      sent.push({ method: r.method(), path: new URL(r.url()).pathname, body: r.postDataJSON() });
  });
  return sent;
}
/** What becomes of the next change: done and not told, or neither. */
const lose = (page: Page, how: 'after' | 'before') =>
  page.route(
    /\/api\/repos\/\d+\/secrets/,
    async (r) => {
      if (how === 'after') await r.fetch();
      await r.abort();
    },
    { times: 1 },
  );

/** The user comes back to the window: the list is read again. */
const again = (page: Page) => page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));

async function open(page: Page, at = AT) {
  await page.goto(at);
  await card(page).waitFor();
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize(DESK);
});

test('tells which holds, where it is from, what it hides and who asks', async ({ page }) => {
  await open(page);
  await expect(card(page).getByRole('listitem')).toHaveCount(50);
  await expect(card(page)).toContainText('50, of them 33 set here');
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Secrets/ })).toHaveText(
    'Secrets50',
  );
  await expect(page.getByRole('navigation', { name: 'Sections' }).locator('a[href$="/secrets"]')).toHaveCount(1);
  await expect(row(page, 'CCACHE_S3_KEY')).toContainText(`Set here · instead of ${ORG} and the server`);
  await expect(row(page, 'AWS_ACCESS_KEY_ID')).toContainText('every event');
  await expect(row(page, 'AWS_ACCESS_KEY_ID')).toContainText('asked for by mtr');
  await expect(row(page, 'FUZZ_KEY')).toContainText('on 11.4');
  await expect(row(page, 'DOCKER_PASSWORD')).toContainText('only plugins/docker-buildx');
  await expect(row(page, 'DOCKER_PASSWORD')).toContainText('From the server');
  await expect(row(page, 'BENCH_DB_PASSWORD')).toContainText('nobody asks for it');
  await expect(row(page, ONE)).toContainText('For the weekly scan');
  // one of another level is not changed here
  await expect(button(page, 'Delete AWS_ACCESS_KEY_ID')).toHaveCount(0);
  await row(page, 'AWS_ACCESS_KEY_ID').getByRole('link', { name: ORG }).click();
  await expect(page).toHaveURL(`/o/${ORG}/settings/secrets#AWS_ACCESS_KEY_ID`);
  await expect(row(page, 'AWS_ACCESS_KEY_ID')).toHaveClass(/aim/);
  await expect(button(page, 'Edit AWS_ACCESS_KEY_ID')).toBeVisible();
});

test('finds one by its name or by who asks, and those nobody asks for', async ({ page }) => {
  await open(page);
  const find = page.getByRole('textbox', { name: 'Find a secret' });
  await find.fill('coverity');
  await expect(card(page).getByRole('listitem')).toHaveCount(2);
  await find.fill('packages');
  await expect(row(page, 'ARTIFACTORY_TOKEN')).toBeVisible();
  await find.fill('no such');
  await expect(card(page)).toContainText('None has “no such”.');
  await find.press('Escape');
  const odd = page.getByRole('button', { name: /nobody asks for$/ });
  const n = parseInt(await odd.innerText());
  await odd.click();
  await expect(card(page).getByRole('listitem')).toHaveCount(n);
  for (const text of await card(page).getByRole('listitem').allInnerTexts())
    expect(text).toContain('nobody asks for it');
  await odd.click();
  await expect(card(page).getByRole('listitem')).toHaveCount(50);
});

test('tells that a service gives more, and why it is not known who asks', async ({ page }) => {
  await fixture(page, 'mode=many&external=1&unsure=variables,branches');
  await open(page);
  await expect(card(page)).toContainText('A service outside the server gives more.');
  await expect(card(page)).toContainText('the files on stable-23.10 read the variables of a run (#712)');
  await expect(row(page, 'BENCH_DB_PASSWORD')).toContainText('not known who asks for it');
  await button(page, 'Delete BENCH_DB_PASSWORD').click();
  await expect(card(page).getByRole('group')).toContainText('It is not known who asks for it.');
});

test('what is typed waits for Save, and only that is sent; the value is shown nowhere', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await edit(page);
  await expect(form(page)).toContainText('On stable-23.10 coverity does.');
  await expect(value(page)).toBeFocused();
  await expect(value(page)).toHaveValue('');
  await value(page).fill('first line\nsecond line');
  await events(page, 'Cron').check();
  await page.getByLabel('Only for these images').fill('plugins/a, plugins/b');
  await page.waitForTimeout(300);
  expect(sent).toEqual([]);
  await button(page, 'Save').click();
  await expect(said(page)).toContainText(`${ONE} is saved.`);
  await expect(form(page)).toHaveCount(0);
  await expect(row(page, ONE)).toContainText('tag, release, cron');
  await expect(row(page, ONE)).toContainText('only plugins/a, plugins/b');
  await expect(button(page, 'Edit ' + ONE)).toBeFocused();
  expect(sent).toEqual([
    {
      method: 'PATCH',
      path: '/api/repos/2/secrets/' + ONE,
      body: {
        events: ['tag', 'release', 'cron'],
        images: ['plugins/a', 'plugins/b'],
        value: 'first line\nsecond line',
      },
    },
  ]);
  await edit(page);
  await expect(value(page)).toHaveValue('');
  expect(await page.content()).not.toContain('second line');
  // the value that is stored stays when none is typed
  await page.getByLabel('Note').fill('Ask bob');
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('Ask bob');
  expect(sent[1]!.body).toEqual({ note: 'Ask bob' });
});

test('an inherited one is replaced here with a value of its own, and holds again once that is deleted', async ({
  page,
}) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Replace DOCKER_PASSWORD').click();
  await expect(form(page)).toContainText('Another DOCKER_PASSWORD here');
  await expect(form(page)).toContainText('The one of the server is not copied.');
  await heardAgain(page);
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('It needs a value.');
  await expect(page.getByLabel('Value', { exact: true })).toBeFocused();
  await page.getByLabel('Value', { exact: true }).fill('x');
  await button(page, 'Save').click();
  await expect(row(page, 'DOCKER_PASSWORD')).toContainText('instead of the server');
  await expect(row(page, 'DOCKER_PASSWORD')).toContainText('Set here');
  expect(sent[0]!.body).toEqual({
    name: 'DOCKER_PASSWORD',
    value: 'x',
    events: ['push', 'pull_request'],
    images: ['plugins/docker-buildx'],
    note: '',
  });
  await heardAgain(page);
  await button(page, 'Delete DOCKER_PASSWORD').click();
  await expect(card(page).getByRole('group')).toContainText('Steps then get the one of the server.');
  await heardAgain(page);
  await card(page).getByRole('group').getByRole('button', { name: 'Delete' }).click();
  await expect(row(page, 'DOCKER_PASSWORD')).toContainText('From the server');
  await expect(said(page)).toHaveText('DOCKER_PASSWORD is deleted.');
});

test('a new one tells what is wrong, and leads to the one that is there', async ({ page }) => {
  await open(page);
  await button(page, 'Add a secret').click();
  await expect(page.getByLabel('Name', { exact: true })).toBeFocused();
  await events(page, 'Push').uncheck();
  await page.getByLabel('Only for these images').fill('https://a');
  await button(page, 'Save').click();
  await expect(page.getByLabel('Name', { exact: true })).toBeFocused();
  for (const text of [
    'It needs a name',
    'It needs a value',
    'Pick one at least',
    '“https://a” is not the name of an image',
  ])
    await expect(form(page)).toContainText(text);
  await page.getByLabel('Name', { exact: true }).fill('..');
  await expect(form(page)).toContainText('It cannot be named “.” or “..”.');
  await page.getByLabel('Name', { exact: true }).fill('codecov_token');
  await expect(form(page)).toContainText(`It takes the place of the one of ${ORG}.`);
  await page.getByLabel('Value', { exact: true }).fill('typed');
  await page.getByLabel('Name', { exact: true }).fill(ONE.toLowerCase());
  await page.getByLabel('Note').fill('mine');
  await page.getByLabel('Only for these images').fill('');
  await events(page, 'Cron').check();
  await form(page).getByRole('button', { name: 'Change that one' }).click();
  await expect(form(page).getByRole('heading')).toHaveText(ONE);
  // what was typed is kept, what was not is of that one
  await expect(value(page)).toHaveValue('typed');
  await expect(page.getByLabel('Note')).toHaveValue('mine');
  await expect(events(page, 'Cron')).toBeChecked();
});

test('two clicks at one place save once and delete once', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await page.route(/\/api\/repos\/\d+\/secrets/, async (r) => {
    await new Promise((ok) => setTimeout(ok, 300));
    await r.continue();
  });
  const twice = async (name: string) => {
    const b = (await button(page, name).last().boundingBox())!;
    const [x, y] = [b.x + b.width / 2, b.y + b.height / 2];
    await page.mouse.click(x, y);
    await page.mouse.click(x, y);
  };
  await edit(page);
  await value(page).fill('x');
  await button(page, 'Save').scrollIntoViewIfNeeded();
  await twice('Save');
  await expect(button(page, 'Saving…')).toBeVisible();
  await expect(said(page)).toContainText('is saved');
  await button(page, 'Delete ' + ONE).click();
  await expect(button(page, 'Keep')).toBeFocused();
  await expect(card(page).getByRole('group')).toContainText(
    'coverity on stable-23.10 asks for it, and fails without it.',
  );
  await twice('Delete');
  await expect(said(page)).toHaveText(`${ONE} is deleted.`);
  await page.waitForTimeout(400);
  expect(sent.map((s) => s.method)).toEqual(['PATCH', 'DELETE']);
  await expect(card(page).getByRole('listitem')).toHaveCount(49);
});

test('two clicks at the place of Delete in the row delete nothing', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  const b = (await button(page, 'Delete ' + ONE).boundingBox())!;
  await page.mouse.dblclick(b.x + b.width / 2, b.y + b.height / 2);
  await expect(card(page).getByRole('group')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(card(page).getByRole('group')).toHaveCount(0);
  // the first of the row, or the one that was clicked last
  await expect(row(page, ONE).locator('.dos button:focus')).toHaveCount(1);
  expect(sent).toEqual([]);
});

test('what somebody else changed meanwhile is told, and not written over unseen', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await edit(page);
  await events(page, 'Cron').check();
  await page.getByLabel('Note').fill('mine');
  await fixture(page, `events=${ONE}:push`);
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText(
    'Somebody else changed it too: it is for push now. Save again to have yours.',
  );
  expect(sent).toEqual([]);
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('tag, release, cron');
  // of another field it is kept
  await edit(page);
  await page.getByLabel('Note').fill('again');
  await fixture(page, `events=${ONE}:manual`);
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('again');
  await expect(row(page, ONE)).toContainText('manual');
  expect(sent.at(-1)!.body).toEqual({ note: 'again' });
});

test('one that somebody else deleted meanwhile keeps its form, and is made anew with a value', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await edit(page);
  await page.getByLabel('Note').fill('mine');
  await fixture(page, 'gone=' + ONE);
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('Somebody else deleted it meanwhile.');
  await expect(page.getByLabel('Note')).toHaveValue('mine');
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('It needs a value.');
  await page.getByLabel('Value', { exact: true }).fill('x');
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('mine');
  expect(sent.map((s) => s.method)).toEqual(['POST']);
});

test('one that somebody else made meanwhile is not written over', async ({ page }) => {
  await open(page);
  await button(page, 'Add a secret').click();
  await page.getByLabel('Name', { exact: true }).fill('NEW_ONE');
  await page.getByLabel('Value', { exact: true }).fill('mine');
  await fixture(page, 'made=NEW_ONE');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('somebody else made one of this name meanwhile');
  await form(page).getByRole('button', { name: 'Change that one' }).click();
  await expect(value(page)).toHaveValue('mine');
  await expect(events(page, 'Tag')).toBeChecked();
});

test('a refusal tells why and keeps what is typed; so does a deletion', async ({ page }) => {
  await open(page);
  await page.request.post('/__fixture/settings?mode=refused');
  await edit(page);
  await value(page).fill('typed');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toHaveText(
    'It was not saved. You need push access to the repository for that.',
  );
  await expect(value(page)).toHaveValue('typed');
  await button(page, 'Cancel').click();
  await button(page, 'Delete ' + ONE).click();
  await button(page, 'Delete').click();
  await expect(card(page).getByRole('alert')).toContainText('It was not deleted.');
  await page.request.post('/__fixture/settings?mode=admin');
  await button(page, 'Delete').click();
  await expect(row(page, ONE)).toHaveCount(0);
});

test('a lost answer is looked into; of a value it is told that this is not known', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await edit(page);
  await page.getByLabel('Note').fill('there');
  await lose(page, 'after');
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('there');
  await edit(page);
  await value(page).fill('x');
  await lose(page, 'after');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('It is not known whether it was saved.');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  await button(page, 'Delete ' + ONE).click();
  await lose(page, 'after');
  await button(page, 'Delete').click();
  await expect(said(page)).toHaveText(`${ONE} is deleted.`);
  expect(sent.map((s) => s.method)).toEqual(['PATCH', 'PATCH', 'PATCH', 'DELETE']);
});

test('leaving asks for what is typed; one on its way is told on the next page if it fails', async ({ page }) => {
  await open(page);
  await edit(page);
  await value(page).fill('typed');
  const crons = page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Crons/ });
  await crons.click();
  const asks = page.getByRole('group', { name: 'Leave without saving?' });
  await expect(asks).toContainText(`What you typed of ${ONE} is lost.`);
  await asks.getByRole('button', { name: 'Stay' }).click();
  await expect(value(page)).toHaveValue('typed');
  await heardAgain(page);
  let answer = () => {};
  const held = new Promise<void>((ok) => (answer = ok));
  await page.route(/\/api\/repos\/\d+\/secrets/, async (r) => {
    await held;
    await r.fulfill({ status: 500, contentType: 'text/plain', body: 'the store does not answer' });
  });
  await button(page, 'Save').click();
  await expect(button(page, 'Saving…')).toBeVisible();
  await crons.click();
  await expect(page).toHaveURL(/\/crons$/);
  answer();
  const told = page.locator('.over-page');
  await expect(told).toContainText(`“${ONE}” was not changed in ${REPO}. The store does not answer.`);
  await told.getByRole('link', { name: 'Open it' }).click();
  await expect(card(page)).toBeVisible();
  await expect(told).toHaveCount(0);
});

test('a failure is told also when it comes as the next page is loaded', async ({ page }) => {
  await open(page);
  await edit(page);
  await value(page).fill('typed');
  let load = () => {};
  const slow = new Promise<void>((ok) => (load = ok));
  await page.route(/assets\/.*(routes-|pulls-)[^/]*\.js/, async (r) => {
    await slow;
    await r.continue();
  });
  let answer = () => {};
  const held = new Promise<void>((ok) => (answer = ok));
  await page.route(/\/api\/repos\/\d+\/secrets/, async (r) => {
    await held;
    await r.fulfill({ status: 500, contentType: 'text/plain', body: 'the store does not answer' });
  });
  await button(page, 'Save').click();
  await expect(button(page, 'Saving…')).toBeVisible();
  await page
    .locator('.rail')
    .getByRole('link', { name: /^Pull requests/ })
    .click();
  answer();
  await expect(page.locator('.over-page')).toContainText(`“${ONE}” was not changed in ${REPO}.`);
  load();
  await expect(page).toHaveURL(/\/pulls/);
  await expect(page.locator('.over-page')).toContainText('The store does not answer.');
});

test('Escape puts what is typed aside, and nothing else is opened over it', async ({ page }) => {
  await open(page);
  await edit(page);
  await expect(value(page)).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(form(page)).toHaveCount(0);
  await edit(page);
  await value(page).fill('typed');
  await page.keyboard.press('Escape');
  const aside = page.getByRole('group', { name: `${ONE} is not saved.` });
  await expect(aside).toBeVisible();
  await expect(button(page, 'Edit COVERITY_EMAIL')).toHaveAttribute('aria-disabled', 'true');
  await button(page, 'Edit COVERITY_EMAIL').click({ force: true });
  await expect(form(page)).toHaveCount(0);
  await aside.getByRole('button', { name: 'Go on' }).click();
  await expect(value(page)).toHaveValue('typed');
  await button(page, 'Cancel').click();
  await expect(aside).toHaveCount(0);
  await edit(page, 'COVERITY_EMAIL');
  await expect(value(page)).toHaveValue('');
});

test('each has its address, and so has each field', async ({ page }) => {
  await open(page, AT + '#ZULIP_TOKEN');
  await expect(row(page, 'ZULIP_TOKEN')).toHaveClass(/aim/);
  await expect(row(page, 'ZULIP_TOKEN')).toBeInViewport();
  await row(page, 'VAULT_ROLE').getByRole('link', { name: 'VAULT_ROLE' }).click();
  await expect(page).toHaveURL(AT + '#VAULT_ROLE');
  await expect(row(page, 'VAULT_ROLE')).toHaveClass(/aim/);
  await page.goto('about:blank');
  await page.goto(AT + `#${ONE}/events`);
  await expect(events(page, 'Push')).toBeFocused();
  await page.goto('about:blank');
  await page.goto(AT + '#AWS_ACCESS_KEY_ID/note');
  await expect(form(page)).toContainText('Another AWS_ACCESS_KEY_ID here');
  await expect(page.getByLabel('Note')).toBeFocused();
  await page.goto('about:blank');
  await page.goto(AT + '?new');
  await expect(page.getByLabel('Name', { exact: true })).toBeFocused();
  await page.goto('about:blank');
  await page.goto(AT + '#NO_SUCH/value');
  await expect(said(page)).toHaveText('There is no NO_SUCH here.');
  await expect(form(page)).toHaveCount(0);
  // a name may be anything
  await fixture(page, 'made=' + encodeURIComponent('+new'));
  await fixture(page, 'made=a%2Fb');
  for (const name of ['+new', 'a/b']) {
    await page.goto('about:blank');
    await page.goto(AT);
    await row(page, name).getByRole('link', { name, exact: true }).click();
    const url = page.url();
    await page.goto('about:blank');
    await page.goto(url);
    await expect(row(page, name)).toHaveClass(/aim/);
    await expect(form(page)).toHaveCount(0);
  }
  await button(page, 'Delete a/b').click();
  await heardAgain(page);
  await button(page, 'Delete').click();
  await expect(row(page, 'a/b')).toHaveCount(0);
});

test('who may not push does not see them, nor that there are any', async ({ page }) => {
  await page.request.post('/__fixture/settings?mode=reader');
  await page.goto(AT);
  await expect(page.locator('.stg')).toContainText('Only who may push to the repository sees its secrets.');
  await expect(card(page)).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Sections' })).not.toContainText('Secrets');
  await page.goto(`/o/${ORG}/settings/secrets`);
  await expect(page.locator('.stg')).toContainText('Only admins of the organization see its secrets.');
  await page.goto('/settings/server/secrets');
  await expect(page.getByTestId('settings')).toHaveCount(0);
});

test('one that cannot be read is told, and read again; none is told too', async ({ page }) => {
  await fixture(page, 'mode=down');
  await page.goto(AT);
  await expect(page.getByRole('alert')).toContainText('The secrets could not be read.');
  await fixture(page, 'mode=none');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(card(page)).toContainText('No secrets yet.');
  await button(page, 'Add a secret').click();
  await page.getByLabel('Name', { exact: true }).fill('FIRST');
  await page.getByLabel('Value', { exact: true }).fill('x');
  await button(page, 'Save').click();
  await expect(card(page)).toContainText('1, all set here');
});

test('a value that is typed oddly', async ({ page }) => {
  await open(page);
  await edit(page);
  await value(page).fill(' \n');
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('It is nothing but white space.');
  await value(page).fill('token\n');
  await expect(value(page)).toHaveAccessibleDescription('It ends with a line break, and steps get that too.');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
});

test('a list that is refused later stays, with what is typed', async ({ page }) => {
  for (const [at, status] of [
    [`/o/${ORG}/settings/secrets`, 401],
    [AT, 404],
  ] as const) {
    await open(page, at);
    const name = at === AT ? ONE : 'AWS_ACCESS_KEY_ID';
    await edit(page, name);
    await value(page).fill('typed');
    const lists = /\/api\/(v2\/)?(repos|orgs)\/\d+\/secrets(\?|$)/;
    await page.route(lists, (r) => (r.request().method() === 'GET' ? r.fulfill({ status, body: '' }) : r.fallback()));
    await button(page, 'Save').click();
    await expect(form(page).getByRole('alert')).toContainText('It was not saved.');
    if (status === 401) await expect(form(page).getByRole('alert')).toContainText('You are signed out');
    await expect(value(page)).toHaveValue('typed');
    await page.unroute(lists);
    await button(page, 'Save').click();
    await expect(said(page)).toContainText('is saved');
  }
});

test('its form stays where it is, and the focus too, as somebody else deletes the secret', async ({ page }) => {
  await open(page);
  await edit(page);
  await page.getByLabel('Note').fill('');
  await page.keyboard.type('mi');
  await fixture(page, 'gone=' + ONE);
  await again(page);
  await expect(form(page)).toContainText('Somebody else deleted it meanwhile.');
  await expect(page.getByLabel('Note')).toBeFocused();
  await page.keyboard.type('ne');
  await expect(page.getByLabel('Note')).toHaveValue('mine');
  await expect(page.getByLabel('Value', { exact: true })).toHaveValue('');
  // between those it was between
  const near = await card(page)
    .getByRole('listitem')
    .evaluateAll((all) => all.map((e) => (e.querySelector('form') ? 'form' : (e as HTMLElement).dataset.name)));
  expect(near[near.indexOf('form') - 1]).toBe('COVERITY_EMAIL');
  await button(page, 'Cancel').click();
  await expect(row(page, ONE)).toHaveCount(0);
  await expect(card(page).getByRole('list')).toBeFocused();
});

test('what others changed besides is taken into the form, not written back', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await edit(page);
  await page.getByLabel('Note').fill('mine');
  await fixture(page, `events=${ONE}:manual`);
  await again(page);
  await expect(events(page, 'Manual')).toBeChecked();
  await expect(events(page, 'Tag')).not.toBeChecked();
  await expect(page.getByLabel('Note')).toHaveValue('mine');
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('manual');
  expect(sent.map((s) => s.body)).toEqual([{ note: 'mine' }]);
});

test('an inherited one that somebody else has replaced meanwhile is changed instead', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Replace DOCKER_PASSWORD').click();
  await page.getByLabel('Value', { exact: true }).fill('mine');
  await fixture(page, 'made=DOCKER_PASSWORD');
  await heardAgain(page);
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('somebody else made one of this name meanwhile');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('button', { name: 'Change that one' })).toBeFocused();
  await form(page).getByRole('button', { name: 'Change that one' }).click();
  await expect(value(page)).toHaveValue('mine');
  await expect(events(page, 'Tag')).toBeChecked();
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('is saved');
  expect(sent.map((s) => [s.method, s.body])).toEqual([
    ['POST', expect.anything()],
    ['PATCH', { value: 'mine' }],
  ]);
});

test('one that is there after a lost answer may be of somebody else: the value is saved again', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Add a secret').click();
  await page.getByLabel('Name', { exact: true }).fill('NEW_ONE');
  await page.getByLabel('Value', { exact: true }).fill('mine');
  await lose(page, 'after');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('it may be of somebody else');
  await expect(value(page)).toHaveValue('mine');
  await button(page, 'Save').click();
  await expect(said(page)).toHaveText('NEW_ONE is saved. Pipelines get it from their next start on.');
  expect(sent.map((s) => [s.method, s.body])).toEqual([
    ['POST', expect.anything()],
    ['PATCH', { value: 'mine' }],
  ]);
});

test('Escape stays on the page and in the field; a question of one that goes is over', async ({ page }) => {
  await open(page);
  await edit(page);
  await page.getByLabel('Note').fill('typed');
  await page
    .getByRole('navigation', { name: 'Sections' })
    .getByRole('link', { name: /^Crons/ })
    .click();
  await expect(button(page, 'Stay')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('group', { name: 'Leave without saving?' })).toHaveCount(0);
  await expect(page.getByLabel('Note')).toBeFocused();
  await button(page, 'Cancel').click();
  await button(page, 'Delete ' + ONE).click();
  await expect(button(page, 'Keep')).toBeFocused();
  await fixture(page, 'gone=' + ONE);
  await again(page);
  await expect(row(page, ONE)).toHaveCount(0);
  await expect(said(page)).toHaveText(`Somebody else has deleted ${ONE}.`);
  await expect(card(page).getByRole('list')).toBeFocused();
  await edit(page, 'COVERITY_EMAIL');
  await expect(form(page)).toBeVisible();
});

test('nothing is taken in while it is saved; after a deletion the list has the focus', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await edit(page);
  await value(page).fill('x');
  let answer = () => {};
  const held = new Promise<void>((ok) => (answer = ok));
  await page.route(/\/api\/repos\/\d+\/secrets/, async (r) => {
    await held;
    await r.continue();
  });
  await button(page, 'Save').click();
  await expect(button(page, 'Saving…')).toBeVisible();
  await events(page, 'Cron').click();
  await expect(events(page, 'Cron')).not.toBeChecked();
  await value(page).focus();
  await page.keyboard.type('more');
  await expect(value(page)).toHaveValue('x');
  answer();
  await expect(said(page)).toContainText('is saved');
  expect(sent.map((s) => s.body)).toEqual([{ value: 'x' }]);
  await button(page, 'Delete ' + ONE).click();
  await button(page, 'Delete').click();
  await expect(said(page)).toHaveText(`${ONE} is deleted.`);
  await expect(card(page).getByRole('list')).toBeFocused();
});

test('a change at one level is told at once at the others', async ({ page }) => {
  await open(page);
  await expect(row(page, 'AWS_ACCESS_KEY_ID')).toContainText('every event');
  await row(page, 'AWS_ACCESS_KEY_ID').getByRole('link', { name: ORG }).click();
  await button(page, 'Delete AWS_ACCESS_KEY_ID').click();
  await button(page, 'Delete').click();
  await expect(said(page)).toHaveText('AWS_ACCESS_KEY_ID is deleted.');
  await page.goBack();
  await expect(page).toHaveURL(AT);
  await expect(row(page, ONE)).toBeVisible();
  await expect(row(page, 'AWS_ACCESS_KEY_ID')).toHaveCount(0);
});

for (const [at, path, words] of [
  [`/o/${ORG}/settings/secrets`, '/api/orgs/1/secrets', `Any step of every repository of ${ORG}`],
  ['/settings/you/secrets', '/api/orgs/2/secrets', 'Any step of your own repositories'],
  ['/settings/server/secrets', '/api/secrets', 'Any step of every repository on the server'],
] as const)
  test(`are set, changed and deleted at ${at}`, async ({ page }) => {
    const sent = changes(page);
    await open(page, at);
    await button(page, 'Add a secret').click();
    await expect(form(page)).toContainText(words);
    await page.getByLabel('Name', { exact: true }).fill('A_NEW? 1');
    await page.getByLabel('Value', { exact: true }).fill('x');
    await button(page, 'Save').click();
    await expect(row(page, 'A_NEW? 1')).toContainText('Set here');
    await edit(page, 'A_NEW? 1');
    await events(page, 'Tag').check();
    await button(page, 'Save').click();
    await expect(row(page, 'A_NEW? 1')).toContainText('push, tag');
    await button(page, 'Delete A_NEW? 1').click();
    await expect(card(page).getByRole('group')).toContainText('who asks is told in the settings of each');
    await button(page, 'Delete').click();
    await expect(row(page, 'A_NEW? 1')).toHaveCount(0);
    expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual([
      'POST ' + path,
      `PATCH ${path}/A_NEW%3F%201`,
      `DELETE ${path}/A_NEW%3F%201`,
    ]);
  });

for (const width of [360, 390])
  test(`on a phone of ${width} its form is a sheet, whose text is kept`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await open(page);
    const menu = () => button(page, 'More for ' + ONE).click();
    // low on the page as well as high its menu has the width of the window
    await button(page, 'More for ' + ONE).evaluate((e) => e.scrollIntoView({ block: 'end' }));
    await menu();
    expect((await page.getByRole('menuitem', { name: 'Delete…' }).boundingBox())!.width).toBeGreaterThan(width - 40);
    await page.getByRole('menuitem', { name: 'Edit' }).click();
    const sheet = page.getByRole('dialog', { name: ONE });
    await expect(value(page)).toBeFocused();
    await value(page).fill('typed');
    await page.goBack();
    await expect(sheet).toHaveCount(0);
    await expect(page).toHaveURL(AT);
    const aside = page.getByRole('group', { name: `${ONE} is not saved.` });
    await expect(aside).toBeInViewport();
    await aside.getByRole('button', { name: 'Go on' }).click();
    await expect(value(page)).toHaveValue('typed');
    await button(page, 'Save').click();
    await expect(sheet).toHaveCount(0);
    await expect(said(page)).toContainText('is saved');
    await menu();
    await page.getByRole('menuitem', { name: 'Delete…' }).click();
    await expect(button(page, 'Keep')).toBeFocused();
    await expect(card(page).getByRole('group')).toBeInViewport();
    await button(page, 'Delete').click();
    await expect(row(page, ONE)).toHaveCount(0);
  });

for (const width of [360, 390, 820, 1440])
  test(`has room for all of it at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await fixture(page, 'mode=many&external=1&unsure=variables');
    await page.goto(AT + '?new');
    await button(page, 'Save').click();
    const wide = () => page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    /** Of what a finger aims at, what is lower than it needs. */
    const low = (of: string) =>
      page.locator(of).evaluateAll((all) =>
        all
          .filter((e) => e.checkVisibility())
          .map((e) => ({
            what: e.textContent,
            // a link has the room around it too
            h: Math.max(e.getBoundingClientRect().height, parseFloat(getComputedStyle(e, '::after').height) || 0),
          }))
          .filter((e) => e.h < 44),
      );
    expect(await wide()).toBeLessThanOrEqual(0);
    if (width < 1180) expect(await low('form :is(button, .ck, input:not([type=checkbox]), textarea)')).toEqual([]);
    await button(page, 'Cancel').click();
    await expect(card(page)).toBeVisible();
    expect(await wide()).toBeLessThanOrEqual(0);
    if (width < 1180) expect(await low('.held :is(button, a, label)')).toEqual([]);
    // nothing of a row goes over what is beside it
    const cut = await card(page)
      .locator('.h-r > div')
      .evaluateAll((all) => all.filter((e) => e.scrollWidth > e.clientWidth + 1).map((e) => e.textContent));
    expect(cut).toEqual([]);
  });

for (const width of [360, 390])
  test(`a name of 60 letters is within the sheets and the line of what was done at ${width}`, async ({ page }) => {
    const long = 'LONG'.repeat(15);
    await page.setViewportSize({ width, height: 844 });
    await fixture(page, 'made=' + long);
    await page.goto(AT);
    const sheet = page.getByRole('dialog');
    const within = async (of: Locator) => {
      expect(await of.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    };
    await button(page, 'More for ' + long).click();
    await within(sheet);
    await expect(sheet.getByRole('button', { name: 'Close' })).toBeInViewport({ ratio: 1 });
    await page.getByRole('menuitem', { name: 'Edit' }).click();
    await expect(form(page)).toBeVisible();
    await within(sheet);
    await expect(sheet.getByRole('button', { name: 'Close' })).toBeInViewport({ ratio: 1 });
    await page.getByLabel('Note').fill('of a phone');
    await button(page, 'Save').click();
    await expect(said(page)).toContainText(long + ' is saved');
    await within(said(page));
  });

test('the words can be read in each theme', async ({ page }) => {
  await fixture(page, 'mode=many&external=1');
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto('about:blank');
    await page.goto(AT + '?new');
    await button(page, 'Save').click();
    for (const of of [
      '.h-r small',
      '.h-r .src',
      '.h-r small.no',
      '.h-n p',
      '.fm .er',
      '.fm .hp',
      '.bx',
      '.own.n',
      '.ck',
    ])
      expect(await contrast(page.locator('.stg ' + of).first()), `${theme} ${of}`).toBeGreaterThanOrEqual(4.5);
    await button(page, 'Cancel').click();
    await button(page, 'Delete ' + ONE).click();
    expect(await contrast(page.locator('.h-q p').first()), theme + ' question').toBeGreaterThanOrEqual(4.5);
    expect(await contrast(page.locator('.h-q .bad')), theme + ' Delete').toBeGreaterThanOrEqual(4.5);
  }
});

test.describe('a session that ends', () => {
  const login = (page: Page, given: string) => page.request.post('/__fixture/login?' + given);
  test.afterEach(async ({ page }) => {
    await login(page, '');
    await page.request.post('/__fixture/tokens?as=');
  });

  test('while a value is typed: it stays, and is saved after a login in another tab', async ({ page, context }) => {
    await open(page);
    await edit(page);
    await value(page).fill('typed');
    await login(page, 'out=1');
    await button(page, 'Save').click();
    const told = form(page).getByRole('alert');
    await expect(told).toContainText('It was not saved. You are signed out: sign in again in another tab');
    await expect(page.locator('.over-out')).toBeHidden();
    // who comes back to it is not led away
    await again(page);
    await expect(value(page)).toHaveValue('typed');

    const tab = context.waitForEvent('page');
    await told.getByRole('link', { name: 'sign in again in another tab' }).click();
    await expect((await tab).getByRole('link', { name: /^Sign in with/ })).toBeVisible();
    expect(new URL((await tab).url()).searchParams.get('return_to')).toBe(AT);
    await login(page, 'csrf=another');
    await (await tab).close();
    await button(page, 'Save').click();
    await expect(said(page)).toContainText('is saved');
    await expect(page).toHaveURL(new RegExp(AT));
  });

  test('and another who signs in: nothing is sent for them, and it is told who it is', async ({ page }) => {
    await open(page);
    await edit(page);
    await value(page).fill('typed');
    await login(page, 'out=1');
    await button(page, 'Save').click();
    const told = form(page).getByRole('alert');
    await expect(told).toContainText('You are signed out');
    const sent = changes(page);
    await page.request.post('/__fixture/tokens?as=bob');
    await login(page, 'csrf=of-bob');
    for (let n = 0; n < 2; n++) {
      await button(page, 'Save').click();
      await expect(told).toContainText('It was not saved. Now bob is signed in, and this page is of ');
    }
    await expect(told.getByRole('link', { name: 'sign out in another tab' })).toHaveAttribute('href', '/logout');
    await expect(value(page)).toHaveValue('typed');
    expect(sent).toEqual([]);
    // the one the page is of is back
    await page.request.post('/__fixture/tokens?as=');
    await login(page, 'csrf=another');
    await button(page, 'Save').click();
    await expect(said(page)).toContainText('is saved');
    expect(sent).toHaveLength(1);
  });

  test('is told over a page that does not tell it, and the next page leads to the login', async ({ page }) => {
    await open(page);
    await edit(page);
    await value(page).fill('typed');
    await login(page, 'out=1');
    await button(page, 'Save').click();
    await expect(form(page).getByRole('alert')).toContainText('You are signed out');
    await button(page, 'Cancel').click();
    await expect(page.locator('.over-out')).toContainText('You are signed out: ');
    // who comes back signed in is told it no more
    await login(page, 'csrf=another');
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await expect(page.locator('.over-out')).toHaveCount(0);

    await edit(page);
    await value(page).fill('typed');
    await login(page, 'out=1');
    await button(page, 'Save').click();
    await expect(form(page).getByRole('alert')).toContainText('You are signed out');
    await button(page, 'Cancel').click();
    await page
      .getByRole('link', { name: /^Pipelines/ })
      .first()
      .click();
    await expect(page).toHaveURL(/\/login\?return_to=/);
  });
});
