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

import { useLayoutEffect, useRef, type ComponentPropsWithRef, type ReactNode } from 'react';
import { useLayout } from '../lib/layout';
import { focusAgain } from '../lib/focus';
import { useSecondClick } from '../lib/secondClick';
import { useBackCloses } from '../lib/sheets';
import { Icon } from './glyphs';
import { Notice } from './SignedOut';

/** So long the veil of a sheet that opens takes no click. */
const VEIL_MS = 400;

/**
 * A sheet over the page of a narrow window: from the bottom of a phone, from
 * the side of a tablet. Modal, so the focus stays in it and goes back to what
 * opened it. Closed by Esc, by Back and by a tap beside it. Its styles are in
 * ShellPhone.css: a wide window has none.
 */
export function Sheet({
  onClose,
  className,
  ...rest
}: { onClose: () => void } & Omit<ComponentPropsWithRef<'dialog'>, 'ref' | 'onClose'>) {
  const ref = useRef<HTMLDialogElement>(null);
  const since = useRef(0);
  useSecondClick();
  useLayoutEffect(() => {
    const dialog = ref.current!;
    const from = document.activeElement;
    dialog.showModal();
    since.current = new Event('open').timeStamp;
    // the field it is opened for; the browser takes the first button, Close
    dialog.querySelector<HTMLElement>('[data-first]')?.focus();
    return () => {
      dialog.close();
      focusAgain(from);
    };
  }, []);
  useBackCloses(onClose);
  return (
    <dialog
      ref={ref}
      aria-modal="true"
      {...rest}
      role={rest.role ?? 'dialog'}
      className={'sheet' + (className ? ' ' + className : '')}
      // by Esc, or by what a phone has for it; the browser does not always ask
      // first (cancel). React tells of a sheet within too, and late of a
      // closing that opened again
      onClose={(e) => {
        if (e.target === e.currentTarget && !e.currentTarget.open) onClose();
      }}
      // a key in the sheet is not a shortcut of the page under it; the arrows are of its menu (menuKeys)
      onKeyDown={(e) => {
        if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') e.stopPropagation();
      }}
      onClick={(e) => {
        // of the veil the dialog itself is told, as of its own padding
        if (e.target !== e.currentTarget) return;
        // meant for what was there before the sheet
        if (e.detail && e.timeStamp - since.current < VEIL_MS) return;
        const { left, right, top, bottom } = e.currentTarget.getBoundingClientRect();
        if (e.clientX < left || e.clientX > right || e.clientY < top || e.clientY > bottom) onClose();
      }}
    >
      {rest.children}
      <Notice />
    </dialog>
  );
}

/** The name of a sheet, and its button to close it. */
export function SheetHead({ title, onClose, children }: { title: string; onClose: () => void; children?: ReactNode }) {
  return (
    <div className="sh-h">
      <b>{title}</b>
      {children}
      <Close onClick={onClose} />
    </div>
  );
}

/** first: the focus of the sheet begins at it, whatever is before it. */
export function Close({ onClick, first }: { onClick: () => void; first?: boolean }) {
  return (
    <button type="button" className="btn icon quiet" aria-label="Close" onClick={onClick} data-first={first}>
      <Icon name="x" />
    </button>
  );
}

/** What a button opens (usePopover): a card by the button, on a phone a sheet with its name. */
export function Pop({
  as: Card = 'div',
  className,
  name,
  onClose,
  children,
  role,
}: {
  /** span: within a line of text */
  as?: 'div' | 'span';
  className?: string;
  name: string;
  onClose: () => void;
  role: 'dialog' | 'menu' | 'note';
  children: ReactNode;
}) {
  const cls = 'pop' + (className ? ' ' + className : '');
  return useLayout() === 'phone' ? (
    <Sheet className={cls} onClose={onClose} role={role === 'menu' ? undefined : role} aria-label={name}>
      <SheetHead title={name} onClose={onClose} />
      {/* a menu has nothing but its items: the button that closes the sheet is outside of it */}
      {role === 'menu' ? (
        <div role="menu" aria-label={name}>
          {children}
        </div>
      ) : (
        children
      )}
    </Sheet>
  ) : (
    <Card className={cls} role={role} aria-label={role === 'note' ? undefined : name}>
      {children}
    </Card>
  );
}
