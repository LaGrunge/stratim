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

// What the filter bars of the lists share: their look and the button of a filter.
import type { MouseEvent, RefObject } from 'react';
import { Glyph, Icon, type IconName } from '../glyphs';
import './filters.css';

/** The button of a filter: its name and what it is set to. */
export function Trigger({
  label,
  icon,
  glyph,
  shown,
  isSet,
  open,
  onClick,
  btnRef,
  opens = 'dialog',
}: {
  label: string;
  icon?: IconName;
  glyph?: boolean;
  shown: string;
  isSet: boolean;
  open: boolean;
  onClick: (e: MouseEvent) => void;
  btnRef?: RefObject<HTMLButtonElement | null>;
  opens?: 'dialog' | 'menu';
}) {
  return (
    <button
      ref={btnRef}
      type="button"
      className={'fl' + (isSet ? ' set' : '')}
      aria-expanded={open}
      aria-haspopup={opens}
      onClick={onClick}
      // a small window has no room for its name
      aria-label={`${label} ${shown}`}
      data-filter={label.toLowerCase()}
    >
      {glyph ? <Glyph kind="ok" size={12} /> : icon ? <Icon name={icon} size={15} /> : null}
      <span className="nm">{label}</span> <b>{shown}</b>
      <Icon name="chev-d" size={12} />
    </button>
  );
}
