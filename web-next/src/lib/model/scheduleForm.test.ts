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

import { describe, expect, it } from 'vitest';
import { expressionOf, timeOf, timeText, USUAL, wordsOf, type Words } from './scheduleForm';

const words = (w: Partial<Words>): Words => ({ ...USUAL, ...w });

describe('a schedule in words', () => {
  it.each<[string, Partial<Words>]>([
    ['30 2 * * *', { kind: 'day' }],
    ['0 7 * * 1', { kind: 'days', time: '07:00', days: [1] }],
    ['0 10 * * 1,2,3', { kind: 'days', time: '10:00', days: [1, 2, 3] }],
    ['30 2-23/6 * * *', { kind: 'hours', every: 6 }],
    ['5 */4 * * *', { kind: 'hours', every: 4, time: '00:05' }],
    ['15 * * * *', { kind: 'hours', every: 1, time: '00:15' }],
    ['30 2 1 * *', { kind: 'month', nth: 1 }],
    ['30 2 L * *', { kind: 'month', nth: 0 }],
    ['30 2 * * 0L', { kind: 'month', nth: 0, weekday: 0 }],
    ['30 2 * * 1#2', { kind: 'month', nth: 2, weekday: 1 }],
  ])('%s, there and back', (expression, w) => {
    expect(wordsOf(expression)).toEqual(words(w));
    expect(expressionOf(words(w))).toBe(expression);
  });

  it('takes a range of days', () => expect(wordsOf('0 10 * * 1-3')?.days).toEqual([1, 2, 3]));

  it('begins the hours from the first of the day', () =>
    expect(expressionOf(words({ kind: 'hours', every: 6, time: '08:15' }))).toBe('15 2-23/6 * * *'));

  it('keeps what the expression does not tell', () =>
    expect(wordsOf('0 1 * * *', words({ kind: 'days', days: [3] }))).toEqual(words({ time: '01:00', days: [3] })));

  it.each(['', '@daily', '0,30 2 * * *', '0 25 * * *', '60 2 * * *', '0 */5 * * *', '0 8-23/6 * * *', '0 2 1 1 *'])(
    'cannot say %s',
    (expression) => expect(wordsOf(expression)).toBeUndefined(),
  );
  it.each(['0 2 1 * 1', '0 2 * * 7', '0 2 0 * *', '0 2 32 * *', '0 2 * * MON', '0 2 * * 5-1', '0 2 * *'])(
    'nor %s',
    (expression) => expect(wordsOf(expression)).toBeUndefined(),
  );

  it('says nothing without a time or a day', () => {
    expect(expressionOf(words({ time: '25:00' }))).toBeUndefined();
    expect(expressionOf(words({ kind: 'days', days: [] }))).toBeUndefined();
  });
});

describe('a time', () => {
  it.each([
    ['2:30', '02:30'],
    ['0230', '02:30'],
    ['230', '02:30'],
    [' 7 ', '07:00'],
    ['23:59', '23:59'],
  ])('%s is %s', (typed, time) => expect(timeText(typed)).toBe(time));
  it.each(['', '24:00', '12:60', '12:3', 'noon'])('%s is none', (typed) => {
    expect(timeOf(typed)).toBeUndefined();
    expect(timeText(typed)).toBe(typed);
  });
});
