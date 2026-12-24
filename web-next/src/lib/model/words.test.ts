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
import { clock, human, num, removedLog, splitTicket, statusWord } from './words';

it('statusWord names a status it does not know as the server does', () => {
  expect(statusWord('frozen', 'unknown')).toBe('frozen');
  expect(statusWord('failure', 'fail')).toBe('Failed');
});

it('removedLog tells of a log the server deleted by its age, of no other', () => {
  const log = { line_count: 0, expired_at: '2026-12-24T10:00:00Z', kept_days: 90 };
  expect(removedLog(log)).toEqual({
    short: 'removed after 90 days',
    full: 'The log was removed after 90 days, on 2026-12-24.',
  });
  expect(removedLog({ ...log, kept_days: 1 })?.short).toBe('removed after 1 day');
  expect(removedLog({ ...log, kept_days: undefined })?.full).toBe('The log was removed, on 2026-12-24.');
  expect(removedLog({ line_count: 0 })).toBeUndefined();
  expect(removedLog({ ...log, line_count: 5 })).toBeUndefined();
  expect(removedLog(undefined)).toBeUndefined();
});

it('splitTicket takes the key off a title that tells more', () => {
  expect(splitTicket('MCOL-5512: Fix join')).toEqual(['MCOL-5512', 'Fix join']);
  for (const title of ['MCOL-5512:', 'MCOL-5512', 'MCOL-5512 : ', 'Fix MCOL-5512'])
    expect(splitTicket(title)).toEqual(['', title]);
});

describe('formatting', () => {
  it('clock and human round fractional seconds', () => {
    expect(clock(401)).toBe('6:41');
    expect(clock(3723)).toBe('1:02:03');
    expect(clock(59.6)).toBe('1:00');
    expect(clock(undefined)).toBe('');
    expect(human(2832)).toBe('47m 12s');
    expect(human(7.4)).toBe('7s');
    expect(human(3600 * 3 + 125)).toBe('3h 2m');
  });
  it('num groups thousands with thin spaces', () => {
    expect(num(4196452)).toBe('4 196 452');
    expect(num(999)).toBe('999');
  });
});
