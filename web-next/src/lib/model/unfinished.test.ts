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
import { unfinishedText } from './unfinished';

it('tells what of its pipelines is not over', () => {
  const [runs, stops] = [{ id: 1 }, { id: 2, canceled: true }];
  expect(unfinishedText([runs], 'it can be deleted')).toBe(
    '1 pipeline has not finished: it can be deleted once that is over.',
  );
  expect(unfinishedText([runs, stops], 'it can be turned off')).toMatch(
    /^2 pipelines have not finished: it can be turned off once/,
  );
  expect(unfinishedText([stops], 'it can be deleted')).toMatch(/^1 canceled pipeline is still to stop on its agent/);
  expect(unfinishedText([stops, stops], 'it can be deleted')).toMatch(
    /^2 canceled pipelines are still to stop on the agents/,
  );
});
