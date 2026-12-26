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

// The tickets that titles and branches name: links to the tracker wherever a
// pull request or a pipeline is told, on a screen and on a phone.
import { test, expect, type Page } from '@playwright/test';
import type { PullList, Ticket } from '../src/lib/api/types';

const PULL = '/r/mariadb-corporation/mariadb-columnstore-engine/pull/3312';
const RUN = '/r/mariadb-corporation/mariadb-columnstore-engine/p/4518';
const JIRA = 'https://jira.example.com/browse/';
const KEY = 'MCOL-5512';

const row = (page: Page, n: number) => page.getByTestId('pull-' + n);

/** The pull requests, or one of them, name these tickets. */
async function name(page: Page, keys: readonly string[], n?: number) {
  const tickets: Ticket[] = keys.map((key) => ({ key, url: JIRA + key }));
  await page.route(/\/api\/v2\/pulls(\?|$)/, async (r) => {
    const response = await r.fetch();
    const list = (await response.json()) as PullList;
    for (const p of list.items) if (n === undefined || p.number === n) p.tickets = tickets;
    await r.fulfill({ response, json: list });
  });
}
const FIVE = ['MCOL-5510', 'MCOL-5511', 'MCOL-5512', 'MCOL-5513', 'MCOL-5514'];
const TWO = ['MCOL-5512', 'DOCS-34567'];
/** as long as a key may be */
const LONGEST = ['ENTERPRISE-1234567', 'PLATFORM42-7654321', 'MCOL-5512'];

test.beforeEach(async ({ page, context }) => {
  await page.request.post('/__fixture/reset');
  await context.route('https://jira.example.com/**', (r) => r.fulfill({ contentType: 'text/html', body: 'a ticket' }));
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

for (const at of ['/', '/pulls'])
  test(`a ticket is a link of its own in a row of ${at}`, async ({ page, context }) => {
    await page.goto(at);
    const title = row(page, 3312).locator('.tt');
    await expect(title).toHaveText(/^Fix join \w+ for outer joins$/);
    const ticket = row(page, 3312).getByRole('link', { name: KEY, exact: true });
    await expect(ticket).toHaveAttribute('href', JIRA + KEY);
    await expect(ticket).toHaveAttribute('rel', 'noopener noreferrer');
    const before = page.url();
    const [tab] = await Promise.all([context.waitForEvent('page'), ticket.click()]);
    await expect(tab).toHaveURL(JIRA + KEY);
    expect(await tab.evaluate(() => window.opener), 'it knows nothing of this page').toBeNull();
    await tab.close();
    expect(page.url(), 'the pull request is not opened').toBe(before);
    // the row still opens it, in a new tab with the key for that
    const [other] = await Promise.all([
      context.waitForEvent('page'),
      row(page, 3312)
        .locator('.id')
        .click({ modifiers: ['ControlOrMeta'] }),
    ]);
    await expect(other).toHaveURL(/\/pull\/3312$/);
    await other.close();
    await row(page, 3312).locator('.id').click();
    await expect(page).toHaveURL(/\/pull\/3312$/);
  });

test('on Team a ticket is a link of its own too', async ({ page, context }) => {
  await page.request.post('/__fixture/team?mode=mixed');
  await page.goto('/team');
  await page.locator('.it[data-person="lagrunge"] .xp').click();
  for (const of of ['.dt .ln', '.lc']) {
    const line = page
      .locator(of)
      .filter({ has: page.locator('.tks') })
      .first();
    const ticket = line.locator('.tks a');
    const key = await ticket.innerText();
    await expect(line.locator('.tt')).not.toContainText(key);
    const [tab] = await Promise.all([context.waitForEvent('page'), ticket.click()]);
    await expect(tab).toHaveURL(JIRA + key);
    await tab.close();
    await expect(page).toHaveURL(/\/team(\?|$)/);
  }
  await page.locator('.dt .ln .m .s').first().click();
  await expect(page).toHaveURL(/\/pull\/\d+$/);
});

for (const [name, at] of [
  ['a pull request', PULL],
  ['a pipeline', RUN],
])
  test(`the page of ${name} links the ticket before its title`, async ({ page }) => {
    await page.goto(at!);
    const h1 = page.locator('h1').first();
    await expect(h1).toContainText(/^MCOL-5512\s*Fix join/);
    await expect(h1.getByRole('link', { name: KEY })).toHaveAttribute('href', JIRA + KEY);
  });

test('the page tells them all, and its title', async ({ page }) => {
  await page.route(/\/api\/v2\/pulls\/.*\/3312/, async (r) => {
    const response = await r.fetch();
    const json = (await response.json()) as { pull: { tickets: Ticket[] } };
    json.pull.tickets = Array.from({ length: 8 }, (_, i) => ({ key: `MCOL-551${i}`, url: `${JIRA}MCOL-551${i}` }));
    await r.fulfill({ response, json });
  });
  for (const width of [1180, 360]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(PULL);
    const h1 = page.locator('h1').first();
    await expect(h1.locator('.tks a')).toHaveCount(8);
    const end = await h1.evaluate((e) => {
      const [last, box] = [e.querySelector('.n')!.getBoundingClientRect(), e.getBoundingClientRect()];
      return last.right <= box.right + 1 && last.bottom <= box.bottom + 1 && box.right <= innerWidth;
    });
    expect(end, `${width}`).toBe(true);
  }
});

test('over an open step the key is a word of the title again', async ({ page }) => {
  await page.goto(RUN);
  await page.getByTestId('open-log-at-cause').click();
  await expect(page.locator('.compact h1')).toContainText(/^MCOL-5512 Fix join/);
  await expect(page.locator('.compact .tks')).toHaveCount(0);
});

test('a row tells two of many', async ({ page }) => {
  await name(page, FIVE, 3312);
  await page.goto('/pulls');
  const tickets = row(page, 3312).locator('.tks');
  await expect(tickets.getByRole('link')).toHaveText(['MCOL-5510', 'MCOL-5511']);
  await expect(tickets.getByText('+3')).toHaveAttribute('title', 'MCOL-5512\nMCOL-5513\nMCOL-5514');
  await expect(row(page, 3312).locator('.tt'), 'its key is not among them').toHaveText(/^Fix join/);
});

for (const [what, keys] of [
  ['two', TWO],
  ['the longest', LONGEST],
] as const)
  test(`a title keeps its place beside ${what} tickets, however wide the window`, async ({ page }) => {
    test.setTimeout(120_000);
    await name(page, keys);
    await page.request.post('/__fixture/team?mode=mixed');
    for (const at of ['/', '/pulls', '/team']) {
      await page.setViewportSize({ width: 1600, height: 1000 });
      await page.goto(at);
      if (at === '/team') await page.locator('.it[data-person="lagrunge"] .xp').click();
      await expect(page.locator('.tks').first()).toBeVisible();
      for (const width of [1600, 1440, 1366, 1280, 1180, 1100, 1000, 900, 768, 700, 600, 430, 390, 360]) {
        await page.setViewportSize({ width, height: 1000 });
        const rows = await page.locator('.tks + .tt, .tks + .tw > .tt').evaluateAll((titles) =>
          titles
            .filter((t) => t.checkVisibility())
            .map((t) => {
              const item = t.parentElement!.matches('.tw') ? t.parentElement! : t;
              const [line, tickets] = [item.parentElement!, item.previousElementSibling!];
              const [a, k, b] = [line, tickets, t].map((e) => e.getBoundingClientRect()) as [DOMRect, DOMRect, DOMRect];
              const range = document.createRange();
              range.selectNodeContents(t);
              const row = t.closest('[role=listitem]')!;
              const later = item.nextElementSibling?.getBoundingClientRect();
              return {
                title: t.textContent,
                // the place is of the title and what it is into together
                width: Math.round(item.getBoundingClientRect().width),
                own: Math.round(b.width),
                // one that is short needs less
                least: Math.min(200, Math.floor(a.width), Math.floor(range.getBoundingClientRect().width)),
                keys: [...tickets.children].filter((e) => e.checkVisibility()).length,
                alone: !!later && later.top >= b.bottom - 1,
                out: Math.max(k.right, b.right, later?.right ?? 0) > a.right + 1,
                // of what follows the line in the row, nothing is under it
                over:
                  row.getBoundingClientRect().bottom <
                  Math.max(k.bottom, b.bottom - parseFloat(getComputedStyle(t).borderBottomWidth)),
              };
            }),
        );
        expect(rows.length, `${at} ${width}`).toBeGreaterThan(1);
        for (const r of rows) {
          const tell = `${at} ${width}: ${JSON.stringify(r)}`;
          expect(r.width, tell).toBeGreaterThanOrEqual(r.least);
          expect(r.least, tell).toBeGreaterThan(40);
          expect(r.own, tell).toBeGreaterThanOrEqual(Math.min(r.least, 100));
          expect(r.keys, tell).toBeGreaterThan(1);
          expect(r.out || r.over || r.alone, tell).toBe(false);
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${at} ${width}`).toBe(
          true,
        );
      }
    }
  });

test('on Team the link of a row tells what to do, of which and since when', async ({ page }) => {
  await page.request.post('/__fixture/team?mode=mixed');
  await page.goto('/team');
  await page.locator('.it[data-person="lagrunge"] .xp').click();
  for (const of of ['.dt .ln:not(.w)', '.lc']) {
    const line = page.locator(of).first();
    await expect(line).toHaveRole('listitem');
    const said = [
      await line.locator('.vb').innerText(),
      await line.locator('.id').innerText(),
      (await line.locator('.age').getAttribute('aria-label'))!,
    ];
    for (const words of said)
      await expect(line.locator('.tt')).toHaveAccessibleDescription(new RegExp(words.trim().replace(/\s+/g, '\\s*')));
  }
});

for (const width of [1920, 1180, 390, 360])
  test.describe(`${width} px wide`, () => {
    const phone = width < 700;
    test.use({ viewport: { width, height: 800 }, isMobile: phone, hasTouch: phone });

    test('the tickets are whole and handy', async ({ page }) => {
      await name(page, FIVE, 3312);
      for (const at of ['/', '/pulls', PULL, RUN, '/team']) {
        // the lists of Team are its own
        if (at === '/team') await page.request.post('/__fixture/team?mode=mixed');
        await page.goto(at);
        if (at === '/team') await page.locator('.it[data-person="lagrunge"] .xp').click();
        const scope = at.length > 6 ? 'h1' : at === '/team' ? '.dt .ln' : '[data-testid="pull-3312"]';
        const ticket = page.locator(`${scope} .tks a`).first();
        await ticket.scrollIntoViewIfNeeded();
        const is = await ticket.evaluate((a) => {
          const r = a.getBoundingClientRect();
          const row = a.closest('h1, .ln, [data-pull]')!.getBoundingClientRect();
          const title = a.closest('h1, .ln, [data-pull]')!.querySelector('.tt')?.getBoundingClientRect();
          const x = r.left + r.width / 2;
          let [top, bottom] = [r.top + 2, r.top + 2];
          while (document.elementFromPoint(x, top - 1) === a) top--;
          while (document.elementFromPoint(x, bottom + 1) === a) bottom++;
          return {
            whole: r.left >= row.left && r.right <= row.right && a.getClientRects().length === 1,
            reach: bottom - top + 1,
            // what it takes of a title under it
            taken: title && title.top > r.top + 5 ? Math.max(0, bottom - r.bottom) : 0,
            sideways: document.documentElement.scrollWidth > innerWidth,
          };
        });
        expect(is, at).toMatchObject({ whole: true, sideways: false });
        expect(is.taken, at).toBeLessThanOrEqual(4);
        if (phone) expect(is.reach, at).toBeGreaterThanOrEqual(40);
      }
    });
  });
