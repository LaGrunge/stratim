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

// A pipeline started by hand: what will start is told before, the start leads
// to the new pipeline, and a run is repeated with one change in three presses.
// cspell:ignore lostrun requestfailed tsan ubsan
import { test, expect, type Locator, type Page, type Request } from '@playwright/test';
import { contrast } from './contrast.ts';
import { endsWhileAway, session, signsInElsewhere } from './session.ts';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const RUN = REPO + '/run';
/** a cron's, with TIER=full, SUITE and a token */
const CRON = 4516;

type Mode = 'whole' | 'slow' | 'down' | 'denied' | 'moved' | 'cancels' | 'refused' | 'broken' | 'empty' | 'no-deploys';
const mode = (page: Page, m: Mode) => page.request.post('/__fixture/run?mode=' + m);

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await mode(page, 'whole');
});
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await mode(page, 'whole');
});

const answer = (page: Page) => page.getByTestId('run-answer');
const start = (page: Page) => page.getByTestId('run-start');
const says = (page: Page) => page.getByTestId('run-says');
const branch = (page: Page) => page.getByTestId('run-branch');
const tier = (page: Page) => page.locator('#param-TIER');
/** on: the target of a deployment */
const told = (page: Page, workflows: number, on = '') =>
  expect(answer(page).getByRole('heading', { level: 2 })).toHaveText(
    `It will start ${workflows} workflows${on && ` on ${on}`}`,
  );
const search = (page: Page) => new URL(page.url()).search;

/** What the start sends. */
const sent = (page: Page) =>
  page.waitForRequest((r) => r.method() === 'POST' && /\/api\/v2\/repos\/2\/pipelines$/.test(r.url()));

test('tells what will start, and goes to the new pipeline', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await expect(answer(page)).toContainText('only if TIER == "full"');
  await expect(answer(page)).toContainText('only on crons');
  await tier(page).focus();
  await tier(page).selectOption('full');
  await told(page, 5);
  await expect(says(page)).toHaveText('5 workflows+mtr-full · TIER set');
  // the control changed keeps the focus
  await expect(tier(page)).toBeFocused();
  await expect(page).toHaveURL(/run\?v\.TIER=full$/);
  await page.getByLabel('Message').fill('nightly again');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({ variables: { TIER: 'full' }, message: 'nightly again' });
  await expect(page).toHaveURL(new RegExp(REPO + '/p/\\d+$'));
  await expect(page.getByRole('heading', { level: 1 })).toContainText('nightly again');
});

test('the address opens the same form, and only what was changed is in it', async ({ page }) => {
  await page.goto(RUN + '?branch=develop&workflow=packages&v.SANITIZER=asan&v.SERVER_BRANCH=11.8');
  await told(page, 2);
  await expect(page.locator('#param-SANITIZER')).toHaveValue('asan');
  await expect(says(page)).toContainText('SANITIZER and SERVER_BRANCH set');
  await page.getByRole('button', { name: 'reset SERVER_BRANCH' }).click();
  await expect(page.locator('#param-SERVER_BRANCH')).toBeFocused();
  await expect(page.locator('#param-SERVER_BRANCH')).toHaveValue('');
  await page.locator('#param-SANITIZER').selectOption('none');
  await expect(page).toHaveURL(/run\?branch=develop&workflow=packages$/);
  await expect(says(page)).toContainText('on develop');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({ branch: 'develop', workflow: 'packages' });
});

test('a run is repeated with one change in three presses, its secret not in the address', async ({ page }) => {
  await page.goto(`${REPO}/p/${CRON}`);
  await page.getByTestId('more').click();
  await page.getByTestId('run-again').click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Run a pipeline as #${CRON}`);
  await told(page, 5);
  await expect(says(page)).toContainText('+mtr-full · 3 variables set');
  expect(search(page)).toBe(`?from=${CRON}`);
  await tier(page).selectOption('light');
  await told(page, 4);
  await expect(page).toHaveURL(new RegExp(`from=${CRON}&`));
  expect(search(page)).not.toContain('TOKEN');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON().variables).toEqual({ SUITE: 'long', UPLOAD_TOKEN: 'abc' });
  await expect(page).toHaveURL(/\/p\/\d+$/);
});

test('the values of a run to repeat are asked for again, and told if they stay away', async ({ page }) => {
  let hidden = 1;
  await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    if (hidden-- > 0) delete p.variables;
    await route.fulfill({ response: res, json: p });
  });
  const missing = page.getByText('The values of its variables are not told to you: SUITE, TIER, UPLOAD_TOKEN.');
  await page.goto(`${RUN}?from=${CRON}`);
  await expect(tier(page)).toHaveValue('full');
  await expect(missing).toHaveCount(0);
  hidden = Infinity;
  await page.reload();
  await expect(missing).toBeVisible();
  await expect(tier(page)).toHaveValue('light');
});

test('a run to repeat that could not be read is read again, with what was changed meanwhile', async ({ page }) => {
  let up = false;
  await page.route(/\/api\/v2\/pipelines\/\d+$/, (r) => (up ? r.fallback() : r.abort()));
  await page.goto(`${RUN}?from=${CRON}`);
  const note = page.locator('.lostrun');
  await expect(note).toContainText(
    `#${CRON} could not be read: The server cannot be reached. The form has the defaults.`,
  );
  await tier(page).selectOption('full');
  const retry = note.getByRole('button', { name: 'Try again' });
  await retry.click();
  await expect(note).toContainText('could not be read');
  await expect(tier(page), 'the form stays').toHaveValue('full');
  up = true;
  await retry.click();
  await expect(note).toHaveCount(0);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Run a pipeline as #${CRON}`);
  await expect(tier(page)).toHaveValue('full');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON().variables).toEqual({ SUITE: 'long', TIER: 'full', UPLOAD_TOKEN: 'abc' });
});

test('a run to repeat that comes with the connection fills only what nobody touched', async ({ page, context }) => {
  let up = false;
  await page.route(/\/api\/v2\/pipelines\/\d+$/, (r) => (up ? r.fallback() : r.abort()));
  await page.goto(`${RUN}?from=${CRON}&without=SUITE`);
  const note = page.locator('.lostrun');
  await expect(note).toContainText('could not be read');
  // chosen, though it is the default
  await tier(page).selectOption('full');
  await tier(page).selectOption('light');
  const message = page.getByLabel('Message');
  await message.fill('typed by hand');
  await context.setOffline(true);
  up = true;
  await context.setOffline(false);
  await expect(note).toHaveCount(0);
  await expect(message).toHaveValue('typed by hand');
  await expect(message).toBeFocused();
  await expect(tier(page)).toHaveValue('light');
  const request = sent(page);
  await start(page).click();
  const { message: said, variables } = (await request).postDataJSON();
  expect(said).toBe('typed by hand');
  expect(variables).toEqual({ UPLOAD_TOKEN: 'abc' });
});

test('a lost start is sent again as it was, though the run to repeat was read meanwhile', async ({ page, context }) => {
  let up = false;
  await page.route(/\/api\/v2\/pipelines\/\d+$/, (r) => (up ? r.fallback() : r.abort()));
  await page.goto(`${RUN}?from=${CRON}`);
  await expect(page.locator('.lostrun')).toContainText('could not be read');
  await told(page, 4);
  await page.route(/\/repos\/2\/pipelines$/, (r) => (r.request().method() === 'POST' ? r.abort() : r.fallback()));
  const first = sent(page);
  await start(page).click();
  await expect(says(page)).toContainText('Not known whether it started');
  await context.setOffline(true);
  up = true;
  await context.setOffline(false);
  await expect(page.locator('.lostrun')).toHaveCount(0);
  await expect(says(page)).toContainText('Not known whether it started');
  await page.unroute(/\/repos\/2\/pipelines$/);
  const again = sent(page);
  await start(page).click();
  expect((await again).postDataJSON()).toEqual((await first).postDataJSON());
  expect((await again).headers()['idempotency-key']).toBe((await first).headers()['idempotency-key']);
});

test('says which pipeline it cancels, with a way to it', async ({ page }) => {
  await mode(page, 'cancels');
  await page.goto(RUN);
  const cancels = page.getByTestId('run-cancels');
  await expect(cancels).toContainText(/It will cancel #\d+, started by hand on stable-23\.10/);
  await expect(cancels.getByRole('link')).toHaveAttribute('href', /\/p\/\d+$/);
  await expect(says(page)).toContainText('cancels #4310');
  // over the list, where it is seen first
  const [above, list] = [await cancels.boundingBox(), await answer(page).getByRole('list').boundingBox()];
  expect(above!.y).toBeLessThan(list!.y);
});

test('a branch is found and chosen by keys', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await branch(page).focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Branch' });
  await expect(dialog.getByRole('status')).toHaveText('50 of 412 branches');
  await expect(page.getByLabel('Find a branch')).toBeFocused();
  await page.keyboard.type('mcol-60');
  await expect(dialog.getByRole('status')).toHaveText('3 of 412 branches');
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(branch(page)).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.type('develop');
  await page.keyboard.press('Enter');
  await expect(branch(page)).toContainText('develop');
  await expect(branch(page)).toBeFocused();
  await expect(page.locator('#param-SANITIZER')).toBeVisible();
});

test('what the files or the fields have wrong is told in the form', async ({ page }) => {
  // forced: Start is told to be off, and a press says why
  let posts = 0;
  page.on('request', (r) => {
    if (r.method() === 'POST' && /\/repos\/2\/pipelines$/.test(r.url())) posts++;
  });
  // a file that cannot be read: its name, the way to it, and nothing starts
  await page.goto(RUN + '?branch=MCOL-6012-rollup');
  await expect(answer(page)).toContainText('It cannot start as it is');
  await expect(answer(page)).toContainText('.woodpecker/mtr.yaml');
  const file = answer(page).getByRole('link', { name: 'Open the file' });
  await expect(file).toHaveAttribute('href', /\/blob\/.*mtr\.yaml$/);
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await start(page).click({ force: true });
  await expect(answer(page)).toBeFocused();

  // nothing runs by hand there
  await page.goto(RUN + '?branch=10.6-docs');
  await expect(answer(page)).toContainText('It would start nothing');

  // a value that is not allowed: Start leads to it
  await page.goto(RUN + '?branch=develop&v.SANITIZER=ubsan');
  await expect(page.getByTestId('param-SANITIZER')).toContainText('ubsan is not one of none, asan, tsan.');
  await start(page).click({ force: true });
  await expect(page.locator('#param-SANITIZER')).toBeFocused();
  await page.locator('#param-SANITIZER').selectOption('tsan');
  await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');

  // a branch that is not there
  await page.goto(RUN + '?branch=gone');
  await expect(page.locator('#run-at')).toContainText('The repository has no branch gone.');
  await start(page).click({ force: true });
  await expect(branch(page)).toBeFocused();
  expect(posts).toBe(0);
});

test('a parameter the other branch does not have is told, and is the same after a reload', async ({ page }) => {
  await page.goto(RUN + '?v.TIER=full');
  await told(page, 5);
  await branch(page).click();
  await page.keyboard.type('develop');
  await page.keyboard.press('Enter');
  const group = page.getByRole('group', { name: 'Variable TIER' });
  for (const again of [false, true]) {
    if (again) await page.reload();
    await told(page, 3);
    await expect(group).toContainText('No workflow that runs declares it');
    await expect(says(page)).toContainText('TIER set');
    await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
  }
  await group.getByRole('button', { name: 'Take out TIER' }).click();
  await expect(group).toHaveCount(0);
  await expect(page.getByTestId('run-add')).toBeFocused();
});

test('a variable of one’s own is added; one like a secret stays out of the address', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('MTR_SUITE');
  await page.keyboard.press('Tab');
  await page.keyboard.type('main');
  await expect(page).toHaveURL(/v\.MTR_SUITE=main/);
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toHaveValue('');
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('MY_TOKEN');
  await page.keyboard.press('Tab');
  await page.keyboard.type('hush');
  await expect(page.getByRole('group', { name: 'Variable MY_TOKEN' })).toContainText('not in the address');
  await expect(page.getByRole('group', { name: 'Variable MTR_SUITE' })).not.toContainText('not in the address');
  await expect(page.getByRole('main').getByRole('link', { name: 'Secrets', exact: true })).toHaveAttribute(
    'href',
    /^\/r\/[^/]+\/[^/]+\/settings\/secrets$/,
  );
  await expect(says(page)).toContainText('MTR_SUITE and MY_TOKEN set');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({ variables: { MTR_SUITE: 'main', MY_TOKEN: 'hush' } });
  await expect(page).toHaveURL(/\/p\/\d+$/);
  await page.goBack();
  await expect(page).toHaveURL(/v\.MTR_SUITE=main/);
  expect(page.url()).not.toMatch(/TOKEN|hush/);
});

test('a value that is not in the address is asked about before the form is left, and stays when the session ends', async ({
  page,
}) => {
  await session(page);
  await page.goto(RUN);
  await told(page, 4);
  const secrets = page.getByRole('main').getByRole('link', { name: 'Secrets', exact: true });
  const leaving = page.getByRole('group', { name: 'Leave without starting it?' });
  // all of it is in the address: back brings it
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toHaveValue('');
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('MTR_SUITE');
  await page.keyboard.press('Tab');
  await page.keyboard.type('main');
  await expect(page).toHaveURL(/v\.MTR_SUITE=main/);
  await secrets.click();
  await expect(page).toHaveURL(/\/settings\/secrets$/);
  await page.goBack();
  await told(page, 4);

  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toHaveValue('');
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('MY_TOKEN');
  await page.keyboard.press('Tab');
  await page.keyboard.type('hush');
  await secrets.click();
  await expect(leaving).toContainText('MY_TOKEN is not in the address, and lost with the page.');
  await expect(leaving.getByRole('button', { name: 'Stay' })).toBeFocused();
  const [stay, leave] = await Promise.all(
    ['Stay', 'Leave'].map((name) => leaving.getByRole('button', { name }).boundingBox()),
  );
  expect([leave!.y, leave!.height]).toEqual([stay!.y, stay!.height]);
  await page.keyboard.press('Enter');
  await expect(leaving).toHaveCount(0);
  await endsWhileAway(page);
  await expect(page.getByLabel('Name').last()).toHaveValue('MY_TOKEN');
  await signsInElsewhere(page);
  await secrets.click();
  await leaving.getByRole('button', { name: 'Leave' }).click();
  await expect(page).toHaveURL(/\/settings\/secrets$/);
});

test('who may no longer start leaves without a question', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await page.route('**/pipelines/preview', (r) =>
    r.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'no push access' } } }),
  );
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('MY_TOKEN');
  await page.keyboard.press('Tab');
  await page.keyboard.type('hush');
  await expect(page.getByTestId('run-start')).toHaveCount(0);
  await page.getByRole('main').getByRole('link').first().click();
  await expect(page).not.toHaveURL(/\/run(\?|$)/);
});

test('what looks like a secret is in no address, history entry or link that is copied', async ({ page }) => {
  await page.addInitScript(() => {
    const seen: string[] = [];
    Object.assign(window, { seen });
    for (const how of ['pushState', 'replaceState'] as const) {
      const was = history[how].bind(history);
      history[how] = (state, title, url) => {
        seen.push(JSON.stringify(state) + String(url));
        was(state, title, url);
      };
    }
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: async (text: string) => void seen.push('copied ' + text) },
    });
  });
  const seen = async () => {
    const links = await page.locator('a').evaluateAll((all) => all.map((a) => (a as HTMLAnchorElement).href));
    const all = await page.evaluate(() => (window as unknown as { seen: string[] }).seen);
    return [page.url(), ...links, ...all].join('\n');
  };
  // one that came with the address leaves it
  await page.goto(RUN + '?v.PLAIN=shown&v.privateKey=hush');
  await told(page, 4);
  await expect(page).toHaveURL(/run\?v\.PLAIN=shown$/);
  for (const name of ['SSHKEY', 'accesskey', 'DB_PWD']) {
    await page.getByTestId('run-add').click();
    await expect(page.getByLabel('Name').last()).toBeFocused();
    await page.keyboard.type(name);
    await page.keyboard.press('Enter');
    await page.keyboard.type('hush');
    await expect(page.getByRole('group', { name: 'Variable ' + name })).toContainText('not in the address');
  }
  await page.waitForTimeout(500);
  expect(await seen()).toContain('PLAIN=shown');
  expect(await seen()).not.toContain('hush');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON().variables).toMatchObject({ privateKey: 'hush', SSHKEY: 'hush' });
  await expect(page).toHaveURL(/\/p\/\d+$/);
  await page.getByTestId('more').click();
  await page.getByRole('menuitem', { name: 'Copy link' }).click();
  await expect.poll(seen).toContain('copied http');
  expect(await seen()).not.toContain('hush');
  await page.goBack();
  await expect(page).toHaveURL(/run\?v\.PLAIN=shown$/);
  expect(await seen()).not.toContain('hush');
});

test('a name half typed is not in the address, whatever its value', async ({ page }) => {
  await page.addInitScript(() => {
    const seen: string[] = [];
    Object.assign(window, { seen });
    const was = history.replaceState.bind(history);
    history.replaceState = (state, title, url) => {
      seen.push(String(url));
      was(state, title, url);
    };
  });
  const seen = () => page.evaluate(() => (window as unknown as { seen: string[] }).seen.join('\n'));
  await page.goto(RUN);
  await told(page, 4);
  await page.getByTestId('run-add').click();
  const [name, value] = [page.getByLabel('Name').last(), page.getByLabel('Value').last()];
  // the form gives the name the focus a frame later
  await expect(name).toBeFocused();
  await value.fill('hush');
  await name.focus();
  await page.keyboard.type('NPM_TOK', { delay: 20 });
  await page.waitForTimeout(600);
  await page.keyboard.type('EN');
  // left at once, before the typing rested
  await page.keyboard.press('Tab');
  await page.waitForTimeout(600);
  expect(await seen()).not.toMatch(/NPM|hush/);
  // another name is there once it is left
  await name.fill('PLAIN');
  await page.waitForTimeout(600);
  expect(await seen()).not.toContain('PLAIN');
  await value.focus();
  await expect(page).toHaveURL(/v\.PLAIN=hush$/);
  expect(await seen()).not.toMatch(/NPM|v\.P[A-Z]{0,3}=/);
});

test('Enter leaves a value of one line as it is, Shift+Enter breaks it', async ({ page }) => {
  await page.goto(RUN + '?branch=develop');
  const server = page.locator('#param-SERVER_BRANCH');
  const hint = page.getByTestId('param-SERVER_BRANCH').getByText('Shift+Enter adds a line');
  await expect(hint).toBeHidden();
  await server.focus();
  await expect(hint).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(server).toHaveValue('');
  await page.keyboard.type('11.8');
  await page.keyboard.press('Enter');
  await expect(server).toHaveValue('11.8');
  await page.locator('#param-PKG_SUFFIX').focus();
  await page.keyboard.type('a');
  await page.keyboard.press('Shift+Enter');
  await page.keyboard.type('b');
  await page.keyboard.press('Enter');
  await page.keyboard.type('c');
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('LIST');
  await page.keyboard.press('Enter');
  await page.keyboard.type('x');
  await page.keyboard.press('Enter');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON().variables).toEqual({ SERVER_BRANCH: '11.8', PKG_SUFFIX: 'a\nb\nc', LIST: 'x' });
});

test('the list of branches cannot be loaded: the form stays, a name can be typed', async ({ page }) => {
  let fail = true;
  await page.route(/\/Branches-.*\.js/, (r) => (fail ? r.abort() : r.fallback()));
  await page.goto(RUN);
  await told(page, 4);
  await page.getByLabel('Message').fill('for the report');
  await branch(page).click();
  const dialog = page.getByRole('dialog', { name: 'Branch' });
  await expect(dialog.getByRole('alert')).toContainText(
    'The branches cannot be listed. A file of the page did not come.',
    {
      timeout: 10_000,
    },
  );
  await dialog.getByLabel('Name of a branch').fill('develop');
  await page.keyboard.press('Enter');
  await expect(branch(page)).toContainText('develop');
  await told(page, 3);
  await expect(page.getByLabel('Message')).toHaveValue('for the report');
  await branch(page).click();
  await dialog.getByRole('alert').waitFor();
  fail = false;
  await dialog.getByRole('button', { name: 'Try again' }).click();
  await expect(dialog.getByRole('status')).toHaveText('50 of 412 branches');
  await expect(page.getByLabel('Message')).toHaveValue('for the report');
});

test('the list of branches is of a new version: it says what brings it', async ({ page }) => {
  await page.route(/\/Branches-.*\.js/, (r) => r.fulfill({ status: 404, body: 'not found' }));
  await page.route(`**${RUN}*`, (r) =>
    r.request().resourceType() === 'fetch'
      ? r.fulfill({ contentType: 'text/html', body: '<script type="module" data-page src="/assets/index-new.js">' })
      : r.fallback(),
  );
  await page.goto(RUN);
  await page.getByLabel('Message').fill('typed by hand');
  await branch(page).click();
  const alert = page.getByRole('dialog', { name: 'Branch' }).getByRole('alert');
  await expect(alert).toContainText('There is a new version of the page. Load the page again to list them.');
  await expect(alert.getByRole('button')).toHaveCount(0);
  await expect(page.getByLabel('Message')).toHaveValue('typed by hand');
});

test('what was told of the form as it was is not told of another', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  // the answer of another branch does not stand in
  await mode(page, 'slow');
  await branch(page).click();
  await page.keyboard.type('develop');
  await page.keyboard.press('Enter');
  await expect(says(page)).toContainText('Reading the files');
  await expect(answer(page)).not.toContainText('It will start 4');
  await mode(page, 'whole');
  await expect(answer(page)).toContainText('It will start 3 workflows', { timeout: 10_000 });
  // nor the refusal of a start, or of another choice
  await mode(page, 'refused');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText('It did not start');
  await page.locator('#param-SANITIZER').selectOption('asan');
  await expect(page.getByTestId('run-error')).toHaveCount(0);
  await page.route('**/pipelines/preview', (r) =>
    r.request().postDataJSON().workflow
      ? r.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'not this one' } } })
      : r.fallback(),
  );
  await mode(page, 'whole');
  await page.locator('#run-workflow').selectOption('packages');
  await expect(answer(page)).toContainText('Not this one.');
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await page.locator('#run-workflow').selectOption('');
  await told(page, 3);
  await expect(answer(page)).not.toContainText('Not this one.');
  await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
});

test('starts with the defaults while the files are still read', async ({ page }) => {
  await mode(page, 'slow');
  await page.goto(RUN);
  await expect(start(page)).toContainText('Start with defaults');
  await expect(answer(page)).toContainText(/\d+ s so far\. You can start it all the same\./);
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({});
  await expect(start(page)).toHaveText('Starting…');
  await expect(page).toHaveURL(/\/p\/\d+$/, { timeout: 10_000 });
});

test('the forge down is no error of the files: Start stays', async ({ page }) => {
  await mode(page, 'down');
  await page.goto(RUN);
  await expect(answer(page)).toContainText('The forge did not answer as it should: try again.');
  await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
  await mode(page, 'whole');
  await page.getByTestId('run-read').click();
  await told(page, 4);
});

test('who may only read is told so instead of the form', async ({ page }) => {
  await mode(page, 'denied');
  await page.goto(RUN);
  await expect(page.getByTestId('run-no-right')).toContainText(
    'You can read this repository, not start its pipelines.',
  );
  await expect(start(page)).toHaveCount(0);
});

test('a start refused is told, the form as it was', async ({ page }) => {
  await mode(page, 'refused');
  await page.goto(RUN + '?v.TIER=full');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText(/It did not start.*would run/);
  await expect(start(page)).toBeFocused();
  await expect(tier(page)).toHaveValue('full');
});

test('sent again after no answer, it is the same start', async ({ page }) => {
  const seen: string[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push(r.request().headers()['idempotency-key'] ?? '');
    return seen.length === 1 ? r.abort() : r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText(/It is not known whether it started.*it starts once/);
  await expect(says(page)).toContainText('Not known whether it started');
  await expect(page.getByText('It did not start')).toHaveCount(0);
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(seen).toHaveLength(2);
  expect(seen[0]).toBeTruthy();
  expect(seen[1]).toBe(seen[0]);
});

test('after a reload it is the same start, with its message, and still told', async ({ page }) => {
  const seen: { key?: string; body: unknown }[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push({ key: r.request().headers()['idempotency-key'], body: r.request().postDataJSON() });
    return seen.length === 1 ? r.abort() : r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await tier(page).selectOption('full');
  await page.getByLabel('Message').fill('for the report');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText('it starts once');
  await expect(page).toHaveURL(/v\.TIER=full/);
  await page.reload();
  await expect(page.getByLabel('Message')).toHaveValue('for the report');
  await expect(page.getByTestId('run-error')).toContainText(/It is not known whether it started.*it starts once/);
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(seen).toHaveLength(2);
  expect(seen[1]).toEqual(seen[0]);
  // its end is known: nothing is told of it any more
  await page.goto(RUN);
  await told(page, 4);
  await expect(page.getByTestId('run-error')).toHaveCount(0);
});

for (const who of ['another login', 'nobody known'])
  test(`the message of a start without an answer is not told to ${who}`, async ({ page }) => {
    await page.route('**/api/v2/repos/2/pipelines', (r) =>
      r.request().method() === 'POST' ? r.abort() : r.fallback(),
    );
    await page.goto(RUN);
    await told(page, 4);
    await page.getByLabel('Message').fill('for my eyes');
    await start(page).click();
    await expect(page.getByTestId('run-error')).toContainText('it starts once');
    await page.route('**/api/v2/whoami', async (r) => {
      if (who === 'nobody known') return r.fulfill({ status: 500, body: '' });
      const answer = await r.fetch();
      const json = await answer.json();
      await r.fulfill({ response: answer, json: { ...json, user: { ...json.user, login: 'somebody' } } });
    });
    const read = page.waitForResponse('**/api/v2/whoami');
    await page.reload();
    await read;
    // without a login nothing can be asked
    if (who === 'another login') await told(page, 4);
    await expect(page.getByTestId('run-error')).toHaveCount(who === 'nobody known' ? 1 : 0);
    await expect(page.getByLabel('Message')).toHaveValue('');
  });

test('another can be started though the answer to the first was lost', async ({ page }) => {
  const seen: (string | undefined)[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push(r.request().headers()['idempotency-key']);
    return seen.length === 1 ? r.abort() : r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await start(page).click();
  await page.getByTestId('run-another').click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(seen).toHaveLength(2);
  expect(seen[1]).not.toBe(seen[0]);
});

test('a variable that is added has the focus at once: it takes it from nothing that is typed after', async ({
  page,
}) => {
  await page.goto(RUN);
  await told(page, 4);
  // a browser that is slow to draw
  await page.evaluate(() => {
    const later = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (f) => window.setTimeout(() => later(f), 300);
  });
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toBeFocused({ timeout: 200 });
  await page.keyboard.type('UPLOAD');
  await page.keyboard.press('Tab');
  await page.keyboard.type('a');
  await page.waitForTimeout(400);
  await page.keyboard.type('bc');
  await expect(page.getByLabel('Name').last()).toHaveValue('UPLOAD');
  await expect(page.getByLabel('Value').last()).toHaveValue('abc');
});

test('a start with a value the address does not tell is another one after a reload', async ({ page }) => {
  const seen: (string | undefined)[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push(r.request().headers()['idempotency-key']);
    return r.abort();
  });
  await page.goto(RUN);
  await told(page, 4);
  const fill = async () => {
    await page.getByTestId('run-add').click();
    await page.getByLabel('Name').last().fill('UPLOAD_TOKEN');
    await page.getByLabel('Value').last().fill('abc');
  };
  await fill();
  const fault = page.getByTestId('run-error');
  for (let i = 0; i < 2; i++) {
    await start(page).click();
    await expect(fault).toContainText('it starts once');
    await expect.poll(() => seen.length).toBe(i + 1);
  }
  expect(seen[1]).toBe(seen[0]);
  await page.reload();
  await told(page, 4);
  await expect(fault).toContainText('It was started with another form');
  await fill();
  await expect(fault).toContainText('It was started with another form');
});

test('the same address is another form once the run to repeat cannot be read', async ({ page }) => {
  const seen: (string | undefined)[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push(r.request().headers()['idempotency-key']);
    return seen.length === 1 ? r.abort() : r.fallback();
  });
  await page.goto(`${RUN}?from=${CRON}`);
  await told(page, 5);
  await start(page).click();
  const fault = page.getByTestId('run-error');
  await expect(fault).toContainText('it starts once');
  await page.route(/\/api\/v2\/pipelines\/\d+$/, (r) => r.fulfill({ status: 500, body: '' }));
  await page.reload();
  await expect(page.getByText('The form has the defaults.')).toBeVisible();
  await expect(fault).toContainText('It was started with another form');
  await start(page).click();
  await expect.poll(() => seen.length).toBe(2);
  expect(seen[1]).toBeTruthy();
  expect(seen[1]).not.toBe(seen[0]);
});

test('another is not started while the form has a fault, and the first stays known', async ({ page }) => {
  const seen: (string | undefined)[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push(r.request().headers()['idempotency-key']);
    return r.abort();
  });
  await page.goto(RUN + '?branch=develop&v.SANITIZER=tsan');
  await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
  await start(page).click();
  const fault = page.getByTestId('run-error');
  await expect(fault).toContainText('it starts once');
  // the file declares other values since
  await page.route('**/api/v2/repos/2/pipelines/preview', async (r) => {
    const res = await r.fetch();
    await r.fulfill({ response: res, body: (await res.text()).replaceAll('"tsan"', '"ubsan"') });
  });
  await page.reload();
  await expect(page.getByTestId('param-SANITIZER')).toContainText('is not one of');
  await page.getByTestId('run-another').click();
  await expect(page.locator('#param-SANITIZER')).toBeFocused();
  await expect(fault).toContainText('it starts once');
  expect(seen).toHaveLength(1);
  await start(page).click();
  await expect.poll(() => seen.length).toBe(2);
  expect(seen[1]).toBe(seen[0]);
});

test('the values of a start without an answer are not kept', async ({ page }) => {
  await page.route('**/api/v2/repos/2/pipelines', (r) => (r.request().method() === 'POST' ? r.abort() : r.fallback()));
  await page.goto(`${RUN}?from=${CRON}`);
  await told(page, 5);
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText('it starts once');
  const kept = await page.evaluate(() => sessionStorage.getItem('stratim.requests'));
  expect(kept).toContain('run/2/');
  for (const value of ['abc', 'long', 'UPLOAD_TOKEN']) expect(kept).not.toContain(value);
});

test('after no answer a changed form is told to make a second pipeline', async ({ page }) => {
  const seen: { key?: string; message?: string }[] = [];
  let lose = true;
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push({ key: r.request().headers()['idempotency-key'], message: r.request().postDataJSON().message });
    return lose ? r.abort() : r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await start(page).click();
  const fault = page.getByTestId('run-error');
  await expect(fault).toContainText('it starts once');
  for (const change of ['message', 'field']) {
    if (change === 'message') await page.getByLabel('Message').fill('other');
    else await tier(page).selectOption('full');
    await expect(fault).toContainText('a start now may make a second pipeline');
    await expect(fault).not.toContainText('it starts once');
    await expect(says(page)).toContainText('May be a second pipeline');
    await expect(fault.getByRole('link', { name: 'pipelines of stable-23.10' })).toHaveAttribute(
      'href',
      /\/pipelines\?repo=.*columnstore-engine&branch=stable-23\.10$/,
    );
    // as it was: the promise is back
    if (change === 'message') await page.getByLabel('Message').fill('');
    else await page.getByRole('button', { name: 'reset TIER' }).click();
    await expect(fault).toContainText('it starts once');
  }
  // the first is sent again as it was, also where the form could not start by now
  await page.route('**/pipelines/preview', (r) =>
    r.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'not now' } } }),
  );
  await start(page).click();
  await expect(fault).toContainText('it starts once');
  await page.unroute('**/pipelines/preview');
  expect(seen[1]).toEqual(seen[0]);
  await page.getByLabel('Message').fill('other');
  lose = false;
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(seen).toHaveLength(3);
  expect(seen[2]!.message).toBe('other');
  expect(seen[2]!.key).not.toBe(seen[0]!.key);
});

test('a refusal before it is looked at says nothing of the start without an answer', async ({ page }) => {
  const seen: string[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push(r.request().headers()['idempotency-key'] ?? '');
    if (seen.length === 1) return r.abort();
    if (seen.length === 2)
      return r.fulfill({ status: 429, json: { error: { code: 'overloaded', message: 'too many requests' } } });
    return r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText('it starts once');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText(/It is not known.*Too many requests.*it starts once/);
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(new Set(seen).size).toBe(1);
});

test('the page of the pipeline is loaded while it is started', async ({ page }) => {
  let go = () => {};
  const wait = new Promise<void>((done) => (go = done));
  await page.route('**/api/v2/repos/2/pipelines', async (r) => {
    if (r.request().method() === 'POST') await wait;
    await r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  const chunk = page.waitForResponse((r) => /\/r\._owner\._repo\.p\._number-.*\.js$/.test(r.url()));
  await start(page).click();
  await chunk;
  go();
  await expect(page).toHaveURL(/\/p\/\d+$/);
});

test('the forge silent at a start: nothing was made, and why', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await mode(page, 'down');
  await start(page).click();
  const why = page.getByTestId('run-error');
  await expect(why).toContainText('It did not start');
  await expect(why).toContainText('The forge did not answer as it should: try again.');
  await expect(why).not.toContainText('it starts once');
  await mode(page, 'whole');
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
});

test('sent again after the files were read, it is the same start', async ({ page }) => {
  const seen: { key?: string; body: unknown }[] = [];
  await page.route('**/api/v2/repos/2/pipelines', (r) => {
    if (r.request().method() !== 'POST') return r.fallback();
    seen.push({ key: r.request().headers()['idempotency-key'], body: r.request().postData() });
    return seen.length === 1 ? r.abort() : r.fallback();
  });
  let answer = () => {};
  const wait = new Promise<void>((done) => (answer = done));
  await page.route('**/pipelines/preview', async (r) => {
    await wait;
    await r.fallback();
  });
  await page.goto(RUN + '?v.SUITE=long&v.TIER=full&empty=EXTRA');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText('it starts once');
  answer();
  await told(page, 5);
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(seen).toHaveLength(2);
  expect(seen[1]).toEqual(seen[0]);
});

test('an answer that comes late leaves one where one has gone', async ({ page }) => {
  let answer = () => {};
  const wait = new Promise<void>((done) => (answer = done));
  await page.route('**/api/v2/repos/2/pipelines', async (r) => {
    if (r.request().method() === 'POST') await wait;
    await r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await start(page).click();
  await expect(start(page)).toHaveText('Starting…');
  await page.getByRole('link', { name: /^Stats/ }).click();
  await expect(page).toHaveURL('/stats');
  const done = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/repos/2/pipelines'));
  answer();
  await done;
  await page.waitForTimeout(300);
  await expect(page).toHaveURL('/stats');
});

test('the preview and the start are asked for with the same variables', async ({ page }) => {
  await page.goto(RUN + '?v.TIER=full&v.SUITE=long&empty=EXTRA');
  await told(page, 5);
  const asked = page.waitForRequest((r) => r.url().endsWith('/pipelines/preview'));
  await page.locator('#run-workflow').selectOption('docs');
  const variables = { TIER: 'full', SUITE: 'long', EXTRA: '' };
  expect((await asked).postDataJSON().variables).toEqual(variables);
  // docs does not take TIER: it is told, and can be taken out
  await expect(page.getByRole('group', { name: 'Variable TIER' })).toContainText('No workflow that runs declares it');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({ workflow: 'docs', variables });
});

test('Enter in no field starts it: Ctrl+Enter does', async ({ page }) => {
  let posts = 0;
  page.on('request', (r) => {
    if (r.method() === 'POST' && /\/repos\/2\/pipelines$/.test(r.url())) posts++;
  });
  await page.goto(RUN + '?branch=develop');
  await told(page, 3);
  // nothing typed, then nothing found
  await branch(page).click();
  await expect(page.getByLabel('Find a branch')).toBeFocused();
  await expect(page.getByRole('dialog', { name: 'Branch' }).getByRole('status')).toHaveText('50 of 412 branches');
  await page.keyboard.press('Enter');
  await page.keyboard.type('no such branch');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('dialog', { name: 'Branch' }).getByRole('status')).toHaveText(
    'No branch has this in its name.',
  );
  await page.keyboard.press('Escape');
  await page.locator('#param-SERVER_BRANCH').press('Enter');
  await page.getByLabel('Message').press('Enter');
  await page.getByTestId('run-add').click();
  await expect(page.getByLabel('Name').last()).toBeFocused();
  await page.keyboard.type('EXTRA');
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Value').last()).toBeFocused();
  await expect(page.getByLabel('Value').last()).toHaveValue('');
  await page.waitForTimeout(200);
  expect(posts).toBe(0);
  await expect(page).toHaveURL(new RegExp(RUN));
  await expect(start(page).locator('kbd')).toBeVisible();
  await page.keyboard.press('Control+Enter');
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(posts).toBe(1);
});

test('Start pressed twice sends it once', async ({ page }) => {
  let posts = 0;
  page.on('request', (r) => {
    if (r.method() === 'POST' && /\/repos\/2\/pipelines$/.test(r.url())) posts++;
  });
  await page.goto(RUN);
  await told(page, 4);
  await start(page).evaluate((b: HTMLButtonElement) => {
    b.click();
    b.click();
  });
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(posts).toBe(1);
});

test('a value of several lines is shown and sent as it is', async ({ page }) => {
  await page.goto(
    `${RUN}?branch=develop&v.PKG_SUFFIX=${encodeURIComponent('a\nb')}&v.LIST=${encodeURIComponent('x\ny\nz')}`,
  );
  await told(page, 3);
  const suffix = page.locator('#param-PKG_SUFFIX');
  await expect(suffix).toHaveValue('a\nb');
  const value = page.getByRole('group', { name: 'Variable LIST' }).getByLabel('Value');
  await expect(value).toHaveValue('x\ny\nz');
  const height = async () => (await value.boundingBox())!.height;
  const before = await height();
  expect(before).toBeGreaterThan(70);
  await value.focus();
  await page.keyboard.press('Control+End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('w');
  expect(await height()).toBeGreaterThan(before);
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON().variables).toEqual({ PKG_SUFFIX: 'a\nb', LIST: 'x\ny\nz\nw' });
});

test('a preview whose answer was lost is asked for again by itself', async ({ page }) => {
  let asked = 0;
  await page.route('**/pipelines/preview', (r) => {
    asked++;
    if (asked === 1) return r.abort('failed');
    return asked === 2 ? r.fulfill({ status: 502, body: 'Bad Gateway' }) : r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  expect(asked).toBe(3);

  // three times is enough, till the network is there again
  asked = 0;
  await page.unroute('**/pipelines/preview');
  await page.route('**/pipelines/preview', (r) => (asked++, r.abort('failed')));
  await page.goto(RUN);
  await expect(answer(page)).toContainText('You can start it all the same');
  expect(asked).toBe(3);
  await page.unroute('**/pipelines/preview');
  // as the browser tells it: a container without a network is never online
  await page.evaluate(() => ['offline', 'online'].forEach((e) => window.dispatchEvent(new Event(e))));
  await told(page, 4);
});

test('what refuses the start too keeps it off, with the reason', async ({ page }) => {
  let status = 409;
  await page.route('**/pipelines/preview', (r) =>
    status === 200
      ? r.fallback()
      : r.fulfill({ status, json: { error: { code: 'x', message: 'the repo is not active' } } }),
  );
  for (status of [409, 404]) {
    await page.goto(RUN);
    await expect(answer(page)).toContainText('The repo is not active.');
    await expect(answer(page)).not.toContainText('You can start it all the same');
    await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  }
  for (status of [429, 500]) {
    await page.goto(RUN);
    await expect(answer(page)).toContainText('You can start it all the same');
    await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
  }
  status = 404;
  await page.goto(RUN);
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  status = 200;
  await page.getByTestId('run-read').click();
  await told(page, 4);
  await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
  // refused as it is read again, with the answer before still there
  await page.clock.install();
  await page.reload();
  await told(page, 4);
  status = 409;
  await page.clock.fastForward(61_000);
  await expect(answer(page)).toContainText('It could not be read again. The repo is not active.');
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
});

test('a change of the form, or leaving it, aborts the preview asked for before', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await mode(page, 'slow');
  const asked: string[] = [];
  const aborted: string[] = [];
  const note = (to: string[]) => (r: Request) => {
    if (r.url().endsWith('/pipelines/preview')) to.push((r.postDataJSON() as { workflow: string }).workflow);
  };
  page.on('request', note(asked));
  page.on('requestfailed', note(aborted));
  await page.locator('#run-workflow').selectOption('docs');
  await expect.poll(() => asked).toEqual(['docs']);
  expect(aborted).toEqual([]);
  await page.locator('#run-workflow').selectOption('mtr');
  await expect.poll(() => asked).toEqual(['docs', 'mtr']);
  await expect.poll(() => aborted).toEqual(['docs']);
  await page.getByRole('link', { name: /^Stats/ }).click();
  await expect.poll(() => aborted).toEqual(['docs', 'mtr']);
});

test('the answer to the form as it was is dimmed until the new one is in', async ({ page }) => {
  await page.goto(RUN);
  await told(page, 4);
  await mode(page, 'slow');
  await tier(page).selectOption('full');
  await expect(says(page)).toContainText('Reading…');
  await expect(answer(page).locator('.old')).toHaveCSS('opacity', '0.5');
  await expect(answer(page)).toContainText(/\d s so far/);
  await told(page, 5);
  await expect(answer(page).locator('.old')).toHaveCount(0);
  await expect(says(page)).toContainText('5 workflows');
});

test('an answer that comes after a newer one is not taken', async ({ page }) => {
  let answerOld = () => {};
  const wait = new Promise<void>((done) => (answerOld = done));
  await page.route('**/pipelines/preview', async (r) => {
    if (r.request().postDataJSON().workflow === 'docs') await wait;
    await r.fallback();
  });
  await page.goto(RUN);
  await told(page, 4);
  await page.locator('#run-workflow').selectOption('docs');
  await expect(says(page)).toContainText('Reading…');
  await page.locator('#run-workflow').selectOption('mtr');
  await told(page, 2);
  answerOld();
  await page.waitForTimeout(300);
  await told(page, 2);
  await expect(says(page)).toContainText('2 workflows');
});

test('a branch that moves on is read anew each minute', async ({ page }) => {
  await page.clock.install();
  await page.goto(RUN);
  await told(page, 4);
  await expect(page.locator('#run-at')).toContainText('At its newest commit');
  await mode(page, 'moved');
  await page.clock.fastForward(61_000);
  await expect(page.locator('#run-at')).toContainText('It has moved on meanwhile');
});

test('a repository that is not there is told apart from one not read', async ({ page }) => {
  let status = 404;
  await page.route(/\/api\/v2\/repos\?repo=/, (r) =>
    r.fulfill({ status, json: { error: { code: 'x', message: 'the disk is full' } } }),
  );
  await page.goto('/r/nobody/nothing/run');
  await expect(page.getByTestId('run-no-right')).toContainText('There is no repository nobody/nothing here');
  status = 500;
  await page.reload();
  await expect(page.getByText('The repository could not be read.')).toBeVisible();
  await expect(page.getByTestId('run-no-right')).toHaveCount(0);
});

test('a pull request leads to the form on its branch, one of a fork does not', async ({ page }) => {
  await page.goto('/pulls');
  const open = async (number: number) => {
    const row = page.getByTestId('pull-' + number);
    await row.getByRole('button', { name: `Details of #${number}` }).click();
    return row.getByTestId('pull-details');
  };
  let details = await open(3312);
  await expect(details.getByTestId('run-branch')).toHaveAttribute('href', new RegExp(`${RUN}\\?branch=feat/`));
  details = await open(3318);
  await expect(details).toContainText('Its branch is in a fork');
  await expect(details.getByTestId('run-branch')).toHaveCount(0);
});

for (const fork of [false, true])
  test(`CI is ${fork ? 'not run by hand on the branch of a fork' : 'run by hand on the branch of a pull request'}`, async ({
    page,
  }) => {
    await page.route(/\/api\/v2\/pulls\?/, async (route) => {
      const res = await route.fetch();
      const list = await res.json();
      for (const p of list.items)
        if (p.number === 3301) Object.assign(p, { head: null, workflows: [], bucket: 'rerun_ci', from_fork: fork });
      await route.fulfill({ response: res, json: list });
    });
    await page.goto('/');
    const run = page.getByTestId('run-ci');
    if (fork) {
      await expect(page.getByTestId('pull-3301').getByRole('link', { name: /^Push/ })).toBeVisible();
      await expect(run).toHaveCount(0);
    } else await expect(run).toHaveAttribute('href', new RegExp(`${RUN}\\?branch=feat/mcol-5401`));
  });

test('a run of a fork is not repeated here, and why is told', async ({ page }) => {
  await page.goto(REPO + '/p/4524');
  await page.getByTestId('more').click();
  const item = page.getByTestId('run-again');
  await expect(item).toHaveAttribute('aria-disabled', 'true');
  await expect(item).toContainText('its branch is in a fork');
  await item.click({ force: true });
  await expect(page).toHaveURL(/\/p\/4524/);
  await page.goto(RUN + '?from=4524');
  await expect(page.getByText('#4524 ran on a branch of a fork')).toBeVisible();
  await expect(branch(page)).toContainText('stable-23.10');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Run a pipeline');
});

test('a run of a pull request is repeated on its source branch, with its workflow', async ({ page }) => {
  await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    await route.fulfill({
      response: res,
      json: { ...p, branch: 'stable-23.10', source_branch: 'develop', picked_workflow: 'packages' },
    });
  });
  await page.goto(`${RUN}?from=${CRON}&without=TIER,SUITE,UPLOAD_TOKEN`);
  await told(page, 2);
  await expect(branch(page)).toContainText('develop');
  await expect(page.locator('#run-workflow')).toHaveValue('packages');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({ branch: 'develop', workflow: 'packages' });
});

test('the lists and a branch lead to the form', async ({ page }) => {
  await page.goto('/pipelines');
  await page.getByTestId('run-new').click();
  const dialog = page.getByRole('dialog', { name: 'Run a pipeline of' });
  await dialog.getByRole('link', { name: /columnstore/ }).click();
  await expect(page).toHaveURL(new RegExp(RUN + '$'));
  await page.goto('/pipelines?repo=mariadb-corporation/mariadb-columnstore-engine');
  await expect(page.locator('a[data-testid="run-new"]')).toHaveAttribute('href', new RegExp(RUN));
  await page.goto('/main');
  await page.locator(`a[href*="${RUN}"]`).first().click();
  await told(page, 4);
});

test('Start stays in view on a wide screen', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 700 });
  await page.goto(RUN + '?branch=develop&workflow=packages');
  await told(page, 2);
  await expect(start(page)).toBeInViewport({ ratio: 1 });
});

test('its text can be read in every theme', async ({ page }) => {
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto(RUN + '?branch=develop&v.SANITIZER=ubsan');
    await expect(page.getByTestId('param-SANITIZER')).toContainText('ubsan is not one of');
    const at: [string, Locator][] = [
      ['help', page.locator('#run-at')],
      ['fault', page.locator('.rnp .d .bad').first()],
      ['who takes it', page.locator('.rnp .d small').first()],
      ['bar', says(page).locator('span')],
    ];
    for (const [of, el] of at) expect(await contrast(el), `${theme}: ${of}`).toBeGreaterThanOrEqual(4.5);
    await page.goto(RUN);
    await told(page, 4);
    expect(await contrast(start(page)), `${theme}: Start`).toBeGreaterThanOrEqual(4.5);
    expect(await contrast(page.locator('.rnp .lo code').first()), `${theme}: why`).toBeGreaterThanOrEqual(4.5);
  }
});

/** passed */
const PASSED = 4505;
const DEPLOY = `${RUN}?deploy=${PASSED}`;
const target = (page: Page) => page.getByLabel('Target');

test('one that passed is deployed from its menu, once a target is named', async ({ page }) => {
  await page.goto(`${REPO}/p/${PASSED}`);
  await page.getByTestId('more').click();
  await page.getByTestId('deploy').click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Deploy #${PASSED}`);
  await expect(page.getByTestId('deploy-of')).toHaveText(/^The commit of #4505, [0-9a-f]{7}\. Passed .* ago\.$/);
  await expect(target(page)).toBeFocused();
  await expect(answer(page)).toHaveText('Name a target: what will start is told then.');
  await expect(page.locator('.f.after')).toContainText('They are told with what will start.');
  await expect(page.getByTestId('run-branch')).toHaveCount(0);
  await expect(page.getByLabel('Message')).toHaveCount(0);
  await expect(start(page)).toHaveText(/^Deploy( |$)/);
  await page.getByLabel(/^Task/).focus();
  await start(page).click({ force: true });
  await expect(target(page), 'without one, Deploy leads to it').toBeFocused();
  await target(page).fill('prod');
  await expect(answer(page).getByRole('alert')).toHaveText(
    'It starts nothingNone of the 9 workflows run on a deployment to prod.',
  );
  await expect(answer(page)).toContainText('only if CI_PIPELINE_DEPLOY_TARGET == "production"');
  await expect(answer(page)).toContainText('only on pushes and pull requests');
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await page.getByRole('button', { name: 'production' }).click();
  await told(page, 2, 'production');
  await expect(target(page)).toHaveValue('production');
  await expect(says(page)).toHaveText(/^2 workflows ?to production/);
  await expect(start(page)).toHaveText(/^Deploy to production/);
  await page.locator('#param-CHANNEL').selectOption('stable');
  await page.getByLabel(/^Task/).fill('canary');
  await expect(page).toHaveURL(new RegExp(`run\\?deploy=${PASSED}&to=production&task=canary&v\\.CHANNEL=stable$`));
  await expect(start(page)).not.toHaveAttribute('aria-disabled');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({
    deploy: { pipeline: PASSED, to: 'production', task: 'canary' },
    variables: { CHANNEL: 'stable' },
  });
  await expect(page).toHaveURL(new RegExp(`${REPO}/p/(?!${PASSED})\\d+$`));
});

test('the address opens a deployment, Cancel leads back to its pipeline', async ({ page }) => {
  await page.goto(DEPLOY + '&to=staging');
  await expect(says(page)).toHaveText(/^1 workflow ?to staging/);
  await page.getByRole('link', { name: 'Cancel' }).click();
  await expect(page).toHaveURL(`${REPO}/p/${PASSED}`);
});

test('what cannot be deployed is told', async ({ page }) => {
  // it failed: not in its menu, and refused by the server
  await page.goto(`${RUN}?deploy=4518&to=production`);
  await expect(answer(page)).toContainText('It cannot be deployed');
  await expect(answer(page)).toContainText('#4518 did not pass');
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await page.goto(`${RUN}?deploy=4524&to=production`);
  await expect(answer(page)).toContainText('a pipeline of a fork cannot be deployed');
  await page.goto(`${RUN}?deploy=999999&to=production`);
  await expect(page.locator('.lostrun')).toHaveText('There is no #999999.');
  await expect(start(page)).toHaveCount(0);
  await mode(page, 'refused');
  await page.goto(DEPLOY + '&to=production');
  await told(page, 2, 'production');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText('It did not start');
});

/** longer than any button, and told apart by its end */
const LONG = `production-${'eu-central-'.repeat(21)}blue`;

for (const [width, form] of [
  [1440, `?deploy=${PASSED}&to=production`],
  [1024, `?deploy=${PASSED}&to=${LONG}`],
  [1600, ''],
] as const)
  for (const apart of [150, 400])
    test(`two clicks ${apart} ms apart at one place start it at ${width} px${form ? ', deployed' : ''}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 900 });
      let posts = 0;
      await page.route(/\/repos\/2\/pipelines$/, async (r) => {
        posts++;
        await new Promise((done) => setTimeout(done, 1500));
        await r.continue();
      });
      await page.goto(RUN + form);
      // with their number: the files are read, and the button has its last label
      await expect(answer(page).getByRole('heading', { level: 2 })).toHaveText(/^It will start \d/);
      const before = (await start(page).boundingBox())!;
      const at = [before.x + before.width / 2, before.y + before.height / 2] as const;
      await page.mouse.click(...at);
      await expect(start(page)).toHaveText(/^Starting/);
      expect((await start(page).boundingBox())!).toEqual(before);
      await page.waitForTimeout(apart);
      await page.mouse.click(...at);
      // nor does Cancel lead away while it is made
      await page.getByRole('link', { name: 'Cancel' }).click({ force: true });
      await expect(page).toHaveURL(new RegExp(`${REPO}/p/(?!${PASSED})\\d+$`));
      expect(posts).toBe(1);
    });

test('a second click at the edge of the button after a lost answer sends it again, until the form changes', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  let posts = 0;
  await page.route(/\/repos\/2\/pipelines$/, (r) => (++posts === 1 ? r.abort() : r.continue()));
  await page.goto(DEPLOY + '&to=production');
  await told(page, 2, 'production');
  const width = async () => Math.round((await start(page).boundingBox())!.width);
  const pressed = await width();
  await start(page).click({ position: { x: 4, y: 18 } });
  await expect(start(page)).toHaveText(/^Deploy again/);
  expect(await width()).toBe(pressed);
  await target(page).fill('staging');
  await expect(start(page)).toHaveText(/^Deploy to staging/);
  expect(await width(), 'of its own label').toBeLessThan(pressed);
  await target(page).fill('production');
  await expect(start(page)).toHaveText(/^Deploy again/);
  await start(page).click({ position: { x: 4, y: 18 } });
  await expect(page).toHaveURL(new RegExp(`${REPO}/p/(?!${PASSED})\\d+$`));
  expect(posts).toBe(2);
});

for (const apart of [150, 400])
  test(`two clicks ${apart} ms apart at the left edge, the first answer lost, start it once`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const keys = new Set<string | undefined>();
    await page.route(/\/repos\/2\/pipelines$/, (r) => {
      keys.add(r.request().headers()['idempotency-key']);
      return r.abort();
    });
    await page.goto(DEPLOY + '&to=production');
    await told(page, 2, 'production');
    const b = (await start(page).boundingBox())!;
    await page.mouse.click(b.x + 4, b.y + b.height / 2);
    await page.waitForTimeout(apart);
    await page.mouse.click(b.x + 4, b.y + b.height / 2);
    await expect(start(page)).toHaveText(/^Deploy again/);
    await expect(page).toHaveURL(/run\?deploy=4505&to=production$/);
    expect(keys.size).toBe(1);
  });

test('a deployment with files that have an error, and with none, is told so', async ({ page }) => {
  await mode(page, 'broken');
  await page.goto(DEPLOY + '&to=production');
  await expect(answer(page).getByRole('alert')).toContainText('did not find expected key');
  await expect(answer(page)).toContainText(`A deployment runs with the files as #${PASSED} had them.`);
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await mode(page, 'empty');
  await page.reload();
  await expect(answer(page).getByRole('alert')).toContainText(`#${PASSED} has no pipeline files.`);
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
});

test('a deployment can be started while its files are read, and though they could not be', async ({ page }) => {
  await mode(page, 'slow');
  await page.goto(DEPLOY + '&to=production');
  await expect(answer(page)).toContainText(`Reading the files of #${PASSED}`);
  await expect(answer(page)).toContainText('You can deploy it all the same');
  await expect(start(page)).not.toHaveAttribute('aria-disabled');
  await mode(page, 'down');
  await page.reload();
  await expect(answer(page)).toContainText('What would start could not be read', { timeout: 20_000 });
  await expect(start(page)).not.toHaveAttribute('aria-disabled');
  await mode(page, 'whole');
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
});

test('who may not deploy is told so, and that a repository allows none', async ({ page }) => {
  await mode(page, 'no-deploys');
  await page.goto(DEPLOY + '&to=production');
  await expect(answer(page)).toContainText('The repo does not allow deployments');
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await mode(page, 'denied');
  await page.reload();
  await expect(page.getByTestId('run-no-right')).toContainText(
    'You can read this repository, not start its pipelines.',
  );
  await expect(start(page)).toHaveCount(0);
});

test('a deployment tells what it cancels', async ({ page }) => {
  await mode(page, 'cancels');
  await page.goto(DEPLOY + '&to=production');
  await expect(page.getByTestId('run-cancels')).toHaveText('It will cancel #4310, started before it.');
});

/** The variables of the pipeline deployed, as its summary tells them. */
const given = (page: Page, more: object) =>
  page.route(/\/api\/v2\/pipelines\/\d+$/, async (r) => {
    const was = await r.fetch();
    await r.fulfill({ response: was, json: { ...(await was.json()), ...more } });
  });

test('the variables of the pipeline are those of its deployment', async ({ page }) => {
  await given(page, { variables: { CHANNEL: 'stable', FLAVOR: 'mini' }, variable_names: ['CHANNEL', 'FLAVOR'] });
  await page.goto(DEPLOY);
  await expect(page.getByLabel('Variable FLAVOR')).toBeVisible();
  await expect(page.locator('.f.after'), 'what runs is not known yet').not.toContainText('No workflow that runs');
  await target(page).fill('production');
  await expect(page.locator('#param-CHANNEL')).toHaveValue('stable');
  await expect(page.getByLabel('Variable FLAVOR')).toContainText('No workflow that runs declares it');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({
    deploy: { pipeline: PASSED, to: 'production' },
    variables: { CHANNEL: 'stable', FLAVOR: 'mini' },
  });
});

test('variables that are withheld are told of', async ({ page }) => {
  await given(page, { variables: undefined, variable_names: ['CHANNEL', 'FLAVOR'] });
  await page.goto(DEPLOY + '&to=production');
  await expect(page.locator('.lostrun').first()).toContainText('not told to you: CHANNEL, FLAVOR');
  await told(page, 2, 'production');
});

test('a pipeline to deploy that is none is not in the address, nor told of', async ({ page }) => {
  for (const [bad, title, address] of [
    ['deploy=abc&to=prod', 'Run a pipeline', ''],
    ['deploy=0&from=4505', 'Run a pipeline as #4505', '?from=4505'],
  ] as const) {
    await page.goto(`${RUN}?${bad}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
    await expect(start(page)).toHaveText(/^Start/);
    await expect(page.locator('.lostrun')).toHaveCount(0);
    await expect(page).toHaveURL(RUN + address);
  }
});

test('a deployment without an answer is sent again as it was', async ({ page }) => {
  const keys: (string | undefined)[] = [];
  let up = false;
  await page.route(/\/repos\/2\/pipelines$/, (r) => {
    keys.push(r.request().headers()['idempotency-key']);
    return up ? r.continue() : r.abort();
  });
  await page.goto(DEPLOY + '&to=production');
  await told(page, 2, 'production');
  await start(page).click();
  await expect(page.getByTestId('run-error')).toContainText(
    'It is not known whether the deployment of #4505 to production started',
  );
  await expect(page.getByTestId('run-error')).toContainText('Press Deploy again: it starts once');
  await expect(start(page)).toHaveText(/^Deploy again/);
  // with another target it is another one: told of the first all the same
  await target(page).fill('staging');
  await expect(page.getByTestId('run-error')).toContainText(/#4505 to production started.*may make a second pipeline/);
  await expect(start(page)).toHaveText(/^Deploy to staging/);
  await target(page).fill('production');
  await expect(start(page)).toHaveText(/^Deploy again/);
  up = true;
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(new Set(keys).size).toBe(1);
});

test.describe('on a phone', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  for (const width of [360, 390])
    test(`fits ${width} px, Start and the fields under a thumb`, async ({ page }) => {
      await page.setViewportSize({ width, height: 780 });
      const urls = [
        '',
        '?branch=develop&workflow=packages&v.SANITIZER=ubsan&v.FOO=1&v.MY_TOKEN=x%0Ay',
        '?branch=MCOL-6012-rollup',
        `?deploy=${PASSED}`,
        `?deploy=${PASSED}&to=production`,
        `?deploy=${PASSED}&to=a-target-with-a-name-that-is-longer-than-the-screen`,
      ];
      for (const url of urls) {
        await page.goto(RUN + url);
        await expect(answer(page).locator('h2, [role="alert"], p').first()).toBeVisible();
        await expect(start(page)).toBeInViewport({ ratio: 1 });
        const seen = await page.evaluate(() => ({
          over: document.documentElement.scrollWidth - innerWidth,
          low: [...document.querySelectorAll('.rnp button, .rnp select, .rnp :is(input, textarea), .rnp .btn')]
            .map((e) => ({ e, r: (e.closest('span.in') ?? e).getBoundingClientRect() }))
            .filter(({ e, r }) => r.height > 0 && r.height < 44 && !e.classList.contains('lnk'))
            .map(({ e, r }) => `${e.className} ${e.textContent} ${r.height}`),
        }));
        expect(seen, url).toEqual({ over: 0, low: [] });
      }
    });

  test('a long target is told whole before it is deployed to', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 780 });
    await page.goto(`${DEPLOY}&to=${LONG}`);
    await told(page, 2, LONG);
    const h2 = answer(page).getByRole('heading', { level: 2 });
    expect(await h2.evaluate((e) => [e.scrollWidth <= e.clientWidth, e.scrollHeight <= e.clientHeight])).toEqual([
      true,
      true,
    ]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
  });

  test('the branch is chosen in a sheet, the bar leads to the answer', async ({ page }) => {
    await page.goto(RUN);
    await told(page, 4);
    await branch(page).tap();
    const dialog = page.getByRole('dialog', { name: 'Branch' });
    await expect(dialog).toBeVisible();
    await page.getByLabel('Find a branch').fill('develop');
    await dialog.getByRole('button', { name: 'develop' }).first().tap();
    await page.locator('#param-PKG_SUFFIX').scrollIntoViewIfNeeded();
    await says(page).tap();
    await expect(answer(page)).toBeInViewport();
    await expect(answer(page)).toBeFocused();
  });
});
