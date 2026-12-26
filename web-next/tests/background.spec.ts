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
// A service of a workflow, or a detached step.
import { test, expect } from '@playwright/test';

const UNIT = 9118 * 1000 + 4;

test('a step that runs beside the others is told as such', async ({ page }) => {
  await page.request.post('/__fixture/reset?live=0');
  // wherever an answer has it
  await page.route(/\/api\/v2\/pipelines[/?]/, async (route) => {
    const res = await route.fetch();
    if (!res.headers()['content-type']?.includes('json')) return route.fulfill({ response: res });
    const json = JSON.parse(await res.text(), (_, v) =>
      v?.id === UNIT && v.workflow ? { ...v, background: true } : v,
    );
    await route.fulfill({ response: res, json });
  });
  await page.goto(`/r/mariadb-corporation/mariadb-columnstore-engine/p/4518?step=${UNIT}`);
  await expect(page.locator(`#tree-s${UNIT}`)).toContainText('background');
  await page.getByRole('tab', { name: 'Details' }).click();
  await expect(page.getByText('Runs beside the other steps, and is stopped once they end')).toBeVisible();
});
