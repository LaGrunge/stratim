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
import { beside, grew, layOut, placed, squarify, type Box, type Room } from './treemap';
import { sum } from './weeks';

const WIDE: Room = { width: 750, height: 440, words: 4800, press: 1300 };
const PHONE: Room = { width: 330, height: 560, words: 5200, press: 3100 };
const ROOMS = {
  wide: WIDE,
  phone: PHONE,
  narrow: { ...PHONE, width: 262 },
  side: { ...WIDE, width: 700, height: 300 },
};

const equal = (n: number) => Array.from({ length: n }, () => 7);
/** Each one a part of the one before. */
const tail = (n: number, part: number) => Array.from({ length: n }, (_, i) => 1000 * part ** i);
const area = (b: Box) => b.w * b.h;
const thinnest = (boxes: Box[]) => Math.min(...boxes.map((b) => Math.min(b.w, b.h)));

/** The boxes fill the room, within it and not over one another. */
function tiles(boxes: Box[], width: number, height: number) {
  expect(sum(boxes.map(area))).toBeCloseTo(width * height, 3);
  for (const [i, a] of boxes.entries()) {
    expect(Math.min(a.x, a.y)).toBeGreaterThanOrEqual(-1e-6);
    expect(a.x + a.w).toBeLessThanOrEqual(width + 1e-6);
    expect(a.y + a.h).toBeLessThanOrEqual(height + 1e-6);
    for (const b of boxes.slice(i + 1)) {
      const over = [
        Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x),
        Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y),
      ];
      expect(Math.min(...over)).toBeLessThan(1e-6);
    }
  }
}

describe('squarify', () => {
  it('has the areas of the values, in their order, and near to squares', () => {
    const values = [6, 6, 4, 3, 2, 2, 1];
    const boxes = squarify(values, 600, 400);
    tiles(boxes, 600, 400);
    boxes.forEach((b, i) => expect(area(b)).toBeCloseTo(values[i]! * 10_000, 6));
    // the example of the paper: no shape worse than 3 : 1
    expect(Math.max(...boxes.map((b) => Math.max(b.w / b.h, b.h / b.w)))).toBeLessThan(3);
  });

  it('gives one value all of it, and none nothing', () => {
    expect(squarify([5], 300, 200)).toEqual([{ x: 0, y: 0, w: 300, h: 200 }]);
    expect(squarify([], 300, 200)).toEqual([]);
  });
});

describe('layOut', () => {
  const cases: Record<string, number[]> = {
    'one workflow': [42],
    two: [60, 40],
    'one giant and one tiny': [9999, 1],
    'one giant and many tiny': [100_000, ...equal(199)],
    'a long tail': tail(200, 0.9),
    'a short tail': tail(12, 0.6),
    'equal values': equal(16),
    '200 equal ones': equal(200),
    '1000 equal ones': equal(1000),
    'next to nothing': [3600, 1e-9],
  };
  for (const [room, r] of Object.entries(ROOMS))
    for (const [name, values] of Object.entries(cases))
      it(`${name}, ${room}: fills the map, and each cell can be hit`, () => {
        const { own, boxes, height } = layOut(values, r);
        tiles(boxes, r.width, height);
        expect(boxes).toHaveLength(own + (own < values.length ? 1 : 0));
        // one is never told as "1 smaller"
        expect(values.length - own).not.toBe(1);
        if (values.length < 1000) expect(thinnest(boxes)).toBeGreaterThan(24);
        if (values.length < 20) expect(thinnest(boxes)).toBeGreaterThan(44);
      });

  it('nothing: no cells, at the height asked for', () => {
    expect(layOut([], WIDE)).toEqual({ own: 0, boxes: [], height: 440 });
  });

  it('gathers the tail in the last cell, at the lower right', () => {
    const values = tail(40, 0.85);
    const { own, boxes, height } = layOut(values, WIDE);
    expect(own).toBeGreaterThan(8);
    expect(own).toBeLessThan(25);
    expect(height).toBe(440);
    const last = boxes.at(-1)!;
    expect(last.x + last.w).toBeCloseTo(750, 6);
    expect(last.y + last.h).toBeCloseTo(440, 6);
    // its area too is the time of all it stands for
    expect(area(last) / (750 * 440)).toBeCloseTo(sum(values.slice(own)) / sum(values), 1);
  });

  it('areas are the times: only a cell too thin to be hit is drawn larger', () => {
    const values = [500, 300, 120, 80];
    const { boxes } = layOut(values, WIDE);
    boxes.forEach((b, i) => expect(area(b)).toBeCloseTo(values[i]! * 330, 3));
    const [giant, tiny] = layOut([9999, 1], WIDE).boxes;
    expect(area(giant!) / (750 * 440)).toBeGreaterThan(0.89);
    expect(tiny!.w).toBeLessThan(75);
  });

  it('none is drawn larger than one of a larger value, whatever is made larger to be hit', () => {
    for (const [room, r] of Object.entries(ROOMS))
      for (const words of [0, r.words])
        for (let n = 3; n < 30; n++)
          for (const by of [0.3, 0.5, 0.7, 0.8, 0.9, 0.97]) {
            const values = [500, ...tail(n, by)];
            const { own, boxes } = layOut(values, { ...r, words });
            const drawn = [...values.slice(0, own), sum(values.slice(own))].slice(0, boxes.length);
            const wrong = drawn.flatMap((a, i) =>
              drawn.flatMap((b, j) => (a > b && area(boxes[i]!) < area(boxes[j]!) - 0.01 ? [[i, j]] : [])),
            );
            expect(wrong, `${room}, ${n} by ${by}, words ${words}`).toEqual([]);
          }
  });

  it('of many of one size none is hidden while each can be pressed; on a phone the map grows for it', () => {
    expect(layOut(equal(200), WIDE).own).toBe(200);
    const phone = layOut(equal(200), PHONE);
    expect(phone.own).toBe(200);
    expect(phone.height).toBeGreaterThan(560);
  });

  it('with none to gather, each has a cell: those of an event that hardly ran as well', () => {
    const { own, boxes } = layOut([800, 150, 40, 1, 0.2], { ...PHONE, height: 480, words: 0 });
    expect(own).toBe(5);
    expect(thinnest(boxes)).toBeGreaterThan(44);
  });

  it('opening the smaller ones comes to an end, however many there are', () => {
    for (const values of [equal(1000), tail(200, 0.97), [1e6, ...equal(300)]]) {
      let [left, times] = [values, 0];
      for (; ; times++) {
        const { own } = layOut(left, PHONE);
        if (own === left.length) break;
        left = left.slice(own);
      }
      expect(times).toBeLessThan(100);
    }
  });
});

describe('grew', () => {
  it('from a tenth more on, and by half a percent of the whole week', () => {
    expect(grew(110, 100, 1000)).toBe(true);
    expect(grew(109, 100, 1000)).toBe(false);
    expect(grew(8, 4, 1000)).toBe(false);
    expect(grew(9, 4, 1000)).toBe(true);
    expect(grew(90, 100, 1000)).toBe(false);
  });
  it('one that is new has; one with a week not counted, or that did not run, has not', () => {
    expect(grew(50, 0, 1000)).toBe(true);
    expect(grew(50, null, 1000)).toBe(false);
    expect(grew(null, 50, 1000)).toBe(false);
    expect(grew(0, 0, 0)).toBe(false);
  });
});

describe('placed', () => {
  const ids = (p: ReturnType<typeof placed>) => p.cells.map((c) => c.id);

  it('within a level a row keeps its element, whatever its rank', () => {
    const a = placed(undefined, 'all', ['x', 'y', 'z']);
    expect(ids(a)).toEqual([0, 1, 2]);
    const b = placed(a, 'all', ['z', 'new', 'x']);
    expect(ids(b)).toEqual([2, 3, 0]);
    // gone and back again: another element, the old one may still be fading
    expect(ids(placed(b, 'all', ['x', 'y', 'z']))).toEqual([0, 4, 2]);
  });

  it('in another level the elements go by rank', () => {
    const a = placed(placed(undefined, 'all', ['x', 'y', 'z']), 'all', ['z', 'x', 'y']);
    expect(ids(a)).toEqual([2, 0, 1]);
    // a step may be called as a workflow is: that means nothing
    expect(ids(placed(a, 'x', ['y', 'build']))).toEqual([2, 0]);
    expect(ids(placed(a, 'x', ['a', 'b', 'c', 'd']))).toEqual([2, 0, 1, 3]);
  });
});

describe('beside', () => {
  // a large one at the left, two over one another beside it, the lower one next to a third
  const boxes = [
    { x: 0, y: 0, w: 100, h: 200 },
    { x: 100, y: 0, w: 100, h: 90 },
    { x: 100, y: 90, w: 50, h: 110 },
    { x: 150, y: 90, w: 50, h: 110 },
  ];
  it('goes to the nearest cell that way, and nowhere at the edge', () => {
    expect(beside(boxes, 0, 'ArrowRight')).toBe(2);
    expect(beside(boxes, 1, 'ArrowDown')).toBe(2);
    expect(beside(boxes, 2, 'ArrowRight')).toBe(3);
    expect(beside(boxes, 3, 'ArrowLeft')).toBe(2);
    expect(beside(boxes, 3, 'ArrowUp')).toBe(1);
    for (const [at, key] of [
      [0, 'ArrowLeft'],
      [1, 'ArrowUp'],
      [3, 'ArrowDown'],
      [0, 'Enter'],
      [9, 'ArrowDown'],
    ] as const)
      expect(beside(boxes, at, key)).toBe(-1);
  });

  it('every cell of a map can be come to with the arrows', () => {
    const { boxes: map } = layOut(tail(40, 0.85), WIDE);
    const seen = new Set([0]);
    for (const at of seen)
      for (const key of ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown']) {
        const to = beside(map, at, key);
        if (to >= 0) seen.add(to);
      }
    expect(seen.size).toBe(map.length);
  });
});
