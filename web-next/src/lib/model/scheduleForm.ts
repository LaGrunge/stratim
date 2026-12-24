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

// A schedule chosen in words, and its expression. What is wrong with an
// expression is told by the server: here one is either of the words, or not.

export type Kind = 'day' | 'days' | 'hours' | 'month';
export const KINDS: readonly (readonly [Kind, string])[] = [
  ['day', 'Every day'],
  ['days', 'Some days'],
  ['hours', 'Every few hours'],
  ['month', 'Every month'],
];

/** The hours a day can be divided by: the times are then the same each day. */
export const EVERY = [1, 2, 3, 4, 6, 8, 12] as const;

/** A choice of each kind: another kind keeps what the first one had. */
export interface Words {
  kind: Kind;
  /** as it is typed: see timeOf */
  time: string;
  /** 0 is Sunday */
  days: readonly number[];
  every: number;
  /** the day of the month, or which of its Sundays; 0 is the last */
  nth: number;
  /** none: any day */
  weekday?: number;
}

export const USUAL: Words = { kind: 'day', time: '02:30', days: [1], every: 6, nth: 1 };

const p2 = (n: number) => String(n).padStart(2, '0');

/** The hour and the minute of "2:30", "02:30", "0230" or "7"; undefined when it is no time. */
export function timeOf(text: string): readonly [number, number] | undefined {
  const m = /^\s*(\d{1,2})(?::?(\d{2}))?\s*$/.exec(text);
  if (!m) return undefined;
  const [hour, minute] = [Number(m[1]), Number(m[2] ?? 0)];
  return hour < 24 && minute < 60 ? [hour, minute] : undefined;
}

/** "02:30" of whatever was typed; that itself when it is no time. */
export function timeText(text: string): string {
  const at = timeOf(text);
  return at ? `${p2(at[0])}:${p2(at[1])}` : text;
}

/** The most of `nth`: a month has five Mondays at most. */
export const mostNth = (w: Words) => (w.weekday === undefined ? 31 : 5);

/** The expression of the words; undefined while they say nothing yet: no time, no day. */
export function expressionOf(w: Words): string | undefined {
  const at = timeOf(w.time);
  if (!at) return undefined;
  const [hour, minute] = at;
  switch (w.kind) {
    case 'day':
      return `${minute} ${hour} * * *`;
    case 'days':
      return w.days.length ? `${minute} ${hour} * * ${[...w.days].sort((a, b) => a - b).join(',')}` : undefined;
    case 'hours': {
      // from 08:00 every 6 hours is also at 02:00
      const first = hour % w.every;
      const hours = w.every === 1 ? '*' : first ? `${first}-23/${w.every}` : `*/${w.every}`;
      return `${minute} ${hours} * * *`;
    }
    case 'month':
      if (w.weekday === undefined) return `${minute} ${hour} ${w.nth || 'L'} * *`;
      return `${minute} ${hour} * * ${w.weekday}${w.nth ? '#' + w.nth : 'L'}`;
  }
}

const NUMBER = /^\d+$/;
const within = (text: string, from: number, to: number) =>
  NUMBER.test(text) && Number(text) >= from && Number(text) <= to ? Number(text) : undefined;

/** 1-5, or 1,3 */
function daysOf(field: string): number[] | undefined {
  const out = new Set<number>();
  for (const part of field.split(',')) {
    const [from, to = from, more] = part.split('-').map((d) => within(d, 0, 6));
    if (more !== undefined || from === undefined || to === undefined || from > to) return undefined;
    for (let d = from; d <= to; d++) out.add(d);
  }
  return [...out];
}

/** The words of an expression; undefined when they cannot say it. What it does not tell is as it was. */
export function wordsOf(expression: string, was: Words = USUAL): Words | undefined {
  const fields = expression.trim().split(/\s+/);
  if (fields.length !== 5) return undefined;
  const [minutes, hours, date, month, day] = fields as [string, string, string, string, string];
  const minute = within(minutes, 0, 59);
  if (minute === undefined || month !== '*') return undefined;
  const at = (hour: number) => `${p2(hour)}:${p2(minute)}`;

  const step = /^(?:\*|(\d+)-23)\/(\d+)$/.exec(hours);
  if (step || hours === '*') {
    const every = Number(step?.[2] ?? 1);
    const first = Number(step?.[1] ?? 0);
    if (date !== '*' || day !== '*' || !(EVERY as readonly number[]).includes(every) || first >= every)
      return undefined;
    return { ...was, kind: 'hours', every, time: at(first) };
  }

  const hour = within(hours, 0, 23);
  if (hour === undefined) return undefined;
  const time = at(hour);
  if (date === '*' && day === '*') return { ...was, kind: 'day', time };
  if (day === '*') {
    const nth = date === 'L' ? 0 : within(date, 1, 31);
    return nth === undefined ? undefined : { ...was, kind: 'month', nth, weekday: undefined, time };
  }
  if (date !== '*') return undefined;
  const one = /^([0-6])(?:#([1-5])|L)$/.exec(day);
  if (one) return { ...was, kind: 'month', weekday: Number(one[1]), nth: Number(one[2] ?? 0), time };
  const days = daysOf(day);
  return days && { ...was, kind: 'days', days, time };
}
