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
// The queue of the server and its version, in the settings of its admins.
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';
import { heardAgain } from './heardAgain.ts';
import { sections } from './places';

const AT = '/settings/server/queue';

const fixture = (page: Page, given: string) => page.request.post('/__fixture/queue?' + given);
const card = (page: Page) => page.getByTestId('queue');
const waiting = (page: Page) => card(page).getByRole('list', { name: 'Waiting' }).getByRole('listitem');
const running = (page: Page) => card(page).getByRole('list', { name: 'Running' }).getByRole('listitem');
const button = (page: Page, name: string | RegExp) => page.getByRole('button', { name, exact: true });
const nav = (page: Page) => sections(page).getByRole('link', { name: /^Queue/ });
const banner = (page: Page) => page.getByRole('region', { name: 'The queue is paused' });

async function open(page: Page, at = AT) {
  await page.goto(at);
  await card(page).waitFor();
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.setViewportSize({ width: 1440, height: 900 });
});

test('tells what waits, for how long and why, and what runs where', async ({ page }) => {
  await open(page, '/settings/server');
  await expect(nav(page)).toHaveText('Queue12 wait');
  await expect(page.locator('.sum')).toHaveText(
    'The queue runs. 6 agents at work, 12 workflows run, 12 workflows wait. Only admins of the server see this page.',
  );
  await expect(waiting(page)).toHaveCount(4);
  // the one no agent takes is before those that wait for their turn
  await expect(waiting(page).first()).toContainText('No agent has the label perf=yes.');
  await expect(waiting(page).first()).toContainText('waits 1h');
  await expect(waiting(page).first().getByRole('link', { name: 'Agents of the server' })).toHaveAttribute(
    'href',
    '/settings/server/agents',
  );
  const mtr = waiting(page).nth(1);
  await expect(mtr).toContainText('mtr ×6, regression, cmapi');
  await expect(mtr).toContainText('All places for linux/arm64 are taken, 32 of 32.');
  await expect(mtr).toContainText('waits 6 min · No workflow of another pipeline comes first.');
  await expect(mtr.getByRole('link', { name: /^#4518 of/ })).toHaveAttribute(
    'href',
    '/r/mariadb-corporation/mariadb-columnstore-engine/p/4518',
  );
  await mtr.getByRole('button', { name: 'and 1 more' }).click();
  await expect(mtr).toContainText('upgrade');
  await button(page, 'Show the 4 that wait for others of the pipeline').click();
  await expect(card(page).getByRole('list', { name: 'After others' })).toContainText('It waits for mtr.');
});

test('a pipeline that runs is a row, each of its workflows is told once it is open', async ({ page }) => {
  await open(page);
  await expect(running(page)).toHaveCount(3);
  const first = running(page).first();
  await expect(first).toContainText('build, mtr ×7');
  await expect(first).toContainText('8 workflows on 2 agents');
  await button(page, 'Show the workflows of #4000 of mariadb-columnstore-engine').click();
  const each = page.getByRole('list', { name: 'Running of #4000' }).getByRole('listitem');
  await expect(each).toHaveCount(8);
  await expect(each.nth(1)).toContainText('mtr');
  await expect(each.nth(1)).toContainText('on arm64-metal-2');
  await expect(each.nth(1).getByRole('link', { name: 'arm64-metal-2' })).toHaveAttribute(
    'href',
    '/settings/server/agents#2',
  );
  await expect(each.nth(1)).toContainText('platform=linux/arm64');
  await expect(each.nth(1).getByRole('link', { name: 'mtr' })).toHaveAttribute('href', /\/p\/4000\?workflow=2$/);
  // one alone has nothing to open
  await expect(running(page).last()).toContainText('platform=linux/arm64');
  await expect(running(page).last()).toContainText('on arm64-metal-1');
  await expect(running(page).last().getByRole('button')).toHaveCount(0);
});

test('how long it waits is of the clock of the server, not of this machine', async ({ page }) => {
  await fixture(page, 'skew=7200000');
  await open(page);
  await expect(waiting(page).nth(1)).toContainText('waits 6 min');
  await expect(waiting(page).first().locator('.wh b')).toHaveText('No agent has the label perf=yes.');
});

test('one no agent takes is told all the same while the queue is paused, and for how long each waits', async ({
  page,
}) => {
  await fixture(page, 'paused=1');
  await open(page);
  await expect(waiting(page).first()).toHaveClass(/bad/);
  await expect(waiting(page).first()).toContainText('No agent has the label perf=yes.');
  await expect(waiting(page).first().getByRole('link', { name: 'Agents of the server' })).toBeVisible();
  await expect(waiting(page).nth(1)).toContainText('waits 6 min');
});

test('who is no admin any more is told so, and it is not asked for again', async ({ page }) => {
  let reads = 0;
  page.on('request', (r) => void (new URL(r.url()).pathname === '/api/v2/queue' && reads++));
  await open(page);
  await page.route('**/api/v2/queue', (route) =>
    route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'only an admin' } } }),
  );
  await expect(page.getByRole('alert')).toContainText('You are no admin of the server any more.', { timeout: 10_000 });
  await expect(card(page)).toHaveCount(0);
  const was = reads;
  await page.waitForTimeout(6_000);
  expect(reads).toBe(was);
});

test('is read again by itself while it is looked at, and only then', async ({ page }) => {
  let reads = 0;
  page.on('request', (r) => void (new URL(r.url()).pathname === '/api/v2/queue' && reads++));
  await open(page);
  expect(reads).toBe(1);
  await fixture(page, 'mode=none');
  await expect(card(page)).toContainText('Nothing waits for an agent.', { timeout: 10_000 });
  await expect(card(page)).toContainText('Nothing runs.');
  await page.getByRole('link', { name: 'About' }).click();
  await expect(page.getByText('next-27b30a3891')).toBeVisible();
  const was = reads;
  await page.waitForTimeout(6_000);
  expect(reads).toBe(was);
});

test('a hidden tab does not ask', async ({ page }) => {
  let reads = 0;
  page.on('request', (r) => void (new URL(r.url()).pathname === '/api/v2/queue' && reads++));
  await open(page);
  await page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  const was = reads;
  await page.waitForTimeout(6_000);
  expect(reads).toBe(was);
});

test('is paused after a question, tells so wherever it is told of, and goes on', async ({ page }) => {
  await open(page);
  await button(page, 'Pause the queue…').click();
  const ask = page.getByRole('group', { name: 'Pause the queue?' });
  await expect(ask).toContainText('also after a restart of the server');
  await expect(ask).toContainText('What runs, 12 workflows, goes on to its end.');
  await expect(button(page, 'Leave it running')).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(ask).toHaveCount(0);
  await expect(button(page, 'Pause the queue…')).toBeFocused();
  await button(page, 'Pause the queue…').click();
  await heardAgain(page);
  await button(page, 'Pause it').click();
  await expect(banner(page)).toBeVisible();
  await expect(button(page, 'Resume')).toBeFocused();
  await expect(nav(page)).toHaveText(/^Queue\s*paused$/);
  await expect(page.locator('.sum')).toContainText('The queue is paused.');
  await expect(waiting(page).nth(1)).not.toContainText('The queue is paused.');
  await page.setViewportSize({ width: 900, height: 900 });
  await page.goto('/settings');
  await expect(page.getByRole('region', { name: 'Server' })).toContainText('the queue is paused');
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page);
  await button(page, 'Resume').click();
  await expect(banner(page)).toHaveCount(0);
  await expect(card(page).getByRole('status')).toHaveText('The queue runs again.');
  await expect(button(page, 'Pause the queue…')).toBeFocused();
});

test('what another admin does meanwhile is shown', async ({ page }) => {
  await open(page);
  await button(page, 'Pause the queue…').click();
  await fixture(page, 'paused=1');
  await expect(banner(page)).toBeVisible({ timeout: 10_000 });
  await expect(button(page, 'Pause it')).toHaveCount(0);
  await fixture(page, 'paused=0');
  await expect(banner(page)).toHaveCount(0, { timeout: 10_000 });
  await button(page, 'Pause the queue…').click();
  await heardAgain(page);
  await button(page, 'Pause it').click();
  await expect(card(page).getByRole('status')).toHaveText('The queue is paused.');
  await fixture(page, 'paused=0');
  await expect(banner(page)).toHaveCount(0, { timeout: 10_000 });
  await expect(card(page).getByRole('status')).toHaveText('');
});

test('pressed twice, it is asked for once', async ({ page }) => {
  let sent = 0;
  page.on('request', (r) => void (r.url().endsWith('/api/queue/pause') && sent++));
  await open(page);
  await button(page, 'Pause the queue…').dblclick();
  await expect(button(page, 'Pause it')).toBeVisible();
  await heardAgain(page);
  await button(page, 'Pause it').dblclick();
  await expect(banner(page)).toBeVisible();
  expect(sent).toBe(1);
});

test('a refusal is told, and of a lost answer what became of it', async ({ page }) => {
  await open(page);
  await page.request.post('/__fixture/settings?mode=refused');
  const pause = async () => {
    await heardAgain(page);
    await button(page, 'Pause it').click();
  };
  await button(page, 'Pause the queue…').click();
  await pause();
  await expect(page.getByRole('alert')).toHaveText(
    'The queue was not paused. Only an admin of the server may do that.',
  );
  await page.request.post('/__fixture/settings?mode=admin');
  await page.route('**/api/queue/pause', (route) => route.abort());
  await pause();
  // it may come to the server yet
  await expect(page.getByRole('alert')).toContainText('It is not known whether the queue was paused.');
  await page.route('**/api/v2/queue', (route) => route.abort());
  await pause();
  await expect(page.getByRole('alert')).toContainText('It is not known whether the queue was paused.');
  await page.unroute('**/api/v2/queue');
  await page.unroute('**/api/queue/pause');
  // the server did it, only its answer was lost
  await page.route('**/api/queue/pause', async (route) => {
    await route.fetch();
    await route.abort();
  });
  await pause();
  await expect(banner(page)).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('what fails after the page is left is told over the next one', async ({ page }) => {
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route('**/api/queue/pause', async (route) => {
    await held;
    await route.fulfill({ status: 403, body: 'User not authorized' });
  });
  await open(page);
  await button(page, 'Pause the queue…').click();
  await heardAgain(page);
  await button(page, 'Pause it').click();
  await expect(button(page, 'Pausing…')).toBeVisible();
  await page.getByRole('link', { name: 'About' }).click();
  await expect(card(page)).toHaveCount(0);
  answer();
  await expect(page.getByRole('alert')).toContainText('“The queue” was not changed in Server.');
});

test('a pipeline is put first', async ({ page }) => {
  await open(page);
  await button(page, 'Put #4521 of mariadb-columnstore-engine first').click();
  await expect(card(page).getByRole('status')).toHaveText(
    'mariadb-columnstore-engine #4521 is first: all that waits of it is handed out before the rest.',
  );
  // below the one no agent takes
  await expect(waiting(page).nth(1)).toContainText('#4521');
  await expect(waiting(page).nth(1).getByText('First', { exact: true })).toBeVisible();
  await expect(button(page, 'Put #4521 of mariadb-columnstore-engine first')).toHaveCount(0);
  await expect(card(page)).toBeFocused();
  // one of which all wait for others
  await button(page, 'Show the 4 that wait for others of the pipeline').click();
  await heardAgain(page);
  await button(page, 'Put #964 of stratim first').click();
  const after = card(page).getByRole('list', { name: 'After others' }).getByRole('listitem');
  await expect(after.last().getByText('First', { exact: true })).toBeVisible();
  await expect(button(page, 'Put #964 of stratim first')).toHaveCount(0);
  await expect(button(page, 'Put #4521 of mariadb-columnstore-engine first')).toBeVisible();
  await fixture(page, 'mode=none');
  await heardAgain(page);
  await waiting(page).getByRole('button', { name: 'Put #4518 of' }).click();
  await expect(page.getByRole('alert')).toContainText('The pipeline was not put first.');
});

test('a long queue shows some, and the others as they are asked for or looked for', async ({ page }) => {
  await fixture(page, 'mode=many');
  await open(page);
  await expect(waiting(page)).toHaveCount(50);
  await expect(running(page)).toHaveCount(50);
  await button(page, 'Show 50 more of 500').click();
  await expect(waiting(page)).toHaveCount(100);
  await page.getByRole('textbox', { name: 'Find in the queue' }).fill('#5499');
  await expect(waiting(page)).toHaveCount(1);
  await expect(card(page)).toContainText('Nothing that runs is found.');
});

test('one that cannot be read tells so, and what was read stays', async ({ page }) => {
  await fixture(page, 'mode=down');
  await page.goto(AT);
  await expect(page.getByRole('alert')).toContainText('The queue could not be read.');
  await fixture(page, 'mode=few');
  await button(page, 'Try again').click();
  await expect(waiting(page)).toHaveCount(4);
  await fixture(page, 'mode=down');
  await expect(card(page)).toContainText('Could not be read again, read last', { timeout: 10_000 });
  await expect(waiting(page)).toHaveCount(4);
});

test('others see none of it', async ({ page }) => {
  await page.request.post('/__fixture/settings?mode=repo-admin');
  let reads = 0;
  page.on('request', (r) => void (r.url().endsWith('/api/v2/queue') && reads++));
  await page.goto(AT);
  await expect(page.getByText('Not found')).toBeVisible();
  await page.setViewportSize({ width: 900, height: 900 });
  await page.goto('/settings');
  await expect(page.getByRole('region', { name: 'Organizations' })).toBeVisible();
  expect(reads).toBe(0);
});

test('the version is told, and leads to no other project', async ({ page }) => {
  await page.goto('/settings/server/about');
  const about = page.locator('.abt');
  await expect(about).toContainText('next-27b30a3891');
  await expect(about).toContainText('1d ago');
  await expect(about.getByRole('link')).toHaveCount(0);
});

for (const width of [320, 360, 390, 768, 1180, 1360])
  test(`nothing goes over the edge, a finger has its room: ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    for (const paused of [0, 1])
      for (const at of [AT, '/settings/server/about']) {
        await fixture(page, `paused=${paused}`);
        await page.goto(at);
        await expect(page.locator('.stg :is(.q, .abt)')).toBeVisible();
        if (at === AT) await button(page, 'Show the 4 that wait for others of the pipeline').click();
        if (at === AT) await button(page, 'Show the workflows of #4000 of mariadb-columnstore-engine').click();
        if (at === AT && !paused) await button(page, 'Pause the queue…').click();
        const faults = await page.locator('.stg').evaluate((root, narrow) => {
          const out = root.scrollWidth > root.clientWidth ? ['the page scrolls sideways'] : [];
          for (const e of root.querySelectorAll('a, button')) {
            const { height, right } = e.getBoundingClientRect();
            if (right > innerWidth) out.push('over the edge: ' + e.textContent);
            if (narrow && height < 43.9 && !e.closest('.crumbs') && !e.matches('.lnk, .wl'))
              out.push(`${height} high: ${e.textContent}`);
          }
          return out;
        }, width < 1180);
        expect(faults, at).toEqual([]);
      }
  });

test('the words can be read in each theme', async ({ page }) => {
  await fixture(page, 'paused=1');
  for (const theme of ['graphite', 'espresso', 'porcelain', 'linen']) {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await open(page);
    for (const css of ['.qp p', '.q .qn dt', '.q small', '.q .bad .wh b, .q .wh', '.q .ab'])
      expect(await contrast(page.locator(css).first()), `${theme} ${css}`).toBeGreaterThan(4.5);
  }
});

test.describe('a session that ends', () => {
  const login = (page: Page, given = '') => page.request.post('/__fixture/login?' + given);
  const as = (page: Page, given = 'as=') => page.request.post('/__fixture/tokens?' + given);
  test.afterEach(async ({ page }) => {
    await login(page);
    await as(page);
  });

  for (const [what, press, failed, done] of [
    [
      'a pause',
      async (page: Page) => {
        if (!(await button(page, 'Pause it').isVisible())) await button(page, 'Pause the queue…').click();
        await button(page, 'Pause it').click();
      },
      'The queue was not paused.',
      'The queue is paused.',
    ],
    [
      'to put one first',
      (page: Page) => waiting(page).nth(1).getByRole('button', { name: /first/i }).click(),
      'The pipeline was not put first.',
      'is first',
    ],
  ] as const)
    test(`${what} is not done, and is not for another user`, async ({ page }) => {
      const sent: string[] = [];
      page.on('request', (r) => void (/\/(pause|prioritize)$/.test(r.url()) && sent.push(r.url())));
      await open(page);
      await login(page, 'out=1');
      await press(page);
      const told = card(page).getByRole('alert');
      await expect(told).toContainText(failed + ' You are signed out: sign in again in another tab');
      await expect(told.getByRole('link')).toHaveAttribute('href', /^\/login\?return_to=/);

      await as(page, 'as=bob');
      await login(page, 'csrf=of-bob');
      sent.length = 0;
      await press(page);
      await expect(told).toContainText(failed + ' Now bob is signed in, and this page is of ');
      expect(sent).toEqual([]);

      await as(page);
      await login(page, 'csrf=another');
      await press(page);
      await expect(card(page).getByRole('status')).toContainText(done);
      expect(sent).toHaveLength(1);
    });
});
