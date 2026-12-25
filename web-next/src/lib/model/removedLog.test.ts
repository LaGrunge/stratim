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
  const log = { deleted: true, expired_at: '2026-12-24T10:00:00Z', kept_days: 90 };
  expect(removedLog(log)).toMatchObject({
    short: 'removed after 90 days',
    full: 'The log was removed after 90 days, on 2026-12-24.',
  });
  expect(removedLog({ ...log, kept_days: 1 })?.short).toBe('removed after 1 day');
  expect(removedLog({ ...log, kept_days: undefined })?.full).toBe('The log was removed, on 2026-12-24.');
  expect(removedLog({ deleted: true })?.full).toBe('Somebody deleted the log.');
  const by = { deleted: true, deleted_by: 'anna', deleted_at: '2026-12-24T14:32:10Z' };
  expect(removedLog(by, 'Failed')).toEqual({
    short: 'deleted',
    full: 'anna deleted this log on 24 Dec, 14:32.',
    why: 'The step still counts as failed.',
  });
  // whatever is left of it
  expect(removedLog({ ...by, line_count: 5 } as typeof by)?.short).toBe('deleted');
  expect(removedLog({})).toBeUndefined();
  expect(removedLog(undefined)).toBeUndefined();
});
