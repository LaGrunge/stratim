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

// The errors of a pipeline itself, against the fixture server: #3999 did not
// run (no workflow, the server's error, a warning of its config); #4502 ran
// green with one warning.
import { test, expect } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
const SECRET = 'secret "aws_access_key_id" is not allowed to be used with pipeline event "push"';

test.beforeEach(async ({ page }) => {
  await page.request.post('/__fixture/reset');
});

test('a pipeline that did not run tells its error, then its warnings', async ({ page }) => {
  await page.goto(REPO + '/p/3999');
  const block = page.getByTestId('pipeline-errors');
  await expect(block).toContainText('Did not run');
  await expect(block).toContainText('Pipeline error');
  await expect(block.locator('li').first()).toContainText('generic');
  await expect(block.locator('li').first()).toContainText(SECRET);
  // the warning below the error, where it is, with its docs
  const warn = block.locator('.wl');
  await expect(warn).toContainText('1 warning');
  await expect(warn).not.toContainText('it ran all the same');
  // nothing ran: no step bar nor counts, the block right under the header
  await expect(page.getByTestId('step-bar')).toHaveCount(0);
  await expect(page.getByText('0 steps in 0 workflows')).toHaveCount(0);
  await expect(warn).toContainText('deprecation');
  await expect(warn).toContainText('.woodpecker/package.yaml › steps.publish.secrets');
  await expect(warn.getByRole('link', { name: 'docs' })).toHaveAttribute('href', /^https:\/\/woodpecker-ci\.org\//);
  // its warnings are told in the block, not by a chip; no empty workflows card
  await expect(page.getByTestId('warnings-chip')).toHaveCount(0);
  await expect(page.locator('.sec.wf')).toHaveCount(0);
  // nothing failed to restart: all of it runs again, by the button or r
  const restart = page.getByTestId('restart');
  await expect(restart).toContainText('Restart');
  await expect(restart).not.toContainText('Restart failed');
  // r does the same: a full restart
  const post = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/restart'));
  await page.keyboard.press('r');
  expect((await post).postDataJSON()).toMatchObject({ failed_only: false });
});

test('a pipeline that ran with a warning has a chip that opens it', async ({ page }) => {
  await page.goto(REPO + '/p/4502');
  const chip = page.getByTestId('warnings-chip');
  await expect(chip).toHaveText('1 warning');
  await expect(chip).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByTestId('pipeline-warnings')).toHaveCount(0);
  await chip.click();
  await expect(chip).toHaveAttribute('aria-expanded', 'true');
  const warn = page.getByTestId('pipeline-warnings');
  await expect(warn).toContainText('it ran all the same');
  await expect(warn).toContainText('bad habit');
  await expect(warn).toContainText('"privileged" is not needed');
  await expect(warn).toContainText('.woodpecker/build.yaml › steps.build');
  await chip.click();
  await expect(page.getByTestId('pipeline-warnings')).toHaveCount(0);
  // a pipeline without warnings has no chip
  await page.goto(REPO + '/p/4518');
  await page.getByTestId('first-cause').waitFor();
  await expect(page.getByTestId('warnings-chip')).toHaveCount(0);
});

test('the list tells the error of a pipeline that did not run as its cause line', async ({ page }) => {
  await page.goto('/pipelines?branch=feat/broken-config');
  const row = page.getByTestId('pipeline-3999');
  await expect(row.getByTestId('pipeline-error')).toContainText('did not run');
  await expect(row.getByTestId('pipeline-error')).toContainText(SECRET);
});
