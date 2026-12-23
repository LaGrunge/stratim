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

import { expect, it } from 'vitest';
import { dayLabel } from './days';

// local times, so that the days do not depend on the time zone of the run
const NOW = new Date(2026, 11, 1, 17, 10).getTime();

it('names the days', () => {
  const day = (d: number) => new Date(2026, 11, d).getTime();
  expect(dayLabel(new Date(2026, 11, 1).getTime(), NOW)).toBe('Today');
  expect(dayLabel(new Date(2026, 10, 30).getTime(), NOW)).toBe('Yesterday');
  expect(dayLabel(new Date(2026, 10, 28).getTime(), NOW)).toBe('Saturday');
  expect(dayLabel(new Date(2026, 10, 20).getTime(), NOW)).toBe('20 November');
  expect(day(1)).toBeLessThan(NOW);
});
