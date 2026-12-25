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

// The logins of registries in the settings of each level. What they share with
// the secrets is in secrets.spec.ts.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const REPO = 'mariadb-corporation/mariadb-columnstore-engine';
const ORG = 'mariadb-corporation';
const AT = `/r/${REPO}/settings/registries`;
const ONE = 'registry.example.com:5000';

const fixture = (page: Page, given: string) => page.request.post('/__fixture/registries?' + given);
const card = (page: Page) => page.getByTestId('held');
const row = (page: Page, name: string) => card(page).locator(`[data-name="${name}"]`);
const form = (page: Page) => page.getByRole('form');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const field = (page: Page, name: string) => page.getByLabel(name, { exact: true });
const said = (page: Page) => card(page).getByRole('status');

/** The changes the page asks for. */
function changes(page: Page) {
  const sent: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (r) => {
    const { pathname } = new URL(r.url());
    if (/^\/api\/(\w+\/\d+\/)?registries/.test(pathname) && r.method() !== 'GET')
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

test('tells which login holds, where it is from, what it hides and which is never used', async ({ page }) => {
  await open(page);
  await expect(card(page).getByRole('listitem')).toHaveCount(6);
  const nav = page.getByRole('navigation', { name: 'Sections' });
  await expect(nav.getByRole('link', { name: /^Registries/ })).toHaveText('Registries6');
  await expect(row(page, 'docker.io')).toContainText('instead of the server');
  await expect(row(page, 'docker.io')).toContainText('login columnstore-ci');
  await expect(row(page, 'ghcr.io')).toContainText('From ' + ORG);
  await expect(card(page)).not.toContainText('org-robot');
  await expect(row(page, 'mirror.example.com')).toContainText('From the server’s file');
  await expect(row(page, 'mirror.example.com')).toContainText('only read here');
  await expect(row(page, 'registry')).toContainText('never used: no image is of this address');
  await button(page, '1 never used').click();
  await expect(card(page).getByRole('listitem')).toHaveCount(1);
  await button(page, 'Delete registry').click();
  await expect(card(page).getByRole('group')).toContainText('It is never used');
  await button(page, 'Keep').click();
  await button(page, '1 never used').click();
  // so few need no search
  await expect(page.getByRole('textbox', { name: 'Find a registry' })).toHaveCount(0);
  for (const made of ['a.example.com', 'b.example.com']) await fixture(page, 'made=' + made);
  await page.reload();
  await page.getByRole('textbox', { name: 'Find a registry' }).fill('builder');
  await expect(card(page).getByRole('listitem')).toHaveCount(1);
  await fixture(page, 'mode=few&external=1');
  await page.reload();
  await expect(card(page)).toContainText('A service outside the server gives more.');
});

test('is added, changed without its password, and deleted', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await button(page, 'Add a registry').click();
  await expect(field(page, 'Address')).toBeFocused();
  await button(page, 'Save').click();
  for (const text of ['It needs an address', 'It needs a login', 'It needs a password'])
    await expect(form(page)).toContainText(text);
  for (const bad of ['https://index.docker.io/v1/', '..']) {
    await field(page, 'Address').fill(bad);
    await expect(form(page)).toContainText('without https:// and a path');
  }
  await field(page, 'Address').fill('Quay.IO');
  await expect(form(page)).toContainText('It takes the place of the one of the server.');
  await field(page, 'Login').fill('me');
  await field(page, 'Password').fill('hidden one');
  await button(page, 'Save').click();
  await expect(said(page)).toContainText('quay.io is saved.');
  await expect(row(page, 'quay.io')).toContainText('login me');
  await expect(row(page, 'quay.io')).toContainText('instead of the server');
  await button(page, 'Edit quay.io').click();
  await expect(field(page, 'New password')).toHaveValue('');
  expect(await page.content()).not.toContain('hidden one');
  await field(page, 'Login').fill('you');
  await button(page, 'Save').click();
  await expect(row(page, 'quay.io')).toContainText('login you');
  await button(page, 'Edit quay.io').click();
  await field(page, 'New password').fill('next');
  await button(page, 'Save').click();
  await expect(form(page)).toHaveCount(0);
  await button(page, 'Delete quay.io').click();
  await expect(card(page).getByRole('group')).toContainText('Steps then get the one of the server.');
  await button(page, 'Delete').click();
  await expect(row(page, 'quay.io')).toContainText('From the server');
  const path = '/api/repos/2/registries';
  expect(sent).toEqual([
    { method: 'POST', path, body: { address: 'quay.io', username: 'me', password: 'hidden one' } },
    { method: 'PATCH', path: path + '/quay.io', body: { username: 'you' } },
    { method: 'PATCH', path: path + '/quay.io', body: { password: 'next' } },
    { method: 'DELETE', path: path + '/quay.io', body: null },
  ]);
});

test('both addresses of Docker Hub are one', async ({ page }) => {
  await open(page);
  await button(page, 'Add a registry').click();
  await field(page, 'Address').fill('index.docker.io');
  await field(page, 'Password').fill('typed');
  await form(page).getByRole('button', { name: 'Change that one' }).click();
  await expect(form(page).getByRole('heading')).toHaveText('docker.io');
  await expect(field(page, 'New password')).toHaveValue('typed');
  await expect(field(page, 'Login')).toHaveValue('columnstore-ci');
});

test('two clicks at one place save once and delete once', async ({ page }) => {
  const sent = changes(page);
  await open(page);
  await page.route(/\/api\/repos\/\d+\/registries/, async (r) => {
    await new Promise((ok) => setTimeout(ok, 300));
    await r.continue();
  });
  const twice = async (name: string) => {
    const b = (await button(page, name).last().boundingBox())!;
    const [x, y] = [b.x + b.width / 2, b.y + b.height / 2];
    await page.mouse.click(x, y);
    await page.mouse.click(x, y);
  };
  await button(page, 'Edit ' + ONE).click();
  await field(page, 'Login').fill('x');
  await button(page, 'Save').scrollIntoViewIfNeeded();
  await twice('Save');
  await expect(said(page)).toContainText('is saved');
  await button(page, 'Delete ' + ONE).click();
  await expect(card(page).getByRole('group')).toContainText(`Steps with a private image of ${ONE} fail without it.`);
  await expect(button(page, 'Keep')).toBeFocused();
  await twice('Delete');
  await expect(said(page)).toHaveText(`${ONE} is deleted.`);
  await page.waitForTimeout(400);
  expect(sent.map((s) => s.method)).toEqual(['PATCH', 'DELETE']);
});

test('what somebody else did meanwhile is told', async ({ page }) => {
  await open(page);
  await button(page, 'Edit ' + ONE).click();
  await field(page, 'Login').fill('mine');
  await fixture(page, `username=${ONE}=theirs`);
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('Somebody else changed it too: the login is “theirs” now.');
  await fixture(page, 'gone=' + ONE);
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('Saved with a password, it is made anew.');
  await field(page, 'Password').fill('x');
  await button(page, 'Save').click();
  await expect(row(page, ONE)).toContainText('login mine');
  await button(page, 'Add a registry').click();
  await field(page, 'Address').fill('new.example.com');
  await field(page, 'Login').fill('mine');
  await field(page, 'Password').fill('x');
  await fixture(page, 'made=new.example.com');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('somebody else made one of this name meanwhile');
});

test('a refusal and a lost answer are told', async ({ page }) => {
  await open(page);
  await button(page, 'Edit ' + ONE).click();
  await field(page, 'New password').fill('typed');
  await page.request.post('/__fixture/settings?mode=refused');
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('You need push access to the repository for that.');
  await page.request.post('/__fixture/settings?mode=admin');
  await page.route(/\/api\/repos\/\d+\/registries/, (r) => r.abort(), { times: 1 });
  await button(page, 'Save').click();
  await expect(form(page).getByRole('alert')).toContainText('It is not known whether it was saved.');
  await expect(field(page, 'New password')).toHaveValue('typed');
});

test('each has its address, and so has each field; one never used is not made again', async ({ page }) => {
  await open(page, AT + '#mirror.example.com');
  await expect(row(page, 'mirror.example.com')).toHaveClass(/aim/);
  await page.goto('about:blank');
  await page.goto(`${AT}#${ONE}/password`);
  await expect(field(page, 'New password')).toBeFocused();
  await page.goto('about:blank');
  await page.goto(AT + '#registry/password');
  await field(page, 'New password').fill('x');
  await fixture(page, 'gone=registry');
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('Somebody else deleted it meanwhile.');
  await button(page, 'Save').click();
  await expect(form(page)).toContainText('No image is of this address.');
});

test('who may not push does not see them; unread and none are told', async ({ page }) => {
  await page.request.post('/__fixture/settings?mode=reader');
  await page.goto(AT);
  await expect(page.locator('.stg')).toContainText('Only who may push to the repository sees its registries.');
  await expect(page.getByRole('navigation', { name: 'Sections' })).not.toContainText('Registries');
  await page.request.post('/__fixture/settings?mode=admin');
  await fixture(page, 'mode=down');
  await page.goto(AT);
  await expect(page.getByRole('alert')).toContainText('The registries could not be read.');
  await fixture(page, 'mode=none');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(card(page)).toContainText('No registries yet.');
});

for (const [at, path] of [
  [`/o/${ORG}/settings/registries`, '/api/orgs/1/registries'],
  ['/settings/you/registries', '/api/orgs/2/registries'],
  ['/settings/server/registries', '/api/registries'],
] as const)
  test(`are set, changed and deleted at ${at}`, async ({ page }) => {
    const sent = changes(page);
    await open(page, at);
    await expect(row(page, 'mirror.example.com')).toContainText('From the server’s file');
    await expect(row(page, 'mirror.example.com').getByRole('button', { name: /^(Edit|Delete)/ })).toHaveCount(0);
    await expect(card(page)).not.toContainText('file-robot');
    await button(page, 'Add a registry').click();
    await field(page, 'Address').fill('new.example.com:5000');
    await field(page, 'Login').fill('a');
    await field(page, 'Password').fill('x');
    await button(page, 'Save').click();
    await expect(row(page, 'new.example.com:5000')).toContainText('Set here');
    await button(page, 'Edit new.example.com:5000').click();
    await field(page, 'Login').fill('b');
    await button(page, 'Save').click();
    await expect(row(page, 'new.example.com:5000')).toContainText('login b');
    await button(page, 'Delete new.example.com:5000').click();
    await button(page, 'Delete').click();
    await expect(row(page, 'new.example.com:5000')).toHaveCount(0);
    expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual([
      'POST ' + path,
      `PATCH ${path}/new.example.com%3A5000`,
      `DELETE ${path}/new.example.com%3A5000`,
    ]);
  });

for (const width of [360, 390, 820, 1440])
  test(`has room for all of it at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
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
            h: Math.max(e.getBoundingClientRect().height, parseFloat(getComputedStyle(e, '::after').height) || 0),
          }))
          .filter((e) => e.h < 44),
      );
    expect(await wide()).toBeLessThanOrEqual(0);
    if (width < 1180) expect(await low('form :is(button, input)')).toEqual([]);
    await button(page, 'Cancel').click();
    await expect(card(page)).toBeVisible();
    expect(await wide()).toBeLessThanOrEqual(0);
    if (width >= 1180) return;
    expect(await low('.held :is(button, a, label)')).toEqual([]);
    await button(page, 'More for ' + ONE).click();
    await page.getByRole('menuitem', { name: 'Edit' }).click();
    await field(page, 'Login').fill('of a phone');
    await button(page, 'Save').click();
    await expect(row(page, ONE)).toContainText('login of a phone');
    await button(page, 'More for ' + ONE).click();
    await page.getByRole('menuitem', { name: 'Delete…' }).click();
    await button(page, 'Delete').click();
    await expect(row(page, ONE)).toHaveCount(0);
  });

for (const width of [360, 390])
  test(`a long address is within the sheets and the line of what was done at ${width}`, async ({ page }) => {
    const long = 'registry.' + 'long'.repeat(12) + '.example.com:5000';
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
    await field(page, 'Login').fill('of a phone');
    await button(page, 'Save').click();
    await expect(said(page)).toContainText(long + ' is saved');
    await within(said(page));
  });

test('the words can be read in each theme', async ({ page }) => {
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto('about:blank');
    await page.goto(AT + '?new');
    await button(page, 'Save').click();
    for (const of of ['.h-r small', '.h-r small.no', '.h-r .src small', '.fm .er', '.fm .bt span'])
      expect(await contrast(page.locator('.stg ' + of).first()), `${theme} ${of}`).toBeGreaterThanOrEqual(4.5);
  }
});
