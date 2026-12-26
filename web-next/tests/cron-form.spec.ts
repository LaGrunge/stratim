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

// The form of a cron: the words and the expression follow each other, what it
// will do is told before it is saved, and only what stops saving is red.
// cspell:ignore requestfailed
import { test, expect, type Locator, type Page, type Request } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';
import { endsWhileAway, outNotice, session } from './session.ts';

const AT = '/r/mariadb-corporation/mariadb-columnstore-engine/settings/crons';
const NEW = AT + '/new';
/** made here, on 11.4 */
const RELEASE = AT + '/106';

const crons = (page: Page, mode: string) => page.request.post('/__fixture/crons?mode=' + mode);
const files = (page: Page, mode: string) => page.request.post('/__fixture/run?mode=' + mode);

test.use({ timezoneId: 'UTC', viewport: { width: 1440, height: 900 } });
test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await crons(page, 'many');
  await files(page, 'whole');
});
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await files(page, 'whole');
});

const name = (page: Page) => page.getByTestId('cron-name');
const expression = (page: Page) => page.getByTestId('cron-expression');
const zone = (page: Page) => page.getByLabel('Time zone');
const next = (page: Page) => page.getByTestId('cron-next');
const answer = (page: Page) => page.getByTestId('run-answer');
const says = (page: Page) => page.getByTestId('cron-says');
const save = (page: Page) => page.getByTestId('cron-save');
const saveRun = (page: Page) => page.getByTestId('cron-save-run');
const kind = (page: Page, k: string) => page.getByRole('radio', { name: k });

/** What the save sends. */
const sent = (page: Page) =>
  page.waitForRequest((r) => /\/api\/v2\/repos\/2\/crons(\/\d+)?$/.test(r.url()) && r.method() !== 'GET');

async function pickBranch(page: Page, branch: string) {
  await page.getByTestId('run-branch').click();
  await page.getByLabel('Find a branch').fill(branch);
  await page.keyboard.press('Enter');
}

test('a new one: a name the files wait for, its times, and it is saved', async ({ page }) => {
  await page.goto(AT);
  await page.getByTestId('new-cron').click();
  await expect(says(page)).toHaveText('It needs a nameAny name will do');
  // pressed all the same, the field has the focus
  await save(page).click({ force: true });
  await expect(name(page)).toBeFocused();
  await page.getByRole('button', { name: 'Use it nightly-big' }).click();
  await expect(name(page)).toHaveValue('nightly-big');
  await expect(name(page)).toBeFocused();
  await expect(page.locator('#cron-name-is')).toHaveText('The step big-tests of mtr waits for this name.');
  await expect(page.getByTestId('cron-waited')).toHaveCount(0);
  await zone(page).selectOption('Europe/Berlin');
  await expect(next(page).locator('.next')).toContainText(/^Berlin *for you/);
  await expect(next(page).locator('.next')).toContainText('02:3001:30');
  await expect(next(page)).toContainText('No run on 28 March at 02:30');
  await expect(next(page)).toContainText('Runs twice on 31 October at 02:30');
  // the zone is named: it is not the reader's
  await expect(says(page).locator('b')).toHaveText(/^First run (today|tomorrow) at 02:30 Berlin$/);
  await expect(says(page).locator('span')).toHaveText('starts 6 workflows');
  const request = sent(page);
  await save(page).click();
  expect((await request).postDataJSON()).toEqual({
    name: 'nightly-big',
    schedule: '30 2 * * *',
    timezone: 'Europe/Berlin',
    branch: '',
    workflow: '',
    variables: {},
  });
  await expect(page).toHaveURL(/crons\?cron=nightly-big$/);
  await expect(page.getByTestId('cron-nightly-big')).toBeVisible();
});

test('the words and the expression follow each other', async ({ page }) => {
  await page.goto(NEW);
  await expect(page.getByText('Change either: the other follows.')).toBeVisible();
  await kind(page, 'Some days').click();
  await expect(page.getByText('Change either: the other follows.')).toHaveCount(0);
  await page.getByRole('button', { name: 'Thursday' }).click();
  await page.getByTestId('cron-time').fill('730');
  await expect(expression(page)).toHaveValue('30 7 * * 1,4');
  await page.getByTestId('cron-time').blur();
  await expect(page.getByTestId('cron-time')).toHaveValue('07:30');
  await kind(page, 'Every month').click();
  await page.getByLabel('Of what').selectOption('Sunday');
  await page.getByLabel('Which').selectOption('last');
  await expect(expression(page)).toHaveValue('30 7 * * 0L');
  await expression(page).fill('15 2-23/6 * * *');
  await expect(kind(page, 'Every few hours')).toBeChecked();
  await expect(page.getByLabel('Hours')).toHaveValue('6');
  // what the words cannot say has the sentence of the list, or none
  await expression(page).fill('*/10 * * * *');
  await expect(page.getByTestId('cron-words')).toContainText('Every 10 minutes.');
  await expression(page).fill('0 9 1-7 * *');
  await expect(page.getByTestId('cron-words')).toContainText('Only the expression can say this one.');
  // none is chosen, and the keyboard still gets there
  await expect(page.getByRole('radio', { checked: true })).toHaveCount(0);
  await kind(page, 'Every day').focus();
  await page.keyboard.press('ArrowRight');
  await expect(kind(page, 'Every day')).toBeChecked();
  await expect(expression(page)).toHaveValue('15 2 * * *');
});

test('a mistake is marked where it is, by the words of the server, and stops saving', async ({ page }) => {
  await page.goto(NEW);
  await name(page).fill('a');
  await expression(page).fill('30 25 * * *');
  await expect(page.locator('.guide .w')).toHaveText('hour');
  await expect(page.getByText('25 is not an hour: 0 to 23.')).toBeVisible();
  await expect(next(page)).toContainText('They are told once the expression is right.');
  await expect(says(page)).toHaveText('It cannot be saved yetThe expression has a mistake');
  await expect(answer(page)).toContainText('It will start 6 workflows');
  await save(page).click({ force: true });
  await expect(expression(page)).toBeFocused();
  await expect(page).toHaveURL(new RegExp(NEW + '$'));
  await expression(page).fill('30 5 * * *');
  await expect(says(page)).toContainText('at 05:30');

  await page.getByTestId('cron-time').fill('25:00');
  await expect(page.locator('.cnf p.bad').getByText('A time is as 02:30.')).toBeVisible();
  await expect(save(page)).toHaveAttribute('aria-disabled', 'true');
  await page.getByTestId('cron-time').fill('05:00');

  await name(page).fill('release-11.4');
  await expect(page.locator('#cron-name-is')).toContainText('There is a cron release-11.4 already.');
  await page.getByRole('link', { name: 'Open it' }).click();
  await page.getByRole('button', { name: 'Leave', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(RELEASE + '$'));
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('release-11.4');
});

test('what is typed is asked about before the user in the rail leads away', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.goto(NEW);
  await name(page).fill('kept');
  const user = page.locator('.rail').getByRole('link', { name: 'LaGrunge' });
  await user.click();
  await page.getByRole('button', { name: 'Stay', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(NEW + '$'));
  await expect(name(page)).toHaveValue('kept');
  await heardAgain(page);
  await user.click();
  await page.getByRole('button', { name: 'Leave', exact: true }).click();
  await expect(page).toHaveURL('/settings/you');
});

test('one that would start nothing can be saved, not by the main button, nor run', async ({ page }) => {
  await page.goto(NEW);
  await name(page).fill('docs-night');
  await expect(saveRun(page)).toBeVisible();
  await pickBranch(page, '10.6-docs');
  await expect(answer(page)).toContainText('It would start nothing');
  await expect(answer(page)).toContainText('only on the cron mirror/hourly');
  await expect(page.getByTestId('cron-last')).toHaveCount(0);
  await expect(save(page)).toHaveText('Save anyway');
  await expect(save(page)).not.toHaveClass(/pri/);
  await expect(saveRun(page)).toHaveCount(0);
  // the one picked runs whatever its when says
  await page.getByLabel('What to run').selectOption('mirror');
  await expect(answer(page)).toContainText('It will start 1 workflow');
  await expect(page.getByTestId('cron-last')).toBeVisible();
  await expect(save(page)).toHaveText('Save');
  await expect(save(page)).toHaveClass(/pri/);
});

test('a branch that is gone is told in amber, and the rest is saved', async ({ page }) => {
  await page.goto(AT + '/102');
  await expect(page.locator('#cron-branch-is')).toHaveClass('warn');
  await expect(page.getByTestId('run-branch')).not.toHaveClass(/bad/);
  await expect(says(page)).toHaveText('No run can startIts branch is gone');
  await page.getByTestId('cron-time').fill('22:15');
  const request = sent(page);
  await save(page).click();
  const r = await request;
  expect(r.method()).toBe('PATCH');
  expect(r.postDataJSON()).toEqual({ schedule: '15 22 * * *' });
  await expect(page).toHaveURL(/cron=release-10.11$/);
  // another that is not there stops it
  await page.goto(NEW);
  await name(page).fill('b');
  await page.route('**/crons/preview', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    if (!route.request().postDataJSON().schedule_only)
      Object.assign(body, { run: undefined, problems: [{ field: 'branch', message: 'no such branch', blocks: true }] });
    await route.fulfill({ response: res, json: body });
  });
  await pickBranch(page, 'develop');
  await expect(page.locator('#cron-branch-is')).toHaveClass('bad');
  await expect(says(page)).toHaveText('It cannot be saved yetThere is no such branch');
});

test('saved and run now, it leads to the pipeline', async ({ page }) => {
  await page.goto(RELEASE);
  await expect(answer(page)).toBeVisible();
  await saveRun(page).click();
  await expect(page).toHaveURL(/\/p\/4600$/);
});

test('it works while the files are read, and says how long that takes', async ({ page }) => {
  await files(page, 'slow');
  await page.goto(NEW);
  await expect(answer(page).locator('.sk')).toBeVisible();
  await name(page).fill('early');
  await expect(says(page)).toHaveText(/^First run .* at 02:30Reading the files$/);
  await expect(save(page)).not.toHaveAttribute('aria-disabled');
  await expect(answer(page)).toContainText(/Reading the files on .*, [34] s so far\. It can be saved all the same\./);
  await expect(answer(page)).toContainText('It will start 6 workflows', { timeout: 10_000 });
  // later the old answer stays, dimmed: no skeleton
  await page.locator('#param-TIER').selectOption('full');
  await expect(answer(page).locator('.old')).toContainText('It will start 6 workflows');
  await expect(answer(page).locator('.sk')).toHaveCount(0);
  await expect(says(page)).toContainText('Reading…');
  await expect(next(page).locator('.old')).toHaveCount(0);
  await expect(answer(page)).toContainText('It will start 7 workflows', { timeout: 10_000 });
});

test('a forge that is silent, or a repository that cannot start, keeps nothing from being saved', async ({ page }) => {
  await files(page, 'down');
  await page.goto(RELEASE);
  await expect(answer(page)).toContainText('The forge did not answer as it should: try again. So it is not known');
  await expect(says(page)).toHaveText(/^Next run .*Not known what it starts$/);
  await expect(save(page)).toHaveClass(/pri/);
  await files(page, 'whole');
  await answer(page).getByRole('button', { name: 'Read again' }).click();
  await expect(answer(page)).toContainText('It will start 6 workflows');

  for (const [mode, title] of [
    ['login', 'No cron of this repository can start now'],
    ['off', 'The repository is turned off'],
  ] as const) {
    await crons(page, mode);
    await page.goto(RELEASE);
    await expect(page.getByTestId('cron-repo')).toContainText(title);
    await expect(save(page)).toHaveText('Save');
    await expect(save(page)).not.toHaveAttribute('aria-disabled');
    await expect(saveRun(page)).toHaveCount(0);
  }
  await expect(next(page)).toContainText('None while the repository is turned off.');
});

test('tells whether its last run is canceled, and where that is set', async ({ page }) => {
  await page.goto(NEW);
  await expect(page.getByTestId('cron-last')).toContainText('this one starts beside it');
  await crons(page, 'cancels');
  await page.goto(NEW);
  await expect(page.getByTestId('cron-last')).toContainText('that one is canceled');
  await expect(page.getByTestId('cron-last').getByRole('link')).toHaveAttribute(
    'href',
    '/r/mariadb-corporation/mariadb-columnstore-engine/settings/builds#cancel_previous.events',
  );
});

test('variables whose values are not told stay as they are', async ({ page }) => {
  const hide = async (url: string, change: (body: Record<string, unknown>) => void) =>
    page.route(url, async (route) => {
      if (route.request().method() === 'PATCH') return route.continue();
      const res = await route.fetch();
      const body = await res.json();
      change(body);
      await route.fulfill({ response: res, json: body });
    });
  await hide('**/api/v2/repos/2/crons', (b) =>
    (b.items as { variable_names?: string[] }[]).forEach((c) => (c.variable_names = ['UPLOAD_TOKEN'])),
  );
  await hide('**/crons/preview', (b) => (b.variables_hidden = true));
  await page.goto(RELEASE);
  await expect(page.locator('.cnf')).toContainText('Its variables UPLOAD_TOKEN stay as they are');
  await expect(page.locator('.cnf .r')).toContainText('worked out without its variables');
  await name(page).fill('release-lts');
  const request = sent(page);
  await save(page).click();
  expect((await request).postDataJSON()).toEqual({ name: 'release-lts' });
});

test('an answer that is lost: the cron that was made is found, else it says that it is not known', async ({ page }) => {
  await page.goto(NEW);
  await name(page).fill('lost-one');
  await expect(says(page)).toContainText('First run');
  let posts = 0;
  await page.route('**/api/v2/repos/2/crons', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    // the first comes through, its answer does not
    if (posts++ === 0) await route.fetch();
    await route.abort();
  });
  await save(page).click();
  await expect(page).toHaveURL(/cron=lost-one$/);

  await page.goto(NEW);
  await name(page).fill('lost-two');
  await expect(says(page)).toContainText('First run');
  await page.route('**/api/v2/repos/2/crons', (route) => route.abort());
  await save(page).click();
  await expect(page.getByTestId('cron-failed')).toContainText('It is not known whether it was saved');
  await expect(says(page)).toContainText('It is not known whether it was saved');
  // it can be pressed again
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await save(page).click();
  await expect(page).toHaveURL(/cron=lost-two$/);
});

test('two change the variables of one cron: both changes stay, and one value of two is asked about', async ({
  page,
  context,
}) => {
  const other = await context.newPage();
  // the files of this branch have more than one parameter
  await page.goto(RELEASE);
  await pickBranch(page, 'develop');
  await expect(page.locator('#param-BUILD_TYPE')).toBeVisible();
  await save(page).click();
  await expect(page).toHaveURL(/cron=release-11.4$/);
  const type = (p: Page) => p.locator('#param-BUILD_TYPE');
  for (const p of [page, other]) {
    await p.goto(RELEASE);
    await expect(type(p)).toBeVisible();
  }
  await type(page).selectOption('Debug');
  const first = sent(page);
  await save(page).click();
  expect((await first).postDataJSON()).toEqual({ variables: { BUILD_TYPE: 'Debug' } });
  await expect(page).toHaveURL(/cron=release-11.4$/);

  await other.locator('#param-SANITIZER').selectOption('asan');
  const second = sent(other);
  await save(other).click();
  expect((await second).postDataJSON()).toEqual({ variables: { SANITIZER: 'asan' } });
  await expect(other).toHaveURL(/cron=release-11.4$/);

  // now both have both, and change the same one
  for (const p of [page, other]) {
    await p.goto(RELEASE);
    await expect(type(p)).toHaveValue('Debug');
    await expect(p.locator('#param-SANITIZER')).toHaveValue('asan');
  }
  await page.locator('#param-SERVER_BRANCH').fill('11.8');
  await save(page).click();
  await expect(page).toHaveURL(/cron=release-11.4$/);
  let patches = 0;
  other.on('request', (r) => (patches += r.method() === 'PATCH' ? 1 : 0));
  await other.locator('#param-SERVER_BRANCH').fill('10.6');
  await save(other).click();
  await expect(says(other)).toContainText('Not saved yet');
  const told = other.getByTestId('cron-met');
  await expect(told).toContainText('SERVER_BRANCH: 11.8. You have 10.6');
  await expect(told).toBeInViewport();
  await expect(other.locator('#param-SERVER_BRANCH')).toHaveValue('10.6');
  expect(patches).toBe(0);
  const third = sent(other);
  await save(other).click();
  expect((await third).postDataJSON()).toEqual({ variables: { SERVER_BRANCH: '10.6' } });
  await expect(other).toHaveURL(/cron=release-11.4$/);
});

test('variables whose values are told only at the save stay', async ({ page }) => {
  // the files of this branch have the parameter
  await page.goto(RELEASE);
  await pickBranch(page, 'develop');
  await page.locator('#param-BUILD_TYPE').selectOption('Debug');
  await save(page).click();
  await expect(page).toHaveURL(/cron=release-11.4$/);

  await page.route('**/api/v2/repos/2/crons', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    for (const c of body.items) if (c.id === 106) [c.variables, c.variable_names] = [undefined, ['BUILD_TYPE']];
    await route.fulfill({ response: res, json: body });
  });
  await page.goto(RELEASE);
  await expect(page.locator('.cnf')).toContainText('Its variables BUILD_TYPE stay as they are');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await name(page).fill('release-lts');
  const request = sent(page);
  await save(page).click();
  expect((await request).postDataJSON()).toEqual({ name: 'release-lts' });
  await expect(page).toHaveURL(/cron=release-lts$/);
  await page.goto(RELEASE);
  await expect(page.locator('#param-BUILD_TYPE')).toHaveValue('Debug');
});

test('a change whose answer is lost: what is typed after it is what is saved', async ({ page }) => {
  const time = page.getByTestId('cron-time');
  let offline = false;
  await page.route('**/api/v2/repos/2/crons', (route) => (offline ? route.abort() : route.continue()));
  await page.route('**/api/v2/repos/2/crons/106', async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue();
    await route.fetch();
    await route.abort();
  });
  // the crons tell that it came through
  await page.goto(RELEASE);
  await expect(says(page)).toContainText('Next run');
  await time.fill('03:00');
  await save(page).click();
  await expect(page).toHaveURL(/cron=release-11.4$/);

  // nor do they answer
  await page.goto(RELEASE);
  await expect(time).toHaveValue('03:00');
  await expect(says(page)).toContainText('Next run');
  await time.fill('04:00');
  const lost = page.waitForRequest((r) => r.method() === 'PATCH');
  // read before it is saved, and not after
  await page.route('**/api/v2/repos/2/crons/106', async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue();
    await route.fetch();
    offline = true;
    await route.abort();
  });
  await save(page).click();
  await lost;
  await expect(page.getByTestId('cron-failed')).toContainText('It is not known whether it was saved');
  offline = false;
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await time.fill('03:00');
  const request = sent(page);
  await save(page).click();
  expect((await request).postDataJSON()).toEqual({ schedule: '0 3 * * *' });
  await expect(page).toHaveURL(/cron=release-11.4$/);
  await page.goto(RELEASE);
  await expect(time).toHaveValue('03:00');
});

test('what somebody else changed to the same is no reason to drop what is typed next', async ({ page, context }) => {
  const other = await context.newPage();
  const time = (p: Page) => p.getByTestId('cron-time');
  await page.goto(RELEASE);
  await expect(time(page)).toHaveValue('22:00');
  await time(page).fill('03:00');
  await other.goto(RELEASE);
  await time(other).fill('03:00');
  await save(other).click();
  await expect(other).toHaveURL(/cron=release-11.4$/);
  const read = page.waitForResponse((r) => /\/repos\/2\/crons$/.test(r.url()));
  await page.evaluate(() => void window.dispatchEvent(new Event('visibilitychange')));
  await read;
  await expect(page.getByTestId('cron-met')).toHaveCount(0);
  await time(page).fill('22:00');
  const request = sent(page);
  await save(page).click();
  expect((await request).postDataJSON()).toEqual({ schedule: '0 22 * * *' });
  await expect(page).toHaveURL(/cron=release-11.4$/);
});

test('why it was not saved is told till the form is changed', async ({ page }) => {
  await page.goto(RELEASE);
  await expect(says(page)).toContainText('Next run');
  await page.route('**/api/v2/repos/2/crons/106', (route) =>
    route.request().method() === 'PATCH'
      ? route.fulfill({ status: 500, json: { error: { code: 'timeout', message: 'It took too long' } } })
      : route.continue(),
  );
  await name(page).fill('release-lts');
  await save(page).click();
  await expect(page.getByTestId('cron-failed')).toContainText('It was not saved');
  await expect(says(page)).toContainText('It was not saved');
  await name(page).fill('release-lt');
  await expect(page.getByTestId('cron-failed')).toHaveCount(0);
  await expect(says(page)).toContainText('Next run');
});

test('an answer to what the form had before tells nothing of what it has', async ({ page }) => {
  await page.goto(RELEASE);
  await expect(says(page)).toContainText('at 22:00');
  let go = () => {};
  const held = new Promise<void>((done) => (go = done));
  await page.route('**/crons/preview', async (route) => {
    await held;
    await route.continue();
  });
  const time = page.getByTestId('cron-time');
  await time.fill('22:15');
  await expect(says(page)).toContainText('Reading');
  await expect(says(page)).not.toContainText('22:00');
  go();
  await expect(says(page)).toContainText('at 22:15');

  // nor does a mistake that is repaired keep it from being saved
  await expression(page).fill('0 25 * * *');
  await expect(save(page)).toHaveAttribute('aria-disabled', 'true');
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.route('**/crons/preview', () => undefined);
  await expression(page).fill('0 5 * * *');
  await expect(save(page)).not.toHaveAttribute('aria-disabled');
});

test('what somebody else changed meanwhile is told, and chosen where it was changed here too', async ({
  page,
  context,
}) => {
  const other = await context.newPage();
  const time = (p: Page) => p.getByTestId('cron-time');
  const change = async (at: string) => {
    await other.goto(RELEASE);
    await time(other).fill(at);
    await save(other).click();
    await expect(other).toHaveURL(/cron=release-11.4$/);
  };
  // back in the tab
  const back = () => page.evaluate(() => void window.dispatchEvent(new Event('visibilitychange')));
  const met = page.getByTestId('cron-met');
  await page.goto(RELEASE);
  await expect(answer(page)).toContainText('It will start 6 workflows');
  await name(page).fill('release-lts');

  // one that was not touched here is as it is now
  await change('05:00');
  await expect(time(page)).toHaveValue('22:00');
  await back();
  await expect(met).toContainText('Changed meanwhile by somebody else');
  await expect(met).toContainText('Schedule: Every day at 05:00');
  await expect(met.getByRole('button')).toHaveCount(0);
  await expect(time(page)).toHaveValue('05:00');
  await expect(name(page)).toHaveValue('release-lts');

  // one that was is chosen: theirs
  await time(page).fill('06:00');
  await change('07:00');
  await back();
  await expect(met).toContainText('Schedule: Every day at 07:00. You have Every day at 06:00');
  await expect(time(page)).toHaveValue('06:00');
  await met.getByRole('button', { name: 'Take theirs for Schedule' }).click();
  await expect(time(page)).toHaveValue('07:00');
  await expect(met).toHaveCount(0);

  // or one's own, and before a save it is looked at too
  await time(page).fill('08:00');
  await change('09:00');
  await save(page).click();
  await expect(says(page)).toContainText('Not saved yet');
  await expect(met).toContainText('Schedule: Every day at 09:00. You have Every day at 08:00');
  const request = sent(page);
  await save(page).click();
  expect((await request).postDataJSON()).toEqual({ name: 'release-lts', schedule: '0 8 * * *' });
  await expect(page).toHaveURL(/cron=release-lts$/);
});

test('a changed form asks once before it is left, and its menu tells what it is of', async ({ page }) => {
  await page.goto(AT);
  await page.goto(RELEASE);
  await expect(answer(page)).toContainText('It will start 6 workflows');
  const more = page.getByRole('button', { name: 'More for release-11.4' });
  const leaving = page.getByRole('group', { name: 'Leave without saving?' });
  const crumb = page.locator('.crumbs').getByRole('link', { name: 'Crons' });
  await more.click();
  await expect(page.getByRole('menuitem', { name: 'Run now', exact: true })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Copy', exact: true })).toBeVisible();
  await page.keyboard.press('Escape');

  await page.getByTestId('cron-time').fill('22:15');
  await crumb.click();
  await expect(leaving).toContainText('What you changed here is lost.');
  await expect(leaving.getByRole('button', { name: 'Stay' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(leaving).toHaveCount(0);
  await expect(page.getByTestId('cron-time')).toHaveValue('22:15');
  await page.getByRole('main').getByRole('link', { name: 'Secrets', exact: true }).click();
  await expect(leaving).toBeVisible();
  await leaving.getByRole('button', { name: 'Stay' }).click();
  // the reload is asked about by the browser
  const asked = page.waitForEvent('dialog');
  await page.evaluate(() => void setTimeout(() => location.reload()));
  const dialog = await asked;
  expect(dialog.type()).toBe('beforeunload');
  await dialog.dismiss();

  // it runs as it was saved, and the form stays
  await more.click();
  await page.getByRole('menuitem', { name: 'Run now as saved' }).click();
  const started = page.getByTestId('cron-started');
  await expect(started).toContainText('It started as #4600, as it was saved');
  await expect(started.getByRole('link')).toHaveAttribute('href', /\/p\/4600$/);
  await more.click();
  await page.getByRole('menuitem', { name: 'Copy as saved' }).click();
  await leaving.getByRole('button', { name: 'Leave' }).click();
  await expect(page).toHaveURL(/new\?copy=106$/);

  // as it was opened, it is left without a question
  await expect(name(page)).toHaveValue('release-11.4-copy');
  await name(page).fill('a');
  await name(page).fill('release-11.4-copy');
  await crumb.click();
  await expect(page).toHaveURL(new RegExp(AT + '$'));
});

test('a new one whose run fails is made once: it has its address, and is saved again as one that is there', async ({
  page,
}) => {
  let runs = 0;
  await page.route('**/api/repos/2/cron/*', async (route) => {
    if (route.request().method() !== 'POST' || ++runs > 2) return route.continue();
    if (runs === 1) return route.fulfill({ status: 500, contentType: 'text/plain', body: 'the forge is away' });
    return route.fulfill({ status: 204 });
  });
  const saves: string[] = [];
  page.on('request', (r) => {
    if (/\/api\/v2\/repos\/2\/crons(\/\d+)?$/.test(r.url()) && r.method() !== 'GET') saves.push(r.method());
  });
  await page.goto(NEW);
  await name(page).fill('just-made');
  await expect(says(page)).toContainText('starts 6 workflows');
  await saveRun(page).click();
  const failed = page.getByTestId('cron-failed');
  await expect(failed).toContainText('It is saved, but did not start');
  await expect(failed).toContainText('The forge is away.');
  await expect(page).toHaveURL(/settings\/crons\/\d+$/);
  await expect(page.locator('.cnf h1')).toHaveText('just-made');
  // at once it would be taken for the second click of two
  await heardAgain(page);
  await saveRun(page).click();
  await expect(failed).toContainText('no workflow runs on this cron');
  await saveRun(page).click();
  await expect(page).toHaveURL(/\/p\/4600$/);
  expect(saves).toEqual(['POST', 'PATCH', 'PATCH']);
});

test('pressed twice it is saved once, and nothing is typed meanwhile', async ({ page }) => {
  let posts = 0;
  let go = () => {};
  const held = new Promise<void>((ok) => (go = ok));
  await page.route('**/api/v2/repos/2/crons', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    posts++;
    await held;
    await route.continue();
  });
  await page.goto(NEW);
  await name(page).fill('twice');
  await expect(says(page)).toContainText('starts 6 workflows');
  await save(page).dblclick();
  await expect(save(page)).toHaveText('Saving…');
  await saveRun(page).click({ force: true });
  await name(page).press('Control+Enter');
  await name(page).pressSequentially('-more');
  await expect(name(page)).toHaveValue('twice');
  go();
  await expect(page).toHaveURL(/cron=twice$/);
  expect(posts).toBe(1);
});

test('another branch has no answer of the one before while its files are read', async ({ page }) => {
  await page.goto(NEW);
  await name(page).fill('other-branch');
  await expect(says(page)).toContainText('starts 6 workflows');
  await files(page, 'slow');
  await pickBranch(page, '10.6-docs');
  await expect(answer(page).locator('.sk')).toBeVisible();
  await expect(answer(page)).not.toContainText('It will start 6 workflows');
  await expect(says(page)).toContainText('Reading the files');
  await expect(save(page)).toHaveText('Save');
  await expect(save(page)).not.toHaveAttribute('aria-disabled');
  await expect(answer(page)).toContainText('It would start nothing', { timeout: 10_000 });
  await expect(save(page)).toHaveText('Save anyway');
});

test('a change of the form aborts the preview asked for before', async ({ page }) => {
  await page.goto(NEW);
  await expect(says(page)).toContainText('It needs a name');
  await expect(answer(page)).toContainText('It will start 6 workflows');
  await files(page, 'slow');
  const asked: string[] = [];
  const aborted: string[] = [];
  const note = (to: string[]) => (r: Request) => {
    const body = r.url().endsWith('/crons/preview') && r.postDataJSON();
    if (body && !body.schedule_only) to.push(body.workflow);
  };
  page.on('request', note(asked));
  page.on('requestfailed', note(aborted));
  await page.getByLabel('What to run').selectOption('docs');
  await expect.poll(() => asked).toEqual(['docs']);
  await page.getByLabel('What to run').selectOption('mtr');
  await expect.poll(() => aborted).toEqual(['docs']);
  await expect.poll(() => asked).toEqual(['docs', 'mtr']);
});

test('a run whose answer is lost is not known, and asked for again it starts once', async ({ page }) => {
  const keys: (string | undefined)[] = [];
  await page.route('**/api/repos/2/cron/106', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    keys.push(route.request().headers()['idempotency-key']);
    if (keys.length > 1) return route.continue();
    await route.fetch();
    await route.abort();
  });
  await page.goto(RELEASE);
  await expect(answer(page)).toContainText('It will start 6 workflows');
  await page.getByTestId('cron-time').fill('22:15');
  await saveRun(page).click();
  const failed = page.getByTestId('cron-failed');
  await expect(failed).toContainText('It is saved; it is not known whether it started');
  await expect(failed.getByRole('link', { name: 'See its runs' })).toHaveAttribute('href', /cron=release-11.4$/);
  await saveRun(page).click();
  await expect(page).toHaveURL(/\/p\/4600$/);
  expect(keys[0]).toBeTruthy();
  expect(keys).toEqual([keys[0], keys[0]]);

  // from its menu too
  keys.length = 0;
  await page.goto(RELEASE);
  const run = async () => {
    await page.getByRole('button', { name: 'More for release-11.4' }).click();
    await page.getByRole('menuitem', { name: 'Run now' }).click();
  };
  await run();
  const error = page.getByTestId('cron-error');
  await expect(error).toContainText('It is not known whether it started');
  await expect(error.getByRole('link', { name: 'See its runs' })).toBeVisible();
  await run();
  await expect(page).toHaveURL(/\/p\/4601$/);
  expect(keys).toEqual([keys[0], keys[0]]);
});

test('after a reload it is the same run, told on the page of the cron', async ({ page }) => {
  const seen: (string | undefined)[] = [];
  await page.route('**/api/repos/2/cron/106', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    seen.push(route.request().headers()['idempotency-key']);
    if (seen.length > 1) return route.continue();
    await route.fetch();
    await route.abort();
  });
  await page.goto(RELEASE);
  await expect(answer(page)).toContainText('It will start 6 workflows');
  await saveRun(page).click();
  await expect(page.getByTestId('cron-failed')).toContainText('it is not known whether it started');
  // once, not by its head as well
  await expect(page.getByTestId('cron-error')).toHaveCount(0);
  await page.reload();
  await expect(page.getByTestId('cron-error')).toContainText('It is not known whether it started');
  await saveRun(page).click();
  await expect(page).toHaveURL(/\/p\/4600$/);
  expect(seen).toEqual([seen[0], seen[0]]);
});

test('once the note of a run is closed on the page of the cron, a run is another one', async ({ page }) => {
  const seen: (string | undefined)[] = [];
  await page.route('**/api/repos/2/cron/106', (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    seen.push(route.request().headers()['idempotency-key']);
    return seen.length > 1 ? route.continue() : route.abort();
  });
  await page.goto(RELEASE);
  const run = async () => {
    await page.getByRole('button', { name: 'More for release-11.4' }).click();
    await page.getByRole('menuitem', { name: 'Run now' }).click();
  };
  await run();
  await page.getByTestId('cron-error').getByRole('button', { name: 'Close' }).click();
  await expect(page.getByTestId('cron-error')).toHaveCount(0);
  await run();
  await expect(page).toHaveURL(/\/p\/4600$/);
  expect(seen).toHaveLength(2);
  expect(seen[1]).not.toBe(seen[0]);
});

test('a run after a change is another one, also where the answers to both were lost', async ({ page }) => {
  const keys: (string | undefined)[] = [];
  await page.route('**/api/repos/2/cron/106', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    keys.push(route.request().headers()['idempotency-key']);
    if (keys.length > 1) return route.continue();
    await route.fetch();
    await route.abort();
  });
  await page.goto(RELEASE);
  await expect(answer(page)).toContainText('It will start 6 workflows');
  await saveRun(page).click();
  await expect(page.getByTestId('cron-failed')).toContainText('it is not known whether it started');
  await page.route('**/api/v2/repos/2/crons/106', async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue();
    await route.fetch();
    await route.abort();
  });
  await page.getByTestId('cron-time').fill('22:15');
  await saveRun(page).click();
  await expect(page).toHaveURL(/\/p\/4601$/);
  expect(keys).toHaveLength(2);
  expect(keys[1]).toBeTruthy();
  expect(keys[1]).not.toBe(keys[0]);
});

test('one that somebody deletes meanwhile keeps what was typed, and is made anew', async ({ page }) => {
  for (const at of ['save', 'variables', 'a minute later']) {
    await crons(page, 'many');
    await page.goto(RELEASE);
    await expect(answer(page)).toContainText('It will start 6 workflows');
    await page.getByTestId('cron-time').fill('22:15');
    if (at === 'variables') await page.locator('#param-TIER').selectOption('full');
    // no preview is on its way: one that finds no cron would tell it before the button is pressed
    if (at !== 'a minute later') await expect(says(page)).toContainText(/at 22:15.*starts/);
    await page.request.post('/__fixture/crons?mode=many&gone=release-11.4');
    if (at === 'a minute later') {
      await page.clock.install();
      await page.clock.runFor(61_000);
    } else await save(page).click();
    const deleted = page.getByTestId('cron-deleted');
    await expect(deleted, at).toContainText('Somebody has deleted release-11.4');
    await expect(page.getByTestId('cron-failed')).toHaveCount(0);
    await expect(page.getByTestId('cron-time')).toHaveValue('22:15');
    await expect(name(page)).toHaveValue('release-11.4');
    await expect(save(page)).toHaveText('Make it anew');
    await expect(answer(page)).toContainText(/It will start [67] workflows/);
    const request = sent(page);
    await deleted.getByRole('button', { name: 'Make it anew' }).click();
    const r = await request;
    expect(r.method()).toBe('POST');
    expect(r.postDataJSON()).toEqual({
      name: 'release-11.4',
      schedule: '15 22 * * *',
      timezone: 'UTC',
      branch: '11.4',
      workflow: '',
      variables: at === 'variables' ? { TIER: 'full' } : {},
    });
    await expect(page).toHaveURL(/cron=release-11.4$/);
  }
});

test('Enter in a field saves nothing, with Ctrl it does', async ({ page }) => {
  await page.goto(NEW);
  await name(page).fill('by-keys');
  await expect(says(page)).toContainText('starts 6 workflows');
  await page.keyboard.press('Enter');
  await expression(page).press('Enter');
  await expect(page).toHaveURL(new RegExp(NEW + '$'));
  const request = sent(page);
  await name(page).press('Control+Enter');
  await request;
  await expect(page).toHaveURL(/cron=by-keys$/);
});

test('one that is there is turned off, copied and deleted from its page', async ({ page }) => {
  await page.goto(RELEASE);
  const more = page.getByRole('button', { name: 'More for release-11.4' });
  await name(page).fill('typed-meanwhile');
  await more.click();
  await page.getByRole('menuitem', { name: 'Turn off' }).click();
  await expect(page.getByText('It is off: it starts nothing.')).toBeVisible();
  await expect(next(page)).toContainText('Next five runs, if turned on');
  await expect(says(page)).toHaveText('It is offSaving does not turn it on');
  await expect(name(page)).toHaveValue('typed-meanwhile');
  await more.click();
  await page.getByRole('menuitem', { name: 'Delete…' }).click();
  await expect(page.getByRole('button', { name: 'Keep' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('delete-cron')).toHaveCount(0);
  await expect(more).toBeFocused();
  await more.click();
  await page.getByRole('menuitem', { name: 'Copy as saved' }).click();
  await page.getByRole('button', { name: 'Leave', exact: true }).click();
  await expect(name(page)).toHaveValue('release-11.4-copy');
  await expect(page.getByTestId('run-branch')).toContainText('11.4');
  await page.goto(RELEASE);
  await more.click();
  await page.getByRole('menuitem', { name: 'Delete…' }).click();
  await page.getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(AT + '$'));
  await expect(page.getByTestId('cron-warm-cache')).toBeVisible();
  await expect(page.getByTestId('cron-release-11.4')).toHaveCount(0);
  await page.goto(RELEASE);
  await expect(page.getByTestId('cron-gone')).toBeVisible();
});

test('one of a file is told, with where it is changed, and copied', async ({ page }) => {
  await page.goto(AT + '/109');
  await expect(page.getByTestId('cron-file')).toContainText('.woodpecker/mtr.yaml, under crons › nightly');
  await expect(page.getByRole('link', { name: 'Open the file' })).toHaveAttribute(
    'href',
    /\/blob\/[0-9a-f]+\/\.woodpecker\/mtr\.yaml$/,
  );
  await expect(page.locator('.ro')).toContainText('mtr, build');
  await expect(page.locator('.cnf :is(input, select, textarea)')).toHaveCount(0);
  await page.getByRole('button', { name: 'Turn off' }).click();
  await expect(page.getByText('It is off: it starts nothing.')).toBeVisible();
  await expect(next(page).locator('.next > span')).toHaveCount(17);
  await page.getByRole('link', { name: 'Copy as one made here' }).click();
  await expect(name(page)).toHaveValue('mtr-nightly-copy');
  await expect(page.getByLabel('What to run')).toHaveValue('mtr');
});

test('who may not push is told so before any field', async ({ page }) => {
  await crons(page, 'reader');
  await page.goto(NEW);
  await expect(page.getByTestId('cron-no-right')).toContainText('You can read this repository, not change its crons.');
  await expect(page.locator('.cnf input')).toHaveCount(0);
});

test('its text can be read in every theme', async ({ page }) => {
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto(AT + '/102');
    await expect(page.locator('#cron-branch-is')).toHaveClass('warn');
    const at: [string, Locator][] = [
      ['amber', page.locator('#cron-branch-is')],
      ['head of the times', next(page).locator('.h').first()],
      ['bar', says(page).locator('span')],
      ['a day', page.locator('.cnf .segs button').nth(1)],
    ];
    for (const [of, el] of at) expect(await contrast(el), `${theme}: ${of}`).toBeGreaterThanOrEqual(4.5);
    await page.goto(NEW + '?copy=103');
    await pickBranch(page, '10.6-docs');
    await expect(answer(page).locator('.er b')).toBeVisible();
    expect(await contrast(answer(page).locator('.er b')), `${theme}: nothing`).toBeGreaterThanOrEqual(4.5);
  }
});

test.describe('on a phone', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  for (const width of [360, 390])
    test(`fits ${width} px, Save and the fields under a thumb`, async ({ page }) => {
      await page.setViewportSize({ width, height: 780 });
      for (const url of ['/new', '/new?copy=103', '/102', '/109']) {
        await page.goto(AT + url);
        await expect(answer(page).locator('h2, [role="alert"]').first()).toBeVisible();
        await expect(page.locator('.cnf .own-bar')).toBeInViewport({ ratio: 1 });
        const seen = await page.evaluate(() => ({
          over: document.documentElement.scrollWidth - innerWidth,
          low: [...document.querySelectorAll('.cnf :is(button, select, input, a, summary)')]
            .map((e) => ({ e, r: (e.closest('span.in') ?? e).getBoundingClientRect() }))
            .filter(({ r }) => r.height > 0 && r.height < 43.5)
            .map(({ e, r }) => `${e.className} ${e.textContent} ${r.height}`),
        }));
        expect(seen, url).toEqual({ over: 0, low: [] });
      }
    });

  test('those left out are folded, the times stand under the schedule', async ({ page }) => {
    await page.goto(NEW);
    const left = answer(page).locator('details');
    await expect(left.locator('summary')).toHaveText('2 left out');
    await expect(left).not.toHaveAttribute('open');
    const top = (l: Locator) => l.evaluate((e) => e.getBoundingClientRect().top);
    const order = [
      name(page),
      expression(page),
      next(page),
      page.getByLabel('What to run'),
      answer(page),
      saveRun(page),
    ];
    const tops = await Promise.all(order.map(top));
    expect(tops).toEqual([...tops].sort((a, b) => a - b));
  });
});

test.describe('a session that ends while a cron is typed', () => {
  test.afterEach(({ page }) => session(page));
  for (const width of [360, 390, 1440])
    test(`at ${width}: it is told beside the field that has the focus`, async ({ page }) => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(NEW);
      await name(page).fill('typed');
      await endsWhileAway(page);
      const apart = async (field: Locator) => {
        await field.focus();
        const [f, n] = [(await field.boundingBox())!, (await outNotice(page).boundingBox())!];
        expect(n.y >= f.y + f.height || n.y + n.height <= f.y).toBe(true);
        await expect(outNotice(page)).toBeInViewport({ ratio: 1 });
      };
      await apart(name(page));
      await apart(expression(page));
      await expect(name(page)).toHaveValue('typed');
      await expect(page).toHaveURL(NEW);
      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${width}-cron-signed-out.png` });
    });

  test('who leaves without saving is led to the login, and by it to where they went', async ({ page }) => {
    await page.goto(NEW);
    await name(page).fill('typed');
    await endsWhileAway(page);
    await page.getByRole('link', { name: 'Stats' }).first().click();
    await page.getByRole('group', { name: 'Leave without saving?' }).getByRole('button', { name: 'Leave' }).click();
    await expect(page).toHaveURL('/login?return_to=' + encodeURIComponent('/stats'));
    await expect(page.getByRole('link', { name: /^Sign in with/ }).first()).toBeVisible();
    await session(page);
    await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
    await expect(page).toHaveURL(/\/stats/);
    await expect(page.locator('.over-out')).toHaveCount(0);
  });
});
