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

// A restart whose answer was lost: pressed again it leads to the pipeline the first press made.
import { expect, test, type Locator, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';

test.beforeEach(({ page }) => page.request.post('/__fixture/reset'));
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

interface Lost {
  /** what the server was sent */
  sent: { url: string; key?: string; body: unknown }[];
  /** the numbers of the pipelines its answers named */
  made: number[];
}

/** The server makes the pipeline of the first restart, but a proxy answers for it. */
async function loseFirst(page: Page): Promise<Lost> {
  const lost: Lost = { sent: [], made: [] };
  await page.route('**/api/v2/pipelines/*/restart', async (route) => {
    const r = route.request();
    lost.sent.push({ url: r.url(), key: r.headers()['idempotency-key'], body: r.postDataJSON() });
    const answer = await route.fetch();
    lost.made.push((await answer.json()).number);
    if (lost.sent.length > 1) return route.fulfill({ response: answer });
    return route.fulfill({ status: 502, contentType: 'text/html', body: '<h1>Bad Gateway</h1>' });
  });
  return lost;
}

function sameOnce({ sent, made }: Lost) {
  expect(sent).toHaveLength(2);
  expect(sent[0]!.key).toBeTruthy();
  expect(sent[1]).toEqual(sent[0]);
  expect(made[1]).toBe(made[0]);
}

/** The lists and the pull request stay as they were first read: no event tells of the new pipeline. */
async function tellNothingNew(page: Page) {
  await page.route('**/api/v2/events*', (route) => route.abort());
  const first = new Map<string, string>();
  await page.route('**/api/v2/pulls**', async (route) => {
    const url = route.request().url();
    if (!first.has(url)) first.set(url, await (await route.fetch()).text());
    await route.fulfill({ contentType: 'application/json', body: first.get(url)! });
  });
}

const SAID = /^It is not known whether it restarted\. Press again: it starts once/;

test('of a pipeline', async ({ page }) => {
  const lost = await loseFirst(page);
  await page.goto(REPO + '/p/4518');
  await page.getByTestId('restart').click();
  await expect(page.getByTestId('action-error')).toHaveText(SAID);
  await expect(page.getByText('Could not restart')).toHaveCount(0);
  await page.getByTestId('restart').click();
  await expect(page).toHaveURL(new RegExp(`/p/${lost.made[0]}$`));
  sameOnce(lost);
});

test('of a pull request', async ({ page }) => {
  await tellNothingNew(page);
  const lost = await loseFirst(page);
  await page.goto(REPO + '/pull/3312');
  await page.getByTestId('pull-restart').click();
  await expect(page.getByRole('alert')).toContainText('It is not known whether it restarted. Press again');
  await page.getByTestId('pull-restart').click();
  await expect(page).toHaveURL(new RegExp(`/p/${lost.made[0]}$`));
  sameOnce(lost);
});

test('of a session that ended: it is told that nothing was done, and is done after a login', async ({ page }) => {
  const who = page.waitForResponse(/whoami$/);
  await page.goto(REPO + '/p/4518');
  await who;
  await page.getByTestId('restart').waitFor();
  // what the page reads by itself would lead to the login before the click
  const ended = /\/api\/v2\/(whoami|pipelines\/\d+\/restart)$/;
  await page.route(ended, (r) =>
    r.fulfill({ status: 401, json: { error: { code: 'unauthorized', message: 'sign in' } } }),
  );
  await page.getByTestId('restart').click();
  await expect(page.getByTestId('action-error')).toHaveText('Sign in to restart pipelines.');
  await expect(page.locator('.over-out')).toContainText('You are signed out: sign in again in another tab');
  await expect(page).toHaveURL(/4518$/);
  await page.unroute(ended);
  await page.getByTestId('restart').click();
  await expect(page).not.toHaveURL(/4518$/);
  await expect(page.locator('.over-out')).toHaveCount(0);
});

/** Its words are not cut. */
async function whole(el: Locator) {
  const cut = await el.evaluate((e) => e.scrollWidth > e.clientWidth || e.scrollHeight > e.clientHeight);
  expect(cut, `cut: ${await el.textContent()}`).toBe(false);
}

for (const [name, width] of [
  ['wide', 1440],
  ['a phone', 360],
] as const)
  test(`of a row of Actions, ${name}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await tellNothingNew(page);
    const lost = await loseFirst(page);
    await page.goto('/');
    const row = page.getByTestId('pull-3301');
    await row.getByTestId('restart-failed').click();
    const again = row.getByTestId('restart-again');
    await expect(again).toHaveText('Press again');
    await expect(row.getByRole('alert')).toHaveText(SAID);
    await expect(row.getByText('Not restarted')).toHaveCount(0);
    await whole(again);
    await whole(row.getByRole('alert'));
    await again.click();
    await expect(row.getByTestId('restarted')).toHaveText(`Restarted: #${lost.made[0]}`);
    sameOnce(lost);
  });

test('when the new pipeline comes to a list by itself, nothing is to be pressed again', async ({ page }) => {
  const lost = await loseFirst(page);
  await page.goto('/');
  const row = page.getByTestId('pull-3301');
  await row.getByTestId('restart-failed').click();
  // no move of theirs any more: it waits for CI
  await expect(page.getByTestId('waits-for').locator('.wl', { hasText: '#3301' })).toBeVisible();
  await expect(row).toHaveCount(0);
  await page.goto(REPO + '/pull/3312');
  lost.sent.length = 0;
  await page.getByTestId('pull-restart').click();
  await expect(page.getByTestId('pull-restart')).toHaveCount(0);
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(lost.sent).toHaveLength(1);
});

test('left for the page of its pipeline and pressed there, it is the same restart', async ({ page }) => {
  const lost = await loseFirst(page);
  await tellNothingNew(page);
  await page.goto(REPO + '/pull/3312');
  await page.getByTestId('pull-restart').click();
  await expect(page.getByRole('alert')).toBeVisible();
  // to the page of the pipeline, without loading anew
  await page.keyboard.press('p');
  await page.getByTestId('restart').click();
  await expect(page).toHaveURL(new RegExp(`/p/${lost.made[0]}$`));
  sameOnce(lost);
});

for (const width of [1440, 360]) {
  test(`all of it, after a restart of the failed ones got no answer, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    const list = (await (await page.request.get('/api/v2/pulls')).json()) as {
      items: { number: number; head?: { id: number } }[];
    };
    const id = list.items.find((p) => p.number === 3301)!.head!.id;
    await page.addInitScript(
      ([id, at]) => {
        const lost = { key: 'k', at, me: 'LaGrunge', lost: 1 };
        sessionStorage.setItem('stratim.requests', JSON.stringify([[`restart/${id}/failed`, lost]]));
      },
      [id, Date.now()],
    );
    await page.goto('/');
    const row = page.getByTestId('pull-3301');
    await expect(row.getByRole('alert')).toHaveText(
      'May make a second pipeline: the restart of the failed ones got no answer.',
    );
    await expect(row.getByTestId('restart-again')).toHaveText('Full restart');
    await whole(row.getByTestId('restart-again'));
    await whole(row.getByRole('alert'));
    const sent = page.waitForRequest((r) => r.url().endsWith('/restart'));
    await row.getByTestId('restart-again').click();
    expect((await sent).headers()['idempotency-key']).not.toBe('k');
    // it runs: what it waits for is CI
    await expect(page.getByTestId('waits-for').locator('.wl', { hasText: '#3301' })).toBeVisible();
    await expect(row).toHaveCount(0);
  });

  test(`a row that was refused tells why, at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.route('**/api/v2/pipelines/*/restart', (r) =>
      r.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'restarting needs push access' } } }),
    );
    await page.goto('/');
    const row = page.getByTestId('pull-3301');
    await row.getByTestId('restart-failed').click();
    await expect(row.getByText('Not restarted')).toBeVisible();
    await expect(row.getByRole('alert')).toContainText('push access');
    await whole(row.getByRole('alert'));
  });
}

for (const [at, button, note] of [
  ['/p/4518', 'restart', 'action-error'],
  ['/pull/3312', 'pull-restart', 'alert'],
] as const)
  test(`after a reload it is the same restart, and still told: ${at}`, async ({ page }) => {
    await tellNothingNew(page);
    const lost = await loseFirst(page);
    await page.goto(REPO + at);
    await page.getByTestId(button).click();
    const told = note === 'alert' ? page.getByRole('alert') : page.getByTestId(note);
    await expect(told).toHaveText(SAID);
    await page.reload();
    await expect(told).toHaveText(SAID);
    await page.getByTestId(button).click();
    await expect(page).toHaveURL(new RegExp(`/p/${lost.made[0]}$`));
    sameOnce(lost);
  });

test('after a reload a row of Actions tells of it still', async ({ page }) => {
  await tellNothingNew(page);
  const lost = await loseFirst(page);
  await page.goto('/');
  const row = page.getByTestId('pull-3301');
  await row.getByTestId('restart-failed').click();
  await expect(row.getByRole('alert')).toHaveText(SAID);
  await page.reload();
  await expect(row.getByRole('alert')).toHaveText(SAID);
  await row.getByTestId('restart-again').click();
  await expect(row.getByTestId('restarted')).toBeVisible();
  sameOnce(lost);
});

test('it is told also when nobody knows who is signed in', async ({ page }) => {
  const lost = await loseFirst(page);
  await page.goto(REPO + '/p/4518');
  await page.getByTestId('restart').click();
  await expect(page.getByTestId('action-error')).toHaveText(SAID);
  await page.route('**/api/v2/whoami', (r) =>
    r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'the server failed' } } }),
  );
  await page.reload();
  await expect(page.getByTestId('action-error')).toHaveText(SAID);
  expect(lost.sent).toHaveLength(1);
});

test('but not to another login', async ({ page }) => {
  await loseFirst(page);
  await page.goto(REPO + '/p/4518');
  await page.getByTestId('restart').click();
  await expect(page.getByTestId('action-error')).toHaveText(SAID);
  await page.route('**/api/v2/whoami', async (r) => {
    const answer = await r.fetch();
    const who = await answer.json();
    await r.fulfill({ response: answer, json: { ...who, user: { ...who.user, login: 'somebody' } } });
  });
  const read = page.waitForResponse('**/api/v2/whoami');
  await page.reload();
  await read;
  await expect(page.getByTestId('restart')).toBeVisible();
  await expect(page.getByTestId('action-error')).toHaveCount(0);
});

test('why a row was refused goes with its head', async ({ page }) => {
  let next = false;
  await page.route('**/api/v2/pulls?*', async (r) => {
    const answer = await r.fetch();
    const list = await answer.json();
    for (const p of list.items) if (next && p.number === 3301) p.head.id += 100_000;
    await r.fulfill({ response: answer, json: list });
  });
  await page.route('**/api/v2/pipelines/*/restart', (r) =>
    r.fulfill({ status: 403, json: { error: { code: 'forbidden', message: 'restarting needs push access' } } }),
  );
  await page.goto('/');
  const row = page.getByTestId('pull-3301');
  await row.getByTestId('restart-failed').click();
  await expect(row.getByRole('alert')).toContainText('push access');
  next = true;
  await page.request.post('/__fixture/touch?number=3301');
  await expect(row.getByRole('alert')).toHaveCount(0);
  await expect(row.getByTestId('restart-failed')).toBeVisible();
});
