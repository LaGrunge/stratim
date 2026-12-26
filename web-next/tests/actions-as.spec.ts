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

// Whose move it is, on Actions: the groups and their order, how each move is
// Actions of another person: it is told whose it is, nothing is done in their
// name, and one click leads back.
// cspell:ignore dagny oskar xyzzy yuki arai
import { expect, test, type Page } from '@playwright/test';
import type { PullList } from '../src/lib/api/types';
import { contrast } from './contrast';

const row = (page: Page, n: number) => page.getByTestId('pull-' + n);
const said = (page: Page) => page.locator('.act-hd p');
const view = (page: Page) => page.getByTestId('view-as');
const theirs = (page: Page) => page.getByTestId('theirs');
const dialog = (page: Page) => page.getByRole('dialog', { name: 'View as' });
const names = (page: Page) => dialog(page).getByRole('option').locator('.pop-t');
const away = { status: 503, json: { error: { code: 'unavailable', message: 'away' } } };

// cspell:ignore activedescendant maximiliane hohenfels oberstein
const LONG = 'maximiliane-von-hohenfels-oberstein-dev';

/** Changes the answer of an address. */
const edit = <T>(page: Page, at: string, how: (x: T) => void) =>
  page.route(at, async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as T;
    how(json);
    await route.fulfill({ response, json, headers: { ...response.headers(), etag: '' } });
  });

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/team?mode=moves');
  await page.request.post('/__fixture/heads?mode=red&owner=LaGrunge');
});
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await page.request.post('/__fixture/reset');
});

test('the queue of another is told as theirs, and nothing in it acts', async ({ page }) => {
  await page.goto('/?as=oskar-lind');
  await expect(said(page)).toHaveText('4 moves are theirs · 1 waits for others');
  await expect(theirs(page)).toContainText(
    'This is the queue of oskar-lind in your repositories. Runs to approve are not shown.',
  );
  await expect(view(page)).toHaveAccessibleName('View as: oskar-lind');
  await expect(page).toHaveTitle(/^Actions of oskar-lind/);
  const others = page.getByRole('region', { name: 'Others wait for them' });
  await expect(others.locator('.mvt')).toHaveText(['Review', 'Review', 'Review again', 'Review']);
  await expect(row(page, 5109)).toContainText(/you\s*wait(?!s)/);
  await expect(page.locator('.act-l').getByRole('button')).toHaveCount(0);
  await expect(page.locator('.act-l .btn')).toHaveText(['Back to yours']);
  await expect(page.locator('.act')).not.toContainText('Approve the run');
  await expect(page.getByRole('heading', { name: 'They wait for' })).toBeVisible();
  // the number in the menu is the user's own
  await expect(page.locator('.rail nav .n.mine')).toHaveText('10');
});

test('a base that they broke once is told, and r runs nothing again', async ({ page }) => {
  await page.request.post('/__fixture/heads?mode=once&owner=dagny');
  let posts = 0;
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().includes('/restart')) posts++;
  });
  await page.goto('/?as=dagny');
  const card = page.getByTestId('broken');
  await expect(card.locator('.mvt')).toHaveText('Rerun');
  await expect(card.getByRole('button')).toHaveCount(0);
  await page.keyboard.press('j');
  await expect(card).toHaveAttribute('aria-current', 'true');
  await page.keyboard.press('r');
  await page.waitForTimeout(300);
  expect(posts).toBe(0);
  await page.request.post('/__fixture/heads?mode=red&owner=dagny');
  await page.reload();
  await expect(card).toContainText('they pushed last');
});

test('Back and one click lead to the user’s own; the address is of the queue', async ({ page }) => {
  await page.goto('/');
  await expect(said(page)).toContainText('yours');
  // whom one waits for leads to theirs
  await page.getByTestId('waits-for').getByRole('link', { name: 'yuki-arai' }).click();
  await expect(page).toHaveURL(/\/\?as=yuki-arai$/);
  await expect(theirs(page)).toContainText('the queue of yuki-arai');
  await page.goBack();
  await expect(said(page)).toHaveText('10 moves are yours · 3 wait for others');
  await expect(theirs(page)).toHaveCount(0);
  await page.goForward();
  await theirs(page).getByRole('link', { name: 'Back to yours' }).click();
  await expect(page).toHaveURL(/\/$/);
  await expect(row(page, 5121)).toBeVisible();
  await expect(view(page)).toBeFocused();
  // the user's own login is no other's
  await page.goto('/?as=lagrunge');
  await expect(said(page)).toContainText('yours');
  await expect(theirs(page)).toHaveCount(0);
});

test('the people of Team are to choose from, by name, read when it is opened', async ({ page }) => {
  await page.goto('/team');
  await expect(page.locator('.it .nm').first()).toBeVisible();
  const team = await page.locator('.it[data-person]:not([data-person^="*"]) .n1 .nm').allTextContents();
  const read: string[] = [];
  page.on('request', (r) => {
    if (/\/api\/v2\/people|\/PeopleMenu/.test(r.url())) read.push(r.url());
  });
  await page.goto('/');
  await expect(row(page, 5121)).toBeVisible();
  await page.waitForTimeout(300);
  expect(read).toEqual([]);
  await view(page).click();
  await expect(dialog(page).getByLabel('Find a person')).toBeFocused();
  await expect(names(page).first()).toHaveText('LaGrunge');
  expect(read.length).toBeGreaterThan(0);
  const all = await names(page).allTextContents();
  expect(all.slice(1)).toEqual([...all.slice(1)].sort((a, b) => (a.toLowerCase() < b.toLowerCase() ? -1 : 1)));
  expect(team.length).toBeGreaterThan(3);
  for (const name of team) expect(all).toContain(name);
  // names alone: nobody is ranked
  await expect(dialog(page).getByRole('listbox')).not.toContainText(/\d/);
  const me = dialog(page).getByRole('option', { name: 'LaGrunge' });
  await expect(me).toHaveAttribute('aria-selected', 'true');

  await page.keyboard.type('Osk');
  await expect(names(page)).toHaveText(['oskar-lind']);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/\?as=oskar-lind$/);
  await expect(dialog(page)).toHaveCount(0);
  await expect(view(page)).toBeFocused();
  // the arrows go over the names
  await view(page).click();
  await expect(names(page).first()).toBeVisible();
  await page.keyboard.press('ArrowDown');
  const field = dialog(page).getByRole('combobox', { name: 'Find a person' });
  await expect(field).toBeFocused();
  await expect(field).toHaveAttribute('aria-activedescendant', (await me.getAttribute('id'))!);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/$/);
  await view(page).click();
  await dialog(page).getByLabel('Find a person').fill('xyzzy');
  await expect(dialog(page)).toContainText('Nobody in these repositories is called that.');
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
});

test('people that could not be read are told in the list', async ({ page }) => {
  let down = true;
  await page.route('**/api/v2/people*', (route) => (down ? route.fulfill(away) : route.fallback()));
  await page.goto('/');
  await view(page).click();
  const alert = dialog(page).getByRole('alert');
  await expect(alert).toContainText('Not all of the people could be read.', { timeout: 15_000 });
  down = false;
  await alert.getByRole('button').click();
  await expect(alert).toHaveCount(0);
  await expect(names(page).filter({ hasText: 'oskar-lind' })).toBeVisible();
});

test('a name nobody has is told so; one with nothing to do is somebody', async ({ page }) => {
  await page.goto('/?as=xyzzy');
  const nobody = page.getByTestId('no-queue');
  await expect(nobody).toContainText('Nobody in your repositories is called xyzzy.');
  await expect(theirs(page)).toHaveCount(0);
  await expect(said(page)).toHaveCount(0);
  await nobody.getByRole('link', { name: 'Back to yours' }).click();
  await expect(row(page, 5121)).toBeVisible();
  // known, but of no pull request
  await page.route('**/api/v2/pulls?*', async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as PullList;
    if (route.request().url().includes('person=oskar-lind')) json.items = [];
    await route.fulfill({ response, json });
  });
  await page.goto('/?as=oskar-lind');
  await expect(said(page)).toHaveText('Nothing is waiting on oskar-lind');
  await expect(page.getByTestId('actions-empty')).toContainText(
    'Nothing is waiting on oskar-lind in your repositories.',
  );
  await expect(page.getByTestId('actions-empty')).toContainText('They have no open pull requests');
  await expect(theirs(page)).toBeVisible();
});

test('of repositories that are not read nobody is said not to be, nor to have nothing to do', async ({ page }) => {
  await page.route('**/api/v2/pulls?*', async (route) => {
    const response = await route.fetch();
    const l = (await response.json()) as PullList;
    const json = { ...l, items: [], errors: [{ repo: 'LaGrunge/stratim', code: 'warming' }] };
    await route.fulfill({ response, json, headers: { ...response.headers(), etag: '' } });
  });
  await page.goto('/?as=xyzzy');
  await expect(page.getByTestId('pulls-warming')).toBeVisible();
  await expect(page.getByTestId('no-queue')).toContainText('What waits for xyzzy is not known yet.');
  await expect(theirs(page)).toHaveCount(0);
  await expect(page.locator('.act')).not.toContainText('Nothing is waiting');
});

for (const [is, part, answer] of [
  ['the people fail', 'people', away],
  ['the pull requests of everybody fail', 'pulls', away],
  ['the history is still read', 'people', { json: { items: [], errors: [{ repo: 'o/r', code: 'history_reading' }] } }],
] as const)
  test(`while ${is} it is not known whether there is anybody of a name`, async ({ page }) => {
    let down = true;
    await page.route(new RegExp(`/api/v2/${part}(\\?|$)`), (route) =>
      down && !route.request().url().includes('person=') ? route.fulfill(answer) : route.fallback(),
    );
    await page.goto('/?as=xyzzy');
    const card = page.getByTestId('no-queue');
    await expect(card).toContainText('What waits for xyzzy is not known', { timeout: 15_000 });
    await expect(theirs(page)).toHaveCount(0);
    await expect(page.locator('.act')).not.toContainText(/Nothing is waiting|This is the queue|Nobody in/);
    if (is === 'the history is still read') return;
    down = false;
    await card.getByRole('button', { name: 'Retry' }).click();
    await expect(card).toContainText('Nobody in your repositories is called xyzzy.');
  });

test('whoever the list has is somebody on the page: also one who reviewed long ago', async ({ page }) => {
  await edit<PullList>(page, '**/api/v2/pulls*', (l) => {
    for (const p of l.items)
      if (p.number === 5113) p.reviewers = [{ login: 'Old-Hand', team: false, requested: false, state: 'approved' }];
  });
  await page.goto('/');
  await view(page).click();
  await expect(names(page).filter({ hasText: 'Old-Hand' })).toBeVisible();
  const all = await names(page).allTextContents();
  await page.goto('/?as=old-hand');
  await expect(theirs(page)).toContainText('This is the queue of');
  await expect(said(page)).toContainText('Nothing is waiting on');
  for (const name of all.filter((n) => n !== 'LaGrunge')) {
    await page.goto('/?as=' + name);
    await expect(theirs(page), name).toBeVisible();
    await expect(page.getByTestId('no-queue'), name).toHaveCount(0);
  }
});

test('a bot has no queue, and is not called nobody', async ({ page }) => {
  await page.goto('/?as=renovate[bot]');
  const card = page.getByTestId('no-queue');
  await expect(card).toContainText('renovate[bot] is a bot.');
  await expect(theirs(page)).toHaveCount(0);
  await expect(page.locator('.act')).not.toContainText(/Nothing is waiting|Nobody in/);
  await expect(card.getByRole('link', { name: 'See them' })).toHaveAttribute('href', /\/pulls\?author=renovate/);
});

test('the scope is told: a chosen repository by its name', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('stratim.scope', 'LaGrunge/stratim'));
  await page.goto('/?as=oskar-lind');
  await expect(theirs(page)).toContainText('This is the queue of oskar-lind in stratim.');
  await page.goto('/?as=xyzzy');
  await expect(page.getByTestId('no-queue')).toContainText('Nobody in stratim is called xyzzy.');
});

test('the best match is first, marked, and what Enter takes', async ({ page }) => {
  await page.route('**/api/v2/people*', (route) =>
    route.fulfill({
      json: { items: ['LaGrunge', 'lars', 'la', 'villa', 'Lana', 'bella'].map((login) => ({ login })) },
    }),
  );
  await page.goto('/');
  await view(page).click();
  const field = dialog(page).getByRole('combobox');
  await expect(names(page).first()).toHaveText('LaGrunge');
  await expect(field).not.toHaveAttribute('aria-activedescendant');
  const marked = dialog(page).locator('.cur .pop-t');
  await expect(marked).toHaveCount(0);
  await page.keyboard.type('la');
  await expect(names(page)).toHaveText(['la', 'LaGrunge', 'Lana', 'lars', 'bella', 'villa']);
  await expect(marked).toHaveText('la');
  await expect(dialog(page).getByRole('status')).toHaveText('6 matches');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(marked).toHaveText('Lana');
  await expect(field).toHaveAttribute(
    'aria-activedescendant',
    (await dialog(page).locator('.cur').getAttribute('id'))!,
  );
  await page.keyboard.type('r');
  await expect(marked).toHaveText('lars');
  await expect(dialog(page).getByRole('status')).toHaveText('1 match');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\?as=lars$/);
});

test('the field has one frame for the focus', async ({ page }) => {
  await page.goto('/');
  await view(page).click();
  const field = dialog(page).getByRole('combobox');
  await expect(field).toBeFocused();
  await page.keyboard.type('o');
  expect(await field.evaluate((e) => getComputedStyle(e).outlineStyle)).toBe('none');
});

test('with nobody chosen the button is no account menu', async ({ page }) => {
  await page.goto('/');
  await expect(view(page)).toHaveText('View as');
  await expect(view(page)).toHaveAccessibleName('View as another person');
  await expect(view(page).locator('.face')).toHaveCount(0);
  await page.goto('/?as=dagny');
  await expect(view(page)).toHaveText('View as dagny');
  await expect(view(page).locator('.face')).toHaveCount(1);
});

test('the user’s own login leaves the address and the title', async ({ page }) => {
  await page.goto('/?as=lagrunge');
  await expect(page).toHaveURL(/\/$/);
  await expect(page).toHaveTitle(/^Actions(?! of)/);
  await expect(row(page, 5121)).toBeVisible();
});

test('nobody signed in: whose queue it is waits for the login', async ({ page }) => {
  await page.request.post('/__fixture/login?out=1');
  await page.goto('/?as=dagny');
  await expect(
    page
      .locator('.act')
      .or(page.getByRole('link', { name: /sign in|log in/i }))
      .first(),
  ).toBeVisible();
  await expect(theirs(page)).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText(/Nothing is waiting|Nobody in/);
});

test('the banner stays, and hides no row that a key goes to', async ({ page }) => {
  await page.request.post('/__fixture/team?mode=edge');
  await page.setViewportSize({ width: 1440, height: 560 });
  await page.goto('/?as=' + LONG);
  const rows = page.locator('.act-l .pr');
  await expect(rows.nth(8)).toBeAttached();
  for (let i = 0; i < 9; i++) await page.keyboard.press('j');
  await expect(rows.nth(8)).toHaveAttribute('aria-current', 'true');
  await expect(rows.nth(8)).toBeInViewport({ ratio: 1 });
  await expect(theirs(page)).toBeInViewport({ ratio: 1 });
  for (let i = 7; i >= 0; i--) {
    await page.keyboard.press('k');
    await expect(rows.nth(i)).toHaveAttribute('aria-current', 'true');
    const bar = (await theirs(page).boundingBox())!;
    expect((await rows.nth(i).boundingBox())!.y, 'row ' + i).toBeGreaterThanOrEqual(bar.y + bar.height - 0.5);
  }
});

for (const width of [1440, 1024, 360])
  test(`a very long login fits, ${width} px`, async ({ page }) => {
    await page.request.post('/__fixture/team?mode=edge');
    await page.setViewportSize({ width, height: 844 });
    await page.goto('/?as=' + LONG);
    await expect(theirs(page)).toContainText(LONG);
    const out = await page
      .locator('.act :is(.act-hd > *, .vas, .theirs, .theirs *)')
      .evaluateAll((all, w) => all.filter((e) => e.getBoundingClientRect().right > w).map((e) => e.className), width);
    expect(out).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    const [button, title] = [view(page), page.getByRole('heading', { level: 1 })];
    const [b, h] = [(await button.boundingBox())!, (await title.boundingBox())!];
    expect(b.x >= h.x + h.width || b.y >= h.y + h.height).toBe(true);
  });

for (const width of [1440, 1024, 390])
  test(`the first line under each name is as far from it, ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('/?as=dagny');
    await expect(page.locator('.who1').first()).toBeVisible();
    const gaps = await page.locator('.who1').evaluateAll((all) =>
      all.map((e) => {
        const [h, x] = ['h3', '.wl .x'].map((s) => e.querySelector(s)!.getBoundingClientRect());
        return Math.round(x!.top - h!.top);
      }),
    );
    expect(gaps.length).toBeGreaterThan(2);
    expect(new Set(gaps).size, String(gaps)).toBe(1);
  });

test('a queue that could not be read is told by its name', async ({ page }) => {
  let down = true;
  await page.route('**/api/v2/pulls?*person=oskar-lind*', (route) => (down ? route.fulfill(away) : route.fallback()));
  await page.goto('/?as=oskar-lind');
  const alert = page.getByRole('alert').filter({ hasText: 'The queue of oskar-lind could not be read.' });
  await expect(alert).toBeVisible({ timeout: 15_000 });
  await expect(view(page)).toHaveAccessibleName('View as: oskar-lind');
  down = false;
  await alert.getByRole('button', { name: 'Retry' }).click();
  await expect(row(page, 5109)).toBeVisible();
});

test('a name in Team leads to their queue, its row still opens', async ({ page }) => {
  await page.goto('/team');
  const oskar = page.locator('.it[data-person="oskar-lind"]');
  await oskar.locator('.xp').click();
  await expect(oskar.locator('.dt')).toBeVisible();
  await expect(oskar.getByRole('link', { name: 'Queue of oskar-lind' })).toHaveAttribute('href', '/?as=oskar-lind');
  // a pointer that rests on a name reads nothing
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes('person=') && asked.push(r.url()));
  await oskar.locator('.n1').getByRole('link', { name: 'oskar-lind' }).hover();
  await page.waitForTimeout(400);
  expect(asked).toEqual([]);
  await oskar.locator('.n1').getByRole('link', { name: 'oskar-lind' }).click();
  await expect(page).toHaveURL(/\/\?as=oskar-lind$/);
  await page.goBack();
  await expect(page).toHaveURL(/\/team/);
  await page.locator('.it[data-person="lagrunge"] .n1').getByRole('link').click();
  await expect(page).toHaveURL(/\/$/);
});

for (const theme of ['graphite', 'porcelain'])
  test('it can be read in ' + theme, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await page.goto('/?as=dagny');
    await expect(row(page, 5102)).toBeVisible();
    for (const part of ['.vas.set b', '.vas.set .l', '.theirs b', '.theirs span', '.theirs .btn', '.mvt', '.who1 h3 a'])
      expect(await contrast(page.locator('.act ' + part).first()), part).toBeGreaterThanOrEqual(4.5);
  });

for (const width of [390, 360])
  test.describe(`a phone of ${width} px`, () => {
    test.use({ viewport: { width, height: 844 }, isMobile: true, hasTouch: true });

    test('whose queue it is stays in view, and a finger hits each part', async ({ page }) => {
      await page.goto('/');
      await expect(row(page, 5121)).toBeVisible();
      expect((await view(page).boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
      await view(page).tap();
      const oskar = dialog(page).getByRole('option', { name: 'oskar-lind' });
      await expect(oskar).toBeVisible();
      expect((await oskar.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
      await oskar.tap();
      await expect(page).toHaveURL(/\/\?as=oskar-lind$/);
      await expect(dialog(page)).toHaveCount(0);
      await expect(theirs(page)).toBeVisible();
      await page.locator('.act-cols').evaluate((e) => e.scrollTo(0, e.scrollHeight));
      await expect(theirs(page)).toBeInViewport({ ratio: 1 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      const back = theirs(page).getByRole('link', { name: 'Back to yours' });
      expect((await back.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
      await back.tap();
      await expect(row(page, 5121)).toBeVisible();
    });
  });
