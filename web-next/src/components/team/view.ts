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

// Which of its two views the screen shows: the address tells it; without one,
// that chosen last on this device, else the people.
export const VIEWS = [
  ['people', 'People'],
  ['waits', 'Waits'],
] as const;
export type View = (typeof VIEWS)[number][0];

export const viewOf = (v: unknown): View | undefined => VIEWS.find(([name]) => name === v)?.[0];

const KEY = 'stratim.team.view';
let tab: View | undefined; // no storage: the choice lasts for the tab

export function loadView(): View {
  try {
    const v = viewOf(localStorage.getItem(KEY));
    if (v) return v;
  } catch {
    // no storage
  }
  return tab ?? 'people';
}

export function saveView(v: View): void {
  tab = v;
  try {
    localStorage.setItem(KEY, v);
  } catch {
    // no storage
  }
}
