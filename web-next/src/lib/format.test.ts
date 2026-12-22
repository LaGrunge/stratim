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
import { dayName, hours, long, longPair, weekday } from './format';

describe('words of times', () => {
  it('agent time', () => {
    expect([0, 20, 90, 3569, 3570, 9.4 * 3600, 35_999, 168.4 * 3600].map(hours)).toEqual([
      '0m',
      '<1m',
      '2m',
      '59m',
      '1.0h',
      '9.4h',
      '10h',
      '168h',
    ]);
  });

  it('how long a run takes', () => {
    expect([null, 12, 59.6, 407, 599.7, 671, 3580, 6420].map(long)).toEqual([
      '–',
      '12s',
      '1m 00s',
      '6m 47s',
      '10m',
      '11m',
      '1h 00m',
      '1h 47m',
    ]);
    expect(longPair(671, 407)).toEqual(['11m', '6m 47s']);
    expect(longPair(671, 640)).toEqual(['11m 11s', '10m 40s']);
  });

  it('a day', () => expect([dayName('2026-12-02'), weekday('2026-12-02')]).toEqual(['Dec 2', 'Wed']));
});
