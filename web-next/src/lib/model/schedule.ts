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

// When a cron runs, in words: "Every day at 02:30" of "30 2 * * *". What the
// words cannot say stays an expression.

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const SHORT = DAYS.map((d) => d.slice(0, 3).toLowerCase());
const NTH = ['First', 'Second', 'Third', 'Fourth', 'Fifth'];
const NAMED: Record<string, string> = {
  '@hourly': '0 * * * *',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@weekly': '0 0 * * 0',
  '@monthly': '0 0 1 * *',
};
/** More times or days than this in a row read worse than the expression. */
const MOST = 3;

const pad = (n: number) => String(n).padStart(2, '0');
const list = (of: readonly string[]) =>
  of.length < 2 ? (of[0] ?? '') : `${of.slice(0, -1).join(', ')} and ${of.at(-1)}`;

/** The numbers of a field without steps, in their order; undefined when it is something else. */
function numbers(field: string, max: number, read = (s: string) => (/^\d+$/.test(s) ? Number(s) : NaN)) {
  const out = new Set<number>();
  for (const part of field.split(',')) {
    const [from, to = from, more] = part.split('-').map(read);
    if (more !== undefined || from === undefined || to === undefined || !(from <= to && to <= max)) return undefined;
    for (let n = from; n <= to; n++) out.add(n);
  }
  return [...out].sort((a, b) => a - b);
}

const weekday = (s: string) => {
  const at = SHORT.indexOf(s.toLowerCase());
  return at >= 0 ? at : /^[0-6]$/.test(s) ? Number(s) : NaN;
};

/** 6 of a star with a step that fits a whole hour or day: the steps between are then all alike. */
function step(field: string, whole: number): number | undefined {
  const n = Number(/^\*\/(\d+)$/.exec(field)?.[1]);
  return n > 0 && n < whole && whole % n === 0 ? n : undefined;
}

function ordinal(n: number): string {
  const end = n % 100 > 10 && n % 100 < 14 ? 0 : n % 10;
  return n + (['th', 'st', 'nd', 'rd'][end] ?? 'th');
}

/** "Mondays", "Weekdays", "First Monday of the month"; undefined when there is no short way to say it. */
function daysOf(field: string): string | undefined {
  const one = /^(\w+)#([1-5])$/.exec(field);
  const last = /^(\w+)L$/i.exec(field);
  if (one || last) {
    const day = DAYS[weekday((one ?? last)![1]!)];
    return day && `${one ? NTH[Number(one[2]) - 1] : 'Last'} ${day} of the month`;
  }
  const days = numbers(field, 6, weekday);
  if (!days) return undefined;
  if (days.length === 7) return 'Every day';
  if (days.join() === '1,2,3,4,5') return 'Weekdays';
  if (days.join() === '0,6') return 'Weekends';
  // a week begins on Monday
  const named = [...days].sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7)).map((d) => DAYS[d]! + 's');
  return named.length <= MOST ? list(named) : undefined;
}

/** "Every 5 minutes" of "@every 5m". */
function interval(text: string): string | undefined {
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:0s)?$/.exec(text);
  const minutes = Number(m?.[1] ?? 0) * 60 + Number(m?.[2] ?? 0);
  if (!minutes) return undefined;
  const [n, unit] = minutes % 60 ? [minutes, 'minute'] : [minutes / 60, 'hour'];
  return n === 1 ? `Every ${unit}` : `Every ${n} ${unit}s`;
}

/** The words of a schedule; undefined when only its expression says it. */
export function scheduleWords(expression: string): string | undefined {
  const text = expression.trim();
  if (/^@every\s/.test(text)) return interval(text.slice(6).trim());
  const fields = (NAMED[text] ?? text).replaceAll('?', '*').split(/\s+/);
  if (fields.length !== 5) return undefined;
  const [minute, hour, date, month, day] = fields as [string, string, string, string, string];
  if (month !== '*' || (date !== '*' && day !== '*')) return undefined;
  const daily = date === '*' && day === '*';

  const minutes = numbers(minute, 59);
  if (hour === '*' || hour.startsWith('*/')) {
    if (!daily) return undefined;
    if (hour === '*' && minute === '*') return 'Every minute';
    const each = hour === '*' ? step(minute, 60) : undefined;
    if (each) return each === 1 ? 'Every minute' : `Every ${each} minutes`;
    const hours = hour === '*' ? 1 : step(hour, 24);
    if (!hours || minutes?.length !== 1) return undefined;
    const every = hours === 1 ? 'Every hour' : `Every ${hours} hours`;
    return minutes[0] ? `${every} at :${pad(minutes[0])}` : every;
  }

  const hours = numbers(hour, 23);
  if (!hours || minutes?.length !== 1 || hours.length > MOST) return undefined;
  const at = ' at ' + list(hours.map((h) => `${pad(h)}:${pad(minutes[0]!)}`));
  if (daily) return 'Every day' + at;
  if (day !== '*') {
    const days = daysOf(day);
    return days && days + at;
  }
  if (date === 'L') return 'On the last day of the month' + at;
  const dates = numbers(date, 31);
  return dates && dates.length <= MOST && dates[0]! > 0 ? `On the ${list(dates.map(ordinal))}${at}` : undefined;
}
