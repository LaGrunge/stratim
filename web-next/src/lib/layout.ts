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

import { useSyncExternalStore } from 'react';

/**
 * How the pages are laid out, by the width of the window alone: a phone, its
 * screens in a bar below; a tablet, or a phone on its side, with the narrow
 * rail; the full pages from 1180px up. The *Phone.css files hold the first
 * two; scripts/page-css.ts checks that they have the same widths.
 */
export type Layout = 'phone' | 'tablet' | 'wide';

const PHONE = '(width < 700px)';
/** What the *Phone.css files are for. index.html loads the one of the frame with the same words. */
export const NARROW = '(width < 1180px)';

// the unit tests render without a window: wide
const phone = globalThis.matchMedia?.(PHONE);
const narrow = globalThis.matchMedia?.(NARROW);

export const getLayout = (): Layout => (phone?.matches ? 'phone' : narrow?.matches ? 'tablet' : 'wide');

export function onLayout(fn: () => void): () => void {
  phone?.addEventListener('change', fn);
  narrow?.addEventListener('change', fn);
  return () => {
    phone?.removeEventListener('change', fn);
    narrow?.removeEventListener('change', fn);
  };
}

export const useLayout = (): Layout => useSyncExternalStore(onLayout, getLayout, getLayout);

/** How long a page waits for its first answer, and for its styles, before it shows its skeleton. */
export const WAIT_MS = 400;
/** After this long a list is shown without its styles: hard to use, not gone. */
const UNSTYLED_MS = 5000;

/** The styles asked for, by their address, till they are read or have failed; the failed are forgotten. */
const asked = new Map<string, Promise<void>>();
/** Read, or waited for once in vain: no page waits for them any more. */
const settled = new Set<string>();
/** Waited for now. */
const late = new Set<string>();
const listeners = new Set<() => void>();
const onLate = (fn: () => void) => {
  listeners.add(fn);
  return () => void listeners.delete(fn);
};

function ask(href: string): Promise<void> {
  const link = document.createElement('link');
  link.rel = 'stylesheet';
  // on once it is read: Safari holds back the styles of the whole page for one on its way
  link.media = 'not all';
  link.fetchPriority = narrow?.matches ? 'high' : 'low';
  // told if it does not come, by index.html
  link.dataset.page = NARROW;
  link.href = href;
  const come = new Promise<void>((done) => {
    const loaded = () => {
      link.media = NARROW;
      settled.add(href);
      done();
    };
    link.addEventListener('load', loaded, { once: true });
    link.addEventListener('error', () => {
      // the next page that needs it asks again
      link.remove();
      asked.delete(href);
      done();
    });
  });
  asked.set(href, come);
  document.head.append(link);
  return come;
}

/**
 * Loads what a screen looks like in a narrow window, and waits for it, not for
 * long (useStyled). In a wide one the browser reads it last and nothing waits.
 */
export function narrowCss(href: string): Promise<void> | undefined {
  const come = asked.get(href) ?? ask(href);
  if (settled.has(href) || !narrow?.matches) return;
  late.add(href);
  return new Promise((done) => {
    const end = () => {
      settled.add(href);
      late.delete(href);
      listeners.forEach((fn) => fn());
      done();
    };
    void come.then(end);
    setTimeout(end, UNSTYLED_MS);
    setTimeout(done, WAIT_MS);
  });
}

/** Whether a screen has its styles (narrowCss); till then it shows its skeleton. */
export const useStyled = (href: string): boolean =>
  useSyncExternalStore(
    onLate,
    () => !late.has(href),
    () => true,
  );
