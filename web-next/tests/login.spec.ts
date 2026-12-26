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

// The page of the login, and the ways to it.
import { test, expect, type Page } from '@playwright/test';

const title = (page: Page) => page.getByRole('heading', { level: 1 });
const sign = (page: Page, name = 'github.com') => page.getByRole('link', { name: `Sign in with ${name}` });
const fixture = (page: Page, query: string) => page.request.post('/__fixture/login?' + query);
const startOf = async (page: Page, name?: string) => {
  const url = new URL((await sign(page, name).getAttribute('href'))!, page.url());
  return [url.pathname, Object.fromEntries(url.searchParams)];
};

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await fixture(page, 'out=1');
});
// the tests after these are of who is signed in
test.afterEach(({ page }) => fixture(page, ''));

test('one forge: one button, and nothing else is asked for', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes('/api/') && asked.push(new URL(r.url()).pathname));
  await page.goto('/login');
  await expect(title(page)).toHaveText('Sign in to Stratim');
  await expect(title(page)).toBeFocused();
  await expect(page).toHaveTitle('Sign in to Stratim');
  await expect(page.getByRole('main').getByRole('link')).toHaveCount(1);
  expect(await startOf(page)).toEqual(['/authorize', { forge_id: '1' }]);
  await expect(page.getByRole('navigation')).toHaveCount(0);
  expect(asked.sort()).toEqual(['/api/forges', '/api/v2/whoami']);
});

test('more forges: a button for each, by its site', async ({ page }) => {
  await fixture(page, 'out=1&forges=2');
  await page.goto('/login?return_to=/pulls');
  expect(await startOf(page)).toEqual(['/authorize', { forge_id: '1', return_to: '/pulls' }]);
  expect(await startOf(page, 'git.example.com')).toEqual(['/authorize', { forge_id: '2', return_to: '/pulls' }]);
});

for (const [query, head, text] of [
  [
    'access_denied&error_description=The+user+has+denied+it',
    'The forge did not let you in',
    'answer of the forge: “The user has denied it”',
  ],
  ['oauth_error', 'The forge did not confirm who you are', 'Sign in again'],
  ['internal_error', 'The sign-in failed on the server', 'Try again in a minute'],
  ['invalid_state', 'The sign-in could not be checked', 'Begin it again'],
  ['registration_closed', 'You have no account here', 'Ask an administrator to add you'],
  ['org_access_denied', 'You are not in an organization that may sign in', 'let Stratim read it'],
  [
    'name_taken&login=ann&error_description=x',
    'The name ann is of another here',
    'an administrator of the server is to settle',
  ],
  ['forge_unanswered&login=ann&error_description=x', 'The forge did not answer', 'the organization ann here'],
  ['temporarily_unavailable', 'The forge cannot sign you in now', 'in a few minutes'],
  ['invalid_scope', 'The forge refused the sign-in', 'It answered “invalid_scope”.'],
] as const)
  test(`tells of ${query.split('&')[0]}, and lets one sign in again`, async ({ page }) => {
    await page.goto(`/login?error=${query}&return_to=/stats`);
    await expect(title(page)).toHaveText(head);
    await expect(title(page)).toBeFocused();
    await expect(page.getByRole('alert')).toContainText(head);
    await expect(page.getByRole('main')).toContainText(text);
    await expect(page.getByRole('main')).not.toContainText('“x”');
    expect(await startOf(page)).toEqual(['/authorize', { forge_id: '1', return_to: '/stats' }]);
  });

test('the help of the forge is a link, that of another site is not', async ({ page }) => {
  const at = '/login?error=invalid_scope&error_uri=';
  await page.goto(at + encodeURIComponent('https://docs.github.com/apps#x'));
  await expect(page.getByRole('link', { name: 'What it tells of this error' })).toHaveAttribute(
    'href',
    'https://docs.github.com/apps#x',
  );
  for (const uri of ['https://evil.example.com/', 'javascript:alert(1)']) {
    await page.goto(at + encodeURIComponent(uri));
    await expect(page.getByRole('main')).toContainText(`It tells more at “${uri}”`);
    await expect(page.getByRole('main').getByRole('link')).toHaveCount(1);
  }
});

for (const to of [
  '//evil.example.com',
  'https://evil.example.com/',
  '/\\evil.example.com',
  '/.//evil.example.com',
  '/logout',
])
  test(`leads to the first page, not to ${to}`, async ({ page }) => {
    const at = '/login?return_to=' + encodeURIComponent(to);
    await page.goto(at);
    expect(await startOf(page)).toEqual(['/authorize', { forge_id: '1' }]);
    await fixture(page, '');
    await page.goto(at);
    await expect(page).toHaveURL((url) => url.pathname === '/');
  });

test('who is signed in does not see it', async ({ page }) => {
  await fixture(page, '');
  await page.goto('/login');
  await expect(page).toHaveURL('/');
  await page.goto('/login?return_to=' + encodeURIComponent('/pipelines?status=failure'));
  await expect(page).toHaveURL('/pipelines?status=failure');
  // Back does not lead to the login
  await page.goBack();
  await expect(page).toHaveURL('/');
});

test('a sign-in in another tab leads this one on too', async ({ page }) => {
  await page.goto('/login?return_to=/stats');
  await expect(sign(page)).toBeVisible();
  await fixture(page, '');
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
  await expect(page).toHaveURL('/stats');
});

test('a session that ended leads to the login, and back to the same place', async ({ page }) => {
  await fixture(page, '');
  await page.goto('/pulls');
  await expect(page.locator('.pulls .it').first()).toBeVisible();
  await fixture(page, 'out=1');
  // what the page reads by itself may lead to the login before that, or meanwhile
  const press = () => document.querySelector<HTMLElement>('nav a[href="/pipelines"]')?.click();
  await page.evaluate(press).catch(() => undefined);
  await expect(title(page)).toHaveText('Sign in to Stratim');
  await expect(page.getByRole('main')).toContainText('You then come back to the page you were on.');
  const back = new URL(page.url()).searchParams.get('return_to')!;
  expect(back).toMatch(/^\/(pulls|pipelines)/);
  expect(await page.evaluate(() => Object.keys(sessionStorage).filter((k) => k.startsWith('stratim.snap.')))).toEqual(
    [],
  );
  // as the server does once the forge told who it is
  await page.route('**/authorize?*', async (route) => {
    await fixture(page, '');
    const to = new URL(route.request().url()).searchParams.get('return_to')!;
    await route.fulfill({ contentType: 'text/html', body: `<script>location.replace(${JSON.stringify(to)})</script>` });
  });
  await sign(page).click();
  await expect(page).toHaveURL(back);
  await expect(page.getByRole('navigation').first()).toBeVisible();
});

test('a forge that was changed meanwhile is told, with the way to sign in again', async ({ page }) => {
  await fixture(page, 'out=1');
  await page.goto('/login?error=forge_changed&return_to=/stats');
  await expect(title(page)).toHaveText('The forge was changed while you signed in');
  expect(await startOf(page)).toEqual(['/authorize', { forge_id: '1', return_to: '/stats' }]);
});

test('to log out leads here', async ({ page }) => {
  await page.goto('/login?signed_out=true');
  await expect(title(page)).toHaveText('You are signed out');
  expect(await startOf(page)).toEqual(['/authorize', { forge_id: '1' }]);
});

test('a server that fails: the login is there still, and the logins are asked for again', async ({ page }) => {
  await fixture(page, 'who=down');
  await page.goto('/login');
  await expect(title(page)).toHaveText('Sign in to Stratim');
  await expect(sign(page)).toBeVisible();

  await fixture(page, 'out=1&forges=down');
  await page.goto('/login?error=internal_error');
  await expect(title(page)).toHaveText('The sign-in failed on the server');
  await expect(page.getByText('The logins could not be read.')).toBeVisible();
  await fixture(page, 'out=1');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(sign(page)).toBeVisible();

  await fixture(page, 'out=1&forges=0');
  await page.goto('/login');
  await expect(page.getByRole('main')).toContainText('There is no forge to sign in with');
});

for (const width of [360, 390, 1440])
  test(`fits ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await fixture(page, 'out=1&forges=2');
    await page.goto('/login?error=registration_closed&return_to=/stats');
    await expect(sign(page)).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    for (const b of await page.getByRole('link', { name: 'Sign in with' }).all())
      expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    const dir = process.env.SHOTS;
    if (!dir) return;
    for (const theme of ['graphite', 'porcelain'])
      for (const [name, query, set] of [
        ['forges', '?return_to=/stats', 'out=1&forges=2'],
        ['one', '', 'out=1'],
        ['registration', '?error=registration_closed', 'out=1'],
        ['name-taken', '?error=name_taken&login=a-rather-long-login-of-somebody&return_to=/stats', 'out=1'],
        [
          'forge-words',
          '?error=access_denied&error_description=The+user+has+denied+your+application+access.&error_uri=https://docs.github.com/x',
          'out=1',
        ],
        ['unread', '?error=internal_error', 'out=1&forges=down'],
        ['signed-out', '?signed_out=true', 'out=1'],
      ] as const) {
        await fixture(page, set);
        await page.goto('/login' + query);
        await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
        await expect(sign(page).or(page.getByRole('button', { name: 'Try again' }))).toBeVisible();
        await page.screenshot({ path: `${dir}/${width}-${theme}-${name}.png` });
      }
  });
