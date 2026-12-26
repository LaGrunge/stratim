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

// The Back button closes what lies over the page: a sheet, Jump to, the tip of
// a run. While something is open, an entry of the same address lies in the
// history over the page's own, so that Back has somewhere to go within the
// page; the router is not told of it. It is always the last one: a page opened
// from a sheet takes its place, and with nothing open it is stepped off.
import { useLayoutEffect, useRef } from 'react';
import { forgetClick } from './secondClick';

interface Entry {
  sheet?: true;
  __TSR_index?: number;
}

/** The page shown, as the router has it. */
interface Shown {
  href: string;
  state: object & Entry;
}

/** What is open, the topmost last, by how it closes. */
const open: (() => void)[] = [];
/** The step this file has made in the history and is still to hear of: onto the entry, or off it. */
let step: 'on' | 'off' | undefined;
/** A page was opened while the step off was on its way. */
let moved = false;
let shown: () => Shown = () => ({ href: '', state: {} });

const here = () => (window.history.state ?? {}) as Entry;
const put = (how: 'pushState' | 'replaceState', state: unknown, href?: string | URL | null) =>
  // the router has methods of its own on the object: these it does not hear
  History.prototype[how].call(window.history, state, '', href);

function go(to: 'on' | 'off', by = to === 'on' ? 1 : -1) {
  step = to;
  window.history.go(by);
}

function putEntry() {
  if (!open.length || step || here().sheet) return;
  put('pushState', { ...here(), sheet: true, __TSR_index: (shown().state.__TSR_index ?? 0) + 0.5 });
}

/** Whether the step back or forward was within the page: the router then does not hear of it. */
function within(): boolean {
  const { sheet, __TSR_index: at = 0 } = here();
  const { href, state } = shown();
  const page = state.__TSR_index ?? 0;
  if (sheet) {
    // with nothing open: gone meanwhile, or come to by Forward
    if (open.length) step = undefined;
    else go('off');
    return true;
  }
  if (step === 'off') {
    step = undefined;
    if (moved) {
      moved = false;
      go('off', 1);
      return true;
    }
    if (at === page) {
      // the address may have changed under the sheet, as that of a filter does
      if (href !== window.location.href.slice(window.location.origin.length))
        put('replaceState', { ...state, sheet: undefined }, href);
      putEntry();
      return true;
    }
  } else if (step === 'on' && at > page) {
    // Back was faster than the step onto the entry
    go('off');
    return true;
  }
  if (!open.length) return false;
  if (step === 'on' && at < page) {
    // Back was pressed before the step onto the entry was made, and WebKit made Back alone:
    // it closes the next one all the same, and the page stays
    forgetClick();
    open.pop()!();
    go(open.length ? 'on' : 'off', page - at + (open.length ? 1 : 0));
    return true;
  }
  if (at === page) {
    forgetClick();
    open.pop()!();
    if (open.length) go('on');
    return true;
  }
  // several steps at once: to another page, with nothing over it
  for (const close of open.splice(0)) close();
  return false;
}

/** Call it before the router is made, which is not to hear of the steps within a page. */
export function watchSheets(page: () => Shown): void {
  shown = page;
  window.addEventListener('popstate', (e) => within() && e.stopImmediatePropagation(), { capture: true });
  const { history } = window;
  history.pushState = (state, _, href) => {
    const over = here().sheet;
    if (over && step === 'off') moved = true;
    put(over ? 'replaceState' : 'pushState', state, href);
    // once React is through: what the page was opened from closes with it, or stays, over the new one
    queueMicrotask(putEntry);
  };
  history.replaceState = (state: Entry | null, _, href) =>
    put(
      'replaceState',
      here().sheet && state ? { ...state, sheet: true, __TSR_index: (state.__TSR_index ?? 0) + 0.5 } : state,
      href,
    );
  // loaded again with something open, which it no longer is
  const { sheet, __TSR_index: at = 0 } = here();
  if (!sheet) return;
  put('replaceState', { ...here(), __TSR_index: Math.floor(at) });
  go('off');
}

/** While it is on, Back closes this and stays on the page. */
export function useBackCloses(onClose: () => void, on = true): void {
  const close = useRef(onClose);
  close.current = onClose;
  useLayoutEffect(() => {
    if (!on) return;
    const mine = () => close.current();
    open.push(mine);
    putEntry();
    return () => {
      const i = open.indexOf(mine);
      if (i >= 0) open.splice(i, 1);
      // later: a link closes it and opens a page, which takes the place of the entry
      setTimeout(() => {
        if (!open.length && !step && here().sheet) go('off');
      });
    };
  }, [on]);
}
