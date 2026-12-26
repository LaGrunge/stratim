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

// Builds, Access and Extensions: the settings the registry of the server draws,
// where each comes from, and how it is changed.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';
import { sections } from './places';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const AT = `/r/${REPO}/settings`;
const ORG = '/o/mariadb-corporation/settings';
const PHONE = { width: 390, height: 844 };
const SETTINGS = '**/api/v2/repos/*/settings';

type Values = Record<string, unknown>;
/** own: what a repository or the organization sets from the start, by its id. */
const fixture = (
  page: Page,
  own: { repo?: Record<number, Values>; org?: Record<number, Values> } = {},
  mode = 'admin',
) => page.request.post('/__fixture/settings?' + new URLSearchParams({ mode, own: JSON.stringify(own) }).toString());
const field = (page: Page, key: string) => page.locator(`[id="${key}"]`);
const timeout = (page: Page) => page.getByRole('textbox', { name: 'Timeout', exact: true });
const bar = (page: Page) => page.locator('.stg .sv');
const press = (page: Page, key: string, name: string | RegExp) =>
  field(page, key).getByRole('button', { name }).click();
/** What the page sends to change the settings, but for what it only tries. */
const changes = (page: Page) => {
  const sent: Values[] = [];
  page.on('request', (r) => {
    if (r.method() !== 'PATCH') return;
    const body = r.postDataJSON() as { settings: Values; dry_run?: boolean };
    if (!body.dry_run) sent.push(body.settings);
  });
  return sent;
};

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('a pick holds at once, tells who made it, and goes back', async ({ page }) => {
  await page.goto(AT + '/builds');
  const runs = field(page, 'accept.pull_requests');
  await expect(runs).toContainText('The server’s default');
  await runs.getByRole('radio', { name: 'Off' }).click();
  await expect(runs).toContainText('Holds from the next pipeline.');
  await expect(sections(page).getByRole('link', { name: /Builds/ })).toContainText('1 set here');
  await runs.getByRole('button', { name: 'Undo' }).click();
  await expect(runs.getByRole('radio', { name: 'On', exact: true })).toBeChecked();
  await runs.getByRole('radio', { name: 'Off' }).click();
  await expect(runs).toContainText('Holds from the next pipeline.');
  await page.reload();
  await expect(runs).toContainText('Set here, inherited is On · LaGrunge, just now');
  await runs.getByRole('button', { name: /^Reset to inherited/ }).click();
  await expect(runs.getByRole('radio', { name: 'On', exact: true })).toBeChecked();
  await expect(sections(page).getByRole('link', { name: /Builds/ })).not.toContainText('set here');
});

test('what is typed waits for one button', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/builds');
  await timeout(page).fill('90');
  await expect(bar(page)).toContainText('Not saved yet. Timeout. Holds from the next pipeline.');
  await page.getByRole('textbox', { name: 'Configuration file' }).fill('.ci/');
  await expect(bar(page)).toContainText('2 changes');
  expect(sent).toEqual([]);
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(bar(page)).toContainText('Holds from the next pipeline.');
  await expect(field(page, 'timeout_minutes')).toContainText('Set here, inherited is 60 minutes');
  expect(sent).toEqual([{ timeout_minutes: 90, config_file: '.ci/' }]);
  await heardAgain(page);
  await bar(page).getByRole('button', { name: 'Undo' }).click();
  await expect(timeout(page)).toHaveValue('60');
  await expect(page.getByRole('textbox', { name: 'Configuration file' })).toHaveValue('');
});

test('what the server would not take is told at its field, before it is sent', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/builds');
  const minutes = timeout(page);
  await minutes.fill('525601');
  await expect(field(page, 'timeout_minutes').getByRole('alert')).toHaveText('Whole minutes, 1 to 525600.');
  await expect(minutes).toHaveAttribute('aria-invalid', 'true');
  await expect(bar(page)).toContainText('Not saved: Timeout needs a fix.');
  await page.getByRole('textbox', { name: 'Configuration file' }).focus();
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(minutes).toBeFocused();
  await minutes.fill('soon');
  await expect(field(page, 'timeout_minutes').getByRole('alert')).toHaveText('Whole minutes, 1 or more.');
  expect(sent).toEqual([]);
  await bar(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(minutes).toHaveValue('60');
  await expect(bar(page)).toHaveCount(0);
});

test('what is typed is not lost without asking', async ({ page }) => {
  await page.goto(AT + '/builds');
  await timeout(page).fill('90');
  await sections(page).getByRole('link', { name: 'Access' }).click();
  const asks = page.getByRole('group', { name: 'Leave without saving?' });
  await expect(asks.getByRole('button', { name: 'Stay' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(timeout(page)).toHaveValue('90');
  await sections(page).getByRole('link', { name: 'Access' }).click();
  await asks.getByRole('button', { name: 'Leave' }).click();
  await expect(field(page, 'visibility')).toBeVisible();
});

test('what somebody else set meanwhile is shown, not written over', async ({ page }) => {
  await fixture(page, {}, 'other');
  await page.goto(AT + '/builds');
  await timeout(page).fill('90');
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(bar(page).or(page.locator('.foot.bad'))).toContainText('It was set to 95 minutes by bob meanwhile');
  await expect(field(page, 'timeout_minutes')).toContainText('now it is 95 minutes');
  await expect(timeout(page)).toHaveValue('90');
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(field(page, 'timeout_minutes')).toContainText('Set here');
  await expect(timeout(page)).toHaveValue('90');
});

test('the events whose pipelines are canceled', async ({ page }) => {
  await page.goto(AT + '/builds');
  const events = field(page, 'cancel_previous.events');
  const main = field(page, 'cancel_previous.default_branch');
  await expect(events.getByRole('checkbox', { checked: true })).toHaveCount(2);
  await expect(main).not.toContainText('does nothing');
  await events.getByLabel('Push').click();
  await expect(events).toContainText('Holds from the next pipeline.');
  await expect(main).toContainText('It does nothing now: Push is not picked above.');
});

test('to show it to everybody is asked about first, and it goes back to the forge', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/access');
  const sees = field(page, 'visibility');
  await expect(sees.getByRole('radio', { name: /^As on the forge/ })).toBeChecked();
  await sees.getByRole('radio', { name: /^Internal/ }).click();
  await expect(sees).toContainText('Holds now.');
  await sees.getByRole('radio', { name: /^Public/ }).click();
  const asks = page.getByRole('group', { name: 'Make it public?' });
  await expect(asks.getByRole('button', { name: 'Make it public' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(asks).toHaveCount(0);
  expect(sent).toEqual([{ visibility: 'internal' }]);
  await sees.getByRole('radio', { name: /^Private/ }).click();
  await expect(sees).toContainText('Holds now.');
  await expect(sees.getByRole('radio', { name: /^Private/ })).toBeChecked();
  await expect.poll(() => sent).toHaveLength(2);
  await page.reload();
  await expect(sees).toContainText('Set here, on the forge it is Public');
  await sees.getByRole('radio', { name: /^Public/ }).click();
  await asks.getByRole('button', { name: 'Make it public' }).click();
  await expect(sees.getByRole('radio', { name: /^Public/ })).toBeChecked();
  await expect(sees).toContainText('Holds now.');
  // it is public there too: nothing to ask
  await sees.getByRole('radio', { name: /^As on the forge/ }).click();
  await expect(sees.getByRole('radio', { name: /^As on the forge/ })).toBeChecked();
  await expect.poll(() => sent.map((s) => s.visibility)).toEqual(['internal', 'private', 'public', null]);
});

test('whatever leads to public asks: the way back to the forge, a reset, an undo', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/access');
  const sees = field(page, 'visibility');
  const asks = page.getByRole('group', { name: 'Make it public?' });
  await sees.getByRole('radio', { name: /^Private/ }).click();
  await expect(sees).toContainText('Holds now.');
  await sees.getByRole('button', { name: 'Undo' }).click();
  await heardAgain(page);
  await asks.getByRole('button', { name: 'Cancel' }).click();
  await expect(sees.getByRole('radio', { name: /^Private/ })).toBeFocused();
  await sees.getByRole('radio', { name: /^As on the forge/ }).click();
  await expect(asks).toBeVisible();
  await page.keyboard.press('Escape');
  await page.reload();
  await sees.getByRole('button', { name: /^Reset to inherited/ }).click();
  await expect(asks).toBeVisible();
  expect(sent).toEqual([{ visibility: 'private' }]);
  await heardAgain(page);
  await asks.getByRole('button', { name: 'Make it public' }).click();
  await expect(sees.getByRole('radio', { name: /^As on the forge/ })).toBeChecked();
  expect(sent).toEqual([{ visibility: 'private' }, { visibility: null }]);
});

test('to run every pipeline without an approval is asked about first', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/access');
  const waits = field(page, 'approval.required_for');
  await expect(waits.getByRole('radio', { name: /^No one/ })).toContainText('pull requests of anybody');
  await waits.getByRole('radio', { name: /^No one/ }).click();
  const asks = page.getByRole('group', { name: 'Run every pipeline at once?' });
  await expect(asks).toContainText('Pull requests of anybody will run too');
  await asks.getByRole('button', { name: 'Cancel' }).click();
  expect(sent).toEqual([]);
  await waits.getByRole('radio', { name: /^No one/ }).click();
  await asks.getByRole('button', { name: 'Run them at once' }).click();
  await expect(waits).toContainText('Holds from the next pipeline.');
  expect(sent).toEqual([{ 'approval.required_for': 'none' }]);
});

test('the arrows only move the focus where a pick is saved, and stop at the ends', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/access');
  const radios = field(page, 'approval.required_for').getByRole('radio');
  await radios.last().click();
  await expect.poll(() => sent.length).toBe(1);
  await radios.last().focus();
  await page.keyboard.press('ArrowDown');
  await expect(radios.last()).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(radios.nth(2)).toBeFocused();
  await expect(radios.last()).toBeChecked();
  expect(sent).toHaveLength(1);
  await page.keyboard.press('Space');
  await expect(radios.nth(2)).toBeChecked();
  await expect.poll(() => sent.length).toBe(2);
  await page.goto(AT);
  const review = page.getByTestId('review-rule').getByRole('radio');
  await review.first().focus();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await expect(review.last()).toBeFocused();
  expect(sent).toHaveLength(2);
});

/** Somebody else sets it. */
async function theirs(page: Page, settings: Values) {
  const { csrf } = (await (await page.request.get('/api/v2/whoami')).json()) as { csrf: string };
  const headers = { 'X-CSRF-TOKEN': csrf };
  const answer = await page.request.patch('/api/v2/repos/2/settings', { data: { settings }, headers });
  expect(answer.ok()).toBe(true);
}
/** The changes of the page wait for `go`; before the first one somebody sets `other`. */
async function hold(page: Page, other?: Values) {
  let go = () => {};
  const free = new Promise<void>((ok) => (go = ok));
  let first = true;
  await page.route(SETTINGS, async (route) => {
    const body = route.request().method() === 'PATCH' && (route.request().postDataJSON() as { dry_run?: boolean });
    if (!body || body.dry_run) return route.continue();
    if (first && other) await theirs(page, other);
    first = false;
    await free;
    return route.continue();
  });
  return go;
}

test('a pick that waits is not sent over what somebody else set', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/access');
  const waits = field(page, 'approval.required_for');
  await expect(waits.getByRole('radio', { name: 'Pull requests from forks' })).toBeChecked();
  const go = await hold(page, { 'approval.required_for': 'pull_requests' });
  await waits.getByRole('radio', { name: /^Everything/ }).click();
  await waits.getByRole('radio', { name: 'Pull requests from forks' }).click();
  go();
  await expect(waits.getByRole('alert')).toContainText('It was set to All pull requests by');
  await expect(waits.getByRole('radio', { name: 'All pull requests' })).toBeChecked();
  expect(sent).toHaveLength(1);
});

test('what somebody else set after a pick is not undone', async ({ page }) => {
  await page.goto(AT + '/builds');
  const file = field(page, 'accept.pull_requests');
  await file.getByRole('radio', { name: 'Off' }).click();
  await expect(file.getByRole('button', { name: 'Undo' })).toBeVisible();
  await theirs(page, { 'accept.pull_requests': true });
  // the answer to another change brings it
  await field(page, 'cancel_previous.events').getByLabel('Push').click();
  await expect(file.getByRole('radio', { name: 'On', exact: true })).toBeChecked();
  await expect(file.getByRole('button', { name: 'Undo' })).toHaveCount(0);
  await expect(file).toContainText('Set here');
});

test('many changes at once do not get in the way of each other', async ({ page }) => {
  const refused: number[] = [];
  page.on('response', (r) => void (r.status() === 409 && refused.push(r.status())));
  await fixture(page, { repo: { 2: { 'extensions.config.url': 'https://ci.example.com' } } });
  await page.goto(AT + '/access');
  const names = ['trusted.network', 'trusted.volumes', 'trusted.security'];
  await expect(field(page, names[0]!)).toBeVisible();
  const go = await hold(page);
  for (const name of names) await field(page, name).getByRole('radio', { name: 'On', exact: true }).click();
  await field(page, 'approval.required_for').getByRole('radio', { name: /^All/ }).click();
  await field(page, 'visibility')
    .getByRole('radio', { name: /^Private/ })
    .click();
  go();
  for (const name of [...names, 'approval.required_for'])
    await expect(field(page, name)).toContainText('Holds from the next pipeline.');
  await expect(field(page, 'visibility')).toContainText('Holds now.');
  expect(refused).toEqual([]);
});

test('an entry tried again is added to what somebody else added', async ({ page }) => {
  await page.goto(AT + '/access');
  const never = field(page, 'approval.never_for');
  await press(page, 'approval.never_for', 'Add a login');
  (await hold(page, { 'approval.never_for': ['ann'] }))();
  await page.keyboard.type('bob');
  await page.keyboard.press('Enter');
  await expect(never.getByRole('alert')).toContainText('It was set to ann by');
  await never.getByRole('button', { name: 'Try again' }).click();
  await expect(never.getByRole('button', { name: /^Remove/ })).toHaveText(['ann', 'bob']);
});

test('what is typed, an undo and an open entry stay as the window turns', async ({ page }) => {
  const LYING = { width: 844, height: 390 };
  await page.setViewportSize(PHONE);
  await page.goto(AT + '/builds');
  await field(page, 'accept.pull_requests').getByRole('radio', { name: 'Off' }).click();
  await timeout(page).fill('90');
  for (const size of [LYING, PHONE, { width: 1440, height: 900 }, { width: 600, height: 900 }]) {
    await page.setViewportSize(size);
    await expect(timeout(page)).toHaveValue('90');
    await expect(field(page, 'accept.pull_requests').getByRole('button', { name: 'Undo' })).toBeVisible();
  }
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(field(page, 'timeout_minutes')).toContainText('Set here');
  await page.goto(AT + '/access');
  await press(page, 'approval.never_for', 'Add a login');
  await page.keyboard.type('bob');
  await page.setViewportSize(LYING);
  await expect(field(page, 'approval.never_for').getByRole('textbox')).toHaveValue('bob');
});

test('the form of a tracker stays as the window turns, also with no section in the address', async ({ page }) => {
  await page.goto(AT);
  await page.getByRole('button', { name: 'Add a tracker', exact: true }).click();
  await page.getByLabel('Address of a ticket').fill('https://jira.example.com/browse/ABC-1');
  await page.setViewportSize(PHONE);
  await expect(page.getByLabel('Address of a ticket')).toHaveValue('https://jira.example.com/browse/ABC-1');
  await page.setViewportSize({ width: 844, height: 390 });
  await expect(page.getByLabel('Address of a ticket')).toHaveValue('https://jira.example.com/browse/ABC-1');
  await page.getByRole('button', { name: 'Cancel' }).click();
  await page.setViewportSize(PHONE);
  await page.locator('.stg .up a').click();
  await expect(sections(page)).toBeVisible();
});

test('an entry that is typed and not added is asked about', async ({ page }) => {
  await page.goto(AT + '/access');
  await press(page, 'approval.never_for', 'Add a login');
  await page.keyboard.type('bob');
  await sections(page).getByRole('link', { name: 'Builds' }).click();
  const asks = page.getByRole('group', { name: 'Leave without saving?' });
  await asks.getByRole('button', { name: 'Stay' }).click();
  await expect(field(page, 'approval.never_for').getByRole('textbox')).toHaveValue('bob');
  await field(page, 'approval.never_for').getByRole('button', { name: 'Cancel' }).click();
  await sections(page).getByRole('link', { name: 'Builds' }).click();
  await expect(timeout(page)).toBeVisible();
});

test('who leaves during a save is not asked when it was taken', async ({ page }) => {
  await page.goto(AT + '/builds');
  const asks = page.getByRole('group', { name: 'Leave without saving?' });
  await timeout(page).fill('90');
  const go = await hold(page);
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await sections(page).getByRole('link', { name: 'Access' }).click();
  await expect(bar(page)).toContainText('Saving…');
  await expect(asks).toHaveCount(0);
  go();
  await expect(field(page, 'visibility')).toBeVisible();
  await expect(asks).toHaveCount(0);
  await sections(page).getByRole('link', { name: 'Builds' }).click();
  await expect(timeout(page)).toHaveValue('90');
});

test('who leaves during a save that takes long is asked, and leaves once it is taken', async ({ page }) => {
  await page.goto(AT + '/builds');
  await timeout(page).fill('90');
  const go = await hold(page);
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await sections(page).getByRole('link', { name: 'Access' }).click();
  await expect(page.getByRole('group', { name: 'Leave without saving?' })).toBeVisible({ timeout: 10_000 });
  go();
  await expect(field(page, 'visibility')).toBeVisible();
});

/** The changes of the page are refused, once `go` is called. */
async function refuse(page: Page, message = 'only an admin') {
  let go = () => {};
  const free = new Promise<void>((ok) => (go = ok));
  await page.route(SETTINGS, async (route) => {
    const body = route.request().method() === 'PATCH' && (route.request().postDataJSON() as { dry_run?: boolean });
    if (!body || body.dry_run) return route.continue();
    await free;
    return route.fulfill({ status: 403, json: { error: { code: 'forbidden', message } } });
  });
  return go;
}

test('who leaves during a save is asked when it was not taken', async ({ page }) => {
  await page.goto(AT + '/builds');
  await timeout(page).fill('90');
  const go = await refuse(page);
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await sections(page).getByRole('link', { name: 'Access' }).click();
  go();
  await page.getByRole('group', { name: 'Leave without saving?' }).getByRole('button', { name: 'Stay' }).click();
  await expect(bar(page)).toContainText('Only an admin.');
  await expect(timeout(page)).toHaveValue('90');
});

test('a pick that fails after its page was left is told over the next one', async ({ page }) => {
  await page.goto(AT + '/builds');
  const go = await refuse(page);
  await field(page, 'accept.pull_requests').getByRole('radio', { name: 'Off' }).click();
  await page.getByRole('link', { name: 'Pipelines' }).first().click();
  await expect(page).toHaveURL(/\/pipelines/);
  go();
  const told = page.getByRole('alert').filter({ hasText: REPO });
  await expect(told).toContainText(`“Run pull requests” was not changed in ${REPO}. Only an admin.`);
  await told.getByRole('link', { name: 'Open it' }).click();
  await expect(field(page, 'accept.pull_requests')).toBeInViewport();
  await expect(told).toHaveCount(0);
});

test('what failed is told until its page is open', async ({ page }) => {
  await page.goto(AT + '/builds');
  const go = await refuse(page);
  await field(page, 'accept.pull_requests').getByRole('radio', { name: 'Off' }).click();
  await sections(page).getByRole('link', { name: 'Access' }).click();
  await press(page, 'approval.never_for', 'Add a login');
  await page.keyboard.type('bob');
  go();
  const told = page.getByRole('alert').filter({ hasText: 'was not changed' });
  await told.getByRole('link', { name: 'Open it' }).click();
  const asks = page.getByRole('group', { name: 'Leave without saving?' });
  await asks.getByRole('button', { name: 'Stay' }).click();
  await expect(told).toBeVisible();
  await told.getByRole('link', { name: 'Open it' }).click();
  await asks.getByRole('button', { name: 'Leave' }).click();
  await expect(field(page, 'accept.pull_requests')).toBeInViewport();
  await expect(told).toHaveCount(0);
});

test('a reset from the organization asks by what it has now, also when the repository was read before', async ({
  page,
}) => {
  await fixture(page, { repo: { 2: { 'approval.required_for': 'all_events' } } });
  const sent = changes(page);
  await page.goto(AT + '/access');
  await expect(field(page, 'approval.required_for')).toContainText('Set here');
  // within the page: what was read of the repository is kept
  await page.evaluate((to) => history.pushState({}, '', to), ORG + '/access');
  const waits = field(page, 'approval.required_for');
  await expect(waits).toContainText('1 of 11 repositories sets its own');
  await waits.getByRole('radio', { name: /^No one/ }).click();
  const asks = page.getByRole('group', { name: 'Run every pipeline at once?' });
  await asks.getByRole('button', { name: 'Run them at once' }).click();
  await expect(waits).toContainText('Holds from the next pipeline');
  await press(page, 'approval.required_for', /sets its own/);
  const own = page.getByRole('list', { name: 'Repositories that set their own: Wait for approval' });
  await own.getByRole('button', { name: /^Reset to inherited/ }).click();
  await expect(asks).toBeVisible();
  expect(sent).toEqual([{ 'approval.required_for': 'none' }]);
  await heardAgain(page);
  await asks.getByRole('button', { name: 'Run them at once' }).click();
  await expect(own).toContainText('It follows the organization.');
  expect(sent).toHaveLength(2);
});

test('after a save and a reset of what is typed the focus is on its field', async ({ page }) => {
  await page.goto(AT + '/builds');
  await timeout(page).fill('90');
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(field(page, 'timeout_minutes')).toContainText('Set here');
  await expect(timeout(page)).toBeFocused();
  await field(page, 'timeout_minutes')
    .getByRole('button', { name: /^Reset to inherited/ })
    .click();
  await expect(timeout(page)).toHaveValue('60');
  await expect(timeout(page)).toBeFocused();
});

test('saved before it was checked, what is wrong is told at its field', async ({ page }) => {
  await page.goto(AT + '/builds');
  await timeout(page).fill('525601');
  await page.keyboard.press('Enter');
  await expect(field(page, 'timeout_minutes').getByRole('alert')).toHaveText('Whole minutes, 1 to 525600.');
  await expect(bar(page)).toContainText('Not saved: Timeout needs a fix.');
  await expect(timeout(page)).toBeFocused();
});

test('the most minutes are of who is not an admin of the server', async ({ page }) => {
  await page.goto(AT + '/builds');
  const minutes = field(page, 'timeout_minutes');
  await expect(minutes).toContainText('Others than the admins of the server may set 480 minutes at most.');
  await timeout(page).fill('900');
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(minutes).toContainText('Set here');
  await fixture(page, {}, 'repo-admin');
  await page.reload();
  await expect(minutes).toContainText('At most 480 minutes on this server.');
  await timeout(page).fill('900');
  await expect(minutes.getByRole('alert')).toHaveText('Whole minutes, 1 to 480.');
});

test('the repositories that set their own are asked for again', async ({ page }) => {
  let down = true;
  await page.route('**/settings/overrides', (route) =>
    down ? route.fulfill({ status: 403, json: { error: { code: 'x', message: 'down' } } }) : route.continue(),
  );
  await page.goto(ORG + '/builds');
  const told = page.getByRole('alert').filter({ hasText: 'Which repositories set their own could not be read.' });
  await expect(told).toBeVisible({ timeout: 15_000 });
  down = false;
  await told.getByRole('button', { name: 'Try again' }).click();
  await expect(field(page, 'accept.pull_requests')).toContainText('All 11 repositories follow');
  await expect(told).toHaveCount(0);
});

test('what is asked of a service with no address does nothing, and says so', async ({ page }) => {
  await page.goto(AT + '/extensions');
  await expect(field(page, 'extensions.config.only')).toContainText('It does nothing now: the service has no address.');
});

test('logins are added and removed', async ({ page }) => {
  await page.goto(AT + '/access');
  const never = field(page, 'approval.never_for');
  await press(page, 'approval.never_for', 'Add a login');
  await expect(never.getByRole('textbox')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(never.getByRole('button', { name: 'Add a login' })).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.type('ann, bob');
  await page.keyboard.press('Enter');
  await expect(never.getByRole('button', { name: /^Remove/ })).toHaveText(['ann', 'bob']);
  await expect(never).toContainText('Holds from the next pipeline.');
  await press(page, 'approval.never_for', 'Remove ann');
  await expect(never.getByRole('button', { name: /^Remove/ })).toHaveText(['bob']);
});

test('what containers may is changed only by an admin of the server', async ({ page }) => {
  await fixture(page, { repo: { 2: { 'trusted.volumes': true } } }, 'repo-admin');
  await page.goto(AT + '/access');
  const volumes = field(page, 'trusted.volumes');
  await expect(volumes).toContainText('Changed only by an admin of the server.');
  await expect(volumes.locator('.val')).toHaveText('On');
  await expect(volumes.getByRole('radio')).toHaveCount(0);
  await expect(field(page, 'visibility').getByRole('radio')).toHaveCount(4);
  await fixture(page);
  await page.reload();
  await volumes.getByRole('radio', { name: 'On', exact: true }).click();
  await expect(volumes).toContainText('Holds from the next pipeline.');
});

test('who only reads has Builds without a button, and no Access or Extensions', async ({ page }) => {
  await fixture(page, { repo: { 2: { timeout_minutes: 90 } } }, 'reader');
  await page.goto(AT + '/builds');
  await expect(field(page, 'timeout_minutes')).toContainText('90 minutes');
  await expect(page.getByTestId('fields').getByRole('button')).toHaveCount(0);
  await expect(page.getByTestId('fields').locator('input')).toHaveCount(0);
  await expect(sections(page).getByRole('link', { name: 'Builds' })).toBeVisible();
  await expect(sections(page).getByRole('link', { name: /Access|Extensions/ })).toHaveCount(0);
  for (const section of ['/access', '/extensions']) {
    await page.goto(AT + section);
    await expect(page.locator('.stg')).toContainText('Only admins of the repository see this section.');
    await expect(page.getByTestId('fields')).toHaveCount(0);
  }
});

test('the services of the extensions, and the key they check with', async ({ page }) => {
  const sent = changes(page);
  await page.goto(AT + '/extensions');
  await page.getByRole('textbox', { name: 'Configuration service', exact: true }).fill('ci.example.com');
  await expect(field(page, 'extensions.config.url').getByRole('alert')).toHaveText('Want an http or https address.');
  await page.getByRole('textbox', { name: 'Configuration service', exact: true }).fill('https://ci.example.com/');
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(field(page, 'extensions.config.url')).toContainText('Set here, the default is empty');
  await field(page, 'extensions.config.only').getByRole('radio', { name: 'On', exact: true }).click();
  await expect
    .poll(() => sent)
    .toEqual([{ 'extensions.config.url': 'https://ci.example.com/' }, { 'extensions.config.only': true }]);
  await expect(page.getByTestId('public-key')).toContainText('BEGIN PUBLIC KEY');
});

test('an organization tells which repositories set their own, and has one follow again', async ({ page }) => {
  await fixture(page, { repo: { 2: { timeout_minutes: 120 }, 903: { timeout_minutes: 90 } } });
  await page.goto(ORG + '/builds');
  const minutes = field(page, 'timeout_minutes');
  await expect(field(page, 'accept.pull_requests')).toContainText('All 11 repositories follow');
  await minutes.getByRole('button', { name: '2 of 11 repositories set their own' }).click();
  const own = page.getByRole('list', { name: 'Repositories that set their own: Timeout' });
  await expect(own.getByRole('listitem')).toHaveCount(2);
  await own.getByRole('button', { name: /of mariadb-corporation\/connector-c$/ }).click();
  await expect(own.getByRole('listitem').first()).toContainText('It follows the organization.');
  await expect(minutes).toContainText('1 of 11 repositories sets its own');
  await own.getByRole('button', { name: 'Undo' }).click();
  await expect(minutes).toContainText('2 of 11 repositories set their own');
  await timeout(page).fill('240');
  await expect(bar(page)).toContainText('9 repositories follow it.');
  await bar(page).getByRole('button', { name: 'Save' }).click();
  await expect(bar(page)).toContainText('in every repository that sets nothing itself.');
  await own.getByRole('link', { name: 'mariadb-columnstore-engine' }).click();
  await expect(minutes).toContainText('Set here, inherited is 240 minutes');
});

test('the address of a setting brings it into view', async ({ page }) => {
  await page.setViewportSize(PHONE);
  await page.goto(AT + '/access#trusted.security');
  await expect(field(page, 'trusted.security')).toBeInViewport();
  await expect(field(page, 'trusted.security')).toHaveClass(/\bled\b/);
});

test('rights not known yet are told, and asked for again', async ({ page }) => {
  await fixture(page, {}, 'asking');
  await page.goto(AT + '/access');
  await expect(page.locator('.stg')).toContainText('Your rights here are not known yet');
  await expect(page.getByTestId('fields')).toHaveCount(0);
  await expect(field(page, 'visibility').getByRole('radio')).toHaveCount(4, { timeout: 15_000 });
});

test('on a phone the menu of a pipeline leads to the settings of its repository', async ({ page }) => {
  await page.setViewportSize(PHONE);
  await page.goto(`/r/${REPO}/p/4518`);
  await expect(page.getByRole('link', { name: `Settings of ${REPO}` })).toHaveCount(0);
  await page.getByTestId('more').click();
  await page.getByRole('menuitem', { name: 'Repository settings' }).click();
  await expect(sections(page)).toBeVisible();
});

test('the pages of a pipeline and of a pull request lead to the settings', async ({ page }) => {
  for (const at of ['/p/4518', '/pull/3312']) {
    await page.goto(`/r/${REPO}${at}`);
    await page.getByRole('link', { name: `Settings of ${REPO}` }).click();
    await expect(page.getByTestId('review-rule')).toBeVisible();
  }
});

test('settings that cannot be shown for want of the schema are asked for again', async ({ page }) => {
  let down = true;
  await page.route('**/api/v2/settings/schema', (route) =>
    down ? route.fulfill({ status: 503, json: { error: { code: 'x', message: 'down' } } }) : route.continue(),
  );
  await page.goto(AT + '/builds');
  await expect(page.locator('.stg')).toContainText('The settings could not be read.');
  down = false;
  await page.getByTestId('settings').getByRole('button', { name: /again/i }).click();
  await expect(field(page, 'timeout_minutes')).toBeVisible();
});

test('a refused pick tells why, and what holds stays', async ({ page }) => {
  await page.goto(AT + '/builds');
  const runs = field(page, 'accept.pull_requests');
  await expect(runs).toBeVisible();
  await page.route(SETTINGS, (route) =>
    route.request().method() === 'PATCH'
      ? route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'only an admin' } } })
      : route.continue(),
  );
  await runs.getByRole('radio', { name: 'Off' }).click();
  await expect(runs.getByRole('alert')).toContainText('It was not changed.');
  await expect(runs.getByRole('radio', { name: 'On', exact: true })).toBeChecked();
});

for (const width of [360, 390, 1440])
  test(`the button for what is typed is in view, over nothing of the page: ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(AT + '/builds');
    await timeout(page).fill('90');
    const save = bar(page).getByRole('button', { name: 'Save' });
    await expect(save).toBeInViewport({ ratio: 1 });
    const { bottom, end } = await page.locator('.stg').evaluate((root) => ({
      bottom: root.querySelector('.sv')!.getBoundingClientRect().bottom,
      end: root.getBoundingClientRect().bottom,
    }));
    // it stands on the edge of the page
    expect(Math.abs(end - bottom)).toBeLessThan(2);
    await page.locator('.stg').evaluate((root) => root.scrollTo(0, root.scrollHeight));
    await expect(field(page, 'cancel_previous.default_branch').getByRole('radio').first()).toBeInViewport({ ratio: 1 });
    await save.click();
    await expect(field(page, 'timeout_minutes')).toContainText('Set here');
  });

for (const width of [320, 360, 390, 768, 1180, 1360])
  test(`nothing goes over the edge, a finger has its room: ${width}`, async ({ page }) => {
    await fixture(page, {
      repo: {
        2: {
          timeout_minutes: 120,
          'approval.never_for': ['a-login-that-is-as-long-as-they-come-1234', 'bob'],
          'git_credentials.images': ['registry.example.com/a-rather-long-name/of-an-image/for-clones'],
          'extensions.config.url': 'https://a-rather-long-host.example.com/with/a/long/path/of/the/service',
          visibility: 'private',
        },
      },
      org: { 1: { timeout_minutes: 240, 'cancel_previous.events': ['pull_request_closed', 'pull_request_metadata'] } },
    });
    await page.setViewportSize({ width, height: 844 });
    for (const at of [AT + '/builds', AT + '/access', AT + '/extensions', ORG + '/builds', ORG + '/access']) {
      await page.goto(at);
      await expect(page.getByTestId('fields')).toBeVisible();
      if (at === ORG + '/builds') {
        await press(page, 'timeout_minutes', /sets its own/);
        await timeout(page).fill('90');
      }
      if (at === AT + '/access') {
        await press(page, 'approval.never_for', 'Add a login');
        await field(page, 'visibility')
          .getByRole('radio', { name: /^Public/ })
          .click();
      }
      const faults = await page.locator('.stg').evaluate((root, narrow) => {
        const out = root.scrollWidth > root.clientWidth ? ['the page scrolls sideways'] : [];
        for (const e of root.querySelectorAll('a, button, label, input:not([type=checkbox])')) {
          const { height, right } = e.getBoundingClientRect();
          if (right > innerWidth) out.push('over the edge: ' + e.textContent);
          if (narrow && height < 43.9 && !e.closest('.crumbs, label') && !e.matches('.lnk'))
            out.push(`${height} high: ${e.textContent}`);
        }
        return out;
      }, width < 1180);
      expect(faults, at).toEqual([]);
    }
  });

test('the words can be read in each theme', async ({ page }) => {
  await fixture(page, { repo: { 2: { timeout_minutes: 120, 'approval.never_for': ['bob'] } } });
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    const reads = async (...all: string[]) => {
      for (const of of all)
        expect(await contrast(page.locator('.stg ' + of).first()), `${theme} ${of}`).toBeGreaterThanOrEqual(4.5);
    };
    await page.goto(AT + '/builds');
    await expect(page.getByTestId('fields')).toBeVisible();
    await reads('.op h3', '.op p', '.op .foot span', '.foot .here', '.foot .btn', '.ck', '.ty .min span');
    await timeout(page).fill('0');
    await expect(field(page, 'timeout_minutes').getByRole('alert')).not.toBeEmpty();
    await reads('.er', '.sv span', '.sv .btn', '.sv .pri');
    await page.goto(AT + '/access');
    await expect(page.getByTestId('fields')).toBeVisible();
    await reads('.rad b', '.rad span', '.rad [aria-checked=true] span', '.cks .btn');
    await page.goto(ORG + '/builds');
    await press(page, 'timeout_minutes', /sets its own/);
    await reads('.ovt .lnk', '.ovs a', '.ovs .foot span', '.ovs .btn');
  }
});
