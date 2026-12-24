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

import type { KeyboardEvent } from 'react';
import { overRadios, STEP, withModifier } from '../lib/focus';
import { Icon, type IconName } from './glyphs';
import './Segments.css';

/** One of a few, side by side: a group of radio buttons, the arrows choose. saved: a choice
 * is saved at once, so they only move the focus there. */
export function Segments<T extends string>({
  label,
  value,
  options,
  onChange,
  saved,
}: {
  label: string;
  value: T;
  options: readonly (readonly [T, string, IconName?])[];
  onChange: (v: T) => void;
  saved?: boolean;
}) {
  const key = (e: KeyboardEvent<HTMLElement>) => {
    const step = STEP[e.key];
    if (!step || withModifier(e)) return;
    e.preventDefault();
    // from none, either arrow goes to an end
    const to = (options.findIndex(([v]) => v === value) + step + options.length) % options.length;
    e.currentTarget.querySelectorAll('button')[to]?.focus();
    onChange(options[to]![0]);
  };
  // the first is reached by the keyboard while none is chosen
  const none = !options.some(([v]) => v === value);
  return (
    <div className="segs" role="radiogroup" aria-label={label} onKeyDown={saved ? overRadios : key}>
      {options.map(([v, text, icon], i) => (
        <button
          key={v}
          type="button"
          role="radio"
          aria-checked={v === value}
          tabIndex={v === value || (none && i === 0) ? 0 : -1}
          className={v === value ? 'on' : undefined}
          onClick={() => onChange(v)}
        >
          {icon && <Icon name={icon} size={14} />}
          {text}
        </button>
      ))}
    </div>
  );
}
