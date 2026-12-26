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

// U2b, the owner's remarks, against the fixture server: the narrow rail, the
// theme menu inside the window, a passing pipeline without empty blocks, the
// tree without a root, the compact header of an open step, the running
// glyph's beat, the compact first cause, the logo, the icon and the pictures
// of people. The build is the production one: the CSS checked is minified.
import { test, expect, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const P4518 = REPO + '/p/4518';
const P4519 = REPO + '/p/4519';
/** #4502 passed: every step green */
const P4502 = REPO + '/p/4502';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

/** The box of an element is inside the window. */
async function insideWindow(page: Page, sel: string) {
  const box = (await page.locator(sel).boundingBox())!;
  const vp = page.viewportSize()!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(vp.width);
  expect(box.y + box.height).toBeLessThanOrEqual(vp.height);
}

test.describe('the rail', () => {
  test('narrows to 56 px and stays narrow after a reload; Jump to and the keys still work', async ({ page }) => {
    await page.goto('/pipelines');
    const rail = page.locator('aside.rail');
    expect((await rail.boundingBox())!.width).toBe(220);
    await expect(page.getByTestId('logo')).toHaveJSProperty('width', 48);

    await page.getByTestId('rail-toggle').click();
    await expect.poll(async () => (await rail.boundingBox())!.width).toBe(56);
    await expect(page.getByRole('link', { name: 'Pipelines' })).toHaveAttribute('title', 'Pipelines');
    await expect(page.locator('.rail nav .lbl').first()).toBeHidden();
    expect((await page.getByTestId('logo').boundingBox())!.width).toBeLessThanOrEqual(40);

    await page.reload();
    await expect.poll(async () => (await rail.boundingBox())!.width).toBe(56);
    // Jump to by its button and by its key
    await page.getByTestId('jump').click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toBeHidden();
    await page.keyboard.press('Control+k');
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');
    // the list's keys
    await page.getByTestId('pipeline-4518').waitFor();
    await page.keyboard.press('j');
    await expect(page.locator('.prow.sel')).toHaveCount(1);

    await page.getByTestId('rail-toggle').click();
    await expect.poll(async () => (await rail.boundingBox())!.width).toBe(220);
  });

  for (const [w, h, narrow] of [
    [1920, 1080, false],
    [1280, 720, false],
    [1280, 720, true],
  ] as const)
    test(`the theme menu is inside the window at ${w}×${h}${narrow ? ', rail narrowed' : ''}`, async ({ page }) => {
      await page.setViewportSize({ width: w, height: h });
      await page.goto('/pipelines');
      if (narrow) await page.getByTestId('rail-toggle').click();
      await page.getByRole('button', { name: 'Theme' }).click();
      const menu = page.getByRole('menu', { name: 'Theme' });
      await expect(menu).toBeVisible();
      await insideWindow(page, '.pop[aria-label="Theme"]');
      await menu.getByRole('menuitemradio', { name: 'Porcelain' }).click();
      await expect(page.locator('html')).toHaveAttribute('data-theme', 'porcelain');
    });
});

test.describe('the pipeline page', () => {
  test('a passing pipeline says nothing of failures; its tree has no root and nothing needs attention', async ({
    page,
  }) => {
    await page.goto(P4502);
    await page.getByTestId('pipeline-header').waitFor();
    await expect(page.getByTestId('first-cause')).toHaveCount(0);
    await expect(page.getByText(/No step (has )?failed/)).toHaveCount(0);
    // no empty column: the workflows take the wide one
    await expect(page.locator('.colL .sec.wf')).toBeVisible();
    // open a step: the tree
    const id = (await (await page.request.get('/api/v2/pipelines/9102')).json()).workflows[0].steps[0].id;
    await page.goto(`${P4502}?step=${id}`);
    await page.locator('.tsc .tn.wfn').first().waitFor();
    await expect(page.getByTestId('needs-attention')).toHaveCount(0);
    await expect(page.locator('.tn.root')).toHaveCount(0);
    await expect(page.getByText(/Pipeline #4502/)).toHaveCount(0);
  });

  test('a pipeline that failed before any step ran says why', async ({ page }) => {
    await page.goto(REPO + '/p/3999');
    const why = page.getByTestId('pipeline-errors');
    await expect(why).toContainText('Did not run');
    await expect(why).toContainText('secret "aws_access_key_id" is not allowed');
    await expect(page.getByTestId('failed-without-step')).toHaveCount(0);
  });

  test('the header is full on the overview and one line with a step open', async ({ page }) => {
    await page.goto(P4518);
    const header = page.getByTestId('pipeline-header');
    await page.getByTestId('first-cause').waitFor();
    await expect(header).not.toHaveClass(/compact/);
    await expect(header.locator('.crumbs')).toBeVisible();
    await expect(page.getByTestId('step-bar').locator('.chips')).toBeVisible();
    const full = (await header.boundingBox())!.height;

    await page.getByTestId('open-log-at-cause').click();
    await expect(header).toHaveClass(/compact/);
    await expect(header.locator('.crumbs')).toHaveCount(0);
    await expect(header.locator('.meta')).toHaveCount(0);
    await expect(page.getByTestId('compact-meta')).toContainText('#4518');
    await expect(page.getByTestId('step-bar').locator('.chips')).toHaveCount(0);
    const compact = (await header.boundingBox())!.height;
    expect(compact).toBeLessThanOrEqual(56);
    expect(compact).toBeLessThan(full / 1.5);
    // Needs attention is there while something failed
    await expect(page.getByTestId('needs-attention')).toBeVisible();
  });

  test('the first cause: more lines of the log, the heading one line of the text size', async ({ page }) => {
    await page.goto(P4518);
    const card = page.getByTestId('first-cause');
    await card.waitFor();
    // the lines around the cause come from the log, more than the 12 of an excerpt at most
    await expect.poll(async () => card.getByTestId('cause-lines').locator('> div').count()).toBeGreaterThanOrEqual(14);
    await expect(card.locator('.hit')).toContainText('4196452');
    const box = (await card.boundingBox())!;
    // the card of U2 was 471 px high for 10 lines; the cores of the crash are besides, with a margin of 10
    const cores = (await card.getByTestId('crash-files').boundingBox())!;
    expect(box.height - cores.height - 10).toBeLessThanOrEqual(471);
    const h2 = card.locator('.ch');
    expect((await h2.boundingBox())!.height).toBeLessThanOrEqual(24);
    expect(await h2.evaluate((e) => getComputedStyle(e).fontSize)).toBe('15px');
  });
});

test.describe('the running glyph', () => {
  /** Found and read at once: a step that ends in between takes its glyph away, and one taken away has no style. */
  const beats = (page: Page) =>
    page.evaluate(() =>
      [...document.querySelectorAll('.g-run .beat')].map((e) => {
        const cs = getComputedStyle(e);
        const a = e.getAnimations()[0];
        const t = a?.effect?.getComputedTiming();
        return {
          name: cs.animationName,
          duration: cs.animationDuration,
          period: t && typeof t.duration === 'number' ? t.duration : null,
          phase: t && typeof t.progress === 'number' ? t.progress * 2400 : null,
        };
      }),
    );

  test('beats slowly, all on one beat, with no long task', async ({ page }) => {
    await page.goto(P4519);
    await page.locator('.g-run .beat').first().waitFor();
    // long tasks while it beats
    await page.evaluate(() => {
      const w = window as unknown as { longTasks: number[] };
      w.longTasks = [];
      new PerformanceObserver((l) => l.getEntries().forEach((e) => w.longTasks.push(e.duration))).observe({
        type: 'longtask',
      });
    });
    await page.waitForTimeout(3000);
    const all = await beats(page);
    expect(all.length).toBeGreaterThan(1);
    for (const b of all) {
      expect(b.name).toBe('beat');
      expect(b.period).toBe(2400);
      // BEAT_MS of glyphs.tsx, the one place the period is set
      expect(b.duration).toBe('2.4s');
    }
    const phases = all.map((b) => b.phase!).filter((p) => p !== null);
    const spread = (xs: number[]) => {
      // on a circle of 2400 ms: the smallest arc that holds them all
      const s = [...xs].sort((a, b) => a - b);
      let gap = s[0]! + 2400 - s[s.length - 1]!;
      for (let i = 1; i < s.length; i++) gap = Math.max(gap, s[i]! - s[i - 1]!);
      return 2400 - gap;
    };
    expect(spread(phases)).toBeLessThan(100);
    const long = await page.evaluate(() => (window as unknown as { longTasks: number[] }).longTasks);
    expect(long.filter((d) => d > 50)).toEqual([]);
  });

  test('is still under reduced motion', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto(P4519);
    await page.locator('.g-run .beat').first().waitFor();
    for (const b of await beats(page)) expect(b.name).toBe('none');
  });
});

test.describe('the icon and the pictures of people', () => {
  test('the page has the icon of the bone logo', async ({ page }) => {
    await page.goto('/pipelines');
    const href = await page.locator('link[rel="icon"][type="image/svg+xml"]').getAttribute('href');
    expect(href).toBeTruthy();
    const r = await page.request.get(href!);
    expect(r.status()).toBe(200);
    expect(await r.text()).toContain('#1f1a16');
    expect(href).toBe('/icon.svg');
    expect((await page.request.get('/icon-32.png')).status()).toBe(200);
  });

  test('pictures where the forge told one, initials where it did not load', async ({ page }) => {
    await page.request.post('/__fixture/pulls?crowd=14');
    await page.goto('/pulls');
    const mine = page.getByTestId('pull-3312').getByTestId('avatar');
    await expect(mine).toBeVisible();
    await expect.poll(() => mine.evaluate((i: HTMLImageElement) => i.complete && i.naturalWidth)).toBeGreaterThan(0);
    // the rail's user
    await expect(page.locator('.rail .me').getByTestId('avatar')).toBeVisible();
    // denis's picture does not load: his initials instead
    const denis = page.locator('.pulls .au > [title="denis"]').first();
    await denis.waitFor();
    await expect(denis).toHaveAttribute('data-testid', 'avatar-initials');
    await expect(denis).toHaveText('DE');

    await page.goto(P4518);
    await expect(page.getByTestId('pipeline-header').getByTestId('avatar')).toBeVisible();
    await page.goto('/');
    await expect(page.locator('.act .pr').getByTestId('avatar').first()).toBeVisible();
  });
});
