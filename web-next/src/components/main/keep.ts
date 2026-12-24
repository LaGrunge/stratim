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

// What Main keeps in place while it is read again behind the reader.
import { useLayoutEffect, useRef, useState, type RefObject } from 'react';
import type { HeadView } from '../../lib/api/types';
import { inPlace } from '../../lib/model/headList';
import { standOf } from '../../lib/model/heads';

export const headKey = (h: HeadView) => `${h.repo}/${h.kind}/${h.name}`;

/**
 * Which rows are open. A default branch that is red when the page is opened is
 * open by itself; one that turns red later is not, nor is a cron: it would push
 * away what is being read. A choice of the reader holds. While a row is open
 * the rows keep their order; one open by itself holds them once the first
 * answer is here, not those kept from an earlier visit.
 */
export function useOpenRows(data: { items: HeadView[] } | undefined, view: string, settled: boolean) {
  const [chosen, setChosen] = useState<{ view: string; rows: ReadonlyMap<string, boolean> }>({ view, rows: new Map() });
  const first = useRef({ view: '', done: false, open: new Set<string>() });
  const last = useRef<{ data?: object; rows: HeadView[] }>({ rows: [] });
  const clicked = useRef<string>(undefined);
  const rows = chosen.view === view ? chosen.rows : new Map<string, boolean>();

  if (first.current.view !== view) first.current = { view, done: false, open: new Set() };
  const isOpen = (h: HeadView) => !!h.break && (rows.get(headKey(h)) ?? first.current.open.has(headKey(h)));
  const holds = last.current.rows.filter((h) => isOpen(h) && (first.current.done || rows.has(headKey(h))));
  if (data && !first.current.done) {
    const now = Date.now();
    first.current.open = new Set(data.items.filter((h) => h.kind !== 'cron' && standOf(h, now) === 'red').map(headKey));
    first.current.done = settled;
  }
  if (last.current.data !== data)
    last.current = {
      data,
      rows: data ? inPlace(data.items, last.current.rows.map(headKey), headKey, holds.length > 0) : [],
    };
  // the row just clicked, else the one the reader opened last, else the first that is open by itself
  const kept = clicked.current ?? [...rows].findLast(([, open]) => open)?.[0] ?? (holds[0] && headKey(holds[0]));
  useLayoutEffect(() => {
    clicked.current = undefined;
  });
  return {
    items: last.current.rows,
    isOpen,
    toggle: (h: HeadView) => {
      const key = (clicked.current = headKey(h));
      const next = new Map(rows);
      next.delete(key); // the last one is the one opened last
      setChosen({ view, rows: next.set(key, !isOpen(h)) });
    },
    /** whose place is kept */
    kept,
  };
}

/** What scrolls the element: the first around it that does. */
function scrollerOf(e: Element): Element {
  for (let p = e.parentElement; p; p = p.parentElement) if (/auto|scroll/.test(getComputedStyle(p).overflowY)) return p;
  return document.documentElement;
}

/** Where the rows are in the window, by their keys. */
const placesOf = (list: Element | null, keys: readonly string[]) =>
  new Map(keys.flatMap((k, i) => (list?.children[i] ? [[k, list.children[i].getBoundingClientRect()] as const] : [])));

/**
 * Keeps what is read where it is when the rows above it grow, shrink or go:
 * the row given, when it is in view, else the first one that begins in view,
 * once the list is scrolled. The browser does so by itself in some, and not when a row takes
 * another place.
 */
export function useKeptPlace(list: RefObject<HTMLElement | null>, keys: readonly string[], row: string | undefined) {
  const drawn = useRef<readonly string[]>([]);
  // as they are before this render is drawn: where it scrolled to since the last one is told nowhere else
  const before = placesOf(list.current, drawn.current);
  const wasAt = useRef(0);
  wasAt.current = list.current ? scrollerOf(list.current).scrollTop : 0;
  useLayoutEffect(() => {
    drawn.current = keys;
    const el = list.current;
    if (!el || !before.size) return;
    const scroller = scrollerOf(el);
    const { top, bottom } = scroller.getBoundingClientRect();
    const seen = (k: string) => before.get(k)!.bottom > top && before.get(k)!.top < bottom && keys.includes(k);
    const key =
      row !== undefined && before.has(row) && seen(row)
        ? row
        : wasAt.current > 0
          ? ([...before.keys()].find((k) => seen(k) && before.get(k)!.top >= top - 1) ?? [...before.keys()].find(seen))
          : undefined;
    const now = key === undefined ? undefined : placesOf(el, keys).get(key);
    const by = now ? now.top - before.get(key!)!.top : 0;
    if (by) scroller.scrollTop += by;
  });
}
