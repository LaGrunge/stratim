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

import { useState, type PointerEvent, type ReactNode } from 'react';
import { cellOf, type Step } from '../../lib/model/flakes';
import { dayTitle } from '../charts/DayChart';
import { Tip } from '../charts/Tip';

/** The step and the day of what has data-cell. */
export function cellAt(target: EventTarget): { id: number; d: number } | undefined {
  const cell = (target as Element).closest<HTMLElement>('[data-cell]')?.dataset.cell;
  if (!cell) return undefined;
  const [id, d] = cell.split('.').map(Number);
  return { id: id!, d: d! };
}

/** What the day under the pointer tells, for the days drawn of each step. */
export function useTip(steps: readonly Step[], dates: readonly string[], counted: number) {
  const [at, setAt] = useState<{ id: number; d: number; x: number; y: number }>();
  const s = at && steps.find((s) => s.id === at.id);
  const tip: ReactNode = s && at.d < dates.length && (
    <Tip x={at.x} y={at.y} head={dayTitle(dates[at.d]!)}>
      {cellOf(s, at.d, counted).words}
    </Tip>
  );
  return {
    tip,
    setAt,
    handlers: {
      onPointerMove: (e: PointerEvent) => {
        const cell = cellAt(e.target);
        setAt(cell && { ...cell, x: e.clientX, y: e.clientY });
      },
      onPointerLeave: () => setAt(undefined),
    },
  };
}
