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
// cspell:ignore tsan ubsan
import { test, expect, type Locator, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const RUN = REPO + '/run';
/** a cron's, with TIER=full, SUITE and a token */
const CRON = 4516;

type Mode = 'whole' | 'slow' | 'down' | 'denied' | 'moved' | 'cancels' | 'refused';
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
const told = (page: Page, workflows: number) =>
  expect(answer(page).getByRole('heading', { level: 2 })).toHaveText(`It will start ${workflows} workflows`);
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

test('says which pipeline it cancels, with a way to it', async ({ page }) => {
  await mode(page, 'cancels');
  await page.goto(RUN);
  const cancels = page.getByTestId('run-cancels');
  await expect(cancels).toContainText(/It will cancel #\d+, started by hand on stable-23\.10/);
  await expect(cancels.getByRole('link')).toHaveAttribute('href', /\/p\/\d+$/);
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

test('a parameter the other branch does not have is marked, and taken out', async ({ page }) => {
  await page.goto(RUN + '?v.TIER=full');
  await told(page, 5);
  await branch(page).click();
  await page.keyboard.type('develop');
  await page.keyboard.press('Enter');
  const fault = page.getByRole('alert').filter({ hasText: 'develop has no parameter TIER (it was full).' });
  await expect(fault).toBeVisible();
  await expect(start(page)).toHaveAttribute('aria-disabled', 'true');
  await fault.getByRole('button').click();
  await expect(fault).toHaveCount(0);
  await expect(page.getByTestId('run-add')).toBeFocused();
  await expect(start(page)).not.toHaveAttribute('aria-disabled', 'true');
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
  await expect(says(page)).toContainText('MTR_SUITE and MY_TOKEN set');
  const request = sent(page);
  await start(page).click();
  expect((await request).postDataJSON()).toEqual({ variables: { MTR_SUITE: 'main', MY_TOKEN: 'hush' } });
  await expect(page).toHaveURL(/\/p\/\d+$/);
  await page.goBack();
  await expect(page).toHaveURL(/v\.MTR_SUITE=main/);
  expect(page.url()).not.toMatch(/TOKEN|hush/);
});

test('starts with the defaults while the files are still read', async ({ page }) => {
  await mode(page, 'slow');
  await page.goto(RUN);
  await expect(start(page)).toHaveText('Start with defaults');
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
  await expect(answer(page)).toContainText('GitHub did not answer');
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
  await expect(page.getByTestId('run-error')).toContainText('would run');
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
  await expect(page.getByTestId('run-error')).toContainText('it starts once');
  await start(page).click();
  await expect(page).toHaveURL(/\/p\/\d+$/);
  expect(seen).toHaveLength(2);
  expect(seen[0]).toBeTruthy();
  expect(seen[1]).toBe(seen[0]);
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

test.describe('on a phone', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

  for (const width of [360, 390])
    test(`fits ${width} px, Start and the fields under a thumb`, async ({ page }) => {
      await page.setViewportSize({ width, height: 780 });
      const urls = ['', '?branch=develop&workflow=packages&v.SANITIZER=ubsan&v.FOO=1', '?branch=MCOL-6012-rollup'];
      for (const url of urls) {
        await page.goto(RUN + url);
        await expect(answer(page).locator('h2, [role="alert"]').first()).toBeVisible();
        await expect(start(page)).toBeInViewport({ ratio: 1 });
        const seen = await page.evaluate(() => ({
          over: document.documentElement.scrollWidth - innerWidth,
          low: [...document.querySelectorAll('.rnp button, .rnp select, .rnp input, .rnp .btn')]
            .map((e) => ({ e, r: (e.closest('span.in') ?? e).getBoundingClientRect() }))
            .filter(({ e, r }) => r.height > 0 && r.height < 44 && !e.classList.contains('lnk'))
            .map(({ e, r }) => `${e.className} ${e.textContent} ${r.height}`),
        }));
        expect(seen, url).toEqual({ over: 0, low: [] });
      }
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
