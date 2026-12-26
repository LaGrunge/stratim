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

// The agents in the settings of the server, of an organization and of a user.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';
import { endsWhileAway, outNotice, session, signsInElsewhere } from './session.ts';

const SERVER = '/settings/server/agents';
const ORG = '/o/mariadb-corporation/settings/agents';
const YOU = '/settings/you/agents';
const TOKEN = 'FIXTURE-TOKEN-OF-';

const fixture = (page: Page, given: string) => page.request.post('/__fixture/agents?' + given);
const card = (page: Page) => page.getByTestId('agents');
const row = (page: Page, id: number) => card(page).locator(`[data-agent="${id}"]`);
const form = (page: Page) => page.getByRole('form');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true });
const said = (page: Page) => card(page).getByRole('status').last();
const question = (page: Page) => card(page).locator('.h-q');
const only = (page: Page) => page.getByTestId('only-own');

function changes(page: Page) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (/^\/api\/(orgs\/\d+|(orgs\/\d+\/)?agents(\/\d+)?)$/.test(pathname) && r.method() !== 'GET')
      sent.push({ method: r.method(), path: pathname, body: r.postDataJSON() });
  });
  return sent;
}
async function open(page: Page, at = SERVER) {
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

test('it is seen at once which agent works, is silent or is turned off, and what each runs', async ({ page }) => {
  await open(page);
  await expect(card(page).locator('.a-r')).toHaveCount(9);
  await expect(row(page, 1)).toContainText('At work');
  await expect(row(page, 1)).toContainText('linux/amd64 · docker · 4 at once');
  await expect(row(page, 1)).toContainText('version 4.7.0');
  await expect(row(page, 1)).toContainText('disk=fast');
  await expect(row(page, 2)).toContainText('Free');
  await expect(row(page, 3)).toContainText('Silent for 3h');
  await expect(row(page, 3)).toContainText('takes only sign=yes');
  await expect(row(page, 4)).toContainText('Turned off');
  await expect(row(page, 4)).toContainText('1 workflow not ended');
  await expect(row(page, 5)).toContainText('Not connected yet');
  await expect(row(page, 13)).toContainText('Outdated');
  await expect(row(page, 13).getByRole('link', { name: 'mariadb-corporation' })).toHaveAttribute('href', ORG);
  const nav = page.getByRole('navigation', { name: 'Sections' });
  await expect(nav.getByRole('link', { name: /^Agents/ })).toHaveText('Agents2 not at work');
  await button(page, '3 of 4 places taken').click();
  await expect(row(page, 1).getByRole('link', { name: 'mariadb-columnstore-engine #4524' })).toHaveCount(2);
  await expect(row(page, 1)).toContainText('and 1 more in repositories you do not see');
  await button(page, '2 not at work').click();
  await expect(card(page).locator('.a-r')).toHaveCount(2);
  await button(page, '2 not at work').click();
  await page.getByRole('textbox', { name: 'Find an agent' }).fill('zone=b');
  await expect(card(page).locator('.a-r')).toHaveCount(1);
  await page.getByRole('textbox', { name: 'Find an agent' }).fill('nothing');
  await expect(card(page)).toContainText('None has “nothing”.');
});

test('the list follows the agents by itself', async ({ page }) => {
  await page.clock.install();
  await open(page);
  await fixture(page, 'silent=2');
  await page.clock.runFor(11_000);
  await expect(row(page, 2)).toContainText('Silent for 2h');
});

test('the agents of a pool are one line, and stay open once they are opened', async ({ page }) => {
  await page.clock.install();
  await fixture(page, 'mode=pools');
  await open(page);
  const pool = card(page).getByRole('button', { name: /^Pool 1/ });
  await expect(pool).toContainText('4 at work, 1 free, 1 starting, 1 being removed');
  await expect(card(page).locator('.a-r')).toHaveCount(9);
  await pool.click();
  await expect(card(page).locator('.a-r')).toHaveCount(16);
  await expect(row(page, 25)).toContainText('Being removed');
  await fixture(page, 'gone=26');
  await page.clock.runFor(11_000);
  await expect(card(page).locator('.a-r')).toHaveCount(15);
  await pool.click();
  await expect(card(page).locator('.a-r')).toHaveCount(9);
  // one that is searched is in view though its pool is closed
  await page.getByRole('textbox', { name: 'Find an agent' }).fill('a81c');
  await expect(row(page, 22)).toBeVisible();
});

test('what becomes of one of the autoscaler is told before it is turned off or deleted', async ({ page }) => {
  const sent = changes(page);
  await fixture(page, 'mode=pools');
  await open(page, SERVER + '#24');
  await expect(row(page, 24)).toBeVisible();
  await pick(page, 'pool-1-agent-q7rs', 'Turn off…');
  await expect(question(page)).toContainText('removes the machine of one that is turned off');
  await button(page, 'Keep').click();
  await expect(question(page)).toHaveCount(0);
  await pick(page, 'pool-1-agent-q7rs', 'Delete…');
  await expect(question(page)).toContainText('it removes the machine too, and makes another one if there is work');
  await button(page, 'Delete').click();
  await expect(row(page, 24)).toHaveCount(0);
  await expect(said(page)).toContainText('pool-1-agent-q7rs is deleted.');
  await button(page, 'Edit pool-1-agent-k3f9').click();
  await expect(field(page, 'Name')).toHaveAttribute('readonly', '');
  await expect(form(page)).toContainText('The autoscaler knows it by this name');
  expect(sent).toEqual([{ method: 'DELETE', path: '/api/agents/24', body: null }]);
});

test('one is added, renamed, given labels, turned off and on, and deleted', async ({ page }) => {
  const sent = changes(page);
  await open(page, ORG);
  await button(page, 'Add an agent').click();
  await expect(field(page, 'Name')).toBeFocused();
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('It needs a name.');
  await field(page, 'Name').fill('build-03');
  await button(page, 'Save').click();
  const added = page.getByRole('group', { name: 'build-03 is added' });
  await expect(added).toContainText('WOODPECKER_AGENT_SECRET');
  await expect(button(page, 'Show the token')).toBeFocused();
  await expect(row(page, 101)).toContainText('Not connected yet');
  await heardAgain(page);
  await button(page, 'Done').click();
  await expect(button(page, 'Edit build-03')).toBeFocused();
  await heardAgain(page);
  await button(page, 'Edit build-03').click();
  await field(page, 'Name').fill('build-3');
  await field(page, 'Label 1').fill('zone');
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('“zone” needs a value; * is any.');
  await expect(field(page, 'Value 1')).toBeFocused();
  await field(page, 'Value 1').fill('b');
  await field(page, 'Label 2').fill('!sign');
  await field(page, 'Value 2').fill('yes');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('build-3 is saved.');
  await expect(row(page, 101)).toContainText('takes only sign=yes, zone=b');
  await heardAgain(page);
  await pick(page, 'build-3', 'Turn off');
  await expect(row(page, 101)).toContainText('Turned off');
  await pick(page, 'build-3', 'Turn on');
  await expect(row(page, 101)).toContainText('Not connected yet');
  await pick(page, 'build-3', 'Delete…');
  await expect(question(page)).toContainText('Its token stops to work');
  await button(page, 'Delete').click();
  await expect(row(page, 101)).toHaveCount(0);
  const filters = { zone: 'b', '!sign': 'yes' };
  const path = '/api/orgs/1/agents/101';
  expect(sent).toEqual([
    { method: 'POST', path: '/api/orgs/1/agents', body: { name: 'build-03', no_schedule: false, filters: {} } },
    { method: 'PATCH', path, body: { name: 'build-3', no_schedule: false, filters } },
    { method: 'PATCH', path, body: { name: 'build-3', no_schedule: true, filters } },
    { method: 'PATCH', path, body: { name: 'build-3', no_schedule: false, filters } },
    { method: 'DELETE', path, body: null },
  ]);
});

test('a token is read when it is asked for, and is left nowhere', async ({ page }) => {
  const read: string[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (/^\/api\/(orgs\/\d+\/)?agents/.test(pathname)) read.push(pathname);
  });
  await open(page);
  await button(page, 'Edit build-02').click();
  await expect(field(page, 'Name')).toHaveValue('build-02');
  expect(read).toEqual([]);
  expect(await page.content()).not.toContain(TOKEN);
  await button(page, 'Show the token').click();
  await expect(form(page).locator('.tk code')).toHaveText(TOKEN + '2');
  expect(read).toEqual(['/api/agents/2']);
  await heardAgain(page);
  await button(page, 'Hide').click();
  expect(await page.content()).not.toContain(TOKEN);
  const kept = await page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state, location.href]),
  );
  expect(kept).not.toContain(TOKEN);
  await page.route('**/api/agents/2', (r) => r.fulfill({ status: 500, body: 'the store does not answer' }));
  await heardAgain(page);
  await button(page, 'Show the token').click();
  await expect(form(page).getByRole('alert')).toContainText('The token could not be read.');
});

test('one that runs something is turned off first', async ({ page }) => {
  await open(page);
  await pick(page, 'build-01', 'Delete…');
  await expect(question(page)).toContainText('build-01 runs 3 workflows.');
  await expect(button(page, 'Delete')).toHaveCount(0);
  await button(page, 'Turn off').click();
  await expect(row(page, 1)).toContainText('Turned off');
  await expect(said(page)).toContainText('it is given no more work, and ends what it runs');
  await heardAgain(page);
  await pick(page, 'build-01', 'Delete…');
  await expect(question(page)).toContainText('can be deleted once it runs nothing');
  // it took one meanwhile
  await button(page, 'Keep').click();
  await fixture(page, 'busy=2');
  await heardAgain(page);
  await pick(page, 'build-02', 'Delete…');
  await button(page, 'Delete').click();
  await expect(question(page)).toContainText('runs 1 workflow');
});

test('what somebody else changed is told, and one that is gone saves nothing', async ({ page }) => {
  await open(page);
  await button(page, 'Edit build-02').click();
  await field(page, 'Name').fill('mine');
  await fixture(page, 'renamed=2=theirs');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('its name is “theirs” now');
  await heardAgain(page);
  await button(page, 'Save').click();
  await expect(row(page, 2)).toContainText('mine');
  await heardAgain(page);
  await button(page, 'Edit mine').click();
  await field(page, 'Name').fill('other');
  await fixture(page, 'gone=2');
  await button(page, 'Save').click();
  await expect(page.getByText('It was deleted meanwhile.').first()).toBeVisible();
  await expect(button(page, 'Save')).toHaveCount(0);
  await button(page, 'Cancel').click();
  await expect(form(page)).toHaveCount(0);
});

test('of two who change one, each has the fields only they changed', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Edit build-02').click();
  await field(page, 'Name').fill('mine');
  await fixture(page, 'renamed=2=theirs&labels=2=c&off=2');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('its name is “theirs” now');
  await expect(field(page, 'Name')).toHaveValue('mine');
  await expect(field(page, 'Value 1')).toHaveValue('c');
  await expect(page.getByRole('checkbox', { name: /^Turned off/ })).toBeChecked();
  await heardAgain(page);
  await button(page, 'Save').click();
  await expect(row(page, 2)).toContainText('mine');
  expect(sent).toEqual([
    { method: 'PATCH', path: '/api/agents/2', body: { name: 'mine', no_schedule: true, filters: { zone: 'c' } } },
  ]);
});

test('an admin of the server opens the agents of anybody, others are not led there', async ({ page }) => {
  await fixture(page, 'other=1');
  await open(page);
  await row(page, 30).getByRole('link', { name: 'somebody' }).click();
  await expect(page).toHaveURL(/\/o\/somebody\/settings\/agents$/);
  await expect(row(page, 30)).toContainText('laptop');
  await expect(only(page)).toBeVisible();
  await page.goto('/o/nobody/settings/agents');
  await expect(page.getByText('Not found')).toBeVisible();
  await page.request.post('/__fixture/settings?mode=reader');
  await page.goto('/o/somebody/settings/agents');
  await expect(page.getByText('Not found')).toBeVisible();
});

test('an organization of another forge opens by its forge too: its name may be of one of this', async ({ page }) => {
  await fixture(page, 'far=1');
  await open(page);
  await expect(row(page, 31)).toContainText('only for mariadb-corporation, of another forge');
  await row(page, 31).getByRole('link', { name: 'mariadb-corporation' }).click();
  await expect(page).toHaveURL('/o/mariadb-corporation/settings/agents?forge=2');
  await expect(row(page, 31)).toContainText('attic');
});

test('the user has the agents next to the tokens, and one page of the old UI is left', async ({ page }) => {
  await page.goto('/settings/you/agents');
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link')).toHaveText([
    /^Tokens/,
    /^Agents/,
    /^Secrets/,
    /^Registries/,
    // in the old UI
    /^Language and theme/,
  ]);
});

test('both workflows of a matrix are listed, though they have one name', async ({ page }) => {
  const wrong: string[] = [];
  page.on('console', (m) => m.type() === 'error' && wrong.push(m.text()));
  await fixture(page, 'matrix=2');
  await open(page);
  await button(page, '2 of 4 places taken').click();
  await expect(row(page, 2).locator('.a-w code')).toHaveText(['tests', 'tests']);
  await fixture(page, 'idle=2');
  await expect(row(page, 2)).toContainText('Free', { timeout: 15_000 });
  await expect(row(page, 2).locator('.a-w')).toHaveCount(0);
  expect(wrong).toEqual([]);
});

test('nothing is refused before it is known what the server lets have', async ({ page }) => {
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route('**/api/v2/settings/schema', async (route) => {
    await held;
    await route.continue();
  });
  await page.goto(YOU);
  await expect(page.locator('.stg [aria-busy=true]')).toBeVisible();
  await expect(page.getByText('On this server only its admins add agents.')).toHaveCount(0);
  answer();
  await expect(card(page)).toContainText('No agents yet.');
});

test('one that is searched and left out by the filter is told of', async ({ page }) => {
  await open(page);
  await button(page, '2 not at work').click();
  await page.getByRole('textbox', { name: 'Find an agent' }).fill('build-02');
  await expect(card(page)).toContainText('One has “build-02”, but not of the 2 not at work.');
  await button(page, 'Look in all').click();
  await expect(row(page, 2)).toBeVisible();
});

test('a pool that an address opened can be folded', async ({ page }) => {
  await fixture(page, 'mode=pools');
  await open(page, SERVER + '#24');
  await expect(row(page, 24)).toBeInViewport();
  const pool = card(page).getByRole('button', { name: /^Pool 1/ });
  await pool.click();
  await expect(row(page, 24)).toHaveCount(0);
  await pool.click();
  await expect(row(page, 24)).toBeVisible();
});

test('one just added that somebody deletes is not to be started any more', async ({ page }) => {
  await open(page, SERVER + '?new');
  await field(page, 'Name').fill('build-03');
  await button(page, 'Save').click();
  const added = page.getByRole('group', { name: 'build-03 is added' });
  await expect(added).toContainText('Start an agent on its machine');
  await fixture(page, 'gone=101');
  await expect(added).toContainText('It was deleted meanwhile', { timeout: 15_000 });
  await expect(added).not.toContainText('Start an agent');
  await expect(button(page, 'Show the token')).toHaveCount(0);
});

test('what is typed is kept when the form is put aside, and asked about before it is left', async ({ page }) => {
  await open(page);
  await button(page, 'Edit build-02').click();
  await field(page, 'Name').fill('typed');
  await page.keyboard.press('Escape');
  await expect(card(page)).toContainText('typed is not saved.');
  await button(page, 'Go on').click();
  await expect(field(page, 'Name')).toHaveValue('typed');
  await page
    .getByRole('navigation', { name: 'Sections' })
    .getByRole('link', { name: /^Secrets/ })
    .click();
  await expect(card(page)).toContainText('Leave without saving?');
  await button(page, 'Stay').click();
  await button(page, 'Cancel').click();
  await expect(row(page, 2)).toContainText('build-02');
});

for (const [who, at, id] of [
  ['an organization', ORG, 1],
  ['a user', YOU, 2],
] as const)
  test(`the pipelines of ${who} can be kept to its own agents`, async ({ page }) => {
    const sent = changes(page);
    await open(page, at + '#only');
    await expect(only(page)).toContainText('take whichever agent is free, of this list or of the server');
    await expect(only(page)).toContainText('what waits already goes by what was set as it started');
    await only(page).getByRole('radio', { name: 'On', exact: true }).click();
    if (id === 2) {
      await expect(question(page)).toContainText('every new pipeline would wait until one is');
      expect(sent).toEqual([]);
      await heardAgain(page);
      await button(page, 'Turn it on').click();
    }
    await expect(only(page)).toContainText('and never take one of the server');
    await expect(only(page).getByRole('status')).toHaveText('Saved.');
    await expect(only(page).getByText('None of these agents is at work:')).toHaveCount(id === 2 ? 1 : 0);
    await page.reload();
    await expect(only(page)).toContainText('and never take one of the server');
    expect(sent).toEqual([{ method: 'PATCH', path: `/api/orgs/${id}`, body: { require_org_agents: true } }]);
  });

test('a refusal is told, and nothing is as if it were saved', async ({ page }) => {
  await open(page, ORG);
  await page.request.post('/__fixture/settings?mode=refused');
  await only(page).getByRole('radio', { name: 'On', exact: true }).click();
  await expect(only(page).getByRole('alert')).toContainText('It was not saved.');
  await expect(only(page)).toContainText('take whichever agent is free');
  await pick(page, 'arm-lab', 'Turn off');
  await expect(card(page)).toContainText('arm-lab is as it was.');
});

test('without agents, and where they cannot be read or had, the page says so', async ({ page }) => {
  await fixture(page, 'mode=none');
  await open(page, YOU);
  await expect(card(page)).toContainText('No agents yet. The pipelines run on those of the server');
  await fixture(page, 'mode=down');
  await page.goto(SERVER);
  await expect(page.getByText('The agents could not be read.')).toBeVisible();
  await fixture(page, 'mode=few');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(row(page, 1)).toBeVisible();
  await page.request.post('/__fixture/settings?mode=admin&agents=0');
  await page.goto(ORG);
  await expect(page.getByText('On this server only its admins add agents.')).toBeVisible();
  await page.request.post('/__fixture/settings?mode=reader');
  await page.goto(ORG);
  await expect(page.getByText('Only admins of the organization see its agents.')).toBeVisible();
});

test('two clicks at one place delete one once', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await pick(page, 'build-02', 'Delete…');
  await button(page, 'Delete').dblclick();
  await expect(row(page, 2)).toHaveCount(0);
  await page.waitForTimeout(300);
  expect(sent).toHaveLength(1);
});

for (const width of [390, 360])
  test(`on a phone of ${width} it is all there, for a finger`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await fixture(page, 'mode=pools');
    const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth);
    await open(page);
    await expect(row(page, 1)).toContainText('At work');
    expect(await fits()).toBe(true);
    await pick(page, 'build-02', 'Edit');
    const sheet = page.getByRole('dialog', { name: 'build-02' });
    await expect(sheet.getByRole('form')).toBeVisible();
    for (const b of await sheet.getByRole('button').all())
      if (await b.isVisible()) expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await button(page, 'Show the token').click();
    await expect(sheet.locator('.tk code')).toHaveText(TOKEN + '2');
    expect(await fits()).toBe(true);
    await field(page, 'Name').fill('from-a-phone');
    await button(page, 'Save').click();
    await expect(sheet).toHaveCount(0);
    await expect(row(page, 2)).toContainText('from-a-phone');
    await button(page, 'Add an agent').click();
    await field(page, 'Name').fill('new-one');
    await button(page, 'Save').click();
    await expect(page.getByRole('group', { name: 'new-one is added' })).toBeInViewport({ ratio: 1 });
    await open(page, YOU);
    await only(page).getByRole('radio', { name: 'On', exact: true }).click();
    await expect(question(page)).toBeVisible();
    expect(await fits()).toBe(true);
  });

test('its text can be read in every theme', async ({ page }) => {
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await fixture(page, 'mode=pools');
    await open(page);
    for (const at of ['.s-bad > b', '.s-off > b', '.s-ok > b', '.nm small', '.ab small', '.pool > button small'])
      expect(await contrast(card(page).locator(at).first()), `${theme} ${at}`).toBeGreaterThanOrEqual(4.5);
  }
});

test.describe('a session that ends while something is typed', () => {
  test.afterEach(({ page }) => session(page));
  for (const width of [1440, 360])
    test(`at ${width}: the page stays, reads no more until a login, and is saved after it`, async ({ page }) => {
      await page.setViewportSize({ width, height: 844 });
      await open(page);
      if (width === 360) {
        await page
          .getByRole('button', { name: /^More for / })
          .first()
          .click();
        await heardAgain(page);
        await page.getByRole('menuitem', { name: 'Edit', exact: true }).click();
      } else await card(page).getByRole('button', { name: /^Edit/ }).first().click();
      await field(page, 'Name').fill('typed');
      await endsWhileAway(page);
      const link = outNotice(page).getByRole('link', { name: 'sign in again in another tab' });
      await expect(link).toBeInViewport();
      // of a phone it is in the sheet, which takes no click beside it
      await link.click({ trial: true });

      if (width === 360) await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click({ trial: true });

      const asked: string[] = [];
      page.on('request', (r) => void (r.url().includes('/api/') && asked.push(new URL(r.url()).pathname)));
      await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
      await page.waitForTimeout(500);
      expect(asked.filter((a) => a !== '/api/v2/whoami')).toEqual([]);
      await expect(field(page, 'Name')).toHaveValue('typed');
      await expect(page).toHaveURL(new RegExp(SERVER));

      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${width}-agent-signed-out.png` });
      await signsInElsewhere(page);
      await expect(field(page, 'Name')).toHaveValue('typed');
      await button(page, 'Save').click();
      await expect(said(page)).toContainText('typed');
      await expect(form(page)).toHaveCount(0);
    });
});
