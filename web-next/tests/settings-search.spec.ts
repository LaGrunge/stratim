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

// The settings in Jump to: what is found, the step that asks for a repository, and where one lands.
// cspell:ignore strat rati activedescendant
import { test, expect, type Locator, type Page } from '@playwright/test';

const COL = 'mariadb-corporation/mariadb-columnstore-engine';
const STR = 'LaGrunge/stratim';
const ORG = 'mariadb-corporation';
const BUILDS = `/r/${COL}/settings/builds`;
const PHONE = { width: 390, height: 844 };
const SCHEMA = '**/api/v2/settings/schema';

const jump = (page: Page) => page.getByRole('dialog', { name: 'Jump to' });
const field = (page: Page) => jump(page).getByRole('combobox');
const options = (page: Page) => jump(page).getByRole('option');
const option = (page: Page, name: string | RegExp) => jump(page).getByRole('option', { name });
const group = (page: Page, name: string) => jump(page).getByRole('group', { name, exact: true });
const groups = (page: Page) =>
  jump(page)
    .getByRole('group')
    .evaluateAll((all) => all.map((g) => g.getAttribute('aria-label')));
const chosen = (page: Page) => jump(page).locator('[aria-selected=true]');
const row = (page: Page, key: string) => page.locator(`[data-setting="${key}"]`);
const settings = (page: Page, query: string) => page.request.post('/__fixture/settings?' + query);

/** Opened on a page, with repositories in scope. */
async function open(page: Page, at = '/pipelines', scope = [STR, COL]) {
  if (scope.length) await page.addInitScript((s) => localStorage.setItem('stratim.scope', s), scope.join());
  await page.goto(at);
  await page.locator('h1').first().waitFor();
  await again(page);
}
async function again(page: Page) {
  await page.keyboard.press('Control+k');
  await expect(field(page)).toBeFocused();
}
async function openPhone(page: Page, width = PHONE.width) {
  await page.setViewportSize({ ...PHONE, width });
  await page.addInitScript((s) => localStorage.setItem('stratim.scope', s), [STR, COL].join());
  await page.goto('/pipelines');
  await page.getByRole('button', { name: 'More' }).click();
  await page.locator('dialog').getByRole('button', { name: 'Jump to…' }).click();
  await expect(field(page)).toBeFocused();
}

const told = (page: Page) => jump(page).getByRole('status');
const REPOS_READ = '**/api/v2/repos?limit=200';

/** What is asked for there waits until the answer is let go. */
async function hold(page: Page, url: string | RegExp) {
  let come = () => {};
  const held = new Promise<void>((go) => (come = go));
  await page.route(url, async (r) => {
    await held;
    await r.continue();
  });
  return () => come();
}
/** The list of the repositories with other rights, or others in it. */
async function repos(page: Page, change: (items: { full_name: string; rights: object }[]) => object[]) {
  await page.route(REPOS_READ, async (r) => {
    const { items } = await (await r.fetch()).json();
    await r.fulfill({ json: { items: change(items) } });
  });
}

/** It has the focus, without a ring, and is in the middle as far as the page goes. */
async function landed(page: Page, key: string) {
  const at = row(page, key);
  await expect(at).toBeFocused();
  await expect(at).toHaveCSS('outline-style', 'none');
  await expect(at).toBeInViewport({ ratio: 0.9 });
}
const markOf = (l: Locator) => l.evaluate((e) => getComputedStyle(e, '::before').opacity);
/** On a clock that stands: it is marked for two seconds, however long the page takes. */
async function marked(page: Page, key: string, go: () => Promise<unknown>) {
  const at = row(page, key);
  await page.clock.pauseAt(Date.now() + 60_000);
  await go();
  // the page's own timers go on, a little at a time
  const there = () => page.evaluate((k) => (document.activeElement as HTMLElement).dataset.setting === k, key);
  for (let ran = 0; ran < 1500 && !(await there()); ran += 10) {
    await page.clock.runFor(10);
    await new Promise((wait) => setTimeout(wait, 20));
  }
  await landed(page, key);
  await expect(at).toHaveClass(/\bled\b/);
  expect(await markOf(at)).toBe('1');
  await page.clock.runFor(2000);
  await expect(at).not.toHaveClass(/\bled\b/);
  return at;
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('nothing typed: the screens and the repositories, no setting, and what may be typed', async ({ page }) => {
  await open(page);
  await expect(field(page)).toHaveAttribute('placeholder', /a repository, a setting, or a pipeline number…$/);
  await expect(option(page, /^Actions screen$/)).toBeVisible();
  await expect(option(page, `${COL} pipelines`)).toBeVisible();
  await expect(jump(page).getByRole('group')).toHaveCount(0);
  await expect(option(page, /Timeout/)).toHaveCount(0);
  await expect(jump(page).getByRole('status')).toHaveText('');
});

test('what is found stands in groups, each row with whose it is and why', async ({ page }) => {
  await page.request.post('/__fixture/many-repos');
  await open(page);
  await field(page).fill('time');
  await expect(option(page, 'Timeout Builds of a repository asks which repository')).toHaveAttribute(
    'aria-selected',
    'true',
  );
  await expect(option(page, 'Crons matches timers section of a repository asks which repository')).toBeVisible();
  await expect(option(page, /^Builds/)).toHaveCount(0);
  await expect(jump(page).getByRole('status')).toHaveText('2 found.');
  await expect(jump(page).locator('mark')).toHaveText(['Time', 'time']);
  // a section comes first by its whole name
  await field(page).fill('builds');
  await expect(chosen(page)).toHaveText(/^Builds section of a repository/);
  await field(page).fill('npm_token');
  await expect(told(page)).toHaveText('Nothing here by that name.');
  await expect(jump(page).locator('.none').first()).toContainText('Nothing here by that name.');
  await expect(jump(page)).toContainText('Secrets, crons, agents and users are not searched by name.');
});

test('a match at the beginning of a word goes before one within it', async ({ page }) => {
  await open(page);
  await field(page).fill('pull');
  await expect(options(page).first()).toBeVisible();
  await expect.poll(() => groups(page)).toEqual(['Screens', 'Settings']);
  // of a repository in the midst of its name
  await field(page).fill('store');
  await expect.poll(() => groups(page)).toEqual(['Repositories']);
  await field(page).fill('tim');
  await expect.poll(() => groups(page)).toEqual(['Settings', 'Repositories']);
  await expect(chosen(page)).toHaveText(/^Timeout/);
});

test('on a page of settings they come first', async ({ page }) => {
  await open(page, BUILDS);
  await field(page).fill('pull');
  await expect.poll(() => groups(page)).toEqual(['Settings', 'Screens']);
  await expect(chosen(page)).toHaveText(/^Pull requests section of this repository$/);
});

test('six are shown, and the others on asking; of seven all', async ({ page }) => {
  await open(page);
  await field(page).fill('con');
  const found = group(page, 'Settings').getByRole('option');
  await expect(found).toHaveCount(7);
  await expect(found.last()).toHaveText(/^\d+ more$/);
  const more = Number.parseInt((await found.last().textContent())!, 10);
  expect(more).toBeGreaterThan(1);
  // it tells of all there are, not of the rows
  const others = await group(page, 'Repositories').getByRole('option').count();
  await expect(told(page)).toHaveText(`${others + 6 + more} found.`);
  await field(page).press('ArrowUp');
  for (let i = 0; i < 20 && !/more$/.test((await chosen(page).textContent())!); i++)
    await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(found).toHaveCount(6 + more);
  // the cursor is on the first of those that came
  await expect(found.nth(6)).toHaveAttribute('aria-selected', 'true');
  await field(page).fill('tok');
  await expect(found).toHaveCount(7);
  await expect(found.last()).toHaveText(/^Git login for the secret service/);
  await field(page).fill('extensions');
  await expect(found).toHaveCount(7);
  await expect(found.last()).toHaveText('2 more');
});

test('a number finds pipelines alone', async ({ page }) => {
  await open(page);
  await field(page).fill('480');
  await expect(options(page)).toHaveText([/^Pipeline #480/, /^Pipeline #480/]);
  await expect(jump(page).getByRole('group')).toHaveCount(0);
});

test('the step asks for the repository, and Esc leads back to what was typed', async ({ page }) => {
  await open(page);
  await field(page).fill('time');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  // Crons have no level of an organization
  await expect(jump(page).getByRole('status')).toHaveText(/^Crons\. Which repository\? \d+ to pick$/);
  await expect(option(page, /default for its repositories/)).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(field(page)).toHaveValue('time');
  await expect(chosen(page)).toHaveText(/^Crons/);
  await page.keyboard.press('ArrowUp');
  await page.keyboard.press('Enter');
  await expect(field(page)).toHaveAccessibleName('Which repository?');
  await expect(field(page)).toHaveValue('');
  await expect(chosen(page)).toHaveText('stratim LaGrunge');
  await expect(option(page, `${ORG} default for its repositories`)).toBeVisible();
  // an empty field: a step back, as the button does
  await page.keyboard.press('Backspace');
  await expect(field(page)).toHaveValue('time');
  await page.keyboard.press('Enter');
  await jump(page).getByRole('button', { name: 'Back' }).click();
  await expect(field(page)).toBeFocused();
  await expect(field(page)).toHaveValue('time');
  await page.keyboard.press('Enter');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(BUILDS + '#timeout_minutes');
  await landed(page, 'timeout_minutes');
});

test('in the step the others stand under their organization, and what is typed makes one list', async ({ page }) => {
  await page.request.post('/__fixture/many-repos');
  await open(page);
  await field(page).fill('timeout');
  await page.keyboard.press('Enter');
  await expect(group(page, 'Repositories of acme').getByRole('option').first()).toBeVisible();
  await expect(jump(page)).toContainText('more repositories: type more of the name.');
  await field(page).fill('tool-019');
  await expect(options(page).first()).toHaveText('tool-019 acme');
  await expect(chosen(page)).toHaveText('tool-019 acme');
  await expect(jump(page).getByRole('group')).toHaveCount(0);
  await field(page).fill('lagrunge');
  await expect(chosen(page)).toHaveText('LaGrunge default for its repositories');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/o/LaGrunge/settings/builds#timeout_minutes');
  await landed(page, 'timeout_minutes');
});

test('secrets may be one’s own and the server’s; the cursor begins at a repository', async ({ page }) => {
  await open(page);
  await field(page).fill('secrets');
  await expect(chosen(page)).toHaveText(/^Secrets section of a repository, or yours/);
  await page.keyboard.press('Enter');
  await expect(field(page)).toHaveAccessibleName('Which repository, yours or the server’s?');
  await expect(options(page).nth(0)).toHaveText(/Your settings$/);
  await expect(options(page).nth(1)).toHaveText('Server');
  await expect(chosen(page)).toHaveText('stratim LaGrunge');
  await option(page, 'Server').click();
  await expect(page).toHaveURL('/settings/server/secrets');
});

test('a repository that is typed too is the place at once', async ({ page }) => {
  await open(page);
  await field(page).fill('timeout strat');
  await expect(options(page)).toHaveText(['Timeout Builds of stratim']);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(`/r/${STR}/settings/builds#timeout_minutes`);
  await landed(page, 'timeout_minutes');
});

test('one repository in scope, or its page open: no step', async ({ page }) => {
  await open(page, '/pipelines', [STR]);
  await field(page).fill('timeout');
  await expect(options(page)).toHaveText(['Timeout Builds of stratim']);
  await page.keyboard.press('Escape');
  await page.goto(`/r/${COL}/p/4518`);
  await page.locator('h1').first().waitFor();
  await again(page);
  await field(page).fill('timeout');
  await expect(options(page)).toHaveText(['Timeout Builds of this repository']);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(BUILDS + '#timeout_minutes');
});

test('of an organization on its page; what only repositories have asks there too', async ({ page }) => {
  await open(page, `/o/${ORG}/settings/builds`);
  await field(page).fill('timeout');
  await expect(options(page)).toHaveText(['Timeout Builds of this organization']);
  await field(page).fill('agents');
  await expect(chosen(page)).toHaveText('Agents section of this organization');
  await field(page).fill('yaml');
  await expect(options(page)).toHaveText([/^Configuration file.*asks which repository$/]);
});

test('who is no admin of the server is not offered what is its', async ({ page }) => {
  await settings(page, 'mode=reader');
  await open(page);
  await field(page).fill('timeout');
  await expect(option(page, /^Timeout/)).toBeVisible();
  await field(page).fill('forges');
  await expect(jump(page)).toContainText('Nothing here by that name.');
  await field(page).fill('agents');
  await expect(chosen(page)).toHaveText('Agents Your settings');
  // a reader sees none but their own
  await field(page).fill('secrets');
  await expect(options(page)).toHaveText(['Secrets Your settings']);
  await settings(page, 'mode=repo-admin');
  await page.reload();
  await page.locator('h1').first().waitFor();
  await again(page);
  await field(page).fill('secrets');
  await expect(chosen(page)).toHaveText(/asks which repository$/);
  await page.keyboard.press('Enter');
  await expect(field(page)).toHaveAccessibleName('Which repository, or yours?');
  await expect(option(page, 'Server')).toHaveCount(0);
  await expect(option(page, /Your settings$/)).toBeVisible();
});

test('a section the open page does not show is not of this repository; the crons are', async ({ page }) => {
  await settings(page, 'mode=reader');
  // the list does not know yet what the page was told
  await repos(page, (items) => items.map((r) => ({ ...r, rights: { ...r.rights, state: 'stale' } })));
  await page.request.post('/__fixture/many-repos');
  await open(page, BUILDS);
  await expect(page.getByRole('link', { name: 'Crons' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Access' })).toHaveCount(0);
  await field(page).fill('privileged');
  await expect(options(page)).toHaveText([/^Containers may run privileged Access of a repository/]);
  await page.keyboard.press('Enter');
  await expect(option(page, /^stratim/)).toBeVisible();
  await expect(option(page, /^mariadb-columnstore-engine/)).toHaveCount(0);
  await page.keyboard.press('Escape');
  await field(page).fill('schedule');
  await expect(chosen(page)).toHaveText(/^Crons.*section of this repository$/);
});

test('the field tells a screen reader of the list and of the row that is chosen', async ({ page }) => {
  await open(page);
  await field(page).fill('time');
  await expect(option(page, /^Timeout/)).toBeVisible();
  const list = jump(page).getByRole('listbox');
  await expect(field(page)).toHaveAttribute('aria-controls', (await list.getAttribute('id'))!);
  const active = async () =>
    page.locator('#' + (await field(page).getAttribute('aria-activedescendant'))).textContent();
  expect(await active()).toMatch(/^Timeout/);
  await page.keyboard.press('ArrowDown');
  expect(await active()).toMatch(/^Crons/);
  await expect(field(page)).toBeFocused();
});

test('the schema is read as Jump to opens, once, and no key asks for anything', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes('/api/') && asked.push(new URL(r.url()).pathname));
  await page.clock.install();
  await page.goto('/pipelines');
  await page.locator('.pls .prow').first().waitFor();
  expect(asked).not.toContain('/api/v2/settings/schema');
  await again(page);
  await field(page).fill('time');
  await expect(option(page, /^Timeout/)).toBeVisible();
  const before = asked.length;
  await field(page).fill('');
  await field(page).pressSequentially('secrets token');
  await expect(jump(page).getByRole('status')).toBeAttached();
  // whatever waits for a pause in the typing
  await page.clock.runFor(10_000);
  await page.evaluate(() => fetch('/').then(() => {}));
  expect(asked.slice(before).filter((p) => /schema|repos$|orgs$|whoami/.test(p))).toEqual([]);
  await page.keyboard.press('Escape');
  await again(page);
  expect(asked.filter((p) => p.endsWith('/schema'))).toHaveLength(1);
});

test('the others are found while the schema is read; a row nobody chose gives way to a better first one', async ({
  page,
}) => {
  const come = await hold(page, SCHEMA);
  await open(page);
  await field(page).fill('tim');
  await expect(chosen(page)).toHaveText(`${STR} pipelines`);
  await expect(jump(page).locator('.none')).toHaveText('Reading the settings…');
  await expect(told(page)).toHaveText('1 found. Reading the settings…');
  // a press at the moment of the change was meant for the other row: it opens nothing
  await page.evaluate(() => {
    const field = document.querySelector('[role=combobox]')!;
    const press = () => field.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    new MutationObserver((_, o) => {
      if (!document.querySelector('[role=option][aria-selected=true]')!.textContent.startsWith('Timeout')) return;
      o.disconnect();
      press();
      document.body.dataset.pressed = 'yes';
    }).observe(field.closest('[role=dialog]')!, { childList: true, subtree: true });
  });
  come();
  await expect(page.locator('body[data-pressed]')).toBeAttached();
  await expect.poll(() => groups(page)).toEqual(['Settings', 'Repositories']);
  await expect(chosen(page)).toHaveText(/^Timeout/);
  await expect(field(page)).toHaveAccessibleName('Jump to');
  await page.waitForTimeout(350);
  await page.keyboard.press('Enter');
  await expect(field(page)).toHaveAccessibleName('Which repository?');
});

test('a row that was chosen by a key stays chosen when better ones come', async ({ page }) => {
  const come = await hold(page, SCHEMA);
  await page.request.post('/__fixture/many-repos');
  await open(page);
  await field(page).fill('t');
  await page.keyboard.press('ArrowDown');
  const it = (await chosen(page).textContent())!;
  come();
  await expect.poll(() => groups(page)).toContain('Settings');
  await expect(chosen(page)).toHaveText(it);
});

test('while the repositories are read the step has none chosen, and Enter opens no organization', async ({ page }) => {
  const come = await hold(page, /\/api\/v2\/repos(\?|$)/);
  await open(page, '/pipelines', []);
  await field(page).fill('timeout');
  await page.keyboard.press('Enter');
  await expect(option(page, `${ORG} default for its repositories`)).toBeVisible();
  await expect(chosen(page)).toHaveCount(0);
  await expect(field(page)).not.toHaveAttribute('aria-activedescendant');
  await page.keyboard.press('Enter');
  await expect(field(page)).toHaveAccessibleName('Which repository?');
  come();
  await expect(chosen(page)).toHaveCount(1);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/^[^?]*\/r\/.*#timeout_minutes$/);
});

test('organizations that could not be read are told in the step', async ({ page }) => {
  await page.route('**/api/v2/orgs', (r) => r.fulfill({ status: 500, body: '{}' }));
  await open(page);
  await field(page).fill('timeout');
  await page.keyboard.press('Enter');
  await expect(jump(page)).toContainText('Your organizations could not be read.');
});

test('one press, or one double click, opens the step and no more', async ({ page }) => {
  await open(page);
  await field(page).fill('timeout');
  await expect(option(page, /^Timeout/)).toBeVisible();
  // held: the second is a repetition
  await page.keyboard.down('Enter');
  await page.keyboard.down('Enter');
  await page.keyboard.up('Enter');
  await expect(field(page)).toHaveAccessibleName('Which repository?');
  await page.keyboard.press('Escape');
  await option(page, /^Timeout/).dblclick();
  await expect(field(page)).toHaveAccessibleName('Which repository?');
  await expect(chosen(page)).toHaveText('stratim LaGrunge');
  await expect(page).toHaveURL('/pipelines');
});

test('a pointer that rests chooses nothing, one that moves does', async ({ page }) => {
  await open(page);
  const { x, y } = (await options(page).nth(3).boundingBox())!;
  await page.mouse.move(x + 100, y + 5);
  await page.mouse.move(x + 100, y + 15);
  await expect(chosen(page)).toHaveText('Pipelines screen');
  await field(page).fill('pull');
  await expect(chosen(page)).toHaveText('Pull requests');
  // as a browser may tell when rows come or scroll under it
  const under = await page.evaluate(
    ([clientX, clientY]) => {
      const row = document.elementFromPoint(clientX!, clientY!)!.closest('[role=option]')!;
      row.dispatchEvent(new PointerEvent('pointermove', { clientX, clientY, bubbles: true }));
      return row.textContent;
    },
    [x + 100, y + 15],
  );
  expect(under).not.toBe('Pull requests');
  await expect(chosen(page)).toHaveText('Pull requests');
  await page.mouse.move(x + 101, y + 15);
  await expect(chosen(page)).toHaveText(under!);
});

test('the list follows the arrows, and fades at its end while there is more', async ({ page }) => {
  await page.request.post('/__fixture/many-repos');
  await open(page);
  await expect(option(page, /^acme/).first()).toBeAttached();
  const list = jump(page).locator('.jump-l');
  await expect(list).toHaveClass(/\blong\b/);
  for (let i = 0; i < 20; i++) await page.keyboard.press('ArrowDown');
  await expect(chosen(page)).toBeInViewport({ ratio: 1 });
  expect(await list.evaluate((l) => l.scrollTop)).toBeGreaterThan(0);
  await list.evaluate((l) => l.scrollTo(0, l.scrollHeight));
  await expect(list).not.toHaveClass(/\blong\b/);
});

test('the others that were asked for are there after the step too', async ({ page }) => {
  await open(page);
  await field(page).fill('extensions');
  const found = group(page, 'Settings').getByRole('option');
  await option(page, '2 more').click();
  await expect(found).toHaveCount(8);
  await found.last().click();
  await field(page).fill('strat');
  await page.keyboard.press('Escape');
  await expect(found).toHaveCount(8);
  await expect(found.last()).toHaveAttribute('aria-selected', 'true');
});

test('a place whose rights do not do is not offered; of two of one name the owner is told', async ({ page }) => {
  await settings(page, 'mode=writer');
  await repos(page, (items) => [
    ...items.map((r) => (r.full_name === STR ? { ...r, rights: { push: true, admin: true, state: 'fresh' } } : r)),
    { id: 77, full_name: 'zoo/stratim', rights: { push: true, admin: false, state: 'fresh' } },
  ]);
  await open(page);
  await expect(option(page, 'zoo/stratim pipelines')).toBeVisible();
  await field(page).fill('privileged');
  await expect(options(page)).toHaveText(['Containers may run privileged Access of LaGrunge/stratim']);
  // who may push sees the secrets, of repositories alone
  await field(page).fill('secrets');
  await page.keyboard.press('Enter');
  await expect(option(page, /^mariadb-columnstore-engine/)).toBeVisible();
  await expect(option(page, /default for its repositories/)).toHaveCount(0);
});

test('a schema that is not read is told in the list, the rest works, and it is asked for again', async ({ page }) => {
  let up = false;
  await page.route(SCHEMA, (r) => (up ? r.continue() : r.fulfill({ status: 500, body: '{}' })));
  await open(page);
  await expect(jump(page)).not.toContainText('could not be read');
  await field(page).fill('stats');
  await expect(jump(page).locator('.none')).toContainText('The settings could not be read, so none are found.');
  await expect(told(page)).toHaveText('1 found. The settings could not be read, so none are found.');
  await expect(chosen(page)).toHaveText('Stats');
  up = true;
  await field(page).fill('timeout');
  await jump(page).getByRole('button', { name: 'Try again' }).click();
  await expect(option(page, /^Timeout/)).toBeVisible();
  await expect(field(page)).toBeFocused();
  await expect(jump(page)).not.toContainText('could not be read');
});

test('landing: the row is in the middle, Tab goes on into it, the mark goes', async ({ page }) => {
  await page.clock.install();
  await open(page);
  await field(page).fill('allow deployments col');
  await expect(options(page)).toHaveCount(1);
  const at = await marked(page, 'accept.deployments', () => page.keyboard.press('Enter'));
  const { y, height } = (await at.boundingBox())!;
  expect(Math.abs(y + height / 2 - 450)).toBeLessThan(40);
  await expect.poll(() => markOf(at)).toBe('0');
  await expect(at).toBeFocused();
  await expect(at).toHaveAccessibleName('Allow deployments');
  await page.keyboard.press('Tab');
  expect(await at.evaluate((e) => e.contains(document.activeElement) && e !== document.activeElement)).toBe(true);
});

test('a landing that comes late leaves the focus to a Jump to that was opened meanwhile', async ({ page }) => {
  const come = await hold(page, '**/api/v2/repos/*/settings');
  await open(page);
  await field(page).fill('timeout strat');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(`/r/${STR}/settings/builds#timeout_minutes`);
  await again(page);
  await page.keyboard.type('sta');
  come();
  await expect(row(page, 'timeout_minutes')).toHaveAttribute('tabindex', '-1');
  await expect(field(page)).toBeFocused();
  await page.keyboard.type('ts');
  await expect(chosen(page)).toHaveText('Stats');
});

test('an organization of the same name on another forge is another page: it is asked before leaving', async ({
  page,
}) => {
  await page.goto(`/o/${ORG}/settings/builds`);
  const minutes = page.getByRole('textbox', { name: 'Timeout', exact: true });
  await expect(minutes).toBeVisible();
  await page.evaluate(() => history.pushState({}, '', '?forge=2'));
  await expect(page).toHaveURL(/forge=2$/);
  await expect(minutes).toBeVisible();
  await minutes.fill('90');
  await page.goBack();
  await expect(page.getByRole('group', { name: 'Leave without saving?' })).toBeVisible();
});

test('landing on the page that is open, and again on the same setting: no entry more, nothing typed is lost', async ({
  page,
}) => {
  await open(page, BUILDS);
  await page.keyboard.press('Escape');
  const minutes = page.getByRole('textbox', { name: 'Timeout', exact: true });
  await minutes.fill('90');
  const to = async (text: string, key: string) => {
    await again(page);
    await field(page).fill(text);
    await expect(options(page).first()).toBeVisible();
    await page.keyboard.press('Enter');
    await landed(page, key);
    await expect(page).toHaveURL(`${BUILDS}#${key}`);
  };
  await to('duplicates', 'cancel_previous.events');
  await to('folder', 'config_file');
  const entries = await page.evaluate(() => history.length);
  await page.mouse.move(900, 400);
  await page.mouse.wheel(0, 3000);
  await to('folder', 'config_file');
  expect(await page.evaluate(() => history.length)).toBe(entries);
  await expect(page.getByRole('group', { name: 'Leave without saving?' })).toHaveCount(0);
  await expect(minutes).toHaveValue('90');
  // to another page of them it is asked
  await again(page);
  await field(page).fill('privileged');
  await expect(options(page).first()).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('group', { name: 'Leave without saving?' })).toBeVisible();
  await expect(page).toHaveURL(new RegExp(BUILDS));
  await page.getByRole('button', { name: 'Leave', exact: true }).click();
  await landed(page, 'trusted.security');
});

test('landing where the page is still read, and in the section of pull requests', async ({ page }) => {
  let come = () => {};
  const held = new Promise<void>((go) => (come = go));
  await page.route('**/api/v2/repos/*/settings', async (r) => {
    await held;
    await r.continue();
  });
  await open(page);
  await field(page).fill('jira strat');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(`/r/${STR}/settings/pull-requests#trackers`);
  await expect(row(page, 'trackers')).toHaveCount(0);
  come();
  await landed(page, 'trackers');
  await again(page);
  await field(page).fill('review before');
  await expect(options(page).first()).toBeVisible();
  await page.keyboard.press('Enter');
  await landed(page, 'review_before_merge');
});

test('a setting that the reader has not, or that there is not: its section', async ({ page }) => {
  await settings(page, 'mode=reader');
  await page.goto(`/r/${COL}/settings/access#trusted.security`);
  await expect(page.getByRole('heading', { name: 'Access' })).toBeVisible();
  await page.goto(BUILDS + '#no.such"one');
  await expect(row(page, 'timeout_minutes')).toBeVisible();
  await expect(page.locator('.led')).toHaveCount(0);
});

test('landing with reduced motion: the mark goes without fading', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.clock.install();
  await open(page, BUILDS);
  await field(page).fill('config file');
  await expect(options(page)).toHaveCount(1);
  const at = await marked(page, 'config_file', () => page.keyboard.press('Enter'));
  expect(await markOf(at)).toBe('0');
});

for (const width of [360, 390])
  test(`a phone of ${width} px: two lines in a row, the step, and the landing`, async ({ page }) => {
    await openPhone(page, width);
    await expect(option(page, 'mariadb-columnstore-engine mariadb-corporation pipelines')).toBeVisible();
    // whose it is goes where there is no room for the reason beside it
    await field(page).fill('tok');
    const why = option(page, /^Secrets/).locator('small');
    await expect(why).toContainText('matches tokens');
    expect((await why.boundingBox())!.height).toBeLessThanOrEqual(20);
    const seen = await why.evaluate((e) =>
      [...e.querySelectorAll('.jb > span')].map(
        (x) => x.getBoundingClientRect().top < e.getBoundingClientRect().bottom,
      ),
    );
    expect(seen).toEqual([true, false]);
    await option(page, /^Secrets/).click();
    await expect(field(page)).toHaveAccessibleName('Which repository, or whose?');
    await jump(page).getByRole('button', { name: 'Back' }).click();
    await field(page).fill('privileged');
    await expect(options(page)).toHaveText([/Containers may run privileged Access of a repository/]);
    await options(page).first().click();
    await expect(field(page)).toBeFocused();
    await expect(field(page)).toHaveAccessibleName('Which repository?');
    const rows = await options(page).evaluateAll((all) => all.map((o) => o.getBoundingClientRect().height));
    expect(Math.min(...rows)).toBeGreaterThanOrEqual(48);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    expect(
      await jump(page).evaluate((e) => [...e.querySelectorAll('*')].every((x) => x.scrollWidth <= innerWidth)),
    ).toBe(true);
    await field(page).fill('columnstore');
    await options(page).first().click();
    await expect(page).toHaveURL(`/r/${COL}/settings/access#trusted.security`);
    await landed(page, 'trusted.security');
  });
