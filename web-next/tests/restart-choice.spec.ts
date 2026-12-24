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

// cspell:ignore rockylinux mtrlog
// The button of a restart: what it does, the choice at its arrow, and the plan it goes by.
import { expect, test, type Page } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/p/';
/** mtr failed in one of three workflows. */
const MTR = 4631;
const NO_INPUTS = 4661;
/** smoke failed in one, build in another, the third passed. */
const TWO = 4663;
const PASSED = 4666;
const NO_PLAN = 4682;
/** One of the others still runs, one waits for its rerun. */
const LEFT = 4667;

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/restarts');
});
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

const line = (page: Page) => page.getByTestId('plan-line');
const button = (page: Page) => page.getByTestId('restart');
const menu = (page: Page) => page.getByRole('menu', { name: 'How to restart' });
const choose = async (page: Page, name: RegExp) => {
  await page.getByTestId('restart-choice').click();
  await menu(page).getByRole('menuitemradio', { name }).click();
  await expect(menu(page).getByRole('menuitemradio', { name })).toBeChecked();
  await page.keyboard.press('Escape');
  await expect(menu(page)).toHaveCount(0);
};
/** The body and the key of the restart that do() asks for. */
async function asked(page: Page, act: () => Promise<unknown>) {
  const sent = page.waitForRequest((r) => r.url().endsWith('/restart') && r.method() === 'POST');
  await act();
  const r = await sent;
  return { body: r.postDataJSON() as unknown, key: r.headers()['idempotency-key'] };
}

test('two workflows that failed: each goes on from its own step, under one name', async ({ page }) => {
  await page.goto(REPO + TWO);
  await expect(button(page)).toHaveText(/^Restart from failed/);
  await expect(line(page)).toContainText(
    'Restart runs pr-ubuntu24.04-11.8 from smoke, pr-rockylinux9-11.8 from build · 1 workflow is not run again',
  );
  await page.getByTestId('restart-choice').click();
  const failed = menu(page).getByRole('menuitemradio', { name: /^Restart from failed/ });
  await expect(failed).toBeChecked();
  await expect(failed).toContainText('pr-ubuntu24.04-11.8 from smoke');
  await expect(failed).toContainText('pr-rockylinux9-11.8 from build');
  await expect(failed).toContainText('1 workflow is not run again: passed');
  await expect(menu(page).getByRole('menuitemradio', { name: /^Full restart/ })).toContainText(
    'all 3 workflows, from the start',
  );
  await page.getByTestId('what-runs').click();
  await expect(menu(page)).toHaveCount(0);
  const plan = page.getByRole('dialog', { name: 'What a restart runs' });
  await expect(plan.getByTestId('plan-sum')).toHaveText(/^2 workflows run, 1 is not run again~/);
  // the second has no room under the first
  const of = plan.getByTestId('plan-of');
  await expect(of).toHaveText([/^pr-ubuntu24\.04-11\.8 ~/, /^pr-rockylinux9-11\.8 from build~/]);
  await expect(plan.getByTestId('fold-credit')).toHaveCount(1);
  await of.last().click();
  await expect(plan.getByTestId('fold-credit')).toHaveCount(2);
  await expect(plan).toContainText('pr-debian13-11.8 passed, and is not run again');
  await plan.getByTestId('fold-credit').first().click();
  await expect(plan).toContainText('cmapi-test');
  await page.keyboard.press('Escape');
  await expect(plan).toHaveCount(0);
});

test('it goes by the plan that is shown', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('Restart runs from mtr · 10 steps are not run again~1h 8m instead of ~1h 57m');
  const { body } = await asked(page, () => page.keyboard.press('r'));
  expect(body).toEqual({ failed_only: true, plan_key: `plan-${MTR + 5000}` });
  await expect(page).not.toHaveURL(new RegExp(`/p/${MTR}$`));
});

test('the plan changed: nothing restarts, what differs is told, and the next press goes by it', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('Restart runs from mtr');
  await page.request.post(`/__fixture/plan?number=${MTR}`);
  const first = await asked(page, () => button(page).click());
  await expect(page.getByTestId('action-error')).toHaveText(
    'Nothing restarted, the plan changed: pr-ubuntu24.04-11.8 runs from pkg, not from mtr: its packages expired; ' +
      'pr-rockylinux9-11.8 runs too, from smoke: it failed meanwhile. Press again to go by the new plan.',
  );
  await expect(page.getByTestId('action-error')).toHaveClass(/warn/);
  await expect(page).toHaveURL(new RegExp(`/p/${MTR}$`));
  await expect(line(page)).toContainText('pr-ubuntu24.04-11.8 from pkg, not mtr');
  const second = await asked(page, () => button(page).click());
  expect(second.key).not.toBe(first.key);
  expect(second.body).toEqual({ failed_only: true, plan_key: `plan-${MTR + 5000}-moved` });
  await expect(page).not.toHaveURL(new RegExp(`/p/${MTR}$`));
});

test('Full restart: r does it, and it is not remembered', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toBeVisible();
  await choose(page, /^Full restart/);
  await expect(button(page)).toHaveText(/^Full restart/);
  await expect(line(page)).toContainText('Restart runs all 3 workflows from the start');
  await page.reload();
  await expect(button(page)).toHaveText(/^Restart from failed/);
  await expect(line(page)).toBeVisible();
  await choose(page, /^Full restart/);
  expect((await asked(page, () => page.keyboard.press('r'))).body).toEqual({ failed_only: false });
});

test('the failed ones from the start, at the foot of the plan', async ({ page }) => {
  await page.goto(REPO + TWO);
  await line(page).click();
  const from = page.getByTestId('run-whole');
  await expect(from).toContainText('Restart the failed workflows from the start');
  expect((await asked(page, () => from.click())).body).toEqual({ failed_only: true, from_start: true });
});

test('of the failed ones from the start: pressed twice it starts once, also when the first got no answer', async ({
  page,
}) => {
  const sent: { body: unknown; key?: string }[] = [];
  await page.route('**/restart', async (r) => {
    sent.push({ body: r.request().postDataJSON(), key: r.request().headers()['idempotency-key'] });
    if (sent.length > 1) return r.continue();
    await r.fetch();
    await r.abort();
  });
  await page.goto(REPO + TWO);
  await line(page).click();
  await page.getByTestId('run-whole').dblclick();
  await expect(page.getByTestId('action-error')).toContainText('Sent again, that one starts once');
  expect(sent).toHaveLength(1);
  // the plan is not to be had any more, and with a step open it has no line: the note has a button
  await page.route('**/restart-plan', (r) =>
    r.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'restarted already' } } }),
  );
  await page.reload();
  await page.getByRole('button', { name: 'Send it again' }).click();
  await expect(page).not.toHaveURL(new RegExp(`/p/${TWO}$`));
  expect(sent).toHaveLength(2);
  expect(sent[1]).toEqual(sent[0]);
});

test('steps that name no inputs: it runs whole, and the lines to add can be copied', async ({ page }) => {
  await page.addInitScript(() => {
    const copied: string[] = [];
    Object.assign(window, { copied });
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: (s: string) => Promise.resolve(void copied.push(s)) },
    });
  });
  await page.goto(REPO + NO_INPUTS);
  await expect(line(page)).toContainText(
    'Restart runs pr-ubuntu24.04-11.8 from the start: 3 of its steps do not say which files they need',
  );
  // nothing is saved
  await expect(line(page)).not.toContainText('instead of');
  await page.getByTestId('restart-choice').click();
  await expect(menu(page)).toContainText('pr-ubuntu24.04-11.8 from the start: 3 of its steps do not say');
  await page.getByTestId('what-runs').click();
  const plan = page.getByRole('dialog', { name: 'What a restart runs' });
  await expect(plan).toContainText('This time it runs from the start, ~1h 53m: 3 of its steps do not say');
  await expect(plan).toContainText('3 steps wait for a line in .woodpecker.jsonnet.');
  await expect(plan.locator('pre')).toHaveText(["inputs: ['pkg/packages'],", 'inputs: [],', 'inputs: [],']);
  await expect(plan).toContainText('This is right if mtrlog reads no files of mtr.');
  await expect(plan.getByTestId('run-whole')).toHaveCount(0);
  await plan.getByRole('button', { name: 'Copy the lines of mtr', exact: true }).first().click();
  await expect(plan.locator('.rp-code').first().locator('use')).toHaveAttribute('href', /check/);
  await plan.getByTestId('copy-adds').click();
  await expect(plan.getByTestId('copy-adds')).toHaveText('Copied');
  // each under the name of its step
  expect(await page.evaluate(() => (window as unknown as { copied: string[] }).copied)).toEqual([
    "inputs: ['pkg/packages'],",
    "// step mtr\ninputs: ['pkg/packages'],\n\n// step mtrlog\ninputs: [],\n\n// step publish-mtrlog\ninputs: [],",
  ]);
});

test('the keys: Tab to the arrow, ArrowDown and Enter, Esc', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toBeVisible();
  const arrow = page.getByTestId('restart-choice');
  await arrow.focus();
  await page.keyboard.press('ArrowDown');
  await expect(menu(page)).toBeVisible();
  await page.keyboard.press('ArrowDown');
  await expect(menu(page).getByRole('menuitemradio', { name: /^Restart from failed/ })).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  // picked, and nothing started
  await expect(menu(page).getByRole('menuitemradio', { name: /^Full restart/ })).toBeChecked();
  await expect(menu(page).getByRole('menuitemradio', { checked: true })).toHaveCount(1);
  await expect(button(page)).toHaveText(/^Full restart/);
  await page.keyboard.press('ArrowDown');
  await expect(page.getByTestId('what-runs')).toBeFocused();
  await page.keyboard.press('ArrowDown');
  const start = page.getByTestId('start-choice');
  await expect(start).toBeFocused();
  await expect(start).toHaveText('Full restart');
  await page.keyboard.press('Escape');
  await expect(menu(page)).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`/p/${MTR}$`));
});

test('the button in the choice does what is picked', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toBeVisible();
  await page.getByTestId('restart-choice').click();
  await menu(page)
    .getByRole('menuitemradio', { name: /^Full restart/ })
    .click();
  expect((await asked(page, () => page.getByTestId('start-choice').click())).body).toEqual({ failed_only: false });
  await expect(page).not.toHaveURL(new RegExp(`/p/${MTR}$`));
});

test('the button does not move as the plan comes', async ({ page }) => {
  let come = () => {};
  const held = new Promise<void>((done) => (come = done));
  await page.route('**/restart-plan', async (r) => {
    await held;
    await r.continue();
  });
  await page.goto(REPO + MTR);
  await expect(page.getByTestId('plan-unknown')).toHaveText('Looking for what a restart runs…');
  const before = await button(page).boundingBox();
  const under = async () => (await page.getByTestId('first-cause').boundingBox())!.y;
  const was = await under();
  come();
  await expect(line(page)).toBeVisible();
  expect(await button(page).boundingBox()).toEqual(before);
  expect(await under()).toBe(was);
});

test('who may not push is told so: there is a plan and no button', async ({ page }) => {
  await page.request.post('/__fixture/rights?mode=pull');
  await page.goto(REPO + MTR);
  await expect(page.getByTestId('restart-denied')).toContainText('you need push access');
  await page.keyboard.press('r');
  await expect(page.getByTestId('action-error')).toContainText('you need push access');
  await expect(line(page)).toContainText('Restart runs from mtr');
  await expect(button(page)).toHaveCount(0);
  const posts: string[] = [];
  page.on('request', (r) => r.method() === 'POST' && posts.push(r.url()));
  await page.keyboard.press('r');
  await line(page).click();
  await expect(page.getByRole('dialog', { name: 'What a restart runs' })).toBeVisible();
  await expect(page.getByTestId('run-whole')).toHaveCount(0);
  expect(posts).toEqual([]);
});

test('no plan now: that is told, and it restarts without one', async ({ page }) => {
  await page.goto(REPO + NO_PLAN);
  await expect(page.getByTestId('plan-unknown')).toContainText(
    'What a restart runs is not known now: the forge does not answer.',
  );
  expect((await asked(page, () => button(page).click())).body).toEqual({ failed_only: true });
});

test('a server that is busy with plans is asked again by itself', async ({ page }) => {
  let times = 0;
  await page.route('**/restart-plan', (r) =>
    times++
      ? r.continue()
      : r.fulfill({ status: 429, json: { error: { code: 'overloaded', message: 'busy', retry_after_s: 3 } } }),
  );
  await page.goto(REPO + MTR);
  await expect(page.getByTestId('plan-unknown')).toContainText('not known now: busy.');
  await expect(line(page)).toContainText('Restart runs from mtr');
});

test('a newer restart has all of it: the server tells so, and is not asked again', async ({ page }) => {
  let times = 0;
  await page.route('**/restart-plan', (r) => {
    times++;
    return r.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'restarted already as #4700' } } });
  });
  await page.goto(REPO + MTR);
  await expect(page.getByTestId('plan-unknown')).toHaveText('Restarted already as #4700.');
  expect(times).toBe(1);
});

test('one that passed has a plain button, and no plan is asked for', async ({ page }) => {
  const plans: string[] = [];
  page.on('request', (r) => r.url().includes('restart-plan') && plans.push(r.url()));
  await page.goto(REPO + PASSED);
  await expect(button(page)).toHaveText(/^Restart(r|$)/);
  await expect(page.getByTestId('restart-choice')).toHaveCount(0);
  await expect(line(page)).toHaveCount(0);
  expect((await asked(page, () => button(page).click())).body).toEqual({ failed_only: false });
  expect(plans).toEqual([]);
});

for (const width of [320, 360, 390])
  test(`on a phone of ${width}: the buttons in one line, the choice and the plan as sheets`, async ({ page }) => {
    await page.setViewportSize({ width, height: 740 });
    await page.goto(REPO + TWO);
    await expect(line(page)).toContainText('from build');
    const row = page.locator('.acts-bar .r');
    expect((await row.boundingBox())!.height).toBeLessThan(50);
    await page.getByTestId('restart-choice').click();
    const sheet = page.getByRole('dialog', { name: 'How to restart' });
    await expect(sheet).toContainText('pr-rockylinux9-11.8 from build');
    for (const b of await sheet.getByRole('menuitemradio').all())
      expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await page.getByTestId('what-runs').click();
    const plan = page.getByRole('dialog', { name: 'What a restart runs' });
    await expect(plan).toContainText('pr-ubuntu24.04-11.8');
    await expect(sheet).toHaveCount(0);
    const cut = await plan.evaluate(
      (e) =>
        [...e.querySelectorAll<HTMLElement>('.nm, .pop-t')].filter((x) => x.scrollWidth > x.clientWidth + 1).length,
    );
    expect(cut).toBe(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    await page.goBack();
    await expect(plan).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`/p/${TWO}$`));
  });

test('a restart is read again while a workflow it took over runs, and no longer', async ({ page }) => {
  let status = 'running';
  let reads = 0;
  await page.route(`**/api/v2/pipelines/${PASSED + 5000}`, async (r) => {
    reads++;
    const answer = await r.fetch();
    const p = await answer.json();
    p.reused = [{ name: 'packaging', pipeline_number: 4600, status }];
    await r.fulfill({ response: answer, json: p });
  });
  await page.clock.install();
  await page.goto(REPO + PASSED);
  await expect(button(page)).toBeVisible();
  const first = reads;
  expect(first).toBeGreaterThan(0);
  status = 'success';
  await page.clock.runFor(11_000);
  await expect.poll(() => reads).toBe(first + 1);
  await page.clock.runFor(30_000);
  expect(reads).toBe(first + 1);
});

test('who may not push is told so of one that passed, and with a step open', async ({ page }) => {
  await page.request.post('/__fixture/rights?mode=pull');
  await page.goto(REPO + PASSED);
  await expect(page.getByTestId('restart-denied')).toBeVisible();
  await expect(button(page)).toBeDisabled();
  await page.goto(REPO + MTR);
  await page.getByTestId('open-log-at-cause').click();
  await expect(button(page)).toBeDisabled();
  await expect(button(page)).toHaveAttribute('title', /you need push access/);
});

test('workflows that did not pass and are left as they are: they run on, or wait', async ({ page }) => {
  await page.goto(REPO + LEFT);
  await page.getByTestId('restart-choice').click();
  const failed = menu(page).getByRole('menuitemradio', { name: /^Restart from failed/ });
  await expect(failed).toContainText('1 workflow is not run again: passed');
  await expect(failed).toContainText('1 workflow still runs, in #4660');
  await expect(failed).toContainText('1 workflow waits for its rerun');
  await page.getByTestId('what-runs').click();
  const plan = page.getByRole('dialog', { name: 'What a restart runs' });
  await expect(plan).toContainText('lint passed, and is not run again');
  await expect(plan).toContainText('pr-rockylinux9-11.8 still runs, in #4660');
  await expect(plan).toContainText('pr-debian13-11.8 waits for its rerun');
});

test('the note of a changed plan is of its choice and of its pipeline', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('from mtr');
  await page.request.post(`/__fixture/plan?number=${MTR}`);
  await button(page).click();
  const note = page.getByTestId('action-error');
  await expect(note).toContainText('Press again to go by the new plan');
  await choose(page, /^Full restart/);
  await expect(note).toHaveCount(0);

  // the refusal comes when another pipeline is on the page
  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/restarts');
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('from mtr');
  await page.request.post(`/__fixture/plan?number=${MTR}`);
  let go = () => {};
  const held = new Promise<void>((done) => (go = done));
  await page.route('**/restart', async (r) => {
    await held;
    await r.continue();
  });
  await button(page).click();
  await page.evaluate((to) => {
    history.pushState(null, '', to);
    dispatchEvent(new PopStateEvent('popstate'));
  }, REPO + TWO);
  await expect(line(page)).toContainText('from smoke');
  const answered = page.waitForResponse('**/restart');
  go();
  expect((await answered).status()).toBe(409);
  await expect(button(page)).toBeEnabled();
  await expect(note).toHaveCount(0);
});

test('a restart that was made does not pull away who went on to another pipeline', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('from mtr');
  let go = () => {};
  const held = new Promise<void>((done) => (go = done));
  await page.route('**/restart', async (r) => {
    await held;
    await r.continue();
  });
  await button(page).click();
  await page.evaluate((to) => {
    history.pushState(null, '', to);
    dispatchEvent(new PopStateEvent('popstate'));
  }, REPO + TWO);
  await expect(line(page)).toContainText('from smoke');
  go();
  const note = page.getByTestId('action-error');
  await expect(note).toContainText(`#${MTR} was restarted.`);
  await expect(page).toHaveURL(new RegExp(`/${TWO}$`));
  const open = note.getByRole('link', { name: /^Open #/ });
  const number = (await open.textContent())!.replace('Open #', '');
  await open.click();
  await expect(page).toHaveURL(new RegExp(`/${number}$`));
  await expect(note).toHaveCount(0);
});

test('another restart passed since: it is told with a link, and nothing restarts', async ({ page }) => {
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('from mtr');
  await page.request.post(`/__fixture/plan?number=${MTR}&passed=${TWO}`);
  const { key } = await asked(page, () => button(page).click());
  const note = page.getByTestId('action-error');
  await expect(note).toContainText(
    `Nothing restarted, the plan changed: its failed workflows passed in #${TWO} already. Press again to run them all the same.`,
  );
  await expect(page).toHaveURL(new RegExp(`/${MTR}$`));
  // the plan has it too
  await line(page).click();
  await expect(page.getByRole('dialog', { name: 'What a restart runs' })).toContainText(`passed in #${TWO} already`);
  await page.keyboard.press('Escape');
  expect((await asked(page, () => button(page).click())).key).not.toBe(key);

  await page.request.post('/__fixture/reset');
  await page.request.post('/__fixture/restarts');
  await page.goto(REPO + MTR);
  await expect(line(page)).toContainText('from mtr');
  await page.request.post(`/__fixture/plan?number=${MTR}&passed=${TWO}`);
  await button(page).click();
  await note.getByRole('link', { name: `Open #${TWO}` }).click();
  await expect(page).toHaveURL(new RegExp(`/${TWO}$`));
  await expect(note).toHaveCount(0);
});
