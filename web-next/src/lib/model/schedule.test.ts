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
import { scheduleWords } from './schedule';

describe('scheduleWords', () => {
  it.each([
    ['30 2 * * *', 'Every day at 02:30'],
    ['0 3,15 * * *', 'Every day at 03:00 and 15:00'],
    ['0 7 * * 1', 'Mondays at 07:00'],
    // the server takes no 7 for Sunday
    ['0 7 * * 7', undefined],
    ['0 7 * * MON,wed', 'Mondays and Wednesdays at 07:00'],
    ['0 7 * * 0,1', 'Mondays and Sundays at 07:00'],
    ['0 10 * * 1-5', 'Weekdays at 10:00'],
    ['0 10 * * 6,0', 'Weekends at 10:00'],
    ['0 10 * * 0-6', 'Every day at 10:00'],
    ['0 2 * * 1#1', 'First Monday of the month at 02:00'],
    ['30 2 * * 0L', 'Last Sunday of the month at 02:30'],
    ['0 6 1 * *', 'On the 1st at 06:00'],
    ['0 6 2,11,23 * ?', 'On the 2nd, 11th and 23rd at 06:00'],
    ['0 6 L * *', 'On the last day of the month at 06:00'],
    ['15 * * * *', 'Every hour at :15'],
    ['0 * * * *', 'Every hour'],
    ['0 */6 * * *', 'Every 6 hours'],
    ['5 */6 * * *', 'Every 6 hours at :05'],
    ['*/10 * * * *', 'Every 10 minutes'],
    ['* * * * *', 'Every minute'],
    ['@daily', 'Every day at 00:00'],
    ['@weekly', 'Sundays at 00:00'],
    ['@monthly', 'On the 1st at 00:00'],
    ['@hourly', 'Every hour'],
    ['@every 5m', 'Every 5 minutes'],
    ['@every 1h0m0s', 'Every hour'],
    ['@every 1h30m', 'Every 90 minutes'],
  ])('says %s', (expression, words) => {
    expect(scheduleWords(expression)).toBe(words);
  });

  it.each([
    // the hours, or the minutes, between are not alike
    '0 */5 * * *',
    '*/7 * * * *',
    '0 6 1 1 *',
    '0 6 1 * 1',
    '0,30 6 * * *',
    '0 1-5 * * *',
    '0 6 * * 1,2,3,4',
    '0 6 15W * *',
    '0 6 0 * *',
    '0 24 * * *',
    '60 1 * * *',
    '0 5-1 * * *',
    '0 6 * * 9#1',
    '*/10 */2 * * *',
    '@every 90s',
    '@every ',
    '@yearly',
    '0 0 0 * * *',
    'CRON_TZ=Asia/Tokyo 0 6 * * *',
    '',
  ])('leaves %s an expression', (expression) => {
    expect(scheduleWords(expression)).toBeUndefined();
  });
});
