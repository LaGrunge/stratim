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

// User-timing marks the budget tests read (tests/budgets.spec.ts). They are
// set only in a build made for them (VITE_PERF_MARKS=1, pnpm build:fixtures)
// or when a page sets window.__stratimPerf; otherwise every call is a no-op.

const enabled =
  import.meta.env.VITE_PERF_MARKS === '1' ||
  (typeof window !== 'undefined' && (window as { __stratimPerf?: boolean }).__stratimPerf === true);

/** Marks kept at most; the oldest go first. */
const MAX_MARKS = 500;
let count = 0;

export function mark(name: string): void {
  if (!enabled) return;
  if (++count > MAX_MARKS) {
    performance.clearMarks();
    count = 1;
  }
  performance.mark(name);
}

/** Marks name once the frame now being built is painted. */
export function markPainted(name: string): void {
  if (!enabled) return;
  requestAnimationFrame(() => setTimeout(() => mark(name), 0));
}

const once = new Set<string>();
export function markOnce(name: string): void {
  if (!enabled || once.has(name)) return;
  once.add(name);
  markPainted(name);
}
