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

// A finger that drags what has no scrolling element (the log of a step), and
// lets it glide on. The mouse is left alone: it has a wheel, and selects text.
import { useCallback, useEffect, useRef, type RefObject } from 'react';

/** Less than this is a tap. */
const SLOP = 6;
/** The share of the speed left after a millisecond, and where it stops, px/ms. */
const KEPT = 0.9975;
const STILL = 0.03;
/** The finger rested before it left: no glide. */
const REST_MS = 60;

/**
 * Tells of the move of the content, in whole pixels, right and down for more
 * than 0. Gives what stops a glide: for whoever moves the content otherwise.
 */
export function useDrag(ref: RefObject<HTMLElement | null>, onMove: (dx: number, dy: number) => void): () => void {
  const move = useRef(onMove);
  move.current = onMove;
  const halt = useRef(() => {});
  useEffect(() => {
    const el = ref.current!;
    let id: number | undefined;
    let [x, y, t, speed, part] = [0, 0, 0, 0, 0];
    /** undefined till it is more than a tap; then the way it goes, which it keeps */
    let way: 'x' | 'y' | undefined;
    let frame = 0;
    /** The tap that stops the glide does nothing else, nor does the end of a short drag. */
    let caught = false;

    const by = (dy: number) => {
      part += dy;
      const whole = Math.trunc(part);
      part -= whole;
      if (whole) move.current(0, whole);
    };
    const glide = (last: number) => (now: number) => {
      const ms = Math.max(0, now - last);
      by(speed * ms);
      speed *= KEPT ** ms;
      frame = Math.abs(speed) > STILL ? requestAnimationFrame(glide(now)) : 0;
    };

    const still = () => {
      cancelAnimationFrame(frame);
      frame = 0;
    };
    halt.current = still;

    const down = (e: PointerEvent) => {
      if (!e.isPrimary) return;
      // no click comes after a long drag: the next one, of a mouse, is not its end
      caught = frame !== 0 && e.pointerType !== 'mouse';
      still();
      if (e.pointerType === 'mouse') return;
      [id, x, y, t, speed, part, way] = [e.pointerId, e.clientX, e.clientY, e.timeStamp, 0, 0, undefined];
    };
    const drag = (e: PointerEvent) => {
      if (e.pointerId !== id) return;
      const [dx, dy] = [x - e.clientX, y - e.clientY];
      if (!way) {
        if (Math.hypot(dx, dy) < SLOP) return;
        way = Math.abs(dx) > Math.abs(dy) ? 'x' : 'y';
        el.setPointerCapture(id);
      }
      if (way === 'x') move.current(dx, 0);
      else by(dy);
      speed = 0.7 * (dy / Math.max(1, e.timeStamp - t)) + 0.3 * speed;
      [x, y, t] = [e.clientX, e.clientY, e.timeStamp];
    };
    const up = (e: PointerEvent) => {
      if (e.pointerId !== id) return;
      id = undefined;
      caught ||= way !== undefined;
      if (e.type === 'pointerup' && way === 'y' && e.timeStamp - t < REST_MS)
        frame = requestAnimationFrame(glide(performance.now()));
    };
    const click = (e: MouseEvent) => {
      // one of the keyboard is none of a finger
      if (caught && e.detail) {
        e.stopPropagation();
        // nor is a link followed
        e.preventDefault();
      }
      caught = false;
    };
    const stop = new AbortController();
    const on = { signal: stop.signal };
    el.addEventListener('pointerdown', down, on);
    el.addEventListener('pointermove', drag, on);
    el.addEventListener('pointerup', up, on);
    el.addEventListener('pointercancel', up, on);
    // else the browser takes it for a glide of its own, and gives no click to the tap that comes in it
    el.addEventListener('touchmove', (e) => e.touches.length === 1 && e.cancelable && e.preventDefault(), {
      ...on,
      passive: false,
    });
    el.addEventListener('click', click, { ...on, capture: true });
    return () => {
      stop.abort();
      still();
    };
  }, [ref]);
  return useCallback(() => halt.current(), []);
}
