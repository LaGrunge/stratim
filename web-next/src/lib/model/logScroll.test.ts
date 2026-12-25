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
import { atEnd, blank, isAtEnd, lineAt, moved, PAD, roomFor, ROW, settle, whole, type Log } from './logScroll';

const flat = (lines: number, height = 220): Log => ({ lines, height, high: () => ROW });
/** Each fifth line takes ten rows, more than the window has. */
const wrapped = (lines: number, height = 200): Log => ({ lines, height, high: (i) => (i % 5 === 2 ? 10 : 1) * ROW });

/** Where the bottom of the last line is. */
const bottom = (at: { line: number; y: number }, log: Log) => {
  let y = at.y;
  for (let i = at.line; i < log.lines; i++) y += log.high(i);
  return y;
};

describe('the place in a log', () => {
  it('leaves no blank over the first line, nor under the last', () => {
    for (const log of [flat(1000), wrapped(1000)]) {
      expect(settle({ line: 0, y: 500 }, log)).toEqual({ line: 0, y: PAD });
      expect(settle({ line: 4, y: 500 }, log)).toEqual({ line: 0, y: PAD });
      const end = settle({ line: 999, y: 0 }, log);
      expect(bottom(end, log)).toBe(log.height - PAD);
      expect(end).toEqual(atEnd(log));
      expect(isAtEnd(end, log)).toBe(true);
      expect(isAtEnd(moved(end, -1, log), log)).toBe(false);
    }
  });

  it('is of a line in view, however far it is moved, and comes back', () => {
    const log = wrapped(1000);
    const from = settle({ line: 500, y: -3 }, log);
    for (const by of [1, 21, 22, 219, 220, 5000, -1, -250, -5000]) {
      const to = moved(from, by, log);
      expect(to.y).toBeLessThanOrEqual(0);
      expect(to.y + log.high(to.line)).toBeGreaterThan(0);
      expect(moved(to, -by, log)).toEqual(from);
    }
  });

  it('puts a line where it is asked for', () => {
    const log = wrapped(1000);
    const at = settle({ line: 503, y: 50 }, log);
    expect(lineAt(at, 49, log)).toBe(502);
    expect(lineAt(at, 50, log)).toBe(503);
  });

  it('a log shorter than the window begins at the top', () => {
    for (const lines of [0, 1, 8]) {
      expect(atEnd(flat(lines))).toEqual({ line: 0, y: PAD });
      expect(moved({ line: 0, y: PAD }, 100, flat(lines))).toEqual({ line: 0, y: PAD });
    }
  });

  it('shows a line cut at the foot whole, and moves for no other', () => {
    const log = flat(1000);
    const at = settle({ line: 100, y: -4 }, log);
    const foot = lineAt(at, log.height - 1, log);
    const to = whole(at, foot, log);
    expect(to.y + (foot - to.line + 1) * ROW).toBe(log.height);
    expect(whole(to, foot, log)).toEqual(to);
    for (const line of [99, 100, 105]) expect(whole(at, line, log)).toEqual(at);
    // one higher than the window is shown from its top
    const high: Log = { ...log, high: (i) => (i === 110 ? 5000 : ROW) };
    expect(whole(settle({ line: 105, y: 0 }, high), 110, high)).toEqual({ line: 110, y: 0 });
  });

  it('keeps a header in its place with room under the last line, for a part of the window', () => {
    const log = flat(1000);
    // nine lines are left under it, in a window of ten
    const near = { line: 995, y: 0 };
    expect(blank(near, log)).toBe(220 - PAD - 5 * ROW);
    expect(roomFor({ line: 993, y: 0 }, log)).toBe(220 - PAD - 7 * ROW);
    const kept = { ...log, room: roomFor({ line: 993, y: 0 }, log) };
    expect(settle({ line: 993, y: 0 }, kept)).toEqual({ line: 993, y: 0 });
    // no more than that, and not further down
    expect(moved({ line: 993, y: 0 }, 50, kept)).toEqual({ line: 993, y: 0 });
    expect(roomFor({ line: 999, y: 0 }, log)).toBe(88);
    expect(atEnd(kept)).toEqual(atEnd(log));
    expect(roomFor({ line: 2, y: 0 }, flat(5)), 'a log that fits').toBe(0);
    expect(blank(atEnd(log), log)).toBe(0);
  });

  it('of millions of lines does not go over them all', () => {
    let asked = 0;
    const log: Log = { ...flat(4_200_000), high: () => (asked++, ROW) };
    atEnd(log);
    moved(settle({ line: 4_196_451, y: 80 }, log), 300, log);
    expect(asked).toBeLessThan(200);
  });
});
