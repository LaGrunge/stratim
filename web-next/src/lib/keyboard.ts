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

// The keyboard of a phone lies over the page and does not make it lower: what
// is to stay in view leaves its height, --kb, free.
import { useEffect, type RefObject } from 'react';

/** Lower than any keyboard: the bars of the browser as they come and go. */
const BARS = 100;

/** Tells an element, by --kb, how much of the window's foot the keyboard has. */
export function useKeyboard(ref: RefObject<HTMLElement | null>, on: boolean): void {
  useEffect(() => {
    const view = window.visualViewport;
    const el = ref.current;
    if (!on || !view || !el) return;
    const tell = () => {
      // zoomed in with two fingers, it is lower too
      const under = view.scale > 1.01 ? 0 : Math.round(window.innerHeight - view.offsetTop - view.height);
      el.style.setProperty('--kb', `${under > BARS ? under : 0}px`);
    };
    tell();
    view.addEventListener('resize', tell);
    view.addEventListener('scroll', tell);
    return () => {
      view.removeEventListener('resize', tell);
      view.removeEventListener('scroll', tell);
      el.style.removeProperty('--kb');
    };
  }, [ref, on]);
}
