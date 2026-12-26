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

// How much room the pages of the settings have. Apart from layout.ts: only they ask.
import { useSyncExternalStore } from 'react';
import { useRail } from './prefs';

function media(query: string) {
  // the unit tests render without a window: wide
  const is = globalThis.matchMedia?.(query);
  const subscribe = (fn: () => void) => {
    is?.addEventListener('change', fn);
    return () => is?.removeEventListener('change', fn);
  };
  const get = () => is?.matches ?? true;
  return () => useSyncExternalStore(subscribe, get, get);
}

/** Whether the list of places stands beside the page; Places.css has the same width. */
export const useBeside = media('(width >= 960px)');

/*
 * Whether a row has the room for its buttons, or a menu in their place: from 830 px of page on, what the
 * rail (220 or 56 px), the list (304, under 1360 px 264) and the edges leave of the window. By the window
 * and not measured, so that it is right on the first paint.
 */
const wideRail = media('(width >= 1418px)');
const narrowRail = media('(width >= 1198px)');
export function useRoomy(): boolean {
  const narrow = useRail() === 'narrow';
  const [wide, slim] = [wideRail(), narrowRail()];
  return narrow ? slim : wide;
}
