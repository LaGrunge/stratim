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

// A workflow none of the connected agents is able to take says so in its row, which
// stays whole in the window of a phone.
import { test, expect } from '@playwright/test';

for (const width of [360, 390]) {
  test(`a workflow no agent takes, at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.route(/\/api\/v2\/pipelines\/\d+$/, async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      const names = ['amd64', 'a-rather-long-name-of-a-workflow', 'arm64'];
      names.forEach((name, i) => {
        const { id, steps } = json.workflows[i];
        for (const s of steps) Object.assign(s, { status: 'pending', started_at: undefined, duration_s: undefined });
        const waiting = { reason: 'no_capable_agent', message: 'no agent with inputs' };
        json.workflows[i] = { id, name, steps, status: 'pending', variant: 'debian-12 amd64 asan', waiting };
      });
      await route.fulfill({ response, json });
    });
    await page.goto('/r/mariadb-corporation/mariadb-columnstore-engine/p/4519');
    const rows = page.locator('[data-testid^="workflow-"]', { hasText: 'no agent' });
    await expect(rows).toHaveCount(3);
    for (const row of await rows.all()) {
      const box = (await row.boundingBox())!;
      const end = (await row.locator('.chev').boundingBox())!;
      const tag = (await row.getByText('no agent').boundingBox())!;
      expect(end.x + end.width, 'the arrow is in the row').toBeLessThanOrEqual(box.x + box.width);
      expect(end.x, 'beside the tag').toBeGreaterThanOrEqual(tag.x + tag.width);
      expect(Math.abs(end.y + end.height / 2 - (tag.y + tag.height / 2)), 'on its line').toBeLessThan(12);
      expect((await row.locator('.nm').boundingBox())!.width).toBeGreaterThan(90);
    }
    await rows.first().scrollIntoViewIfNeeded();
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/no-agent-${width}.png` });
  });
}
