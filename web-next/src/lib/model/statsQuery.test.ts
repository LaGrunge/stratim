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
import { stillCounting, validateStatsSearch } from './statsQuery';

describe('validateStatsSearch', () => {
  it('keeps what the server takes, and leaves the defaults out', () => {
    expect(validateStatsSearch({})).toEqual({});
    expect(validateStatsSearch({ days: '28', by: 'workflow', mode: 'time', repo: '' })).toEqual({});
    expect(
      validateStatsSearch({ days: '84', repo: ['o/b', 'o/a,bad'], by: 'arch', mode: 'superseded', open: 'arm64' }),
    ).toEqual({ days: 84, repo: ['o/a', 'o/b'], by: 'arch', mode: 'superseded', open: 'arm64' });
  });

  it('drops a period of no whole weeks, or none offered', () => {
    for (const days of ['7', '30', '91', '-28', 'x']) expect(validateStatsSearch({ days })).toEqual({});
  });
});

describe('stillCounting', () => {
  it('goes on until 28 days are counted, whatever the period', () => {
    expect(stillCounting(undefined)).toBe(false);
    expect(stillCounting({ to: '2026-12-21' })).toBe(true);
    expect(stillCounting({ to: '2026-12-21', counted_since: '2026-12-22' })).toBe(true);
    expect(stillCounting({ to: '2026-12-21', counted_since: '2026-11-25' })).toBe(true);
    expect(stillCounting({ to: '2026-12-21', counted_since: '2026-11-24' })).toBe(false);
  });
});
