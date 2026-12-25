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

// Where a log stands in its window. A log of millions of lines has no element
// that scrolls, and a line that wraps is as high as its text needs, which is
// known of the lines drawn only. So a place is a line and where its top is:
// what is over it may turn out higher without moving it.

/** The height of a line that does not wrap, and of each row of one that does. */
export const ROW = 22;
/** Over the first line, and under the last. */
export const PAD = 6;

/** The first line in view, from 0, and its top from the top of the window: not below it. */
export interface Place {
  line: number;
  y: number;
}

/** A log in its window. */
export interface Log {
  lines: number;
  /** of the window */
  height: number;
  /** how high a line is; one not drawn yet is taken for a row */
  high: (line: number) => number;
  /** what may stay blank under the last line, for a header that keeps its place as its group folds */
  room?: number;
}

/** The line at the top of the window, with all the window filled if the log can. */
export function settle({ line, y }: Place, log: Log): Place {
  const { lines, height, high, room = 0 } = log;
  if (lines <= 0) return { line: 0, y: PAD };
  line = Math.min(lines - 1, Math.max(0, line));
  // no blank under the last line, but the room
  let bottom = y;
  let i = line;
  while (i < lines && bottom < height) bottom += high(i++);
  if (i === lines && bottom < height - PAD - room) y += height - PAD - room - bottom;
  while (y > 0 && line > 0) y -= high(--line);
  // nor over the first
  if (line === 0 && y > PAD) y = PAD;
  while (line < lines - 1 && y + high(line) <= 0) y += high(line++);
  return { line, y };
}

/** Moved by so many pixels, down for more than 0. */
export const moved = (at: Place, by: number, log: Log): Place => settle({ line: at.line, y: at.y - by }, log);

/** With the last line at the bottom. */
export const atEnd = (log: Log): Place =>
  settle({ line: log.lines - 1, y: -log.high(log.lines - 1) }, { ...log, room: 0 });

/** The blank under the last line, at a place. */
export function blank({ line, y }: Place, log: Log): number {
  let bottom = y;
  for (let i = line; i < log.lines; i++) if ((bottom += log.high(i)) >= log.height) return 0;
  return Math.max(0, log.height - PAD - bottom);
}

/** The most of the window that may be blank. */
const MOST_BLANK = 0.4;

/** The room that keeps a line where it is: of a log that fits its window none. */
export const roomFor = (at: Place, log: Log): number =>
  blank({ line: 0, y: PAD }, log) > 0 ? 0 : Math.min(blank(at, log), Math.round(MOST_BLANK * log.height));

/** With a line that is cut at the foot of the window whole: moved no more than that takes. */
export function whole(at: Place, line: number, log: Log): Place {
  if (line < at.line) return at;
  let top = at.y;
  for (let i = at.line; i < line; i++) top += log.high(i);
  const cut = Math.min(top, top + log.high(line) - log.height);
  return cut > 0 ? moved(at, cut, log) : at;
}

export const isAtEnd = (at: Place, log: Log): boolean => {
  const end = atEnd(log);
  return at.line === end.line ? at.y <= end.y : at.line > end.line;
};

/** The line so many pixels under the top of the window. */
export function lineAt({ line, y }: Place, px: number, log: Log): number {
  while (line < log.lines - 1 && y + log.high(line) <= px) y += log.high(line++);
  return line;
}
