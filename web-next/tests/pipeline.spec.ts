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

// The pipeline page's actions and the log's tools, against the fixture
// server: restart, cancel, deep links from the forge, search, line ranges,
// the agent brief.
import { test, expect, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const P4518 = REPO + '/p/4518';
const P4519 = REPO + '/p/4519';
/** rocky9-arm64 › mtr: columnstore/bugfixes of #4518: the 4.2M-line log, its cause at 4 196 452 */
const BIG_STEP = 9118000 + 36 + 12;
const CAUSE = 4_196_452;
/** rocky9-amd64 › unit-tests */
const UNIT_STEP = 9118000 + 4;

test.use({ permissions: ['clipboard-read', 'clipboard-write'] });

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

const clipboard = (page: Page) => page.evaluate(() => navigator.clipboard.readText());

test('Restart from failed: the new pipeline opens, with the CSRF token whoami gave', async ({ page }) => {
  await page.goto(P4518);
  await page.getByTestId('first-cause').waitFor();
  const asked: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST')
      asked.push(`${r.url()} ${r.headers()['x-csrf-token'] ?? '-'} ${r.headers()['idempotency-key'] ? 'key' : '-'}`);
  });
  const answer = page.waitForResponse((r) => r.url().endsWith('/api/v2/pipelines/9118/restart'));
  await page.keyboard.press('r');
  const res = await answer;
  expect(res.status()).toBe(201);
  const { number } = (await res.json()) as { number: number };
  await expect(page).toHaveURL(new RegExp(`/p/${number}$`));
  await expect(page.locator('.meta .state')).toHaveText(/Pending|Running/);
  expect(asked).toEqual([expect.stringMatching(/\/restart fixture-csrf-token key$/)]);
});

test('a refused restart says why under the header', async ({ page }) => {
  // as for a user without push access; for this page alone, the server is of all the tests
  await page.route('**/api/v2/pipelines/9118/restart', (route) =>
    route.fulfill({
      status: 403,
      json: { error: { code: 'forbidden', message: 'restart needs push access to the repo' } },
    }),
  );
  await page.goto(P4518);
  await page.getByTestId('restart').click();
  await expect(page.getByTestId('action-error')).toContainText(
    'need push access to mariadb-corporation/mariadb-columnstore-engine',
  );
  await expect(page).toHaveURL(new RegExp('/p/4518$'));
});

test('Cancel asks in place: Esc is No, Yes cancels', async ({ page }) => {
  await page.goto(P4519);
  await expect(page.getByTestId('restart')).toHaveCount(0);
  await page.getByTestId('cancel').click();
  await expect(page.getByTestId('cancel-confirm')).toContainText('Cancel pipeline?');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('cancel-confirm')).toHaveCount(0);
  // Shift C asks again
  await page.keyboard.press('Shift+C');
  const answer = page.waitForResponse((r) => r.url().endsWith('/api/v2/pipelines/9119/cancel'));
  await page.getByTestId('cancel-yes').click();
  expect((await answer).status()).toBe(200);
  await expect(page.locator('.meta .state')).toHaveText('Canceled by LaGrunge');
  await expect(page.getByTestId('cancel')).toHaveCount(0);
  await expect(page.getByTestId('restart')).toBeVisible();
});

test('Cancel tells who waits for the pipeline, a matrix its variants', async ({ page }) => {
  // asked for as the question opens: another pipeline may have come to wait since
  let waits = false;
  await page.route('**/api/v2/pipelines/9119', async (route) => {
    const res = await route.fetch();
    const p = await res.json();
    p.workflows[0].variant = 'DISTRO=ubuntu24.04 ARCH=amd64';
    p.workflows[1].variant = 'DISTRO=fedora43 ARCH=arm64';
    p.reused = [{ name: 'packages', variant: 'DISTRO=debian13', status: 'running', pipeline_number: 4517 }];
    if (waits)
      p.waited_for_by = [
        { id: 9120, number: 4520, workflows: [`${p.workflows[0].name} DISTRO=ubuntu24.04 ARCH=amd64`] },
      ];
    await route.fulfill({ response: res, json: p });
  });
  for (const width of [1920, 1280]) {
    waits = false;
    await page.setViewportSize({ width, height: 900 });
    await page.goto(P4519);
    await expect(page.locator('.wf .var').first()).toHaveText('DISTRO=ubuntu24.04 ARCH=amd64');
    waits = true;
    await page.getByTestId('cancel').click();
    await expect(page.getByTestId('cancel-note')).toHaveText(
      /^#4520 waits for \S+ DISTRO=ubuntu24.04 ARCH=amd64 here and will not pass; packages DISTRO=debian13 runs on in #4517$/,
    );
    const box = (await page.getByTestId('cancel-confirm').boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    await expect(page.getByTestId('cancel-yes')).toBeInViewport({ ratio: 1 });
  }
});

test('?workflow= of a commit status opens its leading failed step at the cause', async ({ page }) => {
  // rocky9-arm64 is the second workflow: pid 2
  await page.goto(P4518 + '?workflow=2');
  await expect(page.locator('.ln.hit')).toContainText('mcol-5512.result');
  await expect(page).toHaveURL(new RegExp(`\\?step=${BIG_STEP}&L=${CAUSE}$`));
  await expect(page.locator('.panel .ph')).toContainText('rocky9-arm64');
});

test('?workflow= of a workflow without failures shows it on the overview', async ({ page }) => {
  await page.goto(P4518 + '?workflow=6');
  await expect(page.locator('.wf .row.sel')).toContainText('packaging');
  await expect(page).toHaveURL(/\?workflow=6$/);
});

test('regex search finds the next match; an invalid regex says why', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}&L=1`);
  await page.locator('.ln[data-n="1"] .x').filter({ hasNotText: '·' }).waitFor();
  await page.getByTestId('regex-toggle').click();
  const grep = page.getByTestId('grep');
  await grep.fill('mcol-5512\\s+w\\d \\[ fail');
  await grep.press('Enter');
  await expect(page.getByTestId('log-note')).toContainText('match at line 4', { timeout: 20_000 });
  await expect(page).toHaveURL(/L=4196449$/);
  await expect(page.locator('.ln[data-n="4196449"] mark')).toBeVisible();
  // and back up: none above it
  await grep.press('Shift+Enter');
  await expect(page.getByTestId('log-note')).toContainText(/no match (nearby )?above/, { timeout: 20_000 });
  await grep.fill('(a');
  await grep.press('Enter');
  await expect(page.getByTestId('log-note')).toContainText('regex: error parsing regexp');
});

test('Shift-click selects a range of lines; Copy lines and Copy link copy it', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}&L=${CAUSE}`);
  await page.locator('.ln.hit').waitFor();
  await page.locator(`.ln[data-n="${CAUSE - 2}"] .n`).click();
  await page.locator(`.ln[data-n="${CAUSE + 3}"] .n`).click({ modifiers: ['Shift'] });
  await expect(page).toHaveURL(new RegExp(`L=${CAUSE - 2}-${CAUSE + 3}$`));
  await expect(page.locator('.ln.sel')).toHaveCount(6);
  await expect(page.getByTestId('selection')).toContainText('6 lines');
  await page.getByTestId('copy-lines').click();
  await expect(page.getByTestId('copy-lines')).toContainText('Copied');
  const text = await clipboard(page);
  expect(text.split('\n').filter(Boolean)).toHaveLength(6);
  expect(text).toContain('--- /mtr/suite/columnstore/bugfixes/r/mcol-5512.result');
  await page.getByTestId('copy-link').click();
  expect(await clipboard(page)).toMatch(new RegExp(`\\?step=${BIG_STEP}&L=${CAUSE - 2}-${CAUSE + 3}$`));
  // the range survives a reload
  await page.reload();
  await expect(page.locator('.ln.sel')).toHaveCount(6);
});

test('a click on the number of a line leaves the lines where they are', async ({ page }) => {
  const view = () =>
    page.getByTestId('log').evaluate((log) => {
      const top = log.getBoundingClientRect().top;
      const row = [...log.querySelectorAll('.ln')].find((e) => e.getBoundingClientRect().top >= top)!;
      return `${row.getAttribute('data-n')} at ${row.getBoundingClientRect().top - top}`;
    });
  for (const [step, line] of [
    [UNIT_STEP, undefined],
    [BIG_STEP, CAUSE],
  ]) {
    await page.goto(`${P4518}?step=${step}` + (line ? `&L=${line}` : ''));
    await page.locator('.ln.hit').waitFor();
    await page.waitForTimeout(300);
    const before = await view();
    const n = Number(await page.locator('.ln.hit').getAttribute('data-n'));
    await page.locator(`.ln[data-n="${n + 5}"] .n`).click();
    await expect(page).toHaveURL(new RegExp(`L=${n + 5}$`));
    expect(await view()).toBe(before);
    await page.locator(`.ln[data-n="${n + 8}"] .n`).click({ modifiers: ['Shift'] });
    await expect(page).toHaveURL(new RegExp(`L=${n + 5}-${n + 8}$`));
    expect(await view()).toBe(before);
  }
});

test('Brief for an agent copies a Markdown brief, without a request', async ({ page }) => {
  // the lines around the cause are read once the page is idle, after its excerpt is seen
  const around = page.waitForResponse(/\/steps\/\d+\/log\?/);
  await page.goto(P4518);
  await page.getByTestId('first-cause').locator('.ex .hit').waitFor();
  await around;
  // of the log and its cause: the page reads other things after them
  const requests: string[] = [];
  page.on('request', (r) => /\/steps\/|\/explain|\/log/.test(new URL(r.url()).pathname) && requests.push(r.url()));
  await page.getByTestId('brief').click();
  await expect(page.getByTestId('brief')).toContainText('Copied');
  const brief = await clipboard(page);
  expect(brief).toContain('# Stratim pipeline #4518: `failure`');
  expect(brief).toContain('## Leading cause');
  expect(brief).toContain('mcol-5512.result');
  expect(brief).toContain('ci_status {"pipeline": 9118}');
  expect(requests).toEqual([]);
});

test('Runs of this pull request list its runs and the last one that passed', async ({ page }) => {
  await page.goto(P4518);
  const runs = page.getByTestId('runs');
  await expect(runs).toContainText('Runs of this pull request');
  await expect(runs.locator('[aria-current=page]')).toContainText('#4518');
  await expect(runs).toContainText('#4502');
  await expect(page.getByTestId('last-passed')).toHaveText('#4502');
  await page.getByTestId('run-4509').click();
  await expect(page).toHaveURL(new RegExp('/p/4509$'));
});

test('a step that has not ended follows the tail of its log until the user scrolls up', async ({ page }) => {
  // rocky9-arm64's last step: waiting for a while yet on the live pipeline
  await page.goto(`${P4519}?step=${9119000 + 36 + 35}`);
  const follow = page.getByTestId('follow');
  await expect(follow).toHaveText(/Following/);
  await expect(page.getByTestId('log-note')).toContainText('lines');
  const note = await page.getByTestId('log-note').textContent();
  const count = Number(/^([\d\u2009]+) lines/.exec(note ?? '')![1]!.replace(/\u2009/g, ''));
  const last = page.locator('.ln').last();
  await expect(last).toHaveAttribute('data-n', String(count));
  await page.getByTestId('log').hover();
  await page.mouse.wheel(0, -600);
  await expect(follow).toHaveText(/^Follow$/);
  await expect(last).not.toHaveAttribute('data-n', String(count));
  await follow.click();
  await expect(follow).toHaveText(/Following/);
  await expect(last).toHaveAttribute('data-n', String(count));
});

test('the log has the colors of its tool; a match of a search is over them, and copied lines have none', async ({
  page,
}) => {
  await page.goto(`${P4518}?step=${UNIT_STEP}&L=1`);
  const line = page.locator('.ln[data-n="1"] .x');
  await expect(line.locator('.c3')).toHaveText('[       OK ]');
  const text = await line.textContent();
  const grep = page.getByTestId('grep');
  await grep.fill('ok ]');
  await grep.press('Enter');
  const hit = page.locator('.ln.sel .x');
  await expect(hit.locator('mark')).toHaveText('OK ]');
  await expect(hit.locator('.c3')).toHaveText('[');
  // from the top of the log the first line is the first that matches
  await expect(page).toHaveURL(/[?&]L=1$/);
  await page.getByRole('button', { name: 'Copy lines' }).click();
  await expect.poll(() => clipboard(page)).toBe(text + '\n');
});

test('the diff of a result MTR did not expect has its colors, in the log and on the overview', async ({ page }) => {
  await page.goto(P4518);
  const card = page.getByTestId('cause-lines');
  await expect(card.locator('.c2')).toHaveText([/^--- .*result$/, '-a\tb\tNULL']);
  await expect(card.locator('.c3')).toHaveText([/^\+\+\+ .*reject$/, '+a\tb\t0']);
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  const line = (at: number) => page.locator(`.ln[data-n="${CAUSE + at}"] .x`);
  await expect(line(0).locator('.c2')).toBeVisible();
  await expect(line(2).locator('.c7')).toHaveText('@@ -14,3 +14,3 @@');
  await expect(line(4).locator('.c3')).toBeVisible();
  await expect(line(7).locator('.f')).toHaveText('mysqltest: Result content mismatch');
});

test('the log of a step that runs is asked for with its colors', async ({ page }) => {
  // the step runs on: else it ends 150 ms after the reset, maybe before the page has opened
  await page.request.post('/__fixture/reset?live=0');
  const p = (await (await page.request.get('/api/v2/pipelines/9119')).json()) as {
    workflows: { steps: { id: number; status: string }[] }[];
  };
  const step = p.workflows.flatMap((w) => w.steps).find((s) => s.status === 'running')!;
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes(`/steps/${step.id}/log?`) && asked.push(r.url()));
  await page.goto(`${P4519}?step=${step.id}`);
  await expect(page.locator('.ln .x').filter({ hasNotText: '·' }).first()).toBeVisible();
  // the last page again, as it grows
  await expect.poll(() => asked.length, { timeout: 10_000 }).toBeGreaterThan(2);
  expect(asked.filter((u) => !u.includes('styles=1'))).toEqual([]);
});

test('the code of the pipeline page asks to be compiled as it loads', async ({ page }) => {
  const code = page.waitForResponse((r) => /\/r\._owner\._repo\.p\.[^/]*\.js$/.test(r.url()));
  await page.goto(P4518);
  expect(await (await code).text()).toMatch(/^\/\/# allFunctionsCalledOnLoad\n/);
});

test.describe('keyboard', () => {
  const open = async (page: Page) => {
    await page.goto(`${P4518}?step=${BIG_STEP}`);
    await page.locator('.ln.hit').waitFor();
  };

  test('j/k move in the tree, Enter opens a step, Esc closes the panel', async ({ page }) => {
    await open(page);
    await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP + 1}`));
    await page.keyboard.press('k');
    await page.keyboard.press('k');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP - 1}`));
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('first-cause')).toBeVisible();
    await expect(page).not.toHaveURL(/step=/);
  });

  test('Enter on a workflow folds it; k stops at the top', async ({ page }) => {
    await open(page);
    // from bugfixes, the 13th step of rocky9-arm64, up to its workflow
    for (let i = 0; i < 13; i++) await page.keyboard.press('k');
    const wf = page.locator('.tn.wfn.cur');
    await expect(wf).toContainText('rocky9-arm64');
    await expect(wf).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press('Enter');
    await expect(page.locator('.tn.wfn.cur')).toHaveAttribute('aria-expanded', 'false');
    for (let i = 0; i < 60; i++) await page.keyboard.press('k');
    // the tree has no root node: the first workflow is the top
    await expect(page.locator('.tsc .tn.wfn').first()).toHaveClass(/\bcur\b/);
    await expect(page.locator('.tn.root')).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP}`));
  });

  test('f focuses the filter; keys typed there do not move the tree; Esc there only leaves it', async ({ page }) => {
    await open(page);
    await page.keyboard.press('f');
    const filter = page.getByLabel('Filter steps by name');
    await expect(filter).toBeFocused();
    await page.keyboard.type('jk');
    await expect(filter).toHaveValue('jk');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP}(&|$)`));
    await page.keyboard.press('Escape');
    await expect(filter).not.toBeFocused();
    await expect(page).toHaveURL(new RegExp(`step=${BIG_STEP}`));
  });
});

test('Run details tell why the path filters matched more than the push changed', async ({ page }) => {
  let scope: object | undefined;
  await page.route(/\/api\/v2\/pipelines\/9118(\?|$)/, async (route) => {
    const res = await route.fetch();
    await route.fulfill({ response: res, json: { ...(await res.json()), path_scope: scope } });
  });
  const row = page.locator('.det .row').filter({ hasText: 'Path filters' });
  for (const width of [1920, 390]) {
    await page.setViewportSize({ width, height: 900 });
    for (const [told, want] of [
      [{ since: [4401, 4402] }, 'also count the files of #4401, #4402: no push to stable-23.10 passed since'],
      [
        { since: [1, 2, 3, 4, 5, 6, 7] },
        'also count the files of #1, #2, #3, #4, #5, 2 more: no push to stable-23.10 passed since',
      ],
      [{ everything: 'too_many_pipelines' }, 'all match: no push to stable-23.10 passed in the last 50 pipelines'],
      [{ everything: 'too_many_files' }, 'all match: over 5000 files changed since a push to stable-23.10 passed'],
      [
        { everything: 'files_unknown' },
        'all match: not all pushes to stable-23.10 since one passed, or their files, are known',
      ],
      [
        { since: [7], unrun: 1 },
        'also count the files of #7, 1 without a pipeline: no push to stable-23.10 passed since',
      ],
      [
        { everything: 'none_passed' },
        'all match: no push to stable-23.10 that counted all changes before it passed yet',
      ],
    ] as const) {
      scope = told;
      await page.goto(P4518);
      await expect(row.locator('.v')).toHaveText(want);
      expect(await row.evaluate((el) => el.scrollWidth <= el.clientWidth), `it wraps at ${width}`).toBe(true);
    }
  }
  scope = undefined;
  await page.goto(P4518);
  await expect(page.locator('.det')).toBeVisible();
  await expect(row).toHaveCount(0);
});

const GONE = [
  {
    of: { deleted: true, expired_at: '2026-12-24T10:00:00Z', kept_days: 90 },
    says: 'The log was removed after 90 days, on 2026-12-24.',
    note: 'removed after 90 days',
  },
  { of: { deleted: true }, says: 'Somebody deleted the log.', note: 'deleted' },
  { of: {}, says: 'The step wrote no lines.', note: '0 lines' },
];
for (const width of [360, 390, 1920]) {
  test(`a log without lines says why, ${width} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    let of: object = {};
    await page.route(`**/api/v2/steps/${UNIT_STEP}/log/meta`, async (route) => {
      const meta = (await (await route.fetch()).json()) as object;
      await route.fulfill({ json: { ...meta, line_count: 0, bytes: 0, last_line_t_s: 0, ...of } });
    });
    for (const gone of GONE) {
      of = gone.of;
      await page.goto(`${P4518}?step=${UNIT_STEP}`);
      await expect(page.locator('.log-none')).toContainText(gone.says);
      await expect(page.locator('.log-none')).toBeInViewport();
      await expect(page.getByTestId('log-note')).toContainText(gone.note);
      await expect(page.getByTestId('grep')).toHaveCount(gone.note === '0 lines' ? 1 : 0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/gone-${gone.note[0]}-${width}.png` });
    }
  });
}

for (const width of [360, 1920]) {
  test(`the first cause of a step whose log was removed is told, and that it was, ${width} px wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.route('**/api/v2/steps/*/explain', async (route) => {
      const r = (await (await route.fetch()).json()) as { causes: object[] };
      const causes = r.causes.map((c) => ({ ...c, line: undefined, excerpt: [] }));
      await route.fulfill({
        json: { ...r, causes, line_count: 0, deleted: true, expired_at: '2026-12-24T10:00:00Z', kept_days: 90 },
      });
    });
    await page.goto(P4518);
    const card = page.getByTestId('first-cause');
    await expect(card).toContainText('mtr: columnstore/bugfixes.mcol-5512');
    await expect(card.getByTestId('cause-gone')).toHaveText('The log was removed after 90 days, on 2026-12-24.');
    await expect(card.getByTestId('open-log-at-cause')).toContainText('Open step');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/card-gone-${width}.png` });
  });
}
