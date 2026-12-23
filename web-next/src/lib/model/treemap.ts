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

// The map of Where the time goes, without a browser: which rows have a cell
// of their own, where the cells are, which of them grew, and which element
// draws which cell when the numbers or the level change.
import { sum } from './weeks';

export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

/**
 * A box for each value, in their order, as near to squares as that order
 * lets them be (Bruls, Huizing, van Wijk: Squarified treemaps). The largest
 * goes first, or the shapes get long.
 */
export function squarify(values: readonly number[], width: number, height: number): Box[] {
  const scale = (width * height) / sum(values);
  const areas = values.map((v) => v * scale);
  const out: Box[] = [];
  let [x, y, w, h] = [0, 0, width, height];
  while (out.length < areas.length) {
    const side = Math.min(w, h);
    // the line grows along the short side while its worst shape gets no worse
    let [n, area, worst, least, most] = [0, 0, Infinity, Infinity, 0];
    for (const a of areas.slice(out.length)) {
      const all = area + a;
      const [lo, hi] = [Math.min(least, a), Math.max(most, a)];
      const shape = Math.max((side ** 2 * hi) / all ** 2, all ** 2 / (side ** 2 * lo));
      if (shape > worst) break;
      [n, area, worst, least, most] = [n + 1, all, shape, lo, hi];
    }
    const deep = area / side;
    let at = 0;
    for (const a of areas.slice(out.length, out.length + n)) {
      const long = a / deep;
      out.push(w >= h ? { x, y: y + at, w: deep, h: long } : { x: x + at, y, w: long, h: deep });
      at += long;
    }
    if (w >= h) [x, w] = [x + deep, w - deep];
    else [y, h] = [y + deep, h - deep];
  }
  return out;
}

const thinness = (b: Box) => Math.min(b.w, b.h);

/**
 * How many of the values have a cell of their own when the least of those is
 * `least` px²: the others share the last one, which is as large at least. A
 * few more go there when they would come out as slivers.
 */
function toldApart(values: readonly number[], width: number, height: number, least: number): number {
  const part = least / (width * height);
  const total = sum(values);
  let n = values.length;
  let rest = 0;
  const take = () => (rest += values[--n]!);
  while (n > 1 && (values[n - 1]! < part * total || (rest > 0 && rest < part * total))) take();
  const side = Math.sqrt(least) * 0.85;
  for (let tries = 6; tries && n > 3 && n < values.length; tries--) {
    if (squarify([...values.slice(0, n), rest], width, height).every((b) => thinness(b) >= side)) break;
    take();
  }
  // one alone is no "smaller ones"
  return n >= values.length - 1 ? values.length : n;
}

export interface Room {
  width: number;
  height: number;
  /** px² of the least cell with words in it; 0: every value has a cell */
  words: number;
  /** px² of the least cell that can be pressed, for where hardly any has room for words */
  press: number;
}

export interface Level {
  /** the values with a cell of their own: the first ones */
  own: number;
  /** of those, and last of all the others together, if there are any */
  boxes: Box[];
  /** px, as asked for or more */
  height: number;
}

/** How thin a cell may be, px, when there is room for all of them. */
const THIN = 56;
/** The cells there are at least, however small, so that opening the smaller ones ends. */
const FEW = 12;

/**
 * The cells of a level: the values, the largest first and none of them 0, in
 * a box. The areas are the values, but for a cell too thin to be hit: that
 * one gets the room it needs, and none of a larger value less than it.
 */
export function layOut(values: readonly number[], room: Room): Level {
  const { width } = room;
  let { height, words: least } = room;
  if (!values.length) return { own: 0, boxes: [], height };
  const total = sum(values);
  const own = () => (least ? toldApart(values, width, height, least) : values.length);
  // many of about one size: rather without words, then in a higher map, than nearly all of them in one cell
  const mostHidden = (n: number) => n < values.length && sum(values.slice(n)) > total / 2;
  let n = own();
  while (mostHidden(n) && least > room.press) {
    least = Math.max(room.press, least * 0.7);
    n = own();
  }
  while (mostHidden(n) && height < 3 * room.height) {
    height = Math.round(height * 1.2);
    n = own();
  }
  if (mostHidden(n) && n < FEW) n = Math.min(FEW, values.length);
  const drawn = values.slice(0, n);
  if (n < values.length) drawn.push(sum(values.slice(n)));
  const least1st = drawn.map((v, i) => [v, i] as const).sort(([a], [b]) => a - b);
  const thin = Math.min(THIN, Math.sqrt((width * height) / drawn.length) * 0.6);
  let boxes = squarify(drawn, width, height);
  for (let tries = 40; tries && boxes.some((b) => thinness(b) < thin); tries--) {
    boxes.forEach((b, i) => {
      if (thinness(b) < thin) drawn[i] = Math.max(drawn[i]! * 1.2, total / 1000);
    });
    let most = 0;
    for (const [, i] of least1st) most = drawn[i] = Math.max(most, drawn[i]!);
    boxes = squarify(drawn, width, height);
  }
  return { own: n, boxes, height };
}

/**
 * Whether a row took more in the last week than in the one before: a tenth
 * more at least, and by half a percent of the week of all rows, or every
 * small one that ran twice would be told.
 */
export const grew = (now: number | null, before: number | null, week: number) =>
  now !== null && before !== null && now > before && now - before >= Math.max(0.1 * before, 0.005 * week);

/** Which element draws which cell. */
export interface Places {
  level: string;
  /** in the order of the cells */
  cells: { key: string; id: number }[];
  next: number;
}

/**
 * The elements of the cells: within a level each row keeps its own, so that
 * it glides to its new place. In another level the largest takes the place
 * of the largest, the second of the second.
 */
export function placed(was: Places | undefined, level: string, keys: readonly string[]): Places {
  let next = was?.next ?? 0;
  const own = was?.level === level ? new Map(was.cells.map((c) => [c.key, c.id])) : undefined;
  const cells = keys.map((key, i) => ({ key, id: (own ? own.get(key) : was?.cells[i]?.id) ?? next++ }));
  return { level, cells, next };
}

const STEP: Record<string, readonly [number, number]> = {
  ArrowLeft: [-1, 0],
  ArrowRight: [1, 0],
  ArrowUp: [0, -1],
  ArrowDown: [0, 1],
};

/** The box an arrow key leads to: the nearest that way, straight ahead rather than aside; -1 when there is none. */
export function beside(boxes: readonly Box[], at: number, key: string): number {
  const [dx, dy] = STEP[key] ?? [0, 0];
  const a = boxes[at];
  if (!a || (!dx && !dy)) return -1;
  /** From one side of a stretch to the other: below 0 they overlap. */
  const gap = (p: number, long: number, q: number, wide: number) => Math.max(q - (p + long), p - (q + wide));
  let [best, near] = [-1, Infinity];
  boxes.forEach((b, i) => {
    const ahead = dx
      ? dx > 0
        ? b.x - (a.x + a.w)
        : a.x - (b.x + b.w)
      : dy > 0
        ? b.y - (a.y + a.h)
        : a.y - (b.y + b.h);
    if (i === at || ahead < -1) return;
    const aside = Math.max(0, dx ? gap(a.y, a.h, b.y, b.h) : gap(a.x, a.w, b.x, b.w));
    const mid = dx ? Math.abs(b.y + b.h / 2 - a.y - a.h / 2) : Math.abs(b.x + b.w / 2 - a.x - a.w / 2);
    const far = ahead + aside * 4 + mid / 100;
    if (far < near) [best, near] = [i, far];
  });
  return best;
}
