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

// Where the focus goes on a page of cards and lists: over its rows, through
// an open menu, and back when what held it is gone.
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';

const rowsOf = () => [...document.querySelectorAll<HTMLElement>('[data-row]')];

/**
 * Moves the focus over the rows (data-row) of a list; Enter is then the
 * row's own. From within what a row has opened (data-under, the row's key)
 * it goes on from that row. In a menu the keys are not the list's.
 */
export function moveRow(delta: 1 | -1): void {
  const focused = document.activeElement;
  if (focused?.closest('[role="dialog"], [role="menu"], [aria-haspopup][aria-expanded="true"]')) return;
  const rows = rowsOf();
  const under = focused?.closest<HTMLElement>('[data-under]')?.dataset.under;
  const at = rows.findIndex((r) => r === focused || r.dataset.row === under);
  if (at < 0) return rows.at(delta > 0 ? 0 : -1)?.focus();
  // up from what is under a row is the row itself
  const to = under !== undefined && delta < 0 ? at : at + delta;
  rows[Math.min(rows.length - 1, Math.max(0, to))]?.focus();
}

/** Focuses a row by its key, else the first one. */
export function focusRow(key: string | undefined): void {
  const rows = rowsOf();
  (rows.find((r) => r.dataset.row === key) ?? rows[0])?.focus();
}

/** A key of the browser or the system, not of the page: Alt+Left is Back. */
export const withModifier = (e: { altKey: boolean; ctrlKey: boolean; metaKey: boolean }) =>
  e.altKey || e.ctrlKey || e.metaKey;

/** The step of an arrow over radio buttons. */
export const STEP: Record<string, number> = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 };

/** Over radio buttons whose pick is saved at once: the arrows move the focus alone, up to an end. */
export function overRadios(e: KeyboardEvent<HTMLElement>): void {
  const step = STEP[e.key];
  if (!step || withModifier(e)) return;
  e.preventDefault();
  const all = [...e.currentTarget.querySelectorAll('button')];
  all[all.indexOf(e.target as HTMLButtonElement) + step]?.focus();
}

/** For what scrolls by itself: Up and Down are its own, not the list's. */
export function ownArrows(e: KeyboardEvent<HTMLElement>): void {
  if (e.key === 'ArrowUp' || e.key === 'ArrowDown') e.stopPropagation();
}

/** The keys of an anchor with an open menu: the arrows from its button into the menu and over its items, Home and End. */
export function menuKeys(e: KeyboardEvent<HTMLElement>): void {
  const delta = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
  // in a field they are of its text
  const end = (e.target as HTMLElement).tagName === 'INPUT' ? undefined : { Home: 0, End: -1 }[e.key];
  const items = [
    ...e.currentTarget.querySelectorAll<HTMLElement>(
      ':is([role="dialog"] :is(button, a), [role="menu"] [role^="menuitem"]):not(:disabled, .sh-h *)',
    ),
  ];
  if ((!delta && end === undefined) || withModifier(e) || !items.length) return;
  e.preventDefault();
  if (end !== undefined) return items.at(end)!.focus();
  const at = items.indexOf(document.activeElement as HTMLElement);
  items[at < 0 && delta < 0 ? items.length - 1 : (at + delta + items.length) % items.length]!.focus();
}

/**
 * Gives the focus back to what had it, when nothing has it now. A browser does
 * so itself as a dialog closes, but Safari focuses nothing while styles load:
 * it is tried until they are here.
 */
export function focusAgain(e: Element | null, until = performance.now() + 5000): void {
  if (!(e instanceof HTMLElement) || !e.isConnected || e === document.body) return;
  if (document.activeElement && document.activeElement !== document.body) return;
  e.focus();
  if (document.activeElement !== e && performance.now() < until) requestAnimationFrame(() => focusAgain(e, until));
}

/** Gives the focus back to the button of a popover that closed with the focus in it. */
export function useFocusBack(open: boolean): RefObject<HTMLButtonElement | null> {
  const button = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (!open) return;
    return () => {
      const at = document.activeElement;
      if (!at || at === document.body) button.current?.focus();
    };
  }, [open]);
  return button;
}

/** A list cut short, with a button that shows the rest: the focus goes on to the first item that button showed. */
export function useMore<T extends HTMLElement>(items: string) {
  const box = useRef<T>(null);
  const first = useRef<number>(undefined);
  const [all, setAll] = useState(false);
  useLayoutEffect(() => {
    if (first.current === undefined) return;
    box.current?.querySelectorAll<HTMLElement>(items)[first.current]?.focus();
    first.current = undefined;
  }, [all, items]);
  return {
    all,
    box,
    /** shown are the items there were before */
    more: (shown: number) => {
      first.current = shown;
      setAll(true);
    },
  };
}
