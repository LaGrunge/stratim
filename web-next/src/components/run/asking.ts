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

// What a form that asks the server as it is filled in has in common: it works at
// once, what is typed is asked for once the typing rests, and an answer that
// takes long tells how long.
import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { useClock } from '../../lib/hooks';

const TYPING_MS = 350;
const MAC = /Mac|iP/.test(globalThis.navigator?.platform ?? '');
export const SUBMIT_KEYS = MAC ? '⌘' : 'Ctrl';

export interface Asked<F> {
  form: F;
  /** the form as it is asked about: behind the other while one types */
  asked: F;
  update: (to: (f: F) => F, typed?: boolean) => void;
}

export function useAsked<F>(first: () => F): Asked<F> {
  const [form, setForm] = useState(first);
  const [asked, setAsked] = useState(form);
  const newest = useRef(form);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const update = useCallback((to: (f: F) => F, typed = false) => {
    const next = to(newest.current);
    newest.current = next;
    setForm(next);
    clearTimeout(timer.current);
    if (typed) timer.current = setTimeout(setAsked, TYPING_MS, next);
    else setAsked(next);
  }, []);
  return { form, asked, update };
}

/** For how many seconds an answer has been waited for, from the last change of the form on. */
export function useWaited(form: unknown, reading: boolean): number {
  const now = useClock(1000, reading);
  const since = useRef({ form, at: Date.now() });
  if (since.current.form !== form) since.current = { form, at: Date.now() };
  return reading ? Math.max(0, Math.round((now - since.current.at) / 1000)) : 0;
}

/** Enter in a field sends nothing: Ctrl or Cmd with it does. */
export const submitKeys = (press: () => void) => (e: KeyboardEvent<HTMLElement>) => {
  const at = e.target as HTMLElement;
  if (e.key !== 'Enter' || !(e.ctrlKey || e.metaKey) || e.defaultPrevented || at.closest('a, [role="dialog"]')) return;
  e.preventDefault();
  if (!e.repeat) press();
};

/** What is asked of the files, or of the server, is refused: not for a while, but as it is. */
export const isRefusal = (status: number) => status >= 400 && status < 500 && status !== 429;
