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

// Where the address of a setting leads: its row, in the middle and with the
// focus, marked for a moment.
import { useEffect } from 'react';
import { useRouterState } from '@tanstack/react-router';

declare module '@tanstack/react-router' {
  interface HistoryState {
    /** the setting of the address was asked for, perhaps again: another number each time */
    asked?: number;
  }
}

/** So long it is marked, before that fades. */
const LED_MS = 2000;

/** ready: its row is there, if the reader has it at all; else the page stays as it opens. */
export function useLanding(ready: boolean): void {
  const hash = useRouterState({ select: (s) => s.location.hash });
  const asked = useRouterState({ select: (s) => s.location.state.asked });
  useEffect(() => {
    const row = ready && hash ? document.querySelector<HTMLElement>(`.stg [data-setting="${CSS.escape(hash)}"]`) : null;
    if (!row) return;
    row.scrollIntoView({ block: 'center' });
    row.tabIndex = -1;
    // who is in a dialog or types by now keeps the focus
    if (!document.activeElement?.closest('dialog, [role=dialog], input, textarea, select'))
      row.focus({ preventScroll: true });
    row.classList.add('led');
    const end = () => row.classList.remove('led');
    const t = setTimeout(end, LED_MS);
    return () => {
      clearTimeout(t);
      end();
    };
  }, [ready, hash, asked]);
}
