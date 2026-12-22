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

// How the page tests tell their speed measures: a line "BUDGET <name>
// <value> (budget <limit>)" in the log, and with BUDGETS_OUT set a JSON line
// appended there for the perf workflow (scripts/perf-ui.sh), which gates the
// median of its runs on gate and compares it with main's.
import { appendFileSync } from 'node:fs';
import type { Page } from '@playwright/test';

/**
 * The gate of the budgets of about 100 ms with the CPU 4× slower, until U4b
 * makes room under them: the median of the runs may be at most this.
 */
export const GATE_AT_4X = 130;

/**
 * Tells a measure. limit is its budget; gate the most the perf workflow
 * lets its median be (the least, for fps), the limit unless told.
 */
export function report(name: string, value: number, limit: number, unit = 'ms', gate = limit) {
  console.log(`BUDGET ${name} ${value.toFixed(1)}${unit} (budget ${limit}${unit})`);
  const out = process.env.BUDGETS_OUT;
  if (out) appendFileSync(out, JSON.stringify({ name, value, unit, budget: gate }) + '\n');
}

/** The startTime of the last mark of the name, waiting for it. */
export async function markAt(page: Page, name: string): Promise<number> {
  const h = await page.waitForFunction(
    (n) => {
      const all = performance.getEntriesByName(n, 'mark');
      return all.length ? all[all.length - 1]!.startTime : null;
    },
    name,
    { timeout: 20_000 },
  );
  return (await h.jsonValue()) as number;
}
