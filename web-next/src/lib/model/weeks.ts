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

// Series by day in weeks of seven, of which the first days may not be counted.

export const WEEK = 7;

export interface Week {
  /** the index of its first day */
  first: number;
  /** its days counted in full: 7, fewer, or none */
  days: number;
  /** the sum of those days */
  sum: number;
}

export const sum = (a: readonly number[]) => a.reduce((x, y) => x + y, 0);

/** The weeks of a series, the oldest first: only the days counted in full are summed. */
export function weeksOf(series: readonly number[], counted: number): Week[] {
  const out: Week[] = [];
  for (let first = 0; first < series.length; first += WEEK) {
    const from = Math.min(first + WEEK, Math.max(first, counted));
    out.push({ first, days: first + WEEK - from, sum: sum(series.slice(from, first + WEEK)) });
  }
  return out;
}

/** The last week and the one before it; null for one not counted in full. */
export function lastWeeks(series: readonly number[], counted: number): [number | null, number | null] {
  const whole = weeksOf(series, counted).map((w) => (w.days === WEEK ? w.sum : null));
  return [whole.at(-1) ?? null, whole.at(-2) ?? null];
}
