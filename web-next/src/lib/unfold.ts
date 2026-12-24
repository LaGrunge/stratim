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

import { useState } from 'react';
import { flushSync } from 'react-dom';

const open = new Set<string>();

/** Whether the list was unfolded in this visit: Back finds it as it was left. */
export function useUnfolded(list: string): [unfolded: boolean, unfold: () => void] {
  const [unfolded, setUnfolded] = useState(open.has(list));
  return [
    unfolded,
    () => {
      open.add(list);
      setUnfolded(true);
    },
  ];
}

/** Unfolds, and puts the focus, which goes with the button, on the first row there is more. */
export function unfoldTo(unfold: () => void, row: () => Element | null | undefined) {
  flushSync(unfold);
  row()?.querySelector('a')?.focus();
}
