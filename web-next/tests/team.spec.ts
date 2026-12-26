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

// Team against the fixture server: the two views and the address, a person
// opened, the keys, what is not known, changes that move nobody, and a phone.
// cspell:ignore arai bartholomaeus corte dagny emeka hohenfels kavya maximiliane konstantinopolsky oberstein oskar ruud tomasz yuki
import { test, expect, type Page } from '@playwright/test';
import { contrast } from './contrast.ts';

const person = (page: Page, login: string) => page.locator(`.team [data-person="${login}"]`);
const view = (page: Page, name: string) =>
  page.getByRole('radiogroup', { name: 'View' }).getByRole('radio', { name, exact: true });
const order = (page: Page, of: string) =>
  page.locator(of).evaluateAll((all) => all.map((e) => e.getAttribute('data-person')));
const chosen = (page: Page) => page.locator('.team .sel').first();

const team = (page: Page, search = 'mode=base') => page.request.post('/__fixture/team?' + search);
async function open(page: Page, at = '/team?view=people') {
  await page.goto(at);
  await page.locator('.team :is(.it, .nd, .empty)').first().waitFor();
}
/** Whatever is wider than its place: the page, its list, or the text of a card. */
const sideways = (page: Page) =>
  page.evaluate(() =>
    [...document.querySelectorAll('html, main, .team .sc, .team :is(.rw, .nd, .ln, .lc), .dock .in, dialog')]
      .filter((e) => e.scrollWidth > e.clientWidth + 1)
      .map((e) => `${e.className || e.tagName} ${e.scrollWidth} > ${e.clientWidth}`),
  );

/** The threads an end of which is not at the middle of a card, by what is drawn. */
const astray = (page: Page) =>
  page.evaluate(() => {
    const mids = (of: string) =>
      [...document.querySelectorAll(of)].map((e) => {
        const r = e.getBoundingClientRect();
        return r.top + r.height / 2;
      });
    const [left, right] = [mids('.map .nd.l'), mids('.map .r .nd')];
    return [...document.querySelectorAll<SVGPathElement>('.map path')].filter((p) => {
      const [m, end] = [p.getScreenCTM()!, p.getPointAtLength(p.getTotalLength())];
      const ends = [p.getPointAtLength(0), end].map((at) => at.matrixTransform(m).y);
      const near = (all: number[], y: number) => all.some((x) => Math.abs(x - y) < 1.5);
      return !near(left, ends[0]!) || !near(right, ends[1]!);
    }).length;
  });
/** Text of 200 %, as a browser does it that makes only that larger. */
const larger = (page: Page) =>
  page.evaluate(() => {
    const all = [...document.querySelectorAll<HTMLElement>('body *')].filter((e) => !(e instanceof SVGElement));
    const sizes = all.map((e) => [getComputedStyle(e).fontSize, getComputedStyle(e).lineHeight].map(parseFloat));
    all.forEach((e, i) => {
      e.style.fontSize = sizes[i]![0]! * 2 + 'px';
      if (sizes[i]![1]) e.style.lineHeight = sizes[i]![1]! * 2 + 'px';
    });
  });

test.use({ contextOptions: { reducedMotion: 'reduce' } });

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await team(page);
});

test('the user first, the others by name, with both sides of their waits', async ({ page }) => {
  await open(page);
  await expect(page.locator('.phd p')).toHaveText('14 people · 20 open PRs · 5 long waits');
  const all = await order(page, '.team .it');
  expect(all[0]).toBe('lagrunge');
  expect(all.slice(-2)).toEqual(['*bots', '*nobody']);
  const others = all.slice(1, -2);
  expect(others).toEqual([...others].sort());
  await expect(person(page, 'lagrunge').locator('.you')).toHaveText('you');
  await expect(person(page, 'lagrunge').locator('.lf')).toContainText('2 to review');
  await expect(person(page, 'dagny').locator('.wt .l')).toHaveText(['oskar-lind', 'tomasz-bir']);
  await expect(person(page, 'astrid-vale').locator('.wt .l')).toHaveText('you');
  // the longest first, two of a team are asked for one
  await expect(page.locator('.lc').first()).toContainText('#5102');
  await expect(page.locator('.lc')).toHaveCount(3);
  await page.getByRole('button', { name: 'Show all 5' }).click();
  await expect(page.locator('.lc')).toHaveCount(5);
  await expect(page.locator('.free')).toContainText('Nothing open');
  await expect(page.locator('.free .nmi')).toHaveCount(3);
});

test('a person opens in place, and a line of it is the pull request', async ({ page }) => {
  await open(page);
  const more = person(page, 'lagrunge').getByRole('button', { name: 'Details of LaGrunge' });
  await expect(more).toHaveAttribute('aria-expanded', 'false');
  await more.click();
  await expect(more).toHaveAttribute('aria-expanded', 'true');
  const [moves, waits] = [page.locator('.dt section').nth(0), page.locator('.dt section').nth(1)];
  await expect(moves.getByRole('heading')).toHaveText('Your move');
  await expect(moves.locator('.ln .vb')).toHaveText(['Review again', 'Review', 'Answer', 'Merge']);
  await expect(waits).toContainText('CI is running');
  await expect(page.locator('.dt footer a').last()).toHaveAttribute('href', '/pulls?author=LaGrunge');
  await expect(moves.locator('.ln .tt').first()).toHaveAttribute('href', /\/pull\/5104$/);
  await more.click();
  await expect(page.locator('.dt')).toHaveCount(0);
});

test('bots and what nobody will move are told by themselves', async ({ page }) => {
  await open(page);
  await person(page, '*bots').locator('.xp').click();
  await expect(page.locator('.dt .ln')).toHaveCount(2);
  await person(page, '*nobody').locator('.xp').click();
  // those of bots, which nobody will move either, are among them
  await expect(page.locator('.dt .ln')).toHaveCount(3);
  // no name of the server's groups and roles comes to the page
  await expect(page.locator('main')).not.toContainText(/\w_\w/);
});

test('one that waits for reviews and for its base tells who is to do which', async ({ page }) => {
  await team(page, 'mode=edge');
  await open(page);
  await person(page, 'q').locator('.xp').click();
  const line = page.locator('.dt .ln', { hasText: '#5153' });
  await expect(line.locator('.job .nmi > span:last-child, .job .why')).toHaveText([
    'bartholomaeus-konstantinopolsky',
    'oskar-lind',
    'to review',
    'bartholomaeus-konstantinopolsky',
    'to fix the base',
  ]);
  // what its author left is no long wait
  const long = page.getByRole('region', { name: 'Longest waits' });
  await long.getByRole('button', { name: /^Show all/ }).click();
  await expect(long).toContainText('#5120');
  await expect(long).not.toContainText('#5155');
  // the longer the more: framed from three days, filled from seven
  const age = long.locator('.lc', { hasText: '#5120' }).getByRole('img', { name: /^waits 40 days, since \d+ \w{3}$/ });
  await expect(age).toHaveText('40d');
  await expect(age).toHaveClass('age over');
  await expect(long.locator('.lc', { hasText: '#5102' }).locator('.age')).toHaveClass('age long');
});

test('the view is kept in the address, and the one chosen last on the device', async ({ page }) => {
  await open(page, '/team');
  await expect(page).toHaveURL('/team?view=people');
  await view(page, 'Waits').click();
  await expect(page).toHaveURL('/team?view=waits');
  await page.locator('.team .map').waitFor();
  await page.goto('/team');
  await expect(page).toHaveURL('/team?view=waits');
  // a link shows its view and changes nothing of that
  await open(page, '/team?view=people');
  await page.goto('/team?view=nonsense');
  await expect(page).toHaveURL('/team?view=waits');
  await page.locator('.team .map').waitFor();
  await page.keyboard.press('v');
  await expect(page).toHaveURL('/team?view=people');
});

test('a thread from each who waits to each who can move it', async ({ page }) => {
  await open(page, '/team?view=waits');
  await expect(page.locator('.map .c.r .nd')).toHaveCount(4);
  const waiting = await order(page, '.map .nd.l');
  expect(waiting).toEqual(['astrid-vale', 'dagny', 'ines-corte', 'jonas-wilde', 'kavya-rn', 'yuki-arai']);
  await expect(page.locator('.map path')).toHaveCount(8);
  await expect(page.locator('.map path.long')).toHaveCount(3);
  expect(await astray(page)).toBe(0);
  await person(page, 'dagny').first().hover();
  await expect(page.locator('.map path.mine')).toHaveCount(2);
  await expect(page.locator('.map .lb')).toHaveText(['review6d', 'review6d']);
  // who asked the author something waits as well
  await person(page, 'ines-corte').first().hover();
  await expect(page.locator('.map .lb')).toHaveText('answer1d');
  await person(page, 'dagny').first().hover();
  // told in words to who does not see the threads
  await expect(page.locator('.map .nd.l[data-person="dagny"] .vh')).toContainText(
    'dagny waits for oskar-lind: review #5102, 6 days.',
  );
});

for (const width of [1180, 1440])
  test(`the threads end at their cards with text of 200 % at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await team(page, 'mode=edge');
    await open(page, '/team?view=waits');
    expect(await astray(page)).toBe(0);
    await larger(page);
    expect(await astray(page)).toBe(0);
    const over = await page.evaluate(() =>
      ['.map .nd.l', '.map .r .nd', '.own .nd'].flatMap((of) => {
        const all = [...document.querySelectorAll(of)].map((e) => e.getBoundingClientRect());
        return all.filter((a, i) =>
          all.slice(i + 1).some((b) => a.top < b.bottom && b.top < a.bottom && a.left < b.right && b.left < a.right),
        );
      }),
    );
    expect(over).toEqual([]);
    // nor do the texts of a card leave it
    const out = await page.locator('.team .nd').evaluateAll(
      (all) =>
        all.filter((e) => {
          const card = e.getBoundingClientRect();
          return [...e.querySelectorAll('.mv, .nm, .age, .w')].some(
            (x) => x.getBoundingClientRect().bottom > card.bottom,
          );
        }).length,
    );
    expect(out).toBe(0);
  });

for (const v of ['people', 'waits'])
  test(`the cursor keeps its line in view in a long list: ${v}`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 640 });
    await team(page, 'mode=edge');
    await open(page, '/team?view=' + v);
    await page.keyboard.press('j');
    const who = 'maximiliane-von-hohenfels-oberstein-dev';
    for (let i = 0; i < 12 && !(await page.locator(`.team .sel[data-person="${who}"]`).count()); i++)
      await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    const lines = await page.locator('.dt .ln').count();
    expect(lines).toBeGreaterThan(12);
    for (let i = 0; i < lines; i++) {
      await page.keyboard.press('j');
      const line = page.locator('.dt .ln').nth(i);
      await expect(line).toHaveClass(/ sel/);
      // whole, in what scrolls it
      const seen = await line.evaluate(
        (e, of) => {
          const [r, box] = [e.getBoundingClientRect(), e.closest(of)!.getBoundingClientRect()];
          return r.top >= box.top - 1 && r.bottom <= box.bottom + 1;
        },
        v === 'people' ? '.sc' : '.dock .in',
      );
      expect(seen, `line ${i + 1}`).toBe(true);
    }
  });

test('the focus goes into the dock that a key opened, and back to its card', async ({ page }) => {
  await open(page, '/team?view=waits');
  const card = page.locator('.map .r [data-person="oskar-lind"]');
  await page.keyboard.press('Tab');
  await card.focus();
  await page.keyboard.press('Enter');
  const dock = page.getByRole('region', { name: 'oskar-lind' });
  await expect(dock).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(dock.getByRole('button', { name: 'Close' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(card).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  await expect(dock.locator('.ln a').first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(card).toBeFocused();
  // in the other view it is the row
  await open(page);
  const row = person(page, 'dagny').locator('.xp');
  await row.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('Tab');
  await expect(page.locator('.dt .ln a').first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(row).toBeFocused();
});

test('a person of the threads opens under them, and nothing moves', async ({ page }) => {
  await open(page, '/team?view=waits');
  const card = page.locator('.map .r [data-person="oskar-lind"]');
  const before = await card.boundingBox();
  await card.click();
  const dock = page.getByRole('region', { name: 'oskar-lind' });
  await expect(dock.locator('.ln').first()).toBeVisible();
  expect(await card.boundingBox()).toEqual(before);
  await page.keyboard.press('Escape');
  await expect(dock).toHaveCount(0);
});

test('the keys go over the people and the lines of the one that is open', async ({ page }) => {
  await open(page);
  await page.keyboard.press('j');
  await expect(chosen(page)).toHaveAttribute('data-person', 'lagrunge');
  await page.keyboard.press('Enter');
  await page.keyboard.press('j');
  await expect(page.locator('.dt .ln.sel')).toContainText('#5104');
  await page.keyboard.press('Escape');
  await expect(page.locator('.dt')).toHaveCount(0);
  await expect(chosen(page)).toHaveAttribute('data-person', 'lagrunge');
  await page.keyboard.press('Escape');
  await expect(page.locator('.team .sel')).toHaveCount(0);
  for (const key of ['j', 'j', 'k', 'Enter', 'j', 'Enter']) await page.keyboard.press(key);
  await expect(page).toHaveURL(/\/pull\/5104$/);
});

test('of very many pull requests the first are shown, until all are asked for', async ({ page }) => {
  await page.route(/\/api\/v2\/pulls(\?|$)/, async (r) => {
    const response = await r.fetch();
    const json = (await response.json()) as { items: { number: number; author: string }[] };
    const bot = json.items.find((p) => p.author.endsWith('[bot]'))!;
    json.items.push(...Array.from({ length: 28 }, (_, i) => ({ ...bot, number: 9000 + i })));
    await r.fulfill({ response, json });
  });
  await open(page);
  await person(page, '*bots').locator('.xp').click();
  await expect(page.locator('.dt .ln')).toHaveCount(20);
  await page.locator('.dt').getByRole('button', { name: 'Show all 30' }).click();
  await expect(page.locator('.dt .ln')).toHaveCount(30);
  await expect(page.locator('.dt .ln .tt').nth(20)).toBeFocused();
});

test('a row that goes with its last pull request holds no places', async ({ page }) => {
  await page.clock.install();
  await open(page);
  await person(page, '*bots').locator('.xp').click();
  await expect(page.locator('.dt .ln')).toHaveCount(2);
  await page.mouse.move(5, 5);
  await page.route(/\/api\/v2\/pulls(\?|$)/, async (r) => {
    const response = await r.fetch();
    const json = (await response.json()) as { items: { author: string }[] };
    json.items = json.items.filter((p) => !p.author.endsWith('[bot]') && p.author !== 'yuki-arai');
    await r.fulfill({ response, json });
  });
  await expect(async () => {
    await page.clock.fastForward(61_000);
    await expect(person(page, '*bots')).toHaveCount(0, { timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  // who has nothing open any more has no row either
  await expect(person(page, 'yuki-arai')).toHaveCount(0);
  await expect(page.locator('.dt')).toHaveCount(0);
});

test('the kept lists are drawn before it is known again who the user is', async ({ page }) => {
  await open(page);
  await page.waitForTimeout(500);
  await page.route(/\/whoami/, () => {});
  await page.reload();
  await expect(person(page, 'lagrunge').locator('.you')).toHaveText('you');
  expect((await order(page, '.team .it'))[0]).toBe('lagrunge');
});

test('among many a person is found by name', async ({ page }) => {
  await team(page, 'mode=crowd');
  await open(page);
  await expect(page.locator('.phd p')).toContainText('25 people');
  // also with the pointer over the list, which keeps the places
  await person(page, 'dagny').hover();
  await page.keyboard.press('f');
  await page.keyboard.type('OSKAR');
  await expect(page.locator('.it[data-person]:not([data-person^="*"])')).toHaveCount(1);
  await view(page, 'Waits').click();
  await expect(page.locator('.map .r .nd')).toHaveCount(1);
  await page.locator('.map .r .nd').hover();
  await page.getByLabel('Find a person').fill('emeka');
  await expect(page.getByText('They wait for nobody, and nobody for them.')).toBeVisible();
  await expect(page.locator('.own [data-person="emeka-obi"]')).toBeVisible();
  await page.getByLabel('Find a person').fill('nobody at all');
  await expect(page.getByText('Nobody here is called that.')).toBeVisible();
});

test('a change comes in without a jump: places are kept while the pointer is there', async ({ page }) => {
  await open(page, '/team?view=waits');
  const places = () =>
    page
      .locator('.map .nd.l, .map .r .nd')
      .evaluateAll((all) =>
        all.map((e) => [e.getAttribute('data-person'), Math.round(e.getBoundingClientRect().top)].join(' ')),
      );
  const before = await places();
  await person(page, 'yuki-arai').first().hover();
  await team(page, 'mode=base&changed=1');
  await expect(person(page, 'kavya-rn').first()).not.toContainText('2 PRs', { timeout: 15_000 });
  const after = await places();
  for (const at of before) expect(after).toContain(at);
  await page.mouse.move(700, 20);
  await expect
    .poll(async () => (await order(page, '.map .nd.l')).join())
    .toBe((await order(page, '.map .nd.l')).toSorted().join());
});

test('a list scrolled stays where it is when a change comes in', async ({ page }) => {
  await open(page);
  const list = page.getByTestId('team-scroll');
  await list.hover();
  await page.mouse.wheel(0, 200);
  await expect.poll(() => list.evaluate((e) => e.scrollTop)).toBeGreaterThan(50);
  const row = person(page, 'oskar-lind');
  const [top, at] = [await list.evaluate((e) => e.scrollTop), (await row.boundingBox())!.y];
  await team(page, 'mode=base&changed=1');
  await expect(row).toContainText('2 to review', { timeout: 15_000 });
  expect(await list.evaluate((e) => e.scrollTop)).toBe(top);
  expect((await row.boundingBox())!.y).toBe(at);
});

for (const [mode, says] of [
  ['unread', /The reviews are being read/],
  ['partial', /The reviews of 4 of 20 pull requests are not read yet/],
  ['ci', /CI only: the forge does not tell of reviews/],
  ['none', /No open pull requests\. Nobody waits for anybody/],
  ['alone', /Only you so far/],
  ['base&history=1', /The last 90 days of .* are still being read/],
] as const)
  test(`what is not there is told: ${mode}`, async ({ page }) => {
    await team(page, 'mode=' + mode);
    for (const v of ['people', 'waits']) {
      await open(page, '/team?view=' + v);
      await expect(page.locator('main').getByText(says).first()).toBeVisible();
    }
  });

test('people that cannot be read do not take the page with them', async ({ page }) => {
  await page.route(/\/api\/v2\/people/, (r) =>
    r.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'the store does not answer' } } }),
  );
  await open(page);
  await expect(page.getByText('Who else is on the team could not be read.')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('.phd p')).toHaveText('20 open PRs · 5 long waits');
  await page.unroute(/\/api\/v2\/people/);
  await page.locator('.note').getByRole('button', { name: 'Try again' }).click();
  await expect(page.locator('.phd p')).toContainText('14 people');
});

test('a later read that fails leaves what was read, and says so', async ({ page }) => {
  await page.clock.install();
  await open(page);
  await page.route(/\/api\/v2\/pulls/, (r) => r.fulfill({ status: 503, json: {} }));
  await expect(async () => {
    await page.clock.fastForward(61_000);
    await expect(page.getByText('The pull requests are as last read.')).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  await expect(person(page, 'lagrunge')).toBeVisible();
});

test('offline the page stays as it was, and opens from what it kept', async ({ page }) => {
  await open(page);
  await expect(page.locator('.phd p')).toContainText('14 people');
  await page.waitForTimeout(500);
  await page.route(/\/api\/v2\//, (r) => r.abort());
  await view(page, 'Waits').click();
  await expect(page.locator('.map .nd').first()).toBeVisible();
  await page.reload();
  await expect(page.locator('.map .nd').first()).toBeVisible({ timeout: 20_000 });
});

test('Pull requests and Team share one list', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (r) => asked.push(new URL(r.url()).pathname));
  await page.goto('/pulls');
  await page.locator('.pulls .it').first().waitFor();
  await page.getByRole('link', { name: 'Team' }).click();
  await page.locator('.team .it').first().waitFor();
  expect(asked.filter((a) => a === '/api/v2/pulls')).toHaveLength(1);
  expect(asked.filter((a) => a === '/api/v2/people')).toHaveLength(1);
});

test('no motion for who asked for none', async ({ page }) => {
  const moving = () => page.locator('.team .view').evaluate((e) => getComputedStyle(e).animationName);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await open(page);
  expect(await moving()).toBe('rise');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await open(page);
  expect(await moving()).toBe('none');
});

for (const theme of ['graphite', 'espresso', 'porcelain', 'linen'])
  test(`the text is read in ${theme}`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
    await open(page);
    await person(page, 'lagrunge').locator('.xp').click();
    const check = async (all: string[]) => {
      for (const of of all)
        for (const el of (await page.locator('.team ' + of).all()).slice(0, 6))
          expect(await contrast(el), of).toBeGreaterThanOrEqual(4.5);
    };
    await check([
      '.age',
      '.age.long',
      '.vb',
      '.tk .l',
      '.wt .u',
      '.no',
      '.you',
      '.why',
      '.cols span',
      '.id',
      '.free .q',
    ]);
    await open(page, '/team?view=waits');
    await check(['.mv', '.nd .w', '.mh h2 span', '.own h2 span', '.age']);
    await team(page, 'mode=edge');
    await open(page);
    await check(['.age.long', '.age.over']);
    await open(page, '/team?view=waits');
    // a thread is no text: 3 to 1
    const thread = page.locator('.map path.long').first();
    await thread.evaluate((e) => ((e as SVGElement).style.color = getComputedStyle(e).stroke));
    expect(await contrast(thread)).toBeGreaterThanOrEqual(3);
  });

for (const [width, height] of [
  [1920, 1080],
  [1600, 1000],
  [1360, 800],
  [1180, 800],
  [1000, 700],
  [844, 390],
  [768, 1024],
  [390, 844],
  [360, 740],
  [320, 640],
] as const)
  test(`fits a window of ${width}, also with long names`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    // another team, not the one kept
    await page.addInitScript(() => sessionStorage.clear());
    for (const mode of ['edge', 'dense'])
      for (const v of ['people', 'waits']) {
        await team(page, 'mode=' + mode);
        await open(page, '/team?view=' + v);
        expect(await sideways(page), `${mode} ${v}`).toEqual([]);
        await person(page, mode === 'edge' ? 'maximiliane-von-hohenfels-oberstein-dev' : 'cato-ruud')
          .locator(v === 'people' ? '.xp' : 'xpath=.')
          .first()
          .click();
        await page.locator('.dt .ln').first().waitFor();
        expect(await sideways(page), `${mode} ${v}, one open`).toEqual([]);
      }
  });

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true });

  test('the threads are a list of who can move it and who waits for them', async ({ page }) => {
    await open(page, '/team?view=waits');
    await expect(page.locator('.map')).toHaveCount(0);
    const mine = page.locator('.wc').filter({ has: page.locator('> [data-person="oskar-lind"]') });
    await expect(mine.locator('li [data-person]')).toHaveCount(3);
    await expect(
      mine.getByRole('button', { name: /dagny waits for oskar-lind: review #5102, 6 days\.$/ }),
    ).toBeVisible();
    await mine.locator('> .nd').tap();
    const sheet = page.getByRole('dialog', { name: 'oskar-lind' });
    await expect(sheet.locator('.ln').first()).toBeVisible();
    await page.goBack();
    await expect(sheet).toHaveCount(0);
    await expect(page).toHaveURL('/team?view=waits');
  });

  test('a finger finds everything', async ({ page }) => {
    await team(page, 'mode=crowd');
    for (const v of ['people', 'waits']) {
      await open(page, '/team?view=' + v);
      if (v === 'people') await person(page, 'lagrunge').locator('.xp').tap();
      const small = await page.locator('.team :is(a, button, label)').evaluateAll((all) =>
        all
          .filter((e) => !e.matches('.lnk, .tks a')) // a taller place takes its tap
          .map((e) => ({ is: e.className, r: e.getBoundingClientRect() }))
          .filter(({ r }) => r.height > 0 && (r.height < 44 || r.width < 44))
          .map(({ is, r }) => `${is} ${r.width}×${r.height}`),
      );
      expect(small, v).toEqual([]);
    }
  });
});
