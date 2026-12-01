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

// Screenshots for comparison with the mockups, at 1920×1080 ×2:
//   node tests/screenshots.ts <out dir> <base URL> <themes, comma-separated> [list|pipeline|all]
// "pipeline" takes the failed pipeline's overview, its failed step opened at
// the cause, and the running pipeline with a running step open.
import { chromium } from '@playwright/test';
import { mkdirSync } from 'node:fs';

const out = process.argv[2] ?? 'screenshots';
const base = process.argv[3] ?? 'http://127.0.0.1:8787';
const themes = (process.argv[4] ?? 'graphite').split(',');
const what = process.argv[5] ?? 'all';
const REPO = '/r/mariadb-corporation/mariadb-columnstore-engine';
mkdirSync(out, { recursive: true });

const browser = await chromium.launch();
for (const theme of themes) {
  const page = await browser.newPage({ viewport: { width: 1920, height: 1080 }, deviceScaleFactor: 2 });
  await page.addInitScript((t) => localStorage.setItem('stratim.theme', t), theme);
  await page.request.post(base + '/__fixture/reset');
  if (what !== 'pipeline') {
    await page.goto(base + '/pipelines');
    await page.getByTestId('pipeline-4518').waitFor();
    await page.evaluate(() => document.fonts.ready);
    // the selected row of the mockup: two moves down from the top
    for (let i = 0; i < 6; i++) await page.keyboard.press('j');
    await page.waitForTimeout(600);
    await page.screenshot({ path: `${out}/${theme}.png` });
  }
  if (what !== 'list') {
    await page.goto(base + REPO + '/p/4518');
    await page.getByTestId('first-cause').waitFor();
    await page.getByTestId('runs').waitFor();
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${out}/pipeline-${theme}.png` });
    await page.getByTestId('open-log-at-cause').click();
    await page.locator('.ln.hit').waitFor();
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${out}/pipeline-open-${theme}.png` });
    // the running pipeline once a step failed on it (the fixture fails one on rocky9-arm64),
    // then the running step of rocky9-amd64 open
    await page.goto(base + REPO + '/p/4519');
    await page.getByTestId('first-cause').locator('.ex .hit').waitFor({ timeout: 60_000 });
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${out}/pipeline-running-${theme}.png` });
    await page.locator('.wf .row', { hasText: 'rocky9-amd64' }).click();
    await page.locator('.ln').first().waitFor();
    await page.waitForTimeout(1200);
    await page.screenshot({ path: `${out}/pipeline-running-open-${theme}.png` });
  }
  await page.close();
}
await browser.close();
console.log('wrote', out);
