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

import type { ReactNode } from 'react';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import type { IconName } from '../glyphs';
import { Pop } from '../Sheet';
import { Trigger } from './Trigger';

/** A menu that sets one value, each with how many have it; with any, one that sets none. */
export function Pick({
  label,
  icon,
  value,
  any,
  total,
  options,
  show = (v) => v,
  mark,
  isSet = !!value,
  end = false,
  onPick,
}: {
  label: string;
  icon?: IconName;
  value: string | undefined;
  any?: string;
  total?: number;
  options: readonly { value: string; count?: number }[];
  /** the value on the button, shorter than in the menu */
  show?: (v: string) => string;
  mark?: (v: string) => ReactNode;
  isSet?: boolean;
  end?: boolean;
  onPick: (v: string | undefined) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  const all: readonly { value: string | undefined; count?: number }[] =
    any === undefined ? options : [{ value: undefined, count: total }, ...options];
  return (
    <div className={'pop-anchor' + (end ? ' srt' : '')} ref={ref} onKeyDown={menuKeys}>
      <Trigger
        label={label}
        icon={icon}
        shown={value ? show(value) : (any ?? '')}
        isSet={isSet}
        open={open}
        onClick={() => setOpen(!open)}
        btnRef={button}
      />
      {open && (
        <Pop className={end ? 'end' : undefined} onClose={() => setOpen(false)} role="dialog" name={label}>
          {all.map((o) => (
            <button
              key={o.value ?? ''}
              type="button"
              role="menuitemradio"
              aria-checked={o.value === value}
              className={'pop-i' + (o.value === value ? ' on' : '')}
              onClick={() => {
                onPick(o.value);
                setOpen(false);
              }}
            >
              {o.value !== undefined && mark?.(o.value)}
              <span className="pop-t">{o.value === undefined ? any : any === undefined ? show(o.value) : o.value}</span>
              {o.count !== undefined && <span className="c">{o.count}</span>}
            </button>
          ))}
        </Pop>
      )}
    </div>
  );
}
