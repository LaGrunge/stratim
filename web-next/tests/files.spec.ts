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

// cspell:ignore отчёт прогоне

// The files the steps left, against the fixture server: the core at its cause,
// the Files tab with what became of each output, the list of all files, and
// all of them in the window of a phone.
import { test, expect, type Page } from '@playwright/test';
import type { Output, OutputsPage } from '../src/lib/api/types.ts';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
const P4518 = REPO + 4518;
const stepOf = (pipeline: number, workflow: number, step: number) => pipeline * 1000 + workflow * 36 + step;
const UNIT = stepOf(9118, 0, 4);
/** rocky9-arm64 › mtr: columnstore/bugfixes */
const MTR = stepOf(9118, 1, 12);
const ODD = stepOf(9109, 4, 5);

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

const output = (page: Page, name: string | RegExp) =>
  page.getByTestId('files-tab').locator('.of-o', { has: page.locator('.a', { hasText: name }) });

test('a core is at the cause, on the page and over the log', async ({ page }) => {
  await page.goto(P4518);
  const card = page.getByTestId('first-cause').getByTestId('crash-files');
  await expect(card.locator('.r')).toHaveText([/Core core\.812/, /Cores 2 files/]);
  await card.getByRole('button', { name: '413 more files of rocky9-arm64' }).click();
  await expect(page).toHaveURL(`${P4518}?step=${MTR}&tab=files`);
  await expect(page.getByRole('tab', { name: /Files/ })).toHaveAttribute('aria-selected', 'true');
  await page.goBack();
  await card.getByRole('button', { name: 'Show the files' }).click();
  await expect(page.getByTestId('files-tab').locator('.of-o').first()).toContainText('cores');

  await page.goto(`${P4518}?step=${UNIT}`);
  const banner = page.getByTestId('cause-banner').getByTestId('crash-files');
  await expect(banner).toContainText('core.unit-tests.4711');
  const downloaded = page.waitForEvent('download');
  await banner.getByRole('link', { name: 'Download core.unit-tests.4711' }).click();
  expect((await downloaded).suggestedFilename()).toBe('core.unit-tests.4711');
  await expect(page).toHaveURL(new RegExp(`step=${UNIT}`));
});

test('the cause stays in its place in the log as the core comes after it', async ({ page }) => {
  await page.route('**/api/v2/pipelines/9118/outputs', async (route) => {
    await page.locator('.ln.hit').waitFor();
    await route.continue();
  });
  await page.goto(`${P4518}?step=${UNIT}`);
  await page.getByTestId('cause-banner').getByTestId('crash-files').waitFor();
  const at = () =>
    page.locator('.ln.hit').evaluate((e) => {
      const [line, log] = [e.getBoundingClientRect(), e.closest('[data-testid=log]')!.getBoundingClientRect()];
      return (line.top - log.top) / log.height;
    });
  await expect.poll(at).toBeCloseTo(0.4, 1);
});

test('the list of an output is read when it is opened: directories, a search, the largest', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/outputs')) asked.push(new URL(r.url()).pathname);
  });
  await page.goto(`${P4518}?step=${MTR}&tab=files`);
  const logs = output(page, 'test-logs');
  await expect(logs).toContainText('412 files');
  expect(asked).toEqual(['/api/v2/pipelines/9118/outputs']);
  await logs.locator('.of-tg').click();
  await expect(logs.locator('.of-tg')).toContainText('412 files in test-logs/');
  await expect(logs.locator('.of-files li')).toHaveCount(4);
  await logs.getByRole('button', { name: /^worker-2/ }).click();
  await expect(logs.locator('.of-files li')).toHaveCount(4 + 26);
  await logs.getByLabel('Find a file by its path').fill('5512');
  await expect(logs.locator('.of-f')).toHaveCount(4);
  await expect(logs.locator('.cnt')).toHaveText(/^4 files, /);
  await logs.getByLabel('Find a file by its path').fill('no such');
  await expect(logs).toContainText('No file has this in its path.');
  await logs.getByRole('button', { name: 'Clear' }).click();
  await logs.getByRole('button', { name: 'Largest' }).click();
  await expect(logs.locator('.of-f')).toHaveCount(100);
  await logs.getByRole('button', { name: 'Show 100 more of 412' }).click();
  await expect(logs.locator('.of-f')).toHaveCount(200);
});

test('an output of 2000 files, and names of every kind', async ({ page }) => {
  await page.goto(`${REPO}4509?step=${ODD}&tab=files`);
  const traces = output(page, 'traces');
  await traces.locator('.of-tg').click();
  await expect(traces.locator('.of-f')).toHaveCount(100);
  await traces.getByLabel('Find a file by its path').fill('request-1999');
  await expect(traces.locator('.of-f')).toHaveCount(1);

  const odd = output(page, 'odd-names');
  await odd.locator('.of-tg').click();
  await expect(odd.locator('.of-files')).toContainText('отчёт о прогоне.txt');
  for (const name of ["it's (1) 100% + a#b?.log", 'отчёт о прогоне.txt']) {
    const downloaded = page.waitForEvent('download');
    await odd.getByRole('link', { name: `Download ${name}`, exact: true }).click();
    expect(await (await downloaded).failure()).toBeNull();
  }
  await expect(odd.getByRole('button', { name: /^deep\/deep/ })).toHaveCount(1);
});

test('a name that turns its letters around is told as it is', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.goto(`${REPO}4509?step=${ODD}&tab=files`);
  const odd = output(page, 'odd-names');
  await odd.locator('.of-tg').click();
  const row = odd.locator('.of-f', { hasText: 'photo' });
  await expect(row.locator('.of-fn bdi')).toHaveText('photo<U+202E>gnp.exe');
  await expect(row.getByRole('link')).toHaveAttribute('title', 'Download photo<U+202E>gnp.exe');
  await expect(row.getByRole('link')).toHaveAccessibleName('Download photo<U+202E>gnp.exe');
  // what is copied is the name itself, and it is told
  const copy = row.getByRole('button', { name: 'Copy curl of photo<U+202E>gnp.exe' });
  await copy.click();
  await expect(row.getByRole('status')).toHaveText('Copied');
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain("-o 'photo\u202Egnp.exe'");
});

test('a copy that was refused is told, on the sign alone too', async ({ page }) => {
  await page.addInitScript(() => {
    navigator.clipboard.writeText = () => Promise.reject(new Error('no'));
    document.execCommand = () => false;
  });
  await page.goto(`${REPO}4509?step=${ODD}&tab=files`);
  const odd = output(page, 'odd-names');
  await odd.locator('.of-tg').click();
  const row = odd.locator('.of-f').first();
  await row.getByRole('button', { name: /^Copy curl of / }).click();
  await expect(row.getByRole('status')).toHaveText('Could not copy');
  await expect(row.locator('.cp')).toHaveClass(/\bbad\b/);
  await expect(row.locator('.cp use')).toHaveAttribute('href', '#i-x');
});

test('what became of the outputs that have no files', async ({ page }) => {
  await page.goto(`${P4518}?step=${stepOf(9118, 1, 3)}&tab=files`);
  await expect(page.getByRole('tab', { name: /Files/ })).toHaveText('Files31 not kept');
  await expect(output(page, 'symbols')).toContainText('Could not be keptThe step may keep 5.0 GiB');
  await expect(output(page, 'config')).toContainText('Left out: symbolic links are not followed');
  // the last lines of the log tell of it too
  await output(page, 'symbols').getByRole('button', { name: 'See the log' }).click();
  await expect(page.getByRole('tab', { name: 'Log', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(page).toHaveURL(/[?&]L=\d+$/);

  await page.goto(`${P4518}?step=${stepOf(9118, 0, 5)}&tab=files`);
  await expect(output(page, 'coverage')).toContainText('No such file');
  await expect(output(page, 'cores')).toContainText('SkippedKept only when the step fails.');

  await page.goto(`${REPO}4502?step=${stepOf(9102, 0, 6)}&tab=files`);
  await expect(output(page, 'test-packages')).toContainText(/Expired \w+ \d+1 file, 341 MB, deleted/);
  await expect(output(page, /^packages/)).toContainText('for 5 hours more');

  await page.goto(`${REPO}4509?step=${stepOf(9109, 1, 3)}&tab=files`);
  await expect(output(page, 'symbols')).toContainText('The agent is of a version that keeps no outputs');

  // a step with nothing has no tab
  await page.goto(`${P4518}?step=${stepOf(9118, 0, 0)}&tab=files`);
  await expect(page.getByRole('tab')).toHaveText(['Log', 'Details']);
  const log = page.getByRole('tab', { name: 'Log' });
  await expect(log).toHaveAttribute('aria-selected', 'true');
  // nor on the way back to it
  await page.keyboard.press('Escape');
  await page.getByTestId('first-cause').waitFor();
  await page.goBack();
  await expect(log).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByTestId('log')).toBeVisible();
});

test('what an attempt kept before its agent was lost is asked for by its number', async ({ page }) => {
  await page.goto(`${P4518}?step=${stepOf(9118, 2, 10)}&tab=files`);
  await page.getByRole('button', { name: 'Attempt 1 kept 40 files' }).click();
  const earlier = page.getByTestId('files-tab').locator('.of-o').nth(1);
  await earlier.locator('.of-tg').click();
  await earlier.locator('.of-d button').first().click();
  await expect(earlier.locator('.of-fr a').first()).toHaveAttribute('href', /\?attempt=1$/);
});

test('the files of an attempt come though the one after it was stopped before it had any', async ({ page }) => {
  await page.goto(`${P4518}?step=${stepOf(9118, 4, 11)}&tab=files`);
  // the only output with files is open
  const logs = output(page, 'test-logs');
  await logs.locator('.of-d button').first().click();
  const link = logs.locator('.of-fr a').first();
  await expect(link).toHaveAttribute('href', /\?attempt=1$/);
  const downloaded = page.waitForEvent('download');
  await link.click();
  expect(await (await downloaded).failure()).toBeNull();
  // as the server has it, too
  const href = (await link.getAttribute('href'))!;
  expect((await page.request.get(href.replace(/\?.*/, ''))).status()).toBe(404);
});

const made = (o: Partial<Output>): Output => ({
  step_id: UNIT,
  attempt: 1,
  name: 'packages',
  when: 'always',
  state: 'kept',
  file_count: 1,
  size: 7,
  expires_at: '2100-01-01T00:00:00Z',
  ...o,
});
/** What the pipeline has instead, asked for anew each time. */
const outputs = (page: Page, id: number, told: () => OutputsPage) =>
  page.route(`**/api/v2/pipelines/${id}/outputs`, (route) => route.fulfill({ json: told() }));

test('files on their way come by themselves, and are asked for only till then', async ({ page }) => {
  let asked = 0;
  let sent = false;
  await page.clock.install();
  await outputs(page, 9118, () => {
    asked++;
    return { outputs: [sent ? made({ path: 'a.rpm' }) : made({ state: 'pending', file_count: 0, size: 0 })] };
  });
  await page.goto(`${P4518}?step=${UNIT}&tab=files`);
  await page.clock.runFor(100);
  await expect(page.getByRole('tab', { name: /Files/ })).toContainText('sending');
  await expect(output(page, 'packages')).toContainText('Being sent');
  const before = asked;
  await page.clock.runFor(10_000);
  await expect.poll(() => asked).toBe(before + 1);
  sent = true;
  await page.clock.runFor(10_000);
  await expect(output(page, 'packages')).toContainText('a.rpm');
  const then = asked;
  await page.clock.runFor(5 * 60_000);
  await page.evaluate(() => new Promise((done) => requestIdleCallback(done)));
  expect(asked).toBe(then);
});

test('the outputs are read again after an agent takes a workflow, which declares them', async ({ page }) => {
  let taken = false;
  await page.clock.install();
  await page.route('**/api/v2/pipelines/9119', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    if (taken) p.workflows[5].started_at = '2026-12-01T00:00:00Z';
    await route.fulfill({ response: res, json: p });
  });
  await outputs(page, 9119, () => ({ outputs: taken ? [made({ step_id: stepOf(9119, 0, 0) })] : [] }));
  const read = page.waitForResponse('**/9119/outputs');
  await page.goto(REPO + 4519);
  await page.clock.runFor(100);
  await read;
  taken = true;
  // the question reads the pipeline again
  await page.getByTestId('cancel').click();
  await expect(async () => {
    await page.clock.runFor(1000);
    await expect(page.getByTestId('files-entry')).toHaveText('Files 1 · 7 B', { timeout: 500 });
  }).toPass();
});

test('a core that expired is not told at its cause, nor counted', async ({ page }) => {
  await page.goto(REPO + '4509');
  await expect(page.getByTestId('files-entry')).toHaveText(/^Files 2\s008 · 89 MB$/);
  await expect(page.getByTestId('crash-files')).not.toContainText('Core');
  await page.goto(`${REPO}4509?step=${ODD}&tab=files`);
  await expect(page.getByRole('tab', { name: /Files/ })).toHaveText(/^Files2\s008$/);
  await expect(output(page, 'cores')).toContainText(/Expired \w+ \d+1 file, 700 MB, deleted/);
});

test('more cores than there is room for are told as a number, which leads to all', async ({ page }) => {
  await outputs(page, 9118, () => ({
    outputs: [1, 2, 3, 4, 5].map((n) => made({ step_id: MTR, name: `w${n}-core`, when: 'failure', path: `core.${n}` })),
  }));
  await page.goto(P4518);
  const card = page.getByTestId('first-cause').getByTestId('crash-files');
  await expect(card.locator('.r')).toHaveCount(4);
  await card.getByRole('button', { name: '1 more core', exact: true }).click();
  await expect(page).toHaveURL(P4518 + '?view=files');
  await expect(page.getByTestId('all-files').locator('.of-o')).toHaveCount(5);
});

test('if nothing was kept, the button and the list of all begin with why', async ({ page }) => {
  await outputs(page, 9118, () => ({
    outputs: [made({ state: 'failed', reason: 'too much', file_count: 0, size: 0, expires_at: undefined })],
  }));
  await page.goto(P4518);
  await expect(page.getByTestId('files-entry')).toHaveText('Files 1 not kept');
  await page.getByTestId('files-entry').click();
  await expect(page.getByTestId('all-files').locator('.of-o')).toContainText('Could not be keptToo much');
});

test('a list that could not be read says so, and is read again when asked', async ({ page }) => {
  let fail = true;
  let gone = false;
  await page.route(`**/api/v2/steps/${MTR}/outputs/test-logs?*`, (route) => {
    if (fail) return route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'it is away' } } });
    return gone ? route.fulfill({ json: { ...made({}), files: [] } }) : route.continue();
  });
  const open = async () => {
    await page.goto(`${P4518}?step=${MTR}&tab=files`);
    await output(page, 'test-logs').locator('.of-tg').click();
  };
  await open();
  const alert = output(page, 'test-logs').getByRole('alert');
  await expect(alert).toContainText('The files could not be read: it is away', { timeout: 15_000 });
  fail = false;
  await alert.getByRole('button', { name: 'Try again' }).click();
  await expect(output(page, 'test-logs').locator('.of-d')).toHaveCount(4);
  gone = true;
  await open();
  await expect(output(page, 'test-logs')).toContainText('The files are not there any more.');
});

test('the list of all files says that it could not be read', async ({ page }) => {
  await page.request.post('/__fixture/outputs?fail=1');
  await page.goto(P4518 + '?view=files');
  await expect(page.getByRole('alert')).toContainText('The files could not be read.', { timeout: 20_000 });
});

test('the files of a workflow taken over come after its end, sent later too', async ({ page }) => {
  let ended = false;
  let sent = false;
  await page.clock.install();
  await page.route('**/api/v2/pipelines/9119', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    p.reused = [{ workflow_id: 7, name: 'packages', status: ended ? 'success' : 'running', pipeline_number: 4517 }];
    await route.fulfill({ response: res, json: p });
  });
  await page.route('**/api/v2/pipelines/9119/outputs', (route) =>
    route.fulfill({
      json: {
        outputs: [],
        taken_over: sent
          ? [{ workflow: 'packages', workflow_id: 7, pipeline_number: 4517, file_count: 2, size: 9 }]
          : undefined,
      },
    }),
  );
  const read = page.waitForResponse('**/9119/outputs');
  await page.goto(REPO + 4519);
  await page.clock.runFor(100);
  await read;
  ended = true;
  const again = page.waitForResponse('**/9119/outputs');
  // the question reads the pipeline again
  await page.getByTestId('cancel').click();
  await expect(async () => {
    await page.clock.runFor(1000);
    await expect(page.getByTestId('cancel-note')).toHaveCount(0, { timeout: 500 });
  }).toPass();
  await page.clock.runFor(2000);
  await again;
  await expect(page.getByTestId('files-entry')).toHaveCount(0);
  sent = true;
  await page.clock.runFor(60_000);
  await expect(page.getByTestId('files-entry')).toBeVisible();
});

test('all files of a pipeline: cores and packages first, filters, and those of the workflows taken over', async ({
  page,
}) => {
  await page.goto(P4518);
  await page.getByTestId('files-entry').click();
  await expect(page).toHaveURL(P4518 + '?view=files');
  const all = page.getByTestId('all-files');
  await expect(all.locator('h3').first()).toHaveText(/^cores/);
  await expect(all.locator('h3').nth(1)).toHaveText(/^packages/);
  await all.getByRole('button', { name: /^Failed steps/ }).click();
  await all.getByRole('button', { name: 'By workflow' }).click();
  await expect(all.locator('h3')).toHaveText([
    /^rocky9-amd64/,
    /^rocky9-arm64/,
    /^ubuntu26.04-arm64/,
    /^debian12-amd64/,
  ]);
  await all.getByRole('button', { name: /^Not kept/ }).click();
  await expect(all.locator('.of-o')).toHaveText([/symbols build\s*Could not be kept/]);
  await all.getByRole('button', { name: /^All/ }).click();
  await all.getByLabel('Find an output or a step').fill('aarch64.rpm');
  await expect(all.locator('.of-o')).toHaveCount(1);
  // what is in an output is not looked through: it says what is
  await all.getByLabel('Find an output or a step').fill('server.1.err');
  await expect(all).toContainText('No output or step has this in its name. Open an output to find a file in it.');
  await page.goBack();
  await expect(page.getByTestId('first-cause')).toBeVisible();

  await page.goto(REPO + '4509?view=files');
  await page
    .getByTestId('taken-over')
    .getByRole('link', { name: /rocky9-amd64.*#4502/ })
    .click();
  await expect(page).toHaveURL(REPO + '4502?view=files');
  await expect(page.getByTestId('all-files').locator('h3')).toHaveText([/^packages/]);
});

test('the counts beside the button of the files are whole, a line more if they must', async ({ page }) => {
  for (const width of [1180, 1280, 1440, 1600]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(P4518);
    await page.getByTestId('files-entry').waitFor();
    const heights = await page.locator('.ppl .chip').evaluateAll((all) => all.map((e) => e.scrollHeight));
    expect(Math.max(...heights)).toBeLessThanOrEqual(30);
    expect(await page.locator('.ppl .chips').evaluate((e) => e.scrollWidth - e.clientWidth)).toBe(0);
  }
});

test('without the outputs the page is as it was', async ({ page }) => {
  await page.request.post('/__fixture/outputs?fail=1');
  await page.goto(`${P4518}?step=${UNIT}&tab=files`);
  await expect(page.getByRole('tab', { name: 'Log', exact: true })).toHaveAttribute('aria-selected', 'true', {
    timeout: 20_000,
  });
  await expect(page.getByTestId('crash-files')).toHaveCount(0);
});

for (const width of [320, 360, 390, 844])
  test.describe(`in a window of ${width}px`, () => {
    test.use({ viewport: { width, height: width === 844 ? 390 : 740 }, isMobile: true, hasTouch: true });

    for (const [name, url] of [
      ['the tab', `${P4518}?step=${MTR}&tab=files`],
      ['the odd names', `${REPO}4509?step=${ODD}&tab=files`],
      ['what was not kept', `${P4518}?step=${stepOf(9118, 1, 3)}&tab=files`],
      ['the core over the log', `${P4518}?step=${UNIT}`],
      ['the core in the card', P4518],
      ['the list of all', P4518 + '?view=files'],
    ] as const)
      test(`${name}: nothing goes sideways, and a finger hits everything`, async ({ page }) => {
        await page.goto(url);
        const part = page.locator('.ppl :is(.of, .of-core, .of-page)').first();
        await part.waitFor();
        if (!url.includes('view')) for (const b of await page.locator('.of-tg').all()) await b.tap();
        if (url.includes('tab')) {
          for (const d of await page.locator('.of-d button').all()) await d.tap();
          const first = page.locator('.of-fn').first();
          if (await first.count()) await first.tap();
        }
        const faults = await page.evaluate(() => {
          const out: string[] = [];
          if (document.documentElement.scrollWidth > innerWidth) out.push('the page');
          const parts = [...document.querySelectorAll('.ppl :is(.of, .of-core, .of-page)')];
          for (const el of parts.flatMap((p) => [p, ...p.querySelectorAll('*')])) {
            const r = el.getBoundingClientRect();
            if (!r.width || el.closest('svg')) continue;
            if (r.right > innerWidth + 0.5) out.push(`${el.className || el.tagName} ends at ${r.right}`);
            if (el.matches('a, button, input') && !el.matches('.grep input, .lnk') && r.height < 43.5)
              out.push(`${el.className || el.textContent} is ${r.height} high`);
          }
          const entry = document.querySelector('[data-testid=files-entry]')?.getBoundingClientRect();
          if (entry && (entry.height < 44 || entry.left + 60 > innerWidth)) out.push('the button of all files');
          return [...new Set(out)];
        });
        expect(faults).toEqual([]);
      });

    test('the page goes with the files', async ({ page }) => {
      await page.goto(P4518 + '?view=files');
      const last = page.getByTestId('all-files').locator('.of-o').last();
      await last.scrollIntoViewIfNeeded();
      await expect(last).toBeInViewport();
      expect(await page.getByTestId('all-files').evaluate((e) => e.scrollHeight - e.clientHeight)).toBe(0);
    });
  });
