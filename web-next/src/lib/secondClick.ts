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

// The second of two quick clicks is not for what the first one brought under
// the pointer: a sheet or a menu that closed, a form or a question in the place
// of a row, another page. Such a click is ignored if it is at the same place
// and soon after. Keys are not, nor are the clicks of assistive technology.
import { useLayoutEffect } from 'react';

const NEAR_PX = 24;
const SOON_MS = 400;

interface Click {
  x: number;
  y: number;
  /** of the press, by the clock of the events */
  at: number;
  on: EventTarget | null;
}

/** The clock that events have. */
const now = () => new Event('now').timeStamp;

let press: Click | undefined;
/** The last click of a pointer, while no key was pressed since. */
let last: Click | undefined;
/** Where another click is ignored, and since when. */
let moved: Click | undefined;

const isSecond = (e: MouseEvent) =>
  !!moved &&
  !!press &&
  Math.hypot(e.clientX - moved.x, e.clientY - moved.y) <= NEAR_PX &&
  // it may be pressed before, and let go after
  press.at - moved.at < SOON_MS;

const drop = (e: Event) => {
  e.preventDefault();
  e.stopImmediatePropagation();
};

/** Call it before the page is drawn. */
export function watchClicks(): void {
  const on = <K extends keyof DocumentEventMap>(type: K, does: (e: DocumentEventMap[K]) => void) =>
    document.addEventListener(type, does, { capture: true });
  on('pointerdown', (e) => {
    press = { x: e.clientX, y: e.clientY, at: e.timeStamp, on: e.target };
  });
  on('pointercancel', () => {
    press = undefined;
  });
  on('keydown', () => {
    last = undefined;
  });
  // it would take the focus from where the first one has put it
  on('mousedown', (e) => {
    if (isSecond(e)) drop(e);
  });
  on('click', (e) => {
    if (!e.detail || !press) return;
    if (isSecond(e)) drop(e);
    else {
      last = { x: e.clientX, y: e.clientY, at: press.at, on: e.target };
      // after one elsewhere the next is on purpose
      moved = undefined;
    }
    press = undefined;
  });
  // steps within a page are not heard here: sheets.ts tells of those that are Back
  window.addEventListener('popstate', forgetClick);
}

/** Back has closed what there was, or opened a page: no click has asked for it. */
export function forgetClick(): void {
  last = moved = undefined;
}

/** Whether the last click of a pointer was on what the selector is of. */
export const lastClickIn = (css: string): boolean => last?.on instanceof Element && !!last.on.closest(css);

/** What lies under the pointer is another thing from now on. */
export function ignoreSecondClick(): void {
  moved = last && { ...last, at: now() };
}

/** For what takes the place of something else, as long as it is there and `on`. */
export function useSecondClick(on = true): void {
  useLayoutEffect(() => {
    if (!on) return;
    ignoreSecondClick();
    return ignoreSecondClick;
  }, [on]);
}
