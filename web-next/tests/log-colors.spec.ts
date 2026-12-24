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

// cSpell:ignore CIEDE CIELAB rrggbb bsel
// The colors of a tool in the log: each of the 16 is read on every ground a line
// has, in every theme, and the first eight are told apart.
import { test, expect, type Locator } from '@playwright/test';
import { contrast } from './contrast.ts';

/** rocky9-arm64 › mtr: columnstore/bugfixes of #4518, and the line of its cause */
const STEP = 9118000 + 36 + 12;
const CAUSE = 4_196_452;
const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'];
const LOOKS = [
  ...Array.from({ length: 16 }, (_, i) => `c${i + 1} b0`),
  ...Array.from({ length: 8 }, (_, i) => `c2 b${i + 1}`),
  'c0 b0 di',
  'f',
  'p',
];

/** The difference of two colors as CIEDE2000 has it, 0 for the same. */
function difference(a: Lab, b: Lab): number {
  const rad = Math.PI / 180;
  const mean = (Math.hypot(a[1], a[2]) + Math.hypot(b[1], b[2])) / 2;
  const g = 1.5 - 0.5 * Math.sqrt(mean ** 7 / (mean ** 7 + 25 ** 7));
  const polar = ([l, x, y]: Lab) => [l, Math.hypot(x * g, y), (Math.atan2(y, x * g) / rad + 360) % 360] as const;
  const [l1, c1, h1] = polar(a);
  const [l2, c2, h2] = polar(b);
  const turn = ((h2 - h1 + 540) % 360) - 180;
  const [l, c, h] = [(l1 + l2) / 2, (c1 + c2) / 2, (h1 + turn / 2 + 360) % 360];
  const t =
    1 -
    0.17 * Math.cos((h - 30) * rad) +
    0.24 * Math.cos(2 * h * rad) +
    0.32 * Math.cos((3 * h + 6) * rad) -
    0.2 * Math.cos((4 * h - 63) * rad);
  const dl = (l2 - l1) / (1 + (0.015 * (l - 50) ** 2) / Math.sqrt(20 + (l - 50) ** 2));
  const dc = (c2 - c1) / (1 + 0.045 * c);
  const dh = (2 * Math.sqrt(c1 * c2) * Math.sin((turn / 2) * rad)) / (1 + 0.015 * c * t);
  const bend = -2 * Math.sqrt(c ** 7 / (c ** 7 + 25 ** 7)) * Math.sin(60 * Math.exp(-(((h - 275) / 25) ** 2)) * rad);
  return Math.sqrt(dl ** 2 + dc ** 2 + dh ** 2 + bend * dc * dh);
}
type Lab = [number, number, number];

/** #rrggbb in CIELAB */
function lab(hex: string): Lab {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as Lab;
  const f = (v: number) => (v > 0.008856 ? Math.cbrt(v) : 7.787 * v + 16 / 116);
  const x = f((0.4124564 * r + 0.3575761 * g + 0.1804375 * b) / 0.95047);
  const y = f(0.2126729 * r + 0.7151522 * g + 0.072175 * b);
  const z = f((0.0193339 * r + 0.119192 * g + 0.9503041 * b) / 1.08883);
  return [116 * y - 16, 500 * (x - y), 200 * (y - z)];
}

test('the difference is that of the pairs published with CIEDE2000', () => {
  expect(difference([50, 2.6772, -79.7751], [50, 0, -82.7485])).toBeCloseTo(2.0425, 3);
  expect(difference([50, 2.5, 0], [73, 25, -18])).toBeCloseTo(27.1492, 3);
  expect(difference([60.2574, -34.0099, 36.2677], [60.4626, -34.1751, 39.4387])).toBeCloseTo(1.2644, 3);
});

/** Every look read on a line whose text is of. */
async function read(of: Locator, where: string) {
  await of.evaluate((x, looks) => {
    x.replaceChildren(
      ...looks.map((className) => Object.assign(document.createElement('span'), { className, textContent: 'x' })),
    );
  }, LOOKS);
  for (const [i, look] of LOOKS.entries())
    expect.soft(await contrast(of.locator('> span').nth(i)), `${where}, ${look}`).toBeGreaterThanOrEqual(4.5);
}

for (const width of [1440, 390])
  test(`every color is read on a line, a selected one and the cause, ${width} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`/r/mariadb-corporation/mariadb-columnstore-engine/p/4518?step=${STEP}&L=${CAUSE - 2}`);
    const of = (n: number) => page.locator(`.ln[data-n="${n}"]`);
    await expect(of(CAUSE)).toHaveClass(/\bhit\b/);
    await expect(of(CAUSE - 2)).toHaveClass(/\bsel\b/);
    await expect(of(CAUSE - 4).locator('.p')).toBeVisible();
    for (const theme of THEMES) {
      await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
      for (const n of [CAUSE - 4, CAUSE - 2, CAUSE]) await read(of(n).locator('.x'), `${theme}, line ${n - CAUSE}`);
      const colors = await page
        .locator('.ppl')
        .first()
        .evaluate((el) => {
          const css = getComputedStyle(el);
          return Array.from({ length: 8 }, (_, i) => css.getPropertyValue(`--c${i + 1}`).trim());
        });
      expect(new Set(colors).size).toBe(8);
      for (const [i, a] of colors.entries())
        for (const [j, b] of colors.slice(0, i).entries())
          expect.soft(difference(lab(a), lab(b)), `${theme}: c${j + 1} and c${i + 1}`).toBeGreaterThanOrEqual(15);
    }
  });

for (const width of [1440, 390])
  test(`and in the output of a test, ${width} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`/r/mariadb-corporation/mariadb-columnstore-engine/p/4518?step=${STEP}`);
    await page.getByRole('tab', { name: /Tests/ }).click();
    await page.locator('.tt-row .tt-head').first().click();
    const at = page.locator('.tt-line.at');
    await expect(at).toHaveCount(1);
    // the words of a result and the lines of a diff look as in the log
    const color = (of: Locator) => of.evaluate((e) => getComputedStyle(e).color);
    const lines = page.locator('.tt-lines');
    await expect(lines.locator('.c7')).toHaveText('@@ -14,3 +14,3 @@');
    expect(await color(lines.locator('.f').first())).toBe(await color(lines.locator('.c2').first()));
    for (const theme of THEMES) {
      await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
      await read(at.locator('.tx'), `${theme}, the line of the test`);
      await read(page.locator('.tt-line:not(.at) .tx').first(), `${theme}, another`);
    }
  });
