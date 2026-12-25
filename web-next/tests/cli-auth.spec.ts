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

// The page a login of the command line opens.
import { test, expect, type Page } from '@playwright/test';

const PORT = 12345;
const AT = `/cli/auth?port=${PORT}`;
const OWN = 'fixture-own-token';
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

/** The CLI that waits on this computer, and every other place the page may send to. */
async function cli(page: Page, ok = 'true', away = false) {
  const got: unknown[] = [];
  await page.route(`http://localhost:${PORT}/token`, async (r) => {
    if (away) return r.abort();
    const headers = { 'Access-Control-Allow-Origin': '*', 'Access-Control-Allow-Headers': '*' };
    if (r.request().method() === 'OPTIONS') return r.fulfill({ status: 204, headers });
    got.push(r.request().postDataJSON());
    await r.fulfill({ status: 200, headers, json: { ok } });
  });
  return got;
}

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
});

test('gives the CLI the token once it is let, and keeps it nowhere', async ({ page }) => {
  const got = await cli(page);
  const urls: string[] = [];
  page.on('request', (r) => urls.push(r.url()));
  await page.goto(AT);
  await expect(title(page)).toHaveText('Sign in to the CLI?');
  await expect(page.getByRole('main')).toContainText('It then may do all that');
  // no menu, and nothing asked for but who it is
  await expect(page.getByRole('navigation')).toHaveCount(0);
  expect(urls.filter((u) => u.includes('/api/')).map((u) => new URL(u).pathname)).toEqual(['/api/v2/whoami']);
  expect(got).toEqual([]);
  await button(page, 'Sign in').dblclick();
  await expect(title(page)).toHaveText('The CLI is signed in');
  await expect(page.getByRole('main')).toContainText('You can now close this tab and return to the CLI.');
  expect(got).toEqual([{ token: OWN }]);
  expect(await page.content()).not.toContain(OWN);
  const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state]));
  expect([kept, page.url(), ...urls].join()).not.toContain(OWN);
});

test('tells the CLI that it is declined', async ({ page }) => {
  await page.addInitScript(() => (window.close = () => void document.body.setAttribute('data-closed', '')));
  const got = await cli(page, 'false');
  await page.goto(AT);
  await button(page, 'Do not sign in').click();
  await expect(title(page)).toHaveText('The CLI is not signed in');
  await expect(page.locator('body[data-closed]')).toHaveCount(1);
  expect(got).toEqual([{ token: '' }]);
});

test('a CLI that is away or refuses is told of, and asked again', async ({ page }) => {
  await cli(page, 'true', true);
  await page.goto(AT);
  await button(page, 'Sign in').click();
  await expect(title(page)).toHaveText('The CLI did not take it');
  await page.unroute(`http://localhost:${PORT}/token`);
  await cli(page);
  await button(page, 'Try again').click();
  await expect(title(page)).toHaveText('The CLI is signed in');
});

test('nobody signed in: the login leads back here', async ({ page }) => {
  await page.request.post('/__fixture/tokens?out=1');
  await page.goto(AT);
  await expect(title(page)).toHaveText('Sign in first');
  await expect(page).toHaveURL(AT);
  const href = await page.getByRole('link', { name: 'Sign in with github.com' }).getAttribute('href');
  const to = new URL(href!, page.url());
  expect(to.pathname).toBe('/authorize');
  expect(Object.fromEntries(to.searchParams)).toEqual({ forge_id: '1', return_to: AT });
});

test('a login that ended meanwhile does not lose the page', async ({ page }) => {
  const got = await cli(page);
  await page.goto(AT);
  await expect(title(page)).toHaveText('Sign in to the CLI?');
  await page.request.post('/__fixture/tokens?out=1');
  await button(page, 'Sign in').click();
  await expect(title(page)).toHaveText('Sign in first');
  await expect(page).toHaveURL(AT);
  expect(got).toEqual([]);
});

test('another user who signed in since, in another tab, is asked first', async ({ page, context }) => {
  const got = await cli(page);
  await page.goto(AT);
  await expect(page.getByRole('main')).toContainText('may do all that LaGrunge may');
  await page.request.post('/__fixture/tokens?as=bob');
  const other = await context.newPage();
  await other.goto(AT);
  await expect(other.getByRole('main')).toContainText('may do all that bob may');
  await button(page, 'Sign in').click();
  await expect(page.getByRole('alert')).toContainText('Another user is signed in by now');
  await expect(page.getByRole('main')).toContainText('may do all that bob may');
  expect(got).toEqual([]);
  await button(page, 'Sign in').click();
  await expect(title(page)).toHaveText('The CLI is signed in');
  expect(got).toEqual([{ token: OWN + '-of-bob' }]);
});

for (const port of ['', '?port=', '?port=99999', '?port=80@evil.example', '?port=80%2Fx', '?port=0'])
  test(`an address with ${port || 'no port'} gives nothing to anybody`, async ({ page }) => {
    const urls: string[] = [];
    page.on('request', (r) => urls.push(new URL(r.url()).host));
    await page.goto('/cli/auth' + port);
    await expect(title(page)).toHaveText('This link is not whole');
    await expect(page.getByRole('button')).toHaveCount(0);
    expect(new Set(urls)).toEqual(new Set([new URL(page.url()).host]));
  });

for (const width of [360, 390, 1440])
  test(`fits ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto(AT);
    await expect(title(page)).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    for (const b of await page.getByRole('button').all())
      expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  });
