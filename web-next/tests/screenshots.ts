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

// Screenshots in fixture mode, 1920×1080, to compare with the mockups:
//   node tests/screenshots.ts <out dir> [base url] [themes, comma-separated] [list|pipeline|all]
import { chromium } from '@playwright/test';
import { mkdirSync } from 'node:fs';

const out = process.argv[2] ?? 'screenshots';
const base = process.argv[3] ?? 'http://127.0.0.1:8787';
const themes = (process.argv[4] ?? 'graphite').split(',');
const what = process.argv[5] ?? 'all';
const pipeline = '/r/mariadb-corporation/mariadb-columnstore-engine/p/4518';
mkdirSync(out, { recursive: true });

const browser = await chromium.launch();
for (const theme of themes) {
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: 2 });
  await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
  if (what !== 'pipeline') {
    await page.request.post(base + '/__fixture/reset');
    await page.goto(base + '/pipelines');
    await page.getByTestId('pipeline-4518').waitFor();
    await page.evaluate(() => document.fonts.ready);
    // the selected row of the mockup: two moves down from the top
    for (let i = 0; i < 6; i++) await page.keyboard.press('j');
    await page.waitForTimeout(600);
    await page.screenshot({ path: `${out}/${theme}.png` });
  }
  if (what !== 'list') {
    await page.goto(base + pipeline);
    await page.getByTestId('first-cause').waitFor();
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${out}/pipeline-${theme}.png` });
    await page.getByTestId('open-log-at-cause').click();
    await page.locator('.ln.hit').waitFor();
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${out}/pipeline-open-${theme}.png` });
  }
  await page.close();
}
await browser.close();
console.log('wrote', out);
