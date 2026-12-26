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

// The view chosen last on this device. Apart from view.ts, which the route has
// and so every page loads.
import { viewOf, type View } from './view';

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
