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
import { RAIL, roomyFrom } from './roomSizes';

it('the page has its 830 px from these windows on', () => {
  expect(roomyFrom(RAIL.wide)).toBe(1418);
  // with the slimmer list still
  expect(roomyFrom(RAIL.narrow)).toBe(1198);
});
