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

// The lists in the window of a phone and of a tablet: nothing wider than the
// window, nothing too small for a finger, and a run of a strip told before it
// is opened.
import { test, expect, type Page } from '@playwright/test';
import { PIPELINE_ROW, PULL_ROW } from '../src/components/rowSizes';

const SMALL = { width: 320, height: 640 };
const PHONE = { width: 390, height: 844 };
const PHONES = [SMALL, { width: 360, height: 780 }, PHONE];
const LISTS = {
  '/': '.act .pr',
  '/pulls': '.pulls .it',
  '/main': '.mn .hr',
  '/pipelines': '.pls .prow',
  '/team': '.team .it',
};

test.use({ viewport: PHONE, isMobile: true, hasTouch: true });

async function open(page: Page, at: keyof typeof LISTS) {
  await page.goto(at);
  await page.locator(LISTS[at]).first().waitFor();
}

const sideways = (page: Page) =>
  page.evaluate(() => {
    const wide = [...document.querySelectorAll('html, body, main, .cols2, .sc, .pls-body')];
    return wide.filter((e) => e.scrollWidth > e.clientWidth).map((e) => e.className || e.tagName);
  });

/** The buttons, fields and links in the window that a finger would miss. */
const small = (page: Page) =>
  page.evaluate(() =>
    [...document.querySelectorAll<HTMLElement>('main :is(button, a, input), .tabbar :is(a, button)')]
      // a field is as large as its frame, a bar of a strip is found by the tap
      .filter((e) => !e.closest('.find, .strip'))
      .flatMap((e) => {
        const { width, height, top, bottom } = e.getBoundingClientRect();
        if (!width || bottom < 0 || top > innerHeight) return [];
        const more = getComputedStyle(e, '::after').position === 'absolute' ? 24 : 0;
        return height + more < 43.5 || width + more < 43.5
          ? [`${e.className} ${e.textContent} ${width}x${height}`]
          : [];
      }),
  );

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

for (const size of PHONES)
  for (const at of Object.keys(LISTS) as (keyof typeof LISTS)[])
    test(`${at} fits a window of ${size.width}, also with long names`, async ({ page }) => {
      await page.setViewportSize(size);
      const long = 'nightly_regression_of_every_suite_with_sanitizers_and_debug_symbols';
      await page.route(/\/api\/v2\/(heads|pulls|pipelines)(\?|$)/, async (r) => {
        const response = await r.fetch();
        const json = await response.json();
        for (const x of json.items) {
          if ('kind' in x) x.name += long;
          else Object.assign(x, { title: long, source_branch: long });
        }
        await r.fulfill({ response, json });
      });
      await open(page, at);
      expect(await sideways(page)).toEqual([]);
      expect(await small(page)).toEqual([]);
      await expect(page.locator('aside.rail')).toHaveCount(0);
    });

const tip = (page: Page) => page.locator('.btm-tip');

/** A finger on the middle of a bar of the first strip, above the bar itself. */
async function tapBar(page: Page, i: number) {
  const strip = page.locator('.mn .strip').first();
  const at = await strip.evaluate((e, i) => {
    const bar = e.children[i]!.getBoundingClientRect();
    return bar.left + bar.width / 2 - e.getBoundingClientRect().left;
  }, i);
  await strip.tap({ position: { x: at, y: 2 } });
  return (await strip.locator('.sb').nth(i).getAttribute('aria-label'))!.split(' ')[0]!;
}

test('a tap on the runs of a branch tells of the one under the finger, and opens it from there', async ({ page }) => {
  await open(page, '/main');
  for (const i of [3, 21]) {
    const number = await tapBar(page, i);
    await expect(tip(page).locator('b')).toContainText(number + ' ');
    await expect(page.locator('.mn .strip').first().locator('.sb').nth(i)).toHaveClass(/told/);
  }
  await expect(page).toHaveURL('/main');
  const before = await page.locator('.mn .strip').first().locator('.sb').nth(20).getAttribute('aria-label');
  const number = before!.split(' ')[0]!;
  await tip(page).getByRole('button', { name: 'The run before' }).tap();
  await expect(tip(page).locator('b')).toContainText(number + ' ');
  await tip(page).getByRole('button', { name: 'Open' }).tap();
  await expect(page).toHaveURL(new RegExp(`/p/${number.slice(1)}$`));
  await page.goBack();
  await expect(page).toHaveURL('/main');
  await expect(page.getByRole('heading', { level: 1, name: 'Main' })).toBeVisible();
  await expect(tip(page)).toHaveCount(0);
});

test('the run told of is closed by Back, by Esc and by a tap beside it', async ({ page }) => {
  await open(page, '/');
  await page.getByRole('navigation', { name: 'Screens' }).getByRole('link', { name: 'Main' }).tap();
  await page.locator('.mn .hr').first().waitFor();
  const closed = async () => {
    await expect(tip(page)).toHaveCount(0);
    await expect(page).toHaveURL('/main');
    await expect.poll(() => page.evaluate(() => !!history.state.sheet)).toBe(false);
  };
  await tapBar(page, 4);
  await expect(tip(page)).toBeVisible();
  await page.goBack();
  await closed();
  await tapBar(page, 4);
  await expect(tip(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await closed();
  await tapBar(page, 4);
  await expect(tip(page)).toBeVisible();
  await page.getByRole('heading', { level: 1 }).tap();
  await closed();
  // the tap beside it is a tap on what is there as well
  await tapBar(page, 4);
  await expect(tip(page)).toBeVisible();
  await page.getByRole('navigation', { name: 'Screens' }).getByRole('link', { name: 'Pipelines' }).tap();
  await expect(page).toHaveURL('/pipelines');
  await expect(tip(page)).toHaveCount(0);
  await page.goBack();
  await closed();
});

test('widened and narrow again, the window tells of no run', async ({ page }) => {
  await open(page, '/main');
  await tapBar(page, 4);
  await expect(tip(page)).toBeVisible();
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(tip(page)).toHaveCount(0);
  await expect(page.locator('aside.rail')).toBeVisible();
  await page.setViewportSize(PHONE);
  await expect(page.locator('.tabbar')).toBeVisible();
  await expect(tip(page)).toHaveCount(0);
  await expect.poll(() => page.evaluate(() => !!history.state.sheet)).toBe(false);
});

test('without the code that tells of a run, a tap opens it', async ({ page }) => {
  await page.route(/RunTip.*\.js/, (r) => r.abort());
  await open(page, '/main');
  const number = await tapBar(page, 5);
  await expect(page).toHaveURL(new RegExp(`/p/${number.slice(1)}$`));
});

test('a strip of Actions is high enough for a finger', async ({ page }) => {
  await open(page, '/');
  const strips = await page
    .locator('.act .strip')
    .evaluateAll((all) => all.map((e) => e.getBoundingClientRect().height));
  expect(strips.length).toBeGreaterThan(0);
  for (const height of strips) expect(height).toBeGreaterThanOrEqual(44);
});

for (const [address, tabs] of [
  ['/pulls?state=passed', '.pulls .tabs-l'],
  ['/pipelines?scope=crons', '.pls .fb-seg'],
] as const)
  test(`the tab chosen by ${address} is in view`, async ({ page }) => {
    await page.goto(address);
    const at = page.locator(tabs);
    await at.waitFor();
    await expect
      .poll(() =>
        at.evaluate((e) => {
          const on = e.querySelector('[aria-pressed="true"], [aria-selected="true"], [aria-checked="true"], .on')!;
          const [a, b] = [e.getBoundingClientRect(), on.getBoundingClientRect()];
          return b.left >= a.left - 1 && b.right <= a.right + 1;
        }),
      )
      .toBe(true);
  });

for (const at of Object.keys(LISTS) as (keyof typeof LISTS)[])
  test(`${at} scrolled to its end is not covered by the bar`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 500 });
    await open(page, at);
    // rows are measured as they come: the end moves till the last one is there;
    // under the rows of Actions there is more, its last part counts
    const gap = () =>
      page.evaluate(
        (row) => {
          for (const e of document.querySelectorAll('main, main *'))
            if (e.scrollHeight > e.clientHeight) e.scrollTop = 1e6;
          const last = [...document.querySelectorAll(row)].at(-1)!.getBoundingClientRect();
          const bar = document.querySelector('.tabbar')!.getBoundingClientRect();
          return last.bottom <= bar.top && last.bottom > 0 && bar.bottom <= innerHeight;
        },
        at === '/' ? '.act-cols > *' : LISTS[at],
      );
    await expect.poll(gap).toBe(true);
    await page.waitForTimeout(300);
    expect(await gap()).toBe(true);
  });

test('the styles of a phone held back: the title and a skeleton, then the list', async ({ page }) => {
  const held: (() => void)[] = [];
  await page.route(/assets\/(Actions|Pulls|Pipelines|Main|Team)Phone.*\.css/, async (r) => {
    await new Promise<void>((go) => held.push(go));
    await r.continue();
  });
  for (const [at, title] of [
    ['/pipelines', 'Pipelines'],
    ['/pulls', 'Pull requests'],
    ['/main', 'Main'],
    ['/', 'Actions'],
    ['/team', 'Team'],
  ] as const) {
    await page.goto(at, { waitUntil: 'commit' });
    await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible({ timeout: 3000 });
    await expect(page.locator('main .sk').first()).toBeVisible();
    // the rows would be those of a wide window
    await expect(
      page
        .locator(LISTS[at])
        .filter({ hasNot: page.locator('.sk') })
        .filter({ hasText: /\w/ }),
    ).toHaveCount(0);
    await expect.poll(() => held.length).toBeGreaterThan(0);
    held.splice(0).forEach((go) => go());
    await expect(page.locator(LISTS[at]).filter({ hasText: /\w/ }).first()).toBeVisible();
  }
});

for (const size of [SMALL, PHONE])
  test(`text twice as large in a window of ${size.width}: nothing sideways, nothing over another`, async ({ page }) => {
    await page.setViewportSize(size);
    for (const at of Object.keys(LISTS) as (keyof typeof LISTS)[]) {
      await open(page, at);
      await larger(page);
      expect(await sideways(page), at).toEqual([]);
      expect(await over(page, LISTS[at]), at).toEqual([]);
    }
  });

/** Text of 200 %: as a phone does it, the sizes and the lines, not the boxes. */
async function larger(page: Page) {
  await page.evaluate(() => {
    const all = [...document.querySelectorAll<HTMLElement>('body *')].filter((e) => !(e instanceof SVGElement));
    const sizes = all.map((e) => [getComputedStyle(e).fontSize, getComputedStyle(e).lineHeight].map(parseFloat));
    all.forEach((e, i) => {
      e.style.fontSize = sizes[i]![0]! * 2 + 'px';
      if (sizes[i]![1]) e.style.lineHeight = sizes[i]![1]! * 2 + 'px';
    });
  });
  await page.waitForTimeout(200);
}

/** The parts of a row drawn over one another, by their texts. */
const over = (page: Page, row: string) =>
  page.evaluate((row) => {
    const found: string[] = [];
    for (const r of [...document.querySelectorAll(row)].slice(0, 6)) {
      const texts: [string, DOMRect][] = [];
      const walk = document.createTreeWalker(r, NodeFilter.SHOW_TEXT);
      while (walk.nextNode()) {
        // a word for those who listen, not drawn
        if (walk.currentNode.parentElement!.matches('.pw')) continue;
        const range = document.createRange();
        range.selectNodeContents(walk.currentNode);
        for (const q of range.getClientRects()) {
          let [l, t, right, b] = [q.left, q.top, q.right, q.bottom];
          // what a box around it cuts off is not seen
          for (let e = walk.currentNode.parentElement!; e !== r; e = e.parentElement!) {
            if (getComputedStyle(e).overflow === 'visible') continue;
            const box = e.getBoundingClientRect();
            [l, t] = [Math.max(l, box.left), Math.max(t, box.top)];
            [right, b] = [Math.min(right, box.right), Math.min(b, box.bottom)];
          }
          if (right - l > 1 && b - t > q.height / 2)
            texts.push([walk.currentNode.nodeValue!, new DOMRect(l, t, right - l, b - t)]);
        }
      }
      texts.forEach(([a, p], i) => {
        for (const [b, q] of texts.slice(i + 1)) {
          const x = Math.min(p.right, q.right) - Math.max(p.left, q.left);
          const y = Math.min(p.bottom, q.bottom) - Math.max(p.top, q.top);
          if (a !== b && x > 3 && y > Math.min(p.height, q.height) / 2) found.push(`${a} / ${b}`);
        }
      });
    }
    return found;
  }, row);

const mean = (all: number[]) => all.reduce((a, b) => a + b, 0) / all.length;
/** Within an eighth: the scroll bar does not jump. */
const about = (drawn: number, told: number, what: string) =>
  expect(Math.abs(drawn - told) / told, `${what}: ${drawn} drawn, ${told} told`).toBeLessThan(0.125);

for (const [layout, size] of [
  ['phone', PHONE],
  ['tablet', { width: 768, height: 1024 }],
  ['wide', { width: 1440, height: 900 }],
] as const)
  test(`the rows are about as high as told before they are drawn: ${layout}`, async ({ page }) => {
    await page.setViewportSize(size);
    await open(page, '/pipelines');
    const plain: number[] = [];
    const failed: number[] = [];
    for (let i = 0; i < 4; i++) {
      for (const [cause, height] of await page
        .locator('.pls .vr:has(.prow)')
        .evaluateAll((all) => all.map((e) => [!!e.querySelector('.cz'), (e as HTMLElement).offsetHeight] as const)))
        (cause ? failed : plain).push(height);
      await page.locator('.pls-body').evaluate((e) => e.scrollBy(0, 700));
      await page.waitForTimeout(100);
    }
    const { row, more } = PIPELINE_ROW[layout];
    about(mean(plain), row, 'a pipeline');
    about(mean(failed), row + more, 'a pipeline with a cause');

    await open(page, '/pulls');
    const heights = () =>
      page.locator('.pulls .vr').evaluateAll((all) => all.map((e) => (e as HTMLElement).offsetHeight));
    const pulls = await heights();
    about(mean(pulls), PULL_ROW[layout].row, 'a pull request');
    about(
      await page.locator('.pulls .thd').evaluate((e) => (e as HTMLElement).offsetHeight),
      PULL_ROW[layout].head,
      'the head',
    );
    await page.locator('.pulls .it .xp').first().click();
    await expect.poll(async () => (await heights())[0]! - pulls[0]!).toBeGreaterThan(PULL_ROW[layout].details * 0.7);
  });

test.describe('a tablet', () => {
  test.use({ viewport: { width: 768, height: 1024 } });

  test('has the rail of icons, and every list fits', async ({ page }) => {
    for (const at of Object.keys(LISTS) as (keyof typeof LISTS)[]) {
      await open(page, at);
      expect(await sideways(page)).toEqual([]);
      expect(await small(page)).toEqual([]);
    }
    await expect(page.locator('.tabbar')).toHaveCount(0);
    expect((await page.locator('aside.rail').boundingBox())!.width).toBe(56);
  });

  test('tells a pull request from its row, also where it is narrowest', async ({ page }) => {
    await page.setViewportSize({ width: 700, height: 900 });
    await open(page, '/pulls');
    const cut = await page
      .locator('.pulls .it .tt')
      .evaluateAll((all) => all.filter((e) => e.scrollWidth > e.clientWidth && e.clientWidth < 200).length);
    expect(cut).toBe(0);
  });
});

for (const size of [...PHONES, { width: 520, height: 844 }])
  test(`Flakes: nothing is cut at the edge of a card in a window of ${size.width}`, async ({ page }) => {
    await page.setViewportSize(size);
    await page.goto('/flakes');
    await page.locator('.fk .rk button.r').first().waitFor();
    const cut = await page.evaluate(() =>
      [...document.querySelectorAll('.fk .card :is(.rate *, .num, text)')]
        .filter((e) => e.getClientRects().length)
        .filter((e) => e.getBoundingClientRect().right > e.closest('.card')!.getBoundingClientRect().right - 8)
        .map((e) => e.textContent),
    );
    expect(cut).toEqual([]);
  });

test('the glass of a search is beside its words, in Crons too', async ({ page }) => {
  await page.goto('/r/mariadb-corporation/mariadb-columnstore-engine/settings/crons');
  const find = page.locator('.crons .find');
  const [glass, words] = [await find.locator('svg').boundingBox(), await find.locator('input').boundingBox()];
  expect(words!.x).toBeGreaterThan(glass!.x + glass!.width);
});
