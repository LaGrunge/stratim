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

// What may be done with a cron, behind its three dots: in the list and in its form.
import { useCallback, useState, type ReactNode, type RefObject } from 'react';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';

/** A menu is about so high: with less under it, it opens upwards. */
const MENU_PX = 200;

export const Item = ({ bad, onClick, children }: { bad?: boolean; onClick: () => void; children: ReactNode }) => (
  <button type="button" role="menuitem" className={'pop-i' + (bad ? ' bad' : '')} onClick={onClick}>
    <span className="pop-t">{children}</span>
  </button>
);

export function Menu({
  name,
  busy,
  button,
  children,
}: {
  name: string;
  busy: boolean;
  button: RefObject<HTMLButtonElement | null>;
  children: (close: (then?: () => void) => () => void) => ReactNode;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const [up, setUp] = useState(false);
  const back = useFocusBack(open);
  // the same at each render: another would be off as the menu closes
  const both = useCallback(
    (e: HTMLButtonElement | null) => {
      back.current = button.current = e;
    },
    [back, button],
  );
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        className="btn quiet icon"
        ref={both}
        aria-label={`More for ${name}`}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-disabled={busy}
        onClick={(e) => {
          if (busy) return;
          setUp(window.innerHeight - e.currentTarget.getBoundingClientRect().bottom < MENU_PX);
          setOpen(!open);
        }}
      >
        <Icon name="more" />
      </button>
      {open && (
        <Pop className={'end' + (up ? ' up' : '')} role="menu" name={name} onClose={() => setOpen(false)}>
          {children((then) => () => {
            setOpen(false);
            then?.();
          })}
        </Pop>
      )}
    </div>
  );
}
