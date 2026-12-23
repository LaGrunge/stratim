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
import { useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import type { HeadView } from '../../lib/api/types';
import { inPlace, standOf } from '../../lib/model/heads';

export const headKey = (h: HeadView) => `${h.repo}/${h.kind}/${h.name}`;

/**
 * Which rows are open. A default branch that is red when the page is opened is
 * open by itself; one that turns red later is not, nor is a cron: it would push
 * away what is being read. A choice of the reader holds. While they have a
 * row open the rows keep their order.
 */
export function useOpenRows(data: { items: HeadView[] } | undefined, view: string, settled: boolean) {
  const [chosen, setChosen] = useState<{ view: string; rows: ReadonlyMap<string, boolean> }>({ view, rows: new Map() });
  const first = useRef({ view: '', done: false, open: new Set<string>() });
  const last = useRef<{ data?: object; rows: HeadView[] }>({ rows: [] });
  const rows = chosen.view === view ? chosen.rows : new Map<string, boolean>();

  if (first.current.view !== view) first.current = { view, done: false, open: new Set() };
  if (data && !first.current.done) {
    const now = Date.now();
    first.current.open = new Set(data.items.filter((h) => h.kind !== 'cron' && standOf(h, now) === 'red').map(headKey));
    first.current.done = settled;
  }
  const held = [...rows.values()].some(Boolean);
  if (last.current.data !== data)
    last.current = { data, rows: data ? inPlace(data.items, last.current.rows.map(headKey), headKey, held) : [] };
  const isOpen = (h: HeadView) => !!h.break && (rows.get(headKey(h)) ?? first.current.open.has(headKey(h)));
  return {
    items: last.current.rows,
    isOpen,
    toggle: (h: HeadView) => setChosen({ view, rows: new Map(rows).set(headKey(h), !isOpen(h)) }),
    /** the row the reader opened last, whose place is kept */
    kept: useMemo(() => [...rows].findLast(([, open]) => open)?.[0], [rows]),
  };
}

/** What scrolls the element: the first around it that does. */
function scrollerOf(e: Element): Element {
  for (let p = e.parentElement; p; p = p.parentElement)
    if (/auto|scroll/.test(getComputedStyle(p).overflowY)) return p;
  return document.documentElement;
}

/**
 * Keeps what is read where it is when the rows above it grow, shrink or go:
 * the row given, when it is in view, else the first one in view. The browser
 * does so by itself in some, and not while a row is drawn anew.
 */
export function useKeptPlace(list: RefObject<HTMLElement | null>, keys: readonly string[], row: string | undefined) {
  const was = useRef<{ width: number; tops: Map<string, [top: number, bottom: number]> }>(undefined);
  useLayoutEffect(() => {
    const el = list.current;
    if (!el) return;
    const scroller = scrollerOf(el);
    const from = scroller === document.documentElement ? 0 : scroller.getBoundingClientRect().top;
    const y = scroller.scrollTop;
    const tops = new Map<string, [number, number]>();
    keys.forEach((k, i) => {
      const r = el.children[i]?.getBoundingClientRect();
      if (r) tops.set(k, [r.top - from + y, r.bottom - from + y]);
    });
    const before = was.current;
    was.current = { width: el.clientWidth, tops };
    if (!before || before.width !== el.clientWidth) return;
    const seen = ([top, bottom]: [number, number]) => bottom > y && top < y + scroller.clientHeight;
    const own = row !== undefined && before.tops.get(row);
    const key =
      own && seen(own) && tops.has(row)
        ? row
        : y > 0
          ? [...before.tops].find(([k, t]) => seen(t) && tops.has(k))?.[0]
          : undefined;
    if (key === undefined) return;
    const by = tops.get(key)![0] - before.tops.get(key)![0];
    if (by) scroller.scrollTop = y + by;
  });
}
