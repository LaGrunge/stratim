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
import { validateFlakesSearch } from './flakesQuery';

describe('validateFlakesSearch', () => {
  it('keeps what the page takes, and leaves the defaults out', () => {
    expect(validateFlakesSearch({})).toEqual({});
    expect(
      validateFlakesSearch({ days: 28, repo: '', workflow: '', q: '', manual: false, sort: 'flakes', view: 'ranking' }),
    ).toEqual({});
    const all = {
      days: 84,
      repo: ['o/a'],
      workflow: 'web',
      q: 'e2e',
      manual: true,
      sort: 'lost',
      view: 'map',
      step: 7,
      tab: 'failures',
      day: '2026-12-01',
    };
    expect(validateFlakesSearch(all)).toEqual(all);
    expect(validateFlakesSearch({ ...all, days: '84', manual: 'true', step: '7', repo: 'o/a' })).toEqual(all);
  });

  it('drops what the server would refuse', () => {
    for (const days of ['7', '30', '91', 'x']) expect(validateFlakesSearch({ days })).toEqual({});
    for (const step of ['0', '-1', '1.5', 'x', '1e99']) expect(validateFlakesSearch({ step })).toEqual({});
    for (const day of ['today', '2026-02-30', '2026-13-01'])
      expect(validateFlakesSearch({ step: 1, tab: 'failures', day })).toEqual({ step: 1, tab: 'failures' });
  });

  it('a tab is of a step that is open, a day of its failures', () => {
    expect(validateFlakesSearch({ tab: 'brief', day: '2026-12-01' })).toEqual({});
    expect(validateFlakesSearch({ step: 1, tab: 'brief', day: '2026-12-01' })).toEqual({ step: 1, tab: 'brief' });
    expect(validateFlakesSearch({ step: 1, tab: 'overview' })).toEqual({ step: 1 });
  });
});
