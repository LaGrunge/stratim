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

import { count } from '../format';

export const WEEK = 7;
const DAY_MS = 86_400_000;

/** The days a report is of, and from which on they are counted in full. */
export interface Counted {
  /** YYYY-MM-DD, the oldest first */
  dates: string[];
  /** the index of the first day counted in full, with all after it: dates.length when there is none */
  counted: number;
  /** the server still counts days from before it began to */
  counting: boolean;
}

/** Why a day has no numbers; idle: there was nothing to count, so none is missing. */
export interface Gap {
  words: string;
  idle?: boolean;
}

/** The days from one to another, both of them. */
export function datesOf(from: string | undefined, to: string | undefined): string[] {
  const a = Date.parse(from ?? '');
  const n = Math.round((Date.parse(to ?? '') - a) / DAY_MS) + 1;
  return Number.isFinite(n) && n > 0
    ? Array.from({ length: n }, (_, i) => new Date(a + i * DAY_MS).toISOString().slice(0, 10))
    : [];
}

/** The index of the first day counted in full. */
export function countedFrom(dates: readonly string[], since: string | undefined): number {
  if (!since) return dates.length;
  const i = dates.findIndex((d) => d >= since);
  return i < 0 ? dates.length : i;
}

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

/** The last n days (all without it) as far as they are counted: these 28 days, the last 14 days, the 3 days counted so far. */
export function daysSaid(s: Counted, n = s.dates.length): string {
  const all = s.dates.length;
  const whole = Math.min(n, all - s.counted);
  if (whole < n) return `the ${count(whole, 'day')} counted${s.counting ? ' so far' : ''}`;
  return n < all ? `the last ${n} days` : `these ${n} days`;
}
