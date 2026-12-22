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

// Dates, times and numbers as words, for the reports. Without Intl: its
// first call loads ICU data.

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

/** 2026-12-02 → Dec 2 */
export function dayName(date: string): string {
  return `${MONTHS[Number(date.slice(5, 7)) - 1]} ${Number(date.slice(8, 10))}`;
}
/** Whether it is a day there is, as YYYY-MM-DD: 2026-02-30 is not. */
export function isDay(s: string): boolean {
  const at = /^\d{4}-\d\d-\d\d$/.test(s) ? Date.parse(s + 'T00:00:00Z') : NaN;
  return Number.isFinite(at) && new Date(at).toISOString().startsWith(s);
}

export const weekday = (date: string) => WEEKDAYS[new Date(date).getUTCDay()]!;

/** Mon, Dec 22 */
export const dayTitle = (date: string) => `${weekday(date)}, ${dayName(date)}`;

/** Agent time: 168h, 9.4h, 12m */
export function hours(s: number): string {
  if (s >= 9.95 * 3600) return Math.round(s / 3600) + 'h';
  if (s >= 59.5 * 60) return (s / 3600).toFixed(1) + 'h';
  return s > 0 && s < 30 ? '<1m' : Math.round(s / 60) + 'm';
}

const p2 = (n: number) => String(n).padStart(2, '0');
const minutes = (s: number) => (s >= 60 ? `${Math.floor(s / 60)}m ${p2(s % 60)}s` : s + 's');

/** How long a run takes: 1h 47m, 45m, 6m 47s, 12s; none is – */
export function long(s: number | null | undefined): string {
  if (s === null || s === undefined) return '–';
  const r = Math.round(s);
  const m = Math.round(r / 60);
  if (m >= 60) return `${Math.floor(m / 60)}h ${p2(m % 60)}m`;
  return r >= 600 ? m + 'm' : minutes(r);
}

/** Two durations told to differ: with their seconds when they would read the same. */
export function longPair(a: number, b: number): [string, string] {
  const [x, y] = [long(a), long(b)];
  return x === y ? [minutes(Math.round(a)), minutes(Math.round(b))] : [x, y];
}

/** 1 day, 3 days */
export const count = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`;
