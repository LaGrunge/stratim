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

// A screen looks the same whatever was open before it: the stylesheets of a
// screen stay after it is left, and must say nothing about the others. For
// every two screens the computed style of every element after the way from one
// to the other is compared with that of the screen opened by its address.
import { test, expect, type Page } from '@playwright/test';

const P = '/r/mariadb-corporation/mariadb-columnstore-engine';
/** The failed step of #4518 with an MTR log: it has the Tests tab. */
const STEP = `${P}/p/4518?step=${9118000 + 36 + 12}`;

const SCREENS: { name: string; at: string; tab?: string; ready: string }[] = [
  { name: 'Actions', at: '/', ready: '.act .pr .btn' },
  { name: 'Pull requests', at: '/pulls', ready: '.pulls .it' },
  { name: 'Main', at: '/main', ready: '.mn .hr' },
  { name: 'Pipelines', at: '/pipelines', ready: '.prow .num' },
  { name: 'Flakes', at: '/flakes', ready: '.fk .rk button.r' },
  { name: 'the map of Flakes', at: '/flakes?view=map&step=1', ready: '.fk .cls button.cl' },
  { name: 'Stats', at: '/stats', ready: '.stats .ans' },
  { name: 'the form that starts a pipeline', at: P + '/run', ready: '.rnp .wfs' },
  { name: 'the settings of a repository', at: P + '/settings', ready: '.stg .found' },
  { name: 'all settings', at: '/settings', ready: '.stg .hub .card a, .plc .acts a' },
  { name: 'the crons', at: P + '/settings/crons', ready: '.crons .cr-r .nm' },
  { name: 'a pull request', at: P + '/pull/3312', ready: '.mx' },
  { name: 'a pipeline', at: P + '/p/4518', ready: '.wf .st i' },
  { name: 'the log of a step', at: STEP, tab: 'Log', ready: '.ln .x' },
  { name: 'the tests of a step', at: STEP, tab: 'Tests', ready: '.tt-row' },
  { name: 'the details of a step', at: STEP, tab: 'Details', ready: '.step-details' },
  { name: 'Team', at: '/team?view=people', ready: '.team .it' },
  { name: 'the threads of Team', at: '/team?view=waits', ready: '.team .nd' },
];

type Answer = { status: number; body: Buffer; contentType: string | undefined };
/** The answers of the server, the same for every visit: what is compared differs by the way alone. */
const answers = new Map<string, Promise<Answer>>();
/** By page: how many answers it has asked for, and how many it still waits for. */
const asks = new WeakMap<Page, { all: number; open: number }>();
const NOW = Date.now();

async function still(page: Page) {
  await page.clock.setFixedTime(NOW);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const ask = { all: 0, open: 0 };
  asks.set(page, ask);
  // a picture that comes, or fails, in its own time makes other elements
  await page.route('**/*', (route) => (route.request().resourceType() === 'image' ? route.abort() : route.fallback()));
  await page.route('**/api/v2/**', async (route) => {
    const url = route.request().url();
    if (url.includes('/events')) return route.abort();
    ask.all++;
    ask.open++;
    let a = answers.get(url);
    if (!a) {
      // at once: another window may ask for the same
      a = route.fetch().then(async (r) => ({
        status: r.status(),
        body: await r.body(),
        contentType: r.headers()['content-type'],
      }));
      answers.set(url, a);
    }
    await route.fulfill(await a).finally(() => ask.open--);
  });
}

/** Opens a screen: by its address, or from the page that is open. */
async function open(page: Page, s: (typeof SCREENS)[number], inApp: boolean) {
  if (inApp) await page.evaluate((to) => history.pushState({}, '', to), s.at);
  else await page.goto(s.at);
  if (s.tab) await page.getByRole('tab', { name: s.tab }).click();
  await page.mouse.move(0, 0);
  await page.locator(s.ready).first().waitFor();
  // the counts of Actions, Pull requests and Main on the rail are read after the page is painted
  await expect(page.locator('.rail nav .n')).toHaveCount(3);
  // the plan of a restart comes after the page is painted
  if (await page.locator('.rp-at').count()) await page.getByTestId('plan-line').waitFor();
  const ask = asks.get(page)!;
  // at rest from the last answer on: one that comes while it is looked at may not be drawn yet
  for (let rest = false; !rest; ) {
    const { all, open } = ask;
    await settle(page);
    rest = !open && all === ask.all;
  }
  // a log is drawn without its last answers when they are slow, and then stays at another line
  if (s.tab === 'Log') {
    await page.locator('.logw .log').press('Home');
    await settle(page);
  }
}

/** Nothing moves, nothing is under the mouse or in focus, all that has come is drawn. */
const settle = (page: Page) =>
  page.evaluate(async () => {
    await document.fonts.ready;
    (document.activeElement as HTMLElement | null)?.blur();
    let was = '';
    for (let same = 0; same < 3; ) {
      // of frames, however long they take: the counts on the rail are asked for after the first one
      await new Promise((r) => requestAnimationFrame(() => setTimeout(r, 20)));
      document.getAnimations().forEach((a) => a.finish());
      const is = document.body.innerHTML;
      same = is === was ? same + 1 : 0;
      was = is;
    }
  });

/** Every element with its computed style, and those of what CSS puts in it: in full, or as a number of each. */
const styles = (page: Page, full: boolean) =>
  page.evaluate((full) => {
    const hash = (s: string) => {
      let h = 0;
      for (let i = 0; i < s.length; i++) h = (Math.imul(h, 31) + s.charCodeAt(i)) | 0;
      return String(h);
    };
    const names = [...getComputedStyle(document.body)]
      // the place of a breath in its beat is the moment's (glyphs.tsx)
      .filter((name) => name !== 'animation-delay');
    const out: { of: string; css: string }[] = [];
    for (const e of document.body.querySelectorAll('*')) {
      const of = e.tagName.toLowerCase() + [...e.classList].map((c) => '.' + c).join('');
      for (const part of [undefined, '::before', '::after']) {
        const cs = getComputedStyle(e, part);
        if (part && cs.content === 'none') continue;
        // not cssText: of a computed style it is empty
        let css = '';
        // the place of a breath in its beat is the moment's (glyphs.tsx)
        for (const name of names) css += name + ': ' + cs.getPropertyValue(name) + ';\n';
        // an id of React is of how many it gave before
        css = css.replace(/_r_\w+_/g, '_r_');
        out.push({ of: of + (part ?? ''), css: full ? css : hash(css) });
      }
    }
    return out;
  }, full);

type Styles = Awaited<ReturnType<typeof styles>>;

/** What differs, in words: the element, and its properties by the way and by the address. */
function differences(way: Styles, address: Styles): string[] {
  const out: string[] = [];
  if (way.map((e) => e.of).join() !== address.map((e) => e.of).join())
    out.push(`other elements: ${way.length} by the way, ${address.length} by the address`);
  way.forEach((e, i) => {
    const want = address[i];
    if (!want || want.of !== e.of || want.css === e.css) return;
    const of = (css: string) => new Set(css.split(';\n'));
    const [a, b] = [of(e.css), of(want.css)];
    out.push(`${e.of}: ${[...a].filter((d) => !b.has(d)).join('; ')} | ${[...b].filter((d) => !a.has(d)).join('; ')}`);
  });
  return out;
}

// at 900 px the settings are without the list of places, and the styles of narrow windows are there
for (const size of [
  { width: 1920, height: 1080 },
  { width: 900, height: 900 },
])
  test.describe(`a screen looks as when opened by its address: ${size.width}`, () => {
    test.use({ viewport: size });
    const direct = new Map<string, Styles>();
    /** The stylesheets of the screens that were left: the tabs of a step share theirs, and one of them does. */
    const left = new Set<string>();

    test.beforeAll(async ({ browser }) => {
      const page = await browser.newPage({ viewport: size });
      await page.request.post('/__fixture/reset');
      await still(page);
      for (const s of SCREENS) {
        await open(page, s, false);
        direct.set(s.name, await styles(page, false));
        expect((await styles(page, true))[0]!.css).toContain('display: ');
      }
      await page.close();
    });

    for (const from of SCREENS)
      test('after ' + from.name, async ({ page, browser }) => {
        await still(page);
        await open(page, from, false);
        const sheets = await page.evaluate(() => [...document.styleSheets].map((x) => x.href).join());
        test.skip(left.has(sheets), 'its stylesheets are those of a screen before');
        left.add(sheets);
        // each way in the window of one of a few, side by side: they mostly wait for a page to stand still
        const ways = SCREENS.filter((s) => s !== from);
        const walk = async (page: Page) => {
          for (let to = ways.shift(); to; to = ways.shift()) {
            await open(page, from, false);
            await open(page, to, true);
            const way = await styles(page, false);
            if (JSON.stringify(way) === JSON.stringify(direct.get(to.name))) continue;
            // both once more, in full, to say what differs
            const inFull = await styles(page, true);
            await open(page, to, false);
            const differs = differences(inFull, await styles(page, true));
            expect.soft(differs.slice(0, 12), `${from.name} → ${to.name}, ${differs.length} in all`).toEqual([]);
          }
        };
        const others = await Promise.all([1, 2, 3].map(() => browser.newPage({ viewport: size })));
        await Promise.all(others.map(still));
        await Promise.all([page, ...others].map(walk));
        await Promise.all(others.map((p) => p.close()));
      });
  });
