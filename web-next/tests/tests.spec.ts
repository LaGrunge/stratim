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

// The Tests tab of a step, against the fixture server: the counts, the
// failed and flaky tests first, a test's output and history, and its line
// opened in the Log tab.
import { test, expect } from '@playwright/test';

const P4518 = '/r/mariadb-corporation/mariadb-columnstore-engine/p/4518';
/** rocky9-arm64 › mtr: columnstore/bugfixes of #4518, its cause at 4 196 452 */
const BIG_STEP = 9118000 + 36 + 12;
const CAUSE = 4_196_452;

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test.setTimeout(120_000);

test('the failed test of a step, its output and history, and its line in the log', async ({ page }) => {
  await page.goto(`${P4518}?step=${BIG_STEP}`);
  const tab = page.getByRole('tab', { name: /Tests/ });
  await expect(tab).toContainText('1');
  await tab.click();
  await expect(page.locator('.tt-sum')).toContainText('467 tests');
  await expect(page.locator('.tt-sum')).toContainText('1 failed · 1 flaky · 9 skipped · 1 disabled');

  const rows = page.locator('.tt-row');
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(0)).toContainText('columnstore/bugfixes.mcol-5512');
  await expect(rows.nth(0)).toContainText('result content mismatch');
  await expect(rows.nth(1)).toContainText("columnstore/basic.mcol-4740 'innodb'");

  await rows.nth(0).locator('.tt-head').click();
  await expect(rows.nth(0).locator('.tt-dot')).toHaveCount(20);
  await expect(rows.nth(0).locator('.tt-line.at')).toContainText('4 196 452');

  await page.getByRole('radio', { name: /All not passed/ }).click();
  await expect(rows).toHaveCount(12);
  await page.getByLabel('Find a test by name').fill('BIG-0');
  await expect(rows).toHaveCount(9);

  await page.getByLabel('Find a test by name').fill('');
  await page.getByRole('radio', { name: /Failed & flaky/ }).click();
  await expect(page.locator('.tt-foot')).toHaveText('455 passed, 9 skipped and 1 disabled are not listed');
  await page.getByRole('button', { name: /Open in log at line/ }).click();
  await expect(page.getByRole('tab', { name: 'Log', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(page).toHaveURL(new RegExp(`L=${CAUSE}`));
});

/** debian12-amd64 and ubuntu26.04-amd64 › cmapi-build of #4509: of go test without -v */
const P4509 = '/r/mariadb-corporation/mariadb-columnstore-engine/p/4509';
const GO_STEP = 9109000 + 4 * 36 + 5;
const GO_PASSED_STEP = 9109000 + 2 * 36 + 5;

test('the failed subtests of go test, their package, and that the tests that passed are not listed', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1100, height: 900 });
  await page.goto(`${P4509}?step=${GO_STEP}`);
  await page.getByRole('tab', { name: /Tests/ }).click();
  await expect(page.locator('.tt-sum')).toContainText('2 failed');
  await expect(page.locator('.tt-sum')).not.toContainText('tests');
  await expect(page.locator('.tt-foot')).toHaveText('tests that passed are not listed');

  const rows = page.locator('.tt-row');
  await expect(rows).toHaveCount(2);
  await expect(rows.nth(1).locator('.tt-suite')).toHaveText(
    'go.woodpecker-ci.org/woodpecker/v3/server/store/datastore.',
  );
  await expect(rows.nth(1).locator('.tt-name')).toHaveText(/datastore\.TestPipelineCheckoutBaseline\/v1\.2_a\.b$/);
  // a long name wraps: it is read whole, and stays in the row
  const name = await rows
    .nth(0)
    .locator('.tt-name')
    .evaluate((e) => [e.scrollWidth, e.clientWidth]);
  expect(name[0]).toBeLessThanOrEqual(name[1]!);

  await rows.nth(0).locator('.tt-head').click();
  await expect(rows.nth(0).locator('.tt-line.at')).toContainText('--- FAIL: TestPipelineCheckoutBaseline/a_push');
  await expect(rows.nth(0).locator('.tt-lines')).toContainText('Received unexpected error');
  await expect(rows.nth(0).locator('.tt-dot.k-unknown')).not.toHaveCount(0);
  await expect(rows.nth(0).locator('.tt-dot.k-ok')).toHaveCount(0);
  // what a row opens to is under it, the numbers of the lines beside them
  const box = async (at: string) => (await rows.nth(0).locator(at).first().boundingBox())!;
  const [head, lines, number] = [await box('.tt-head'), await box('.tt-lines'), await box('.tt-ln')];
  expect(lines.y).toBeGreaterThanOrEqual(head.y + head.height);
  expect(number.x).toBeGreaterThanOrEqual(lines.x);
});

test('a step of go test where none failed tells no number of tests', async ({ page }) => {
  await page.goto(`${P4509}?step=${GO_PASSED_STEP}`);
  const tab = page.getByRole('tab', { name: /Tests/ });
  await tab.click();
  await expect(tab).toHaveText('Tests');
  await expect(page.locator('.tt-sum')).toContainText('none failed');
  await expect(page.locator('.tt-calm')).toContainText('No test failed. The log does not list the tests that passed.');
});

test('a step whose log told no tests has no Tests tab', async ({ page }) => {
  // the step's clone: no MTR log
  await page.goto(`${P4518}?step=${9118000 + 36 + 1}`);
  await expect(page.getByRole('tab', { name: 'Details' })).toBeVisible();
  await expect(page.getByRole('tab', { name: /Tests/ })).toHaveCount(0);
});

test('the pipeline page leads to the tests of the first step with a failed test', async ({ page }) => {
  await page.goto(P4518);
  const entry = page.getByTestId('tests-entry');
  await expect(entry).toContainText('2 failed');
  await expect(entry).toContainText('2 flaky');
  await entry.click();
  await expect(page).toHaveURL(/tab=tests/);
  await expect(page.getByRole('tab', { name: /Tests/ })).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('.tt-row').first()).toContainText('columnstore/bugfixes.mcol-5512');
});
