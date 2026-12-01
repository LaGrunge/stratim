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

// User-timing marks the budget tests read (tests/budgets.spec.ts). They cost
// nothing worth measuring and stay in production builds: the same numbers can
// be read from a real browser's performance panel.

export function mark(name: string): void {
  performance.mark(name);
}

/** Marks name once the frame now being built is painted. */
export function markPainted(name: string): void {
  requestAnimationFrame(() => setTimeout(() => performance.mark(name), 0));
}

const once = new Set<string>();
export function markOnce(name: string, painted = true): void {
  if (once.has(name)) return;
  once.add(name);
  if (painted) markPainted(name);
  else mark(name);
}
