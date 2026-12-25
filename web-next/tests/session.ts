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

import { expect, type Page } from '@playwright/test';

/** Who is signed in: out=1 nobody, csrf= another session (POST /__fixture/login). */
export const session = (page: Page, given = '') => page.request.post('/__fixture/login?' + given);
/** The notice that nobody is signed in by now, over the page. */
export const outNotice = (page: Page) => page.locator('.over-out').last();

/** The user comes back to the window, whose session ended: what the page reads is refused. */
export async function endsWhileAway(page: Page) {
  await session(page, 'out=1');
  await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')));
  await expect(outNotice(page)).toContainText('What is on this page stays. You are signed out');
}

/** ... and then from the tab somebody signed in in. */
export async function signsInElsewhere(page: Page) {
  await session(page, 'csrf=another');
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await expect(page.locator('.over-out')).toHaveCount(0);
}
