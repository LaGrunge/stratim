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
import { keepLast, keepPlaces, keepRows } from './places';

it('who is there stays, also when gone, and who is new comes last', () => {
  const kept = ['a', 'c', 'd'];
  expect(keepPlaces(kept, ['a', 'b', 'c'])).toEqual(['a', 'c', 'd', 'b']);
  // the same list, so that nothing is drawn again for it
  expect(keepPlaces(kept, ['d', 'a'])).toBe(kept);
  expect(keepPlaces([], ['b', 'a'])).toEqual(['b', 'a']);
});

it('rows keep their gaps, and the new ones are under all of them', () => {
  const kept = new Map([
    ['a', 0],
    ['b', 3],
  ]);
  const ideal = new Map([
    ['x', 0],
    ['b', 1],
    ['y', 2],
  ]);
  expect(Object.fromEntries(keepRows(kept, ideal))).toEqual({ a: 0, b: 3, x: 4, y: 5 });
  expect(keepRows(kept, new Map([['b', 0]]))).toBe(kept);
  expect(Object.fromEntries(keepRows(new Map(), new Map([['x', 0]])))).toEqual({ x: 0 });
});

it('what is gone is as it was last, and what no place is of is forgotten', () => {
  const now = new Map([
    ['a', 2],
    ['z', 9],
  ]);
  const last = new Map([
    ['a', 1],
    ['b', 1],
    ['c', 1],
  ]);
  expect(Object.fromEntries(keepLast(['a', 'b', 'q'], now, last))).toEqual({ a: 2, b: 1 });
});
