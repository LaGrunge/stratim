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

import type { Locator } from '@playwright/test';

/** A name with no place to break but in a word. */
export const LONG_NAME = 'nightly_columnstore_regression_every_suite_ubuntu26_04_enterprise_asan';

/**
 * The right edge of the text of an element as it is seen: of the letters, as
 * the box of an element says nothing of text that runs out of it, up to where
 * the element itself cuts them off.
 */
export const textRight = (l: Locator) =>
  l.evaluate((el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const { right } = range.getBoundingClientRect();
    return getComputedStyle(el).overflowX === 'visible' ? right : Math.min(right, el.getBoundingClientRect().right);
  });

/**
 * What lies over what in the rows: the texts, by their own ink and as far as
 * the boxes around them show it, and the pictures. And what is out of its row.
 */
export const clashes = (rows: Locator) =>
  rows.evaluateAll((all) => {
    type Box = { of: Node; what: string; l: number; t: number; r: number; b: number };
    const out: string[] = [];
    for (const row of all) {
      const edge = row.getBoundingClientRect();
      const boxes: Box[] = [];
      const add = (of: Node, what: string, at: DOMRect) => {
        let { left: l, top: t, right: r, bottom: b } = at;
        for (let e = of.parentElement; e && e !== row; e = e.parentElement) {
          const s = getComputedStyle(e);
          if (s.clipPath !== 'none') return;
          if (s.overflowX === 'visible') continue;
          const c = e.getBoundingClientRect();
          // it cuts off within its border
          const [over, under] = [c.top + parseFloat(s.borderTopWidth), c.bottom - parseFloat(s.borderBottomWidth)];
          [l, t, r, b] = [Math.max(l, c.left), Math.max(t, over), Math.min(r, c.right), Math.min(b, under)];
        }
        if (r - l > 0.5 && b - t > 0.5) boxes.push({ of, what, l, t, r, b });
      };
      const texts = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
      while (texts.nextNode()) {
        const n = texts.currentNode as Text;
        if (!n.data.trim()) continue;
        const range = document.createRange();
        range.selectNodeContents(n);
        for (const r of range.getClientRects()) add(n, n.data.trim(), r);
      }
      for (const e of row.querySelectorAll('svg, img, .av, .strip, .btn, .tag'))
        add(e, '<' + (e.getAttribute('class') ?? e.tagName) + '>', e.getBoundingClientRect());
      for (const [i, a] of boxes.entries()) {
        if (a.l < edge.left - 0.5 || a.r > edge.right + 0.5) out.push(`${a.what} is out of its row`);
        for (const b of boxes.slice(i + 1)) {
          // a text that is cut short has a box with its dots and one without
          if (a.of === b.of) continue;
          // the sign of a verdict is on the corner of the picture of its reviewer
          if (a.of.parentElement === b.of.parentElement && a.of.parentElement?.matches('.r1')) continue;
          const w = Math.min(a.r, b.r) - Math.max(a.l, b.l);
          const h = Math.min(a.b, b.b) - Math.max(a.t, b.t);
          // a line of text is taller than its letters: two lines may share a little
          if (w <= 1 || h <= 4) continue;
          const holds = (x: Box, y: Box) =>
            /^<(btn|tag|av)/.test(x.what) && x.l <= y.l + 1 && x.r >= y.r - 1 && x.t <= y.t + 2 && x.b >= y.b - 2;
          if (holds(a, b) || holds(b, a)) continue;
          out.push(`${a.what} over ${b.what}, by ${w.toFixed(1)} × ${h.toFixed(1)}`);
        }
      }
    }
    return out;
  });
