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

// The title of the browser's tab: ten of them are told apart by it.
import { expect, test } from '@playwright/test';

const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine/';

test('the tab tells the state of the pipeline as it changes, and what is on each page', async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  await page.goto(REPO + 'p/4519');
  await expect(page).toHaveTitle(/^Running #4519 · MCOL-5520 Parallel hash join spill · mariadb-columnstore-engine/);
  await page.getByTestId('cancel').click();
  await page.getByTestId('cancel-yes').click();
  await expect(page).toHaveTitle(/^Canceled #4519 · /);
  await page.getByRole('link', { name: 'Pipelines', exact: true }).first().click();
  await expect(page).toHaveTitle('Pipelines · Stratim');
  await page.goBack();
  await expect(page).toHaveTitle(/^Canceled #4519 · /);
  await page.goto(REPO + 'p/99999');
  await expect(page.getByText('Not found')).toBeVisible();
  await expect(page).toHaveTitle(/^#99999 · /);
  await page.goto('/no/such/page');
  await expect(page).toHaveTitle('Nothing here · Stratim');
});
