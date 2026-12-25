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

import { useCallback, useEffect, useRef, useState, type RefObject } from 'react';
import { useQuery, type UseQueryResult } from '@tanstack/react-query';
import { q } from './api/client';
import type { Whoami } from './api/types';
import { useStyled } from './layout';
import { moveCursor } from './model/cursor';
import { ignoreSecondClick, lastClickIn } from './secondClick';

/** True once the first content is painted: what is not needed for it waits until then. */
export function useAfterPaint(): boolean {
  const [ready, setReady] = useState(false);
  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | undefined;
    const raf = requestAnimationFrame(() => (t = setTimeout(() => setReady(true), 0)));
    return () => {
      cancelAnimationFrame(raf);
      clearTimeout(t);
    };
  }, []);
  return ready;
}

/**
 * The signed-in user's login. Read after the first paint, so that it never
 * counts among the requests before content (the Mine scope reads it before).
 */
export function useMe(now = false): string | undefined {
  return useWhoami(now)?.user?.login;
}

/**
 * Whoami, read after the first paint (or at once with now): one query that
 * useMe and useMyAvatar select from.
 */
export function useWhoami(now = false): Whoami | undefined {
  const ready = useAfterPaint();
  return useQuery({ ...q.whoami(), enabled: ready || now, retry: false }).data;
}

/** The URL of the signed-in user's picture, read as useMe reads the login. */
export function useMyAvatar(): string | undefined {
  return useWhoami()?.user?.avatar_url;
}

/** Date.now() every ms milliseconds while on; the time of the render while off. */
export function useClock(ms: number, on = true): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [ms, on]);
  return on ? now : Date.now();
}

/** What was read less than this ago is not read again at once when the user comes back. */
export const RETURN_GAP_MS = 5000;

/**
 * Reads a query again when the user comes back to the tab or its window: what
 * they did elsewhere shows. Going back and forth reads it once in
 * RETURN_GAP_MS at most, and no return is lost: one too soon is read later.
 */
export function useRereadOnReturn(query: UseQueryResult, on = true): void {
  const ref = useRef(query);
  ref.current = query;
  useEffect(() => {
    if (!on) return;
    let away = false;
    let t: ReturnType<typeof setTimeout> | undefined;
    const look = (e: Event) => {
      if (document.visibilityState === 'hidden' || e.type === 'blur') {
        away = true;
        clearTimeout(t);
      } else if (away) {
        away = false;
        const { dataUpdatedAt, errorUpdatedAt } = ref.current;
        const wait = Math.max(dataUpdatedAt, errorUpdatedAt) + RETURN_GAP_MS - Date.now();
        t = setTimeout(() => void ref.current.refetch({ cancelRefetch: false }), Math.max(0, wait));
      }
    };
    document.addEventListener('visibilitychange', look);
    window.addEventListener('blur', look);
    window.addEventListener('focus', look);
    return () => {
      clearTimeout(t);
      document.removeEventListener('visibilitychange', look);
      window.removeEventListener('blur', look);
      window.removeEventListener('focus', look);
    };
  }, [on]);
}

/** Open state of a popover that closes on Esc and on a click outside it. */
export function usePopover<T extends HTMLElement>(): {
  open: boolean;
  setOpen: (v: boolean) => void;
  ref: RefObject<T | null>;
} {
  const [open, setOpen] = useState(false);
  const ref = useRef<T>(null);
  useEffect(() => {
    if (!open) return;
    const down = (e: PointerEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('pointerdown', down);
    document.addEventListener('keydown', key, true);
    return () => {
      document.removeEventListener('pointerdown', down);
      document.removeEventListener('keydown', key, true);
    };
  }, [open]);
  const set = useCallback((v: boolean) => {
    // the button that opens it stays where it is, and may be pressed again at once
    if (!v && lastClickIn('.pop')) ignoreSecondClick();
    setOpen(v);
  }, []);
  return { open, setOpen: set, ref };
}

/** Whether a key event is typing into a field. */
export function typing(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null;
  return !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable);
}

/**
 * Single-key shortcuts of a page, by KeyboardEvent.key ('r', 'C' is Shift C):
 * not while typing in a field, nor with Ctrl, Alt or Meta; Enter on a focused
 * button or link is that control's own. The handlers are read at the key
 * press, so they may change every render.
 */
export function useShortcuts(map: Record<string, (e: KeyboardEvent) => void>, on = true): void {
  const ref = useRef(map);
  ref.current = map;
  useEffect(() => {
    if (!on) return;
    const key = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || typing(e)) return;
      if (e.key === 'Enter' && (e.target as Element | null)?.closest?.('a, button')) return;
      const fn = ref.current[e.key];
      if (!fn) return;
      e.preventDefault();
      fn(e);
    };
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  }, [on]);
}

/**
 * The cursor of a list over the keys of its rows: j, k and the arrows move
 * it. It stays on its row as rows come and go, and starts over in another
 * view (a tab, a filter, an order). A move takes the focus off any link or
 * button, so that the next Enter is the row's; while the focus is in an open
 * menu the keys are not the list's.
 */
export function useListCursor(keys: readonly string[], view = '', onMove?: (i: number) => void) {
  const [cursor, setCursor] = useState<{ view: string; key: string } | undefined>();
  // forgotten, not hidden: coming back to the view starts over too
  if (cursor && cursor.view !== view) setCursor(undefined);
  const key = cursor?.view === view ? cursor.key : undefined;
  const at = key === undefined ? -1 : keys.indexOf(key);
  const seen = useRef(0);
  if (at >= 0) seen.current = at;
  const select = useCallback((key: string) => setCursor({ view, key }), [view]);
  const move = (delta: number) => {
    const focused = document.activeElement;
    if (focused?.closest('[role="dialog"], [role="menu"], [aria-haspopup][aria-expanded="true"]')) return;
    const i = moveCursor(keys, key === undefined ? undefined : { key, at: seen.current }, delta);
    if (i === undefined) return;
    if (focused instanceof HTMLElement && focused.matches('a, button')) focused.blur();
    select(keys[i]!);
    onMove?.(i);
  };
  return {
    /** the index of its row, -1 when it is on none */
    at,
    select,
    shortcuts: { j: () => move(1), k: () => move(-1), ArrowDown: () => move(1), ArrowUp: () => move(-1) },
  };
}

/**
 * For a strip of radio buttons that goes sideways in a narrow window: brings
 * the chosen one into view. css: the styles that make it so; ready: whether
 * the counts are in it, which make it wider. Who has scrolled it is let be
 * till another is chosen.
 */
export function useChosenInView<T extends HTMLElement>(
  css: string,
  chosen: string | undefined,
  ready: boolean,
): RefObject<T | null> {
  const box = useRef<T>(null);
  const put = useRef<{ chosen: string | undefined; left: number }>(undefined);
  const styled = useStyled(css);
  useEffect(() => {
    const e = box.current;
    const on = e?.querySelector('[aria-checked="true"]')?.getBoundingClientRect();
    if (!e || !on) return;
    if (put.current && put.current.chosen === chosen && Math.abs(e.scrollLeft - put.current.left) > 1) return;
    const { left, width } = e.getBoundingClientRect();
    e.scrollLeft += on.left + on.width / 2 - left - width / 2;
    put.current = { chosen, left: e.scrollLeft };
  }, [styled, chosen, ready]);
  return box;
}
