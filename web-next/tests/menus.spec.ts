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

// Who canceled a pipeline, the menu of a pipeline and that of a step, and the config a pipeline ran with.
// cspell:ignore comands cbar
import { test, expect, type Locator, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
/** waits for agents */
const WAITS = REPO + 4524;
const UNIT = 9118 * 1000 + 4;
const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'];
const PLACE = 'packaging › steps.2.comands:24';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

const more = (page: Page) => page.getByTestId('more');
const menu = (page: Page, name = 'Pipeline menu') => page.getByRole('menu', { name });
const item = (page: Page, name: string | RegExp) => page.getByRole('menuitem', { name });
const config = (page: Page) => page.getByTestId('config');
const row = (page: Page, n: number) => config(page).locator(`[data-n="${n}"]`);
/** What is wider than the window, or cut. */
const cut = (of: Locator) =>
  of.evaluate((el) => el.getBoundingClientRect().right > innerWidth || el.scrollWidth > el.clientWidth + 1);
const sized = async (of: Locator) => {
  for (const b of await of.all()) {
    const { width, height } = (await b.boundingBox())!;
    expect(Math.round(Math.min(width, height)), await b.innerText()).toBeGreaterThanOrEqual(44);
  }
};
/** What the page copies, wherever the browser keeps it. */
const copies = async (page: Page) => {
  await page.addInitScript(() => {
    const w = window as unknown as { copied: string };
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: async (t: string) => void (w.copied = t) },
    });
  });
  return () => page.evaluate(() => (window as unknown as { copied: string }).copied);
};

for (const [by, words] of [
  ['user', 'Canceled by LaGrunge'],
  ['token', 'Canceled by deploy-bot, a token of LaGrunge'],
  ['step', 'Canceled by step lint (failure: cancel)'],
  ['newer', 'Canceled: #4518 is newer'],
  // one of before it was kept
  ['', 'Killed'],
] as const)
  test(`the header tells who canceled it: ${by || 'not known'}`, async ({ page }) => {
    await page.request.post('/__fixture/canceled?by=' + by);
    for (const width of [1440, 390, 360]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(REPO + 4502);
      const state = page.getByTestId('state');
      await expect(state).toHaveText(words, { ignoreCase: !by });
      await expect(page.locator('.meta')).toContainText(/canceled .* ago/);
      await expect(page.getByTestId('failed-without-step')).toHaveText(
        `${by ? 'Canceled' : 'Killed'} before any step failed`,
      );
      expect(await cut(state)).toBe(false);
      if (width > 700 || !by) continue;
      // on a phone the line is its own
      const { y, height } = (await state.boundingBox())!;
      const next = page.locator('.meta > :not(.dot, .state)').first();
      expect((await next.boundingBox())!.y).toBeGreaterThanOrEqual(y + height - 1);
    }
    if (by === 'newer') {
      await page.getByTestId('state').getByRole('link').click();
      await expect(page).toHaveURL(REPO + 4518);
    }
  });

test('puts a pipeline first that waits', async ({ page }) => {
  await page.request.post('/__fixture/waits');
  await page.goto(WAITS);
  await more(page).click();
  await item(page, 'Put first').click();
  await expect(menu(page)).toHaveCount(0);
  await expect(more(page)).toBeFocused();
  const note = page.getByTestId('first-note');
  await expect(note).toHaveText(/^\d+ workflows? of #4524 (is|are) first in the queue$/);
  await note.getByRole('button', { name: 'Dismiss' }).click();
  await expect(note).toHaveCount(0);
  // meanwhile an agent took it
  await page.route('**/prioritize', (r) =>
    r.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'nothing waits' } } }),
  );
  await more(page).click();
  await item(page, 'Put first').click();
  await expect(note).toHaveText('Nothing of it waits in the queue');
  await expect(note.locator('svg'), 'no mark of a success, only the cross of Dismiss').toHaveCount(1);
  await page.unroute('**/prioritize');
  await page.route('**/prioritize', (r) =>
    r.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'no' } } }),
  );
  await more(page).click();
  await item(page, 'Put first').click();
  await expect(page.getByTestId('action-error')).toContainText('Only an admin of the server');
  await expect(note).toHaveCount(0);
});

test('what one may not do is not in the menu', async ({ page }) => {
  await page.request.post('/__fixture/waits');
  await page.request.post('/__fixture/settings?mode=reader');
  await page.request.post('/__fixture/rights?mode=pull');
  const who = page.waitForResponse('**/whoami');
  await page.goto(WAITS);
  await who;
  await more(page).click();
  await expect(item(page, 'Config')).toBeVisible();
  await expect(item(page, 'Put first')).toHaveCount(0);
  await expect(item(page, /metadata/)).toHaveCount(0);
  await expect(item(page, 'Copy the command')).toHaveCount(0);
  // nothing waits: not for an admin either
  await page.request.post('/__fixture/reset');
  await page.goto(REPO + 4518);
  await more(page).click();
  await expect(item(page, /^Download metadata/)).toBeVisible();
  await expect(item(page, 'Put first')).toHaveCount(0);
  // it did not pass
  await expect(item(page, /Deploy/)).toHaveCount(0);
  await page.goto(REPO + 4505);
  await more(page).click();
  await expect(item(page, 'Deploy…')).toBeVisible();
  await page.request.post('/__fixture/rights?mode=pull');
  await page.reload();
  await more(page).click();
  await expect(item(page, 'Run again…')).toBeVisible();
  await expect(item(page, /Deploy/)).toHaveCount(0);
});

test('the metadata as a file, and the command to use it with', async ({ page }) => {
  const copied = await copies(page);
  await page.goto(REPO + 4518);
  await more(page).click();
  const file = page.waitForEvent('download');
  await item(page, /^Download metadata/).click();
  const name = (await file).suggestedFilename();
  expect(name).toBe('mariadb-columnstore-engine-4518-metadata.json');
  await item(page, 'Copy the command').click();
  await expect.poll(copied).toBe('woodpecker-cli exec --metadata-file ' + name);
  await page.keyboard.press('Escape');
  // refused: told on the page, which stays
  await page.route('**/metadata', (r) =>
    r.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'no' } } }),
  );
  await more(page).click();
  await item(page, /^Download metadata/).click();
  await expect(page.getByTestId('action-error')).toContainText('you need push access');
  await expect(item(page, 'Copy the command')).toHaveCount(0);
  await expect(page).toHaveURL(REPO + 4518);
});

test('Put first is sent once, tells that it is, and no longer than something waits', async ({ page }) => {
  await page.request.post('/__fixture/waits');
  let sent = 0;
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route('**/prioritize', async (r) => {
    sent++;
    await held;
    await r.continue();
  });
  await page.goto(WAITS);
  await more(page).click();
  await item(page, 'Put first').click();
  const note = page.getByTestId('first-note');
  await expect(note).toHaveText('Putting it first…');
  await more(page).click();
  await expect(item(page, 'Put first')).toBeDisabled();
  await page.keyboard.press('Escape');
  const why = page.getByTestId('why-it-waits');
  await expect(why).toContainText('4 workflows of other pipelines come first.');
  answer();
  await expect(note).toContainText('first in the queue');
  await expect(note.locator('svg').first()).toBeVisible();
  // no event tells of it, and its next read is 15 s away
  await expect(why).toContainText('No workflow of another pipeline comes first.');
  await expect(why).not.toContainText('of other pipelines come first');
  expect(sent).toBe(1);
  await page.getByTestId('cancel').click();
  await page.getByTestId('cancel-yes').click();
  await expect(page.getByTestId('state')).toHaveText('Canceled by LaGrunge');
  await expect(note).toHaveCount(0);
});

test('a canceled pipeline whose finishing steps still run is canceled again', async ({ page }) => {
  await page.request.post('/__fixture/finishing');
  await page.goto(`${REPO}4519`);
  const button = page.getByTestId('cancel');
  await expect(button).toHaveText('Stop finishing steps');
  await button.click();
  await expect(page.getByTestId('cancel-confirm')).toContainText('Stop the finishing steps too?');
  await page.getByTestId('cancel-yes').click();
  await expect(button).toHaveText('Stopping…');
  await expect(button, 'nothing runs any more').toHaveCount(0);
});

test('a pipeline canceled by another while it was asked is not asked on: yes to one is not yes to the other', async ({
  page,
}) => {
  await page.goto(`${REPO}4519`);
  await page.getByTestId('cancel').click();
  await expect(page.getByTestId('cancel-confirm')).toContainText('Cancel pipeline?');
  await page.request.post('/__fixture/finishing');
  await expect(page.getByTestId('cancel')).toHaveText('Stop finishing steps');
  await expect(page.getByTestId('cancel-confirm')).toHaveCount(0);
});

test('the menu of a step has its log as a file', async ({ page }) => {
  const copied = await copies(page);
  await page.goto(`${REPO}4518?step=${UNIT}`);
  await page.getByTestId('step-menu').click();
  await expect(menu(page, 'Step menu')).toBeVisible();
  const file = page.waitForEvent('download');
  await item(page, 'Download log').click();
  expect((await file).url()).toMatch(new RegExp(`/api/v2/steps/${UNIT}/log/download$`));
  await item(page, 'Copy the download command').click();
  await expect.poll(copied).toMatch(/^curl -fL .*\/log\/download$/);
  await page.keyboard.press('Escape');
  await expect(menu(page, 'Step menu')).toHaveCount(0);
  await expect(page.getByTestId('log')).toBeVisible();
});

const ask = (page: Page) => page.getByTestId('delete-log');
const openStep = async (page: Page, step = UNIT, number = 4518) => {
  await page.goto(`${REPO}${number}?step=${step}`);
  await page.getByTestId('step-menu').click();
};

test('the log of a step is deleted, once asked, and who did it is told', async ({ page }) => {
  await openStep(page);
  await item(page, 'Delete the log…').click();
  await expect(ask(page)).toContainText(
    /Delete the log of unit-tests in #4518\? [\d\s]+ lines\. The cause, the test results and the files it kept stay: if a secret leaked, it may be there too\. This cannot be undone\./,
  );
  const keep = ask(page).getByRole('button', { name: 'Keep' });
  await expect(keep).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(ask(page)).toHaveCount(0);
  await expect(page.getByTestId('step-menu')).toBeFocused();
  await expect(page.getByTestId('log')).toBeVisible();

  await page.getByTestId('step-menu').click();
  await item(page, 'Delete the log…').click();
  await page.getByTestId('delete-yes').click();
  await expect(page.locator('.log-none')).toHaveText(
    /^LaGrunge deleted this log on \d+ [A-Z][a-z]{2}, \d\d:\d\d\.The step still counts as failed\.$/,
  );
  await expect(ask(page)).toHaveCount(0);
  await expect(page.getByTestId('log')).toHaveCount(0);
  await expect(page.getByTestId('step-menu')).toHaveCount(0);
  await expect(page.getByRole('tab', { name: 'Log' })).toBeFocused();
  await expect(page.getByTestId('log-note')).toHaveText('deleted');
  await expect(page.getByTestId('cause-banner')).not.toContainText(' line ');
  // and after a new start of the page
  await page.reload();
  await expect(page.locator('.log-none')).toContainText('LaGrunge deleted this log on');
});

test('a log somebody else deletes goes from the page that shows it', async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await openStep(page);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('log')).toBeVisible();
  await page.request.post(`/__fixture/delete-log?step=${UNIT}&by=anna`);
  await expect(page.locator('.log-none')).toContainText('anna deleted this log on');
});

test('a log that was not deleted is told why, and stays', async ({ page }) => {
  await openStep(page);
  await item(page, 'Delete the log…').click();
  await page.request.post('/__fixture/rights?mode=push');
  await page.getByTestId('delete-yes').click();
  await expect(ask(page).getByRole('alert')).toHaveText('Only an admin of the repository deletes a log.');
  await expect(ask(page).getByRole('button', { name: 'Keep' })).toBeFocused();
  await page.route('**/api/v2/steps/*/log', (r) =>
    r.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'the tests are not read yet' } } }),
  );
  await page.getByTestId('delete-yes').click();
  await expect(ask(page).getByRole('alert')).toHaveText('The tests are not read yet.');
  await ask(page).getByRole('button', { name: 'Keep' }).click();
  await expect(page.getByTestId('log')).toBeVisible();
});

test('only an admin is offered to delete a log, and none of a step that runs', async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.request.post('/__fixture/rights?mode=push');
  await openStep(page);
  await expect(item(page, 'Download log')).toBeVisible();
  await expect(item(page, 'Delete the log…')).toHaveCount(0);
  await page.request.post('/__fixture/rights?mode=admin');
  const { workflows } = (await (await page.request.get('/api/v2/pipelines/9119')).json()) as {
    workflows: { steps: { id: number; status: string }[] }[];
  };
  const step = workflows.flatMap((w) => w.steps).find((s) => s.status === 'running')!;
  await openStep(page, step.id, 4519);
  await expect(item(page, 'Download log')).toBeVisible();
  await expect(item(page, 'Delete the log…')).toHaveCount(0);
});

for (const width of [360, 390])
  test(`the question fits a phone, ${width} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await openStep(page);
    await item(page, 'Delete the log…').click();
    await ask(page).waitFor();
    await sized(ask(page).getByRole('button'));
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.getByTestId('delete-yes').click();
    await expect(page.locator('.log-none')).toContainText('LaGrunge deleted this log on');
    await expect(page.locator('.log-none')).toBeInViewport();
  });

test('a step that did not run has no menu', async ({ page }) => {
  await page.route('**/api/v2/pipelines/9118', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    const step = p.workflows[0].steps.find((s: { id: number }) => s.id === UNIT);
    Object.assign(step, { status: 'skipped', started_at: undefined, finished_at: undefined });
    await route.fulfill({ response: res, json: p });
  });
  await page.goto(`${REPO}4518?step=${UNIT}`);
  await expect(page.locator('.ph .ti')).toContainText('unit-tests');
  await expect(page.getByTestId('step-menu')).toHaveCount(0);
});

test('the menus by the keyboard', async ({ page, browserName }) => {
  test.skip(browserName === 'webkit', 'Safari has the links out of the Tab key');
  await page.goto(REPO + 4518);
  await more(page).focus();
  await page.keyboard.press('ArrowDown');
  await expect(menu(page)).toBeVisible();
  await page.keyboard.press('ArrowDown');
  await expect(item(page, 'Run again…')).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(item(page, 'Config')).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(item(page, 'Copy the command')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(menu(page)).toHaveCount(0);
  await expect(more(page)).toBeFocused();
  // into the config, and out of it
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page.getByTestId('config-lines')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(config(page)).toHaveCount(0);
  await expect(page).toHaveURL(REPO + 4518);
  await expect(more(page)).toBeFocused();
});

test('the config: its files, a line with an address, the one it is compared to', async ({ page }) => {
  const copied = await copies(page);
  await page.goto(REPO + 4518);
  await more(page).click();
  await item(page, 'Config').click();
  await expect(config(page)).toContainText('#4518 · 2 files');
  await expect(config(page)).toContainText('Secrets are here by name only, as from_secret.');
  await expect(page.getByTestId('step-bar')).toHaveCount(0);
  await expect(row(page, 1)).toContainText('when:');
  await expect(page.getByTestId('config-errors')).toHaveCount(0);
  await page.getByRole('tab', { name: 'build.yaml' }).press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'packaging.yaml' })).toBeFocused();
  await expect(row(page, 23)).toContainText('depends_on: [repo-metadata]');
  await row(page, 23).getByRole('button').click();
  await expect(page).toHaveURL(/view=config&.*packaging\.yaml&L=23$/);
  await expect(row(page, 23)).toHaveClass(/sel/);
  await page.getByRole('button', { name: 'Copy the file' }).click();
  await expect.poll(copied).toContain('comands:');
  const file = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download the file' }).click();
  expect((await file).suggestedFilename()).toBe('packaging.yaml');
  // the address alone opens the same
  await page.reload();
  await expect(row(page, 23)).toHaveClass(/sel/);
  await expect(row(page, 23)).toBeInViewport();
  // the config of the run it was restarted from
  await expect(config(page)).toContainText('Differs from #4509');
  await config(page).getByRole('link', { name: '#4509' }).click();
  await expect(config(page)).toContainText('#4509 · 2 files');
  await expect(config(page)).not.toContainText('Differs');
  await page.goBack();
  await expect(config(page)).toContainText('#4518 · 2 files');
});

test('from an error to its line, and back to it', async ({ page }) => {
  await page.request.post('/__fixture/config-error');
  await page.goto(REPO + 4509);
  const link = page.getByTestId('error-line');
  await expect(link).toHaveText(PLACE);
  await link.click();
  await expect(row(page, 24)).toHaveClass(/warn/);
  await expect(row(page, 24)).toBeInViewport();
  await expect(page.getByTestId('config-errors')).toHaveText('Line 24: Additional property comands is not allowed');
  await page.keyboard.press('Escape');
  await expect(config(page)).toHaveCount(0);
  await expect(link).toBeFocused();
  // from a step it goes back to the step
  await page.goto(`${REPO}4518?step=${UNIT}`);
  await more(page).click();
  await item(page, 'Config').click();
  await config(page).waitFor();
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(new RegExp(`step=${UNIT}`));
  await expect(page.getByTestId('log')).toBeVisible();
});

test('an error with no line leads nowhere', async ({ page }) => {
  const asked = page.waitForResponse('**/config');
  await page.goto(REPO + 3999);
  await asked;
  await expect(page.getByTestId('pipeline-errors')).toContainText('.woodpecker/package.yaml › steps.publish.secrets');
  await expect(page.getByTestId('error-line')).toHaveCount(0);
});

test('a config that cannot be read, and one that is not kept', async ({ page }) => {
  await page.route('**/pipelines/9118/config', (r) =>
    r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'the store does not answer' } } }),
  );
  await page.goto(REPO + '4518?view=config');
  await expect(config(page)).toContainText('The config could not be read.', { timeout: 20_000 });
  await page.unroute('**/pipelines/9118/config');
  await page.route('**/pipelines/9118/config', (r) =>
    r.fulfill({ json: { pipeline_id: 9118, repo_id: 1, number: 4518, repo: 'a/b', files: [] } }),
  );
  await config(page).getByRole('button', { name: 'Try again' }).click();
  await expect(config(page)).toContainText('No config is kept of #4518.');
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

  for (const width of [390, 360])
    test(`the menus and the config at ${width}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 740 });
      await page.request.post('/__fixture/waits');
      await page.goto(WAITS);
      await more(page).tap();
      await expect(item(page, 'Put first')).toBeVisible();
      await sized(page.getByRole('menuitem'));
      for (const t of await menu(page).locator('.pop-t').all()) expect(await cut(t)).toBe(false);
      await item(page, 'Put first').tap();
      const note = page.getByTestId('first-note');
      await expect(note).toBeInViewport({ ratio: 1 });
      await expect(page.locator('.acts-bar')).toContainText('first in the queue');

      await page.request.post('/__fixture/config-error');
      await page.goto(REPO + 4509);
      const link = page.getByTestId('error-line');
      await sized(link);
      await link.tap();
      await expect(row(page, 24)).toBeInViewport();
      await sized(config(page).locator('.ph .btn, .tabs button, .cfg-e button'));
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      for (const x of await config(page).locator('.ln .x').all()) expect(await cut(x)).toBe(false);
      // a line picked is told by its number
      await row(page, 23).getByRole('button').tap();
      await expect(row(page, 23)).toHaveClass(/sel/);
      await page.getByRole('button', { name: 'Back to the pipeline' }).tap();
      await expect(page).toHaveURL(REPO + 4509);
      await expect(link).toBeVisible();
      await link.tap();
      await config(page).waitFor();
      await page.goBack();
      await expect(config(page)).toHaveCount(0);

      await page.goto(`${REPO}4518?step=${UNIT}`);
      await page.getByTestId('step-menu').waitFor();
      await sized(page.locator('.ph .btn'));
      expect(await cut(page.locator('.ph h1'))).toBe(false);
      await page.getByTestId('step-menu').tap();
      await sized(page.locator('[role^=menuitem]'));
      const file = page.waitForEvent('download');
      await item(page, 'Download log').tap();
      await file;
      await page.getByRole('dialog', { name: 'Step menu' }).getByRole('button', { name: 'Close' }).tap();
      await expect(page.getByTestId('step-menu')).toBeFocused();
      await expect(page).toHaveURL(new RegExp(`step=${UNIT}`));
    });
});

test('all of it can be read in the four themes', async ({ page }) => {
  test.setTimeout(120_000);
  await page.request.post('/__fixture/config-error');
  await page.request.post('/__fixture/canceled?by=newer');
  for (const width of [1440, 390])
    for (const theme of THEMES) {
      await page.setViewportSize({ width, height: 844 });
      await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
      const read = async (of: Locator) => {
        await of.first().waitFor();
        // what comes in is clear at first
        for (const e of await of.all())
          await expect
            .poll(() => contrast(e), { message: `${theme} ${width}: ${await e.innerText()}`, timeout: 2000 })
            .toBeGreaterThanOrEqual(4.5);
      };
      await page.goto(REPO + 4502);
      await read(page.locator('[data-testid=state], [data-testid=state] a'));
      await more(page).click();
      await read(menu(page).locator('.pop-t, small, .mono'));
      await page.goto(REPO + 4509);
      await read(page.getByTestId('error-line'));
      await page.goto(REPO + '4509?view=config&file=.woodpecker/packaging.yaml&L=23');
      await row(page, 24).waitFor();
      await read(config(page).locator('.ti .s, .tabs button, .cbar span, .cfg-e button, .cfg-e b'));
      await read(config(page).locator(':is([data-n="22"], [data-n="23"], [data-n="24"]) :is(.n, .x)'));
      await page.goto(REPO + '4518?view=config');
      await read(config(page).locator('.cbar b, .cbar a'));
      await openStep(page);
      await read(item(page, 'Delete the log…').locator('.pop-t'));
      await item(page, 'Delete the log…').click();
      await read(ask(page).locator('p, .btn'));
      await page.route('**/steps/*/log', (r) => (r.request().method() === 'DELETE' ? r.abort() : r.continue()));
      await page.getByTestId('delete-yes').click();
      await read(ask(page).getByRole('alert'));
      await page.unroute('**/steps/*/log');
    }
});

test('an address of a file that is not there, and of a line after the end', async ({ page }) => {
  await page.goto(REPO + '4518?view=config&file=gone.yaml&L=3');
  await expect(config(page)).toContainText('gone.yaml is not in the config of #4518.');
  await expect(row(page, 1)).toHaveCount(0);
  await expect(page.getByRole('tab', { selected: true })).toHaveCount(0);
  await page.getByRole('tab', { name: 'packaging.yaml' }).click();
  await expect(row(page, 1)).toContainText('when:');
  await page.goto(REPO + '4518?view=config&file=.woodpecker/packaging.yaml&L=900');
  await expect(config(page)).toContainText('The file has 26 lines.');
  await row(page, 2).getByRole('button').click();
  await expect(config(page)).not.toContainText('The file has');
});

test('the config of a pipeline that is only created is read again once it is there', async ({ page }) => {
  let created = true;
  await page.route('**/api/v2/pipelines/9119', async (r) => {
    const res = await r.fetch();
    const p = await res.json();
    await r.fulfill({ response: res, json: created ? { ...p, status: 'created' } : p });
  });
  await page.route('**/pipelines/9119/config', async (r) => {
    if (!created) return r.continue();
    await r.fulfill({ json: { pipeline_id: 9119, repo_id: 1, number: 4519, repo: 'a/b', files: [] } });
  });
  await page.goto(REPO + '4519?view=config');
  await expect(config(page)).toContainText('The config is still being read.');
  created = false;
  const p = await (await page.request.get('/api/v2/pipelines/9119')).json();
  await page.request.post('/__fixture/after?step=' + p.workflows[0].steps[0].id);
  await expect(row(page, 1)).toContainText('when:');
});

test('errors that come after an approval get their lines, in a config that is open', async ({ page }) => {
  await page.goto(WAITS + '?view=config&file=.woodpecker/packaging.yaml');
  await expect(row(page, 24)).toBeVisible();
  await expect(row(page, 24)).not.toHaveClass(/bad/);
  await page.request.post('/__fixture/config-error?number=4524');
  await expect(row(page, 24)).toHaveClass(/bad/);
  await expect(page.getByTestId('config-errors')).toContainText('Line 24: go-yaml load error');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('error-line')).toHaveText('packaging:24');
});

test('a wait for the config is told', async ({ page }) => {
  let go = () => {};
  const held = new Promise<void>((done) => (go = done));
  await page.route('**/pipelines/9118/config', async (r) => {
    await held;
    await r.continue();
  });
  await page.goto(REPO + '4518?view=config');
  await expect(config(page)).toContainText('Reading the config…');
  go();
  await expect(row(page, 1)).toBeVisible();
  await expect(config(page)).not.toContainText('Reading the config…');
});

/** Has the page of a pipeline tell of a deployment. */
const deploys = (page: Page, id: number, more: object) =>
  page.route(`**/api/v2/pipelines/${id}`, async (r) => {
    const res = await r.fetch();
    await r.fulfill({ response: res, json: { ...(await res.json()), trigger: 'deployment', ...more } });
  });
const deploysTo = (page: Page) => page.getByTestId('deploys-to');

for (const width of [1440, 390, 360])
  test(`a deployment tells where to, and its task, at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 860 });
    await deploys(page, 20_027, { deploy: { to: 'production', task: 'migrate' }, author: 'LaGrunge' });
    await page.goto(REPO + 4505);
    await expect(deploysTo(page)).toHaveText('Deployment to production');
    expect(await cut(deploysTo(page))).toBe(false);
    // it is the first of the line; a phone has it in a line of its own
    const [to, state] = [await deploysTo(page).boundingBox(), await page.getByTestId('state').boundingBox()];
    if (width < 700) expect(state!.y).toBeGreaterThanOrEqual(to!.y + to!.height);
    else expect(state!.x).toBeGreaterThan(to!.x + to!.width);
    if (width === 1440) {
      const trigger = page.locator('.det .row', { hasText: 'Trigger' }).locator('.v');
      await expect(trigger).toHaveText('Deployment to production by LaGrunge · task migrate');
      expect(await cut(trigger)).toBe(false);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
  });

test('a long target is cut with the whole of it in the title, and whole on a phone', async ({ page }) => {
  const to = `production-${'eu-central-'.repeat(25)}`.slice(0, 246) + 'blue';
  await deploys(page, 20_027, { deploy: { to } });
  await page.setViewportSize({ width: 1440, height: 860 });
  await page.goto(REPO + 4505);
  await expect(deploysTo(page)).toHaveAttribute('title', 'Deployment to ' + to);
  expect(await cut(deploysTo(page))).toBe(true);
  await expect(page.getByTestId('state')).toBeInViewport({ ratio: 1 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
  await page.setViewportSize({ width: 360, height: 860 });
  await expect.poll(() => cut(deploysTo(page))).toBe(false);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
});

test('what deploys nothing tells no target', async ({ page }) => {
  await page.goto(REPO + 4505);
  await expect(page.getByTestId('state')).toBeVisible();
  await expect(deploysTo(page)).toHaveCount(0);
});

for (const [id, number, what] of [
  [20_027, 4505, 'passed'],
  [9118, 4518, 'failed'],
] as const)
  for (const width of [1440, 360])
    test(`the restart of a deployment that ${what} is off, with the reason, at ${width} px`, async ({ page }) => {
      let posts = 0;
      page.on('request', (r) => void (r.method() === 'POST' && r.url().endsWith('/restart') && posts++));
      await page.setViewportSize({ width, height: 860 });
      await deploys(page, id, { deploy: { to: 'production' }, may_restart: false, may_deploy: false });
      await page.goto(REPO + number);
      const why = `#${number} is a deployment to production, and the repo does not allow deployments. Who administers the repo can allow them in its settings.`;
      await expect(page.getByTestId('restart')).toBeDisabled();
      await expect(page.getByTestId('restart')).toHaveAttribute('title', why);
      await expect(page.getByTestId('restart-denied')).toHaveText(why);
      await expect(page.getByTestId('restart-choice')).toHaveCount(0);
      const [button, menu] = [await page.getByTestId('restart').boundingBox(), await more(page).boundingBox()];
      expect(Math.abs(button!.y - menu!.y), 'one line of buttons').toBeLessThan(6);
      await page.keyboard.press('r');
      await expect(page.getByTestId('action-error')).toContainText(why);
      expect(posts).toBe(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
    });
