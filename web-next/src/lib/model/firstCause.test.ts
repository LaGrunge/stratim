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
import { summary } from '../testing';
import { firstCause, kindBefore } from './firstCause';

it('leads with the first failed step that has a cause, and counts the other causes', () => {
  const cause = (title: string) => ({ kind: 'mtr', title, confidence: 'high' });
  const step = (id: number, extra = {}) => ({
    id,
    name: 's' + id,
    workflow_id: 1,
    workflow: 'w',
    status: 'failure',
    ...extra,
  });
  const p = summary([], {
    failed_steps: [
      step(1),
      step(2, { cause: cause('A') }),
      step(3, { cause: cause('A') }),
      step(4, { cause: cause('B') }),
    ],
  });
  const fc = firstCause(p)!;
  expect(fc.step.id).toBe(2);
  expect(fc.cause?.title).toBe('A');
  expect(fc.more).toBe(2); // B, and step 1 whose cause is not known
  expect(firstCause(summary([]))).toBeUndefined();
});

it('names the kind of a cause only when its title does not begin with it', () => {
  const before = (kind: string, title: string) => kindBefore({ kind, title });
  expect(before('exit', 'exit code 1: Unknown word')).toBeUndefined();
  expect(before('gotest', 'go test: store.TestA failed')).toBeUndefined();
  expect(before('oom', 'the step was killed for running out of memory (OOM)')).toBeUndefined();
  expect(before('playwright', 'menus.spec.ts:430 › on a phone: expect failed')).toBe('playwright');
  // told only by what comes after
  expect(before('compile', 'link error: cannot compile')).toBe('compile');
});
