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
import { removedLog } from './removedLog';

it('removedLog tells who deleted a log, and nothing of one that is there or never had a line', () => {
  const log = { line_count: 0, deleted: true, expired_at: '2026-12-24T10:00:00Z', kept_days: 90 };
  expect(removedLog(log)).toMatchObject({
    short: 'removed after 90 days',
    full: 'The log was removed after 90 days, on 2026-12-24.',
  });
  expect(removedLog({ ...log, kept_days: 1 })?.short).toBe('removed after 1 day');
  expect(removedLog({ ...log, kept_days: undefined })?.full).toBe('The log was removed, on 2026-12-24.');
  expect(removedLog({ line_count: 0, deleted: true })?.full).toBe('Somebody deleted the log.');
  expect(removedLog({ line_count: 0 })).toBeUndefined();
  expect(removedLog({ ...log, line_count: 5 })).toBeUndefined();
  expect(removedLog(undefined)).toBeUndefined();
});
