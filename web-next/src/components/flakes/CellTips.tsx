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

import { useState, type HTMLAttributes, type ReactNode } from 'react';
import { dayTitle } from '../../lib/format';
import { cellOf, type Step } from '../../lib/model/flakes';
import { Tip } from '../charts/Tip';
import './CellTips.css';

/** The step and the day of what has data-cell. */
export function cellAt(target: EventTarget): { id: number; d: number } | undefined {
  const cell = (target as Element).closest<HTMLElement>('[data-cell]')?.dataset.cell;
  if (!cell) return undefined;
  const [id, d] = cell.split('.').map(Number);
  return { id: id!, d: d! };
}

/**
 * A box of days drawn by step (data-cell), with what the one under the pointer
 * tells. The state is here, so that a move draws the hint alone: a map has
 * thousands of days.
 */
export function CellTips({
  steps,
  dates,
  counted,
  children,
  ...box
}: { steps: readonly Step[]; dates: readonly string[]; counted: number; children: ReactNode } & Pick<
  HTMLAttributes<HTMLDivElement>,
  'className' | 'onClick' | 'onKeyDown' | 'onFocus' | 'onBlur'
> & { 'data-testid': string }) {
  const [at, setAt] = useState<{ id: number; d: number; x: number; y: number }>();
  const s = at && steps.find((s) => s.id === at.id);
  return (
    <div
      {...box}
      onKeyDown={(e) => {
        setAt(undefined);
        box.onKeyDown?.(e);
      }}
      onPointerMove={(e) => {
        const cell = cellAt(e.target);
        setAt(cell && { ...cell, x: e.clientX, y: e.clientY });
      }}
      onPointerLeave={() => setAt(undefined)}
    >
      {children}
      {s && at.d < dates.length && (
        <Tip x={at.x} y={at.y} head={dayTitle(dates[at.d]!)}>
          {cellOf(s, at.d, counted).words}
        </Tip>
      )}
    </div>
  );
}
