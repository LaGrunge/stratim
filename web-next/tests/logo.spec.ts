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

// The logo that flaps its wings when it is pressed: three times, from the logo
// at rest and back to it with nothing to be seen of the change, and at no cost
// to a page where nobody presses it. The build is the production one.
import { test, expect, type Page } from '@playwright/test';

/**
 * The most a channel of a pixel (0 to 255) may differ between the logo and the bird
 * at rest. They are the same shapes in the same place, but the largest one is cut in
 * two, and a browser rounds the edges of the halves in another way.
 */
const SAME = 20;
const FLIGHT_MS = 3000;

const logo = (page: Page) => page.getByRole('button', { name: 'Flap the wings of the Stratim bird' });
const flap = (page: Page) => page.getByTestId('flap').locator('svg');

/** What is asked for of the bird that flies. */
function asked(page: Page) {
  const urls: string[] = [];
  page.on('request', (r) => {
    if (/\/flap-[\w-]+\.js$/.test(r.url())) urls.push(r.url());
  });
  return urls;
}

/** Holds the bird at a time of its flight. */
const holdAt = (page: Page, ms: number) =>
  flap(page).evaluate((el, at) => {
    for (const a of el.getAnimations({ subtree: true })) {
      a.pause();
      a.currentTime = at;
    }
  }, ms);

const land = (page: Page) =>
  flap(page).evaluate((el) => {
    for (const a of el.getAnimations({ subtree: true })) a.finish();
  });

const wings = (page: Page) =>
  page.evaluate(() =>
    ['.flap', '.wing-l', '.wing-r'].map(
      (s) => getComputedStyle(document.querySelector(`[data-testid=flap] ${s}`)!).transform,
    ),
  );

/** The logo and what is about it: its name, the live state, the button under it. */
async function shot(page: Page) {
  const box = (await logo(page).boundingBox())!;
  const clip = { x: Math.max(0, box.x - 8), y: Math.max(0, box.y - 8), width: box.width + 16, height: box.height + 16 };
  return (await page.screenshot({ clip })).toString('base64');
}

/** The pixels that differ, and the most a channel does. */
const difference = (page: Page, a: string, b: string) =>
  page.evaluate(
    async ([a, b]) => {
      const read = async (png: string) => {
        const img = new Image();
        img.src = 'data:image/png;base64,' + png;
        await img.decode();
        const canvas = Object.assign(document.createElement('canvas'), { width: img.width, height: img.height });
        const c = canvas.getContext('2d')!;
        c.drawImage(img, 0, 0);
        return c.getImageData(0, 0, img.width, img.height).data;
      };
      const [x, y] = [await read(a!), await read(b!)];
      if (x.length !== y.length) throw new Error('another size');
      let [pixels, most] = [0, 0];
      for (let i = 0; i < x.length; i += 4) {
        const d = Math.max(...[0, 1, 2].map((c) => Math.abs(x[i + c]! - y[i + c]!)));
        if (d) pixels++;
        most = Math.max(most, d);
      }
      return { pixels, most };
    },
    [a, b],
  );

const places = (page: Page) =>
  page.evaluate(() =>
    ['.logo', '.logo img', '.brand', '.live', '.cmd', '.rail nav'].map((s) =>
      JSON.stringify(document.querySelector(s)!.getBoundingClientRect()),
    ),
  );

/** Still: the light of the live state is not of the logo. */
async function open(page: Page, theme = 'graphite', narrow = false) {
  await page.addInitScript(
    ([t, n]) => {
      localStorage.setItem('stratim.theme', t as string);
      localStorage.setItem('stratim.rail', n ? 'narrow' : 'wide');
    },
    [theme, narrow] as const,
  );
  await page.goto('/pipelines');
  await page.getByTestId('pipeline-4518').waitFor();
  await expect(page.getByTestId('live')).toHaveClass('live live');
}

test('the bird is read when the logo is pointed at, not with the page', async ({ page }) => {
  const urls = asked(page);
  await open(page);
  await page.waitForTimeout(1000);
  expect(urls).toEqual([]);
  await logo(page).hover();
  await expect.poll(() => urls.length).toBe(1);
  await expect(flap(page)).toHaveCount(0);
});

test('pressed, it flaps three times and is the logo again; pressed meanwhile, it flies on', async ({ page }) => {
  await open(page);
  // each turn of the wing, by the frame
  await page.evaluate(() => {
    const seen = ((window as unknown as { seen: { t: number; m: string }[] }).seen = []) as { t: number; m: string }[];
    const look = (t: number) => {
      const wing = document.querySelector('[data-testid=flap] .wing-l');
      if (wing) seen.push({ t, m: getComputedStyle(wing).transform });
      requestAnimationFrame(look);
    };
    requestAnimationFrame(look);
  });
  await logo(page).click();
  await expect(flap(page)).toBeVisible();
  await page.waitForTimeout(700);
  await logo(page).click();
  await logo(page).click();
  await expect(flap(page)).toHaveCount(0);
  await expect(page.getByTestId('logo')).toBeVisible();

  const seen = await page.evaluate(() =>
    (window as unknown as { seen: { t: number; m: string }[] }).seen.map(({ t, m }) => {
      const { a, b } = new DOMMatrix(m === 'none' ? undefined : m);
      return { t, deg: (Math.atan2(b, a) * 180) / Math.PI };
    }),
  );
  // one flight, not a longer one
  const took = seen.at(-1)!.t - seen[0]!.t;
  expect(took).toBeGreaterThan(FLIGHT_MS - 400);
  expect(took).toBeLessThan(FLIGHT_MS + 400);
  // from rest to rest
  expect(Math.abs(seen[0]!.deg)).toBeLessThan(1);
  expect(Math.abs(seen.at(-1)!.deg)).toBeLessThan(1);
  // three times down
  const downs = seen.filter((s, i) => i > 0 && seen[i - 1]!.deg > -10 && s.deg <= -10);
  expect(downs).toHaveLength(3);
  // never faster than the wing goes: 28° in 450 ms, twice as fast in the middle
  for (let i = 1; i < seen.length; i++)
    expect(Math.abs(seen[i]!.deg - seen[i - 1]!.deg)).toBeLessThan(0.13 * (seen[i]!.t - seen[i - 1]!.t + 17) + 0.5);

  // and once more
  await logo(page).click();
  await expect(flap(page)).toBeVisible();
  const before = await wings(page);
  await expect.poll(() => wings(page)).not.toEqual(before);
  await land(page);
  await expect(flap(page)).toHaveCount(0);
});

test('by the keys, with the focus to be seen', async ({ page }) => {
  await open(page);
  await page.keyboard.press('Tab');
  // Safari goes over the buttons by Tab when it is told to
  await logo(page).focus();
  await expect(logo(page)).toHaveCSS('outline-style', 'solid');
  await page.keyboard.press('Enter');
  await expect(flap(page)).toBeVisible();
  await land(page);
  await expect(flap(page)).toHaveCount(0);
  await expect(logo(page)).toBeFocused();
  await page.keyboard.press('Space');
  await expect(flap(page)).toBeVisible();
});

test('no motion when less of it is asked for, and nothing is read', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const urls = asked(page);
  await open(page);
  await logo(page).hover();
  await logo(page).click();
  await page.waitForTimeout(500);
  expect(urls).toEqual([]);
  await expect(flap(page)).toHaveCount(0);
  await expect(page.getByTestId('logo')).toBeVisible();
});

test('a bird that does not come leaves the logo as it is', async ({ page }) => {
  await page.route('**/flap-*.js', (route) => route.abort());
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await open(page);
  await logo(page).click();
  // it is asked for again after 0.5 and 2 s
  await page.waitForTimeout(4000);
  await expect(flap(page)).toHaveCount(0);
  await expect(page.getByTestId('logo')).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
  expect(errors).toEqual([]);
});

for (const dpr of [1, 2])
  test.describe(`at ${dpr} dots a pixel`, () => {
    test.use({ deviceScaleFactor: dpr });
    for (const theme of ['graphite', 'espresso', 'porcelain', 'linen'])
      for (const narrow of [false, true])
        test(`nobody sees it change: ${theme}, ${narrow ? 'narrow' : 'wide'} rail`, async ({ page }, info) => {
          await open(page, theme, narrow);
          await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
          // read before, so that the pointer rests at the same place in every picture
          await logo(page).hover();
          const where = await places(page);
          const rest = await shot(page);

          await logo(page).click();
          await flap(page).waitFor();
          for (const [name, ms] of [
            ['first', 0],
            ['last', FLIGHT_MS - 0.01],
          ] as const) {
            await holdAt(page, ms);
            const d = await difference(page, rest, await shot(page));
            const at = `${info.project.name} ${dpr}x ${theme} ${narrow ? 'narrow' : 'wide'} ${name}`;
            console.log(`  ${at}: ${d.pixels} px, ${d.most}`);
            expect(d.most).toBeLessThanOrEqual(SAME);
          }
          // nothing moves beside it, and its wings are not cut off
          await holdAt(page, 690);
          expect(await places(page)).toEqual(where);
          expect((await difference(page, rest, await shot(page))).most).toBeGreaterThan(100);

          await land(page);
          await expect(flap(page)).toHaveCount(0);
          expect(await places(page)).toEqual(where);
          // Chromium draws its own still logo a little otherwise when it draws it again
          expect((await difference(page, rest, await shot(page))).most).toBeLessThanOrEqual(SAME);
        });
  });

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 740 }, hasTouch: true, isMobile: true, deviceScaleFactor: 2 });

  test('the logo of the menu does the same; the menu opens at Close, as before', async ({ page }) => {
    await page.goto('/pulls');
    await page.locator('.tabbar').getByRole('button').tap();
    const menu = page.getByRole('dialog', { name: 'Menu' });
    await expect(menu.getByRole('button', { name: 'Close' })).toBeFocused();
    await logo(page).tap();
    await expect(flap(page)).toBeVisible();
    await holdAt(page, 690);
    // no wing makes the menu wider or longer
    expect(await menu.evaluate((e) => e.scrollWidth - e.clientWidth)).toBe(0);
    await land(page);
    await expect(flap(page)).toHaveCount(0);
    await expect(menu).toBeVisible();
  });
});
