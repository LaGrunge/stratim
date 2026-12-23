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

/** The limit of the page tests for them, a third above what the pages take; for limitHere. */
export const LIMIT_AT_4X = 150;

/**
 * What the fixed work takes with the CPU 4× slower where the limits were set,
 * in ms: a 32-core x86 machine half busy, the Chromium of Playwright 1.65.1.
 */
const WORK_AT_4X = 11;
/** Work this fast is done without the CPU 4× slower. */
const NOT_SLOWED = 5;
/** On a machine slower than this many times no time tells anything of a page. */
const TOO_SLOW = 2.5;

/**
 * How many times slower the machine is now than where the limits were set, at
 * least 1, by a fixed piece of work in the page with the CPU 4× slower. A CI
 * agent that is slow or busy is no slower page. Ask right beside the measure it
 * is for. The perf workflow, which has a machine to itself, compares with main
 * without this.
 */
export async function slowness(page: Page): Promise<number> {
  const took = await page.evaluate(() => {
    const work = () => {
      const start = performance.now();
      const rows = Array.from({ length: 6000 }, (_, i) => ({
        id: (i * 7919) % 6007,
        name: `row ${i}`,
        tags: [i, i + 1],
      }));
      const read = JSON.parse(JSON.stringify(rows)) as typeof rows;
      read.sort((x, y) => x.id - y.id);
      const box = document.createElement('div');
      for (const r of read.slice(0, 600))
        box.append(Object.assign(document.createElement('p'), { textContent: r.name }));
      return performance.now() - start;
    };
    work(); // not yet compiled
    return Array.from({ length: 7 }, work).sort((x, y) => x - y)[3]!;
  });
  const slower = Math.max(1, took / WORK_AT_4X);
  console.log(
    `  this machine: ${took.toFixed(1)} ms of work, ${slower.toFixed(2)}× the time where the limits were set`,
  );
  if (took < NOT_SLOWED) throw new Error(`the CPU is not 4× slower: the work took ${took.toFixed(1)} ms`);
  if (slower > TOO_SLOW) throw new Error(`the machine is too slow to time a page: ${slower.toFixed(1)}×`);
  return slower;
}

/** A limit of a time with the CPU 4× slower, on the machine as it is now. */
export const limitHere = async (page: Page, limit: number): Promise<number> => limit * (await slowness(page));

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
