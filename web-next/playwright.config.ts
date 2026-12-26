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

import { defineConfig } from '@playwright/test';

// The budget tests run the production build against the fixture server.
const PORT = Number(process.env.E2E_PORT ?? 8788);
/** In CI (next-e2e-…) the step has built dist-fixtures/ right before. */
const CI = !!process.env.CI;

export default defineConfig({
  testDir: 'tests',
  testMatch: '*.spec.ts',
  // one at a time: the tests share the fixture server's live pipeline, and time the pages
  workers: 1,
  retries: CI ? 1 : 0,
  forbidOnly: CI,
  timeout: 60_000,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    viewport: { width: 1920, height: 1080 },
  },
  projects: [
    { name: 'chromium', use: { browserName: 'chromium' } },
    // tells of the history in another order
    { name: 'firefox', use: { browserName: 'firefox' }, testMatch: 'back.spec.ts' },
    // an iPhone's; it needs packages of the system, which the image of CI has
    ...(CI
      ? [
          {
            name: 'webkit',
            use: { browserName: 'webkit' as const },
            testMatch:
              /(agents|back|cli-auth|cron-form|crons|forges|live|log-groups|log-links|login|menus|people|phone|phone-lists|phone-map|phone-pipeline|pull-failing|queue|recover|registries|repository|run|second-click|secrets|settings|settings-fields|settings-places|settings-search|text-file|titles|tokens|turn-on)\.spec\.ts/,
          },
        ]
      : []),
  ],
  webServer: {
    // built here (in CI by the step itself), with the marks the tests read: never a stale or
    // unmarked build; in dist-fixtures/, so that dist/ stays the one the server embeds
    command: `${CI ? '' : 'pnpm build:fixtures && '}node fixtures/server.ts --static dist-fixtures`,
    timeout: 180_000,
    url: `http://127.0.0.1:${PORT}/api/v2/pipelines?repo=2`,
    env: { PORT: String(PORT), LIVE_TICK_MS: '150' },
    reuseExistingServer: false,
  },
});
