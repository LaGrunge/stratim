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

// The widths of what is beside a page of the settings, in px, as the CSS has
// them: scripts/page-css.ts fails the build when that says another. Without an
// import, for the scripts.

/** Of the window: from here on the list of places stands beside the page. */
export const BESIDE = 960;
/** Of the window: from here on the list and the edges are wider. */
export const WIDER = 1360;
export const LIST = { slim: 264, wide: 304 };
/** On each side of the page. */
export const EDGE = { slim: 24, wide: 32 };
export const RAIL = { narrow: 56, wide: 220 };
/** Of the page: from here on a row has the room for its buttons. */
export const ROOMY = 830;

/** The window from which on the page has that room, beside a rail so wide. */
export function roomyFrom(rail: number): number {
  const of = (w: 'slim' | 'wide') => ROOMY + rail + LIST[w] + 2 * EDGE[w];
  return of('slim') < WIDER ? of('slim') : of('wide');
}
