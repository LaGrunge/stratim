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

import type { KeyboardEvent, ReactNode } from 'react';
import { withModifier } from '../lib/focus';
import './Panel.css';

/**
 * The tabs of a panel, one stop of the Tab key: Left and Right go over them.
 * With an id the tabs are told of their panel, which has id-tabpanel, and is
 * labelled by id-tab-name.
 */
export function Tabs<T extends string>({
  tabs,
  value,
  label,
  id,
  onPick,
}: {
  tabs: readonly (readonly [T, ReactNode])[];
  value: T;
  label: string;
  id?: string;
  onPick: (tab: T) => void;
}) {
  // a value of no tab (its tab is gone): the first is the stop
  const stop = Math.max(
    0,
    tabs.findIndex(([t]) => t === value),
  );
  const key = (e: KeyboardEvent<HTMLElement>) => {
    const by = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!by || withModifier(e)) return;
    e.preventDefault();
    const to = (stop + by + tabs.length) % tabs.length;
    e.currentTarget.querySelectorAll<HTMLElement>('[role=tab]')[to]?.focus();
    onPick(tabs[to]![0]);
  };
  return (
    <div className="tabs" role="tablist" aria-label={label} onKeyDown={key}>
      {tabs.map(([t, name], i) => (
        <button
          key={t}
          type="button"
          role="tab"
          id={id && `${id}-tab-${t}`}
          aria-selected={t === value}
          aria-controls={id && `${id}-tabpanel`}
          tabIndex={i === stop ? 0 : -1}
          className={t === value ? 'on' : undefined}
          onClick={() => onPick(t)}
        >
          {name}
        </button>
      ))}
    </div>
  );
}
