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

import { Fragment, useLayoutEffect, useRef, type ReactNode } from 'react';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import type { IconName } from '../glyphs';
import { Pop } from '../Sheet';
import { Trigger } from './Trigger';

interface Option {
  value: string;
  count?: number;
  /** its name, when that is not the value */
  label?: string;
  /** a line before it */
  apart?: boolean;
}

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
  note,
  onPick,
}: {
  label: string;
  icon?: IconName;
  value: string | undefined;
  any?: string;
  total?: number;
  options: readonly Option[];
  /** the value on the button, shorter than in the menu */
  show?: (v: string) => string;
  mark?: (v: string) => ReactNode;
  isSet?: boolean;
  end?: boolean;
  /** said under the values */
  note?: string;
  onPick: (v: string | undefined) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  const byKey = useRef(false);
  // opened by a key, it is gone on with by the keys: from what is set
  useLayoutEffect(() => {
    if (open && byKey.current)
      ref.current?.querySelector<HTMLElement>('[role^="menuitem"][aria-checked="true"]')?.focus();
  }, [open, ref]);
  const all: readonly (Omit<Option, 'value'> & { value: string | undefined })[] =
    any === undefined ? options : [{ value: undefined, count: total }, ...options];
  return (
    <div className={'pop-anchor' + (end ? ' srt' : '')} ref={ref} onKeyDown={menuKeys}>
      <Trigger
        label={label}
        icon={icon}
        shown={value ? show(value) : (any ?? '')}
        isSet={isSet}
        open={open}
        onClick={(e) => {
          byKey.current = e.detail === 0;
          setOpen(!open);
        }}
        btnRef={button}
        opens="menu"
      />
      {open && (
        <Pop className={end ? 'end' : undefined} onClose={() => setOpen(false)} role="menu" name={label}>
          <div role="group" aria-label={note ?? label}>
            {all.map((o) => (
              <Fragment key={o.value ?? ''}>
                {o.apart && <div className="pop-sep" role="separator" />}
                <button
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
                  <span className="pop-t">
                    {o.label ?? (o.value === undefined ? any : any === undefined ? show(o.value) : o.value)}
                  </span>
                  {o.count !== undefined && <span className="c">{o.count}</span>}
                </button>
              </Fragment>
            ))}
          </div>
          {note && (
            <p className="fb-hint" aria-hidden="true">
              {note}
            </p>
          )}
        </Pop>
      )}
    </div>
  );
}
