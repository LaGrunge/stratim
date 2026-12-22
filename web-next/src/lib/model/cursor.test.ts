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
import { moveCursor } from './cursor';

describe('moveCursor', () => {
  const keys = ['a', 'b', 'c', 'd'];

  it('starts at the end it comes from', () => {
    expect(moveCursor(keys, undefined, 1)).toBe(0);
    expect(moveCursor(keys, undefined, -1)).toBe(3);
    expect(moveCursor([], undefined, 1)).toBeUndefined();
    expect(moveCursor([], { key: 'a', at: 0 }, 1)).toBeUndefined();
  });

  it('moves from its row, wherever that is now, and stops at the ends', () => {
    expect(moveCursor(keys, { key: 'b', at: 3 }, 1)).toBe(2);
    expect(moveCursor(keys, { key: 'b', at: 3 }, -1)).toBe(0);
    expect(moveCursor(keys, { key: 'd', at: 3 }, 1)).toBe(3);
    expect(moveCursor(keys, { key: 'a', at: 0 }, -1)).toBe(0);
  });

  it('goes on from where its row was once that is gone', () => {
    // x was between b and c
    expect(moveCursor(keys, { key: 'x', at: 2 }, 1)).toBe(2);
    expect(moveCursor(keys, { key: 'x', at: 2 }, -1)).toBe(1);
    expect(moveCursor(keys, { key: 'x', at: 0 }, -1)).toBe(0);
    expect(moveCursor(keys, { key: 'x', at: 9 }, 1)).toBe(3);
  });
});
