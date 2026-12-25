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

// The menus behind "⋯": that of the pipeline and that of a step.
import type { ReactNode } from 'react';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import type { useCopy } from '../../lib/clipboard';
import { Icon, type IconName } from '../glyphs';
import { Pop } from '../Sheet';

/** The button and what it opens: the arrows go over the items, Esc closes it and the focus is on the button again. */
export function Menu({
  name,
  small,
  testid,
  children,
}: {
  name: string;
  small?: boolean;
  testid: string;
  children: (close: () => void) => ReactNode;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  const close = () => setOpen(false);
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        ref={button}
        className={'btn icon' + (small ? ' sm quiet' : '')}
        aria-label={name}
        title={name}
        aria-expanded={open}
        aria-haspopup="menu"
        onClick={() => setOpen(!open)}
        onKeyDown={(e) => {
          if (e.key !== 'ArrowDown' || open) return;
          e.preventDefault();
          e.stopPropagation();
          setOpen(true);
        }}
        data-testid={testid}
      >
        <Icon name="more" />
      </button>
      {open && (
        <Pop className="end" onClose={close} role="menu" name={name}>
          {children(close)}
        </Pop>
      )}
    </div>
  );
}

export const Line = () => <div className="pop-sep" role="separator" />;

/** An item that copies: its words tell how it went. */
export function CopyItem({
  by,
  id,
  text,
  label,
  icon,
  children,
}: {
  by: ReturnType<typeof useCopy>;
  id: string;
  text: string;
  label: string;
  icon?: IconName;
  children?: ReactNode;
}) {
  const s = by.state(id);
  return (
    <button type="button" role="menuitem" className="pop-i" onClick={() => void by.copy(id, text)}>
      <span className="pop-t">
        {s === 'copied' ? 'Copied' : s === 'failed' ? 'Could not copy' : label}
        {children}
      </span>
      {s === 'copied' ? <Icon name="check" size={14} /> : icon && <Icon name={icon} size={14} />}
    </button>
  );
}
