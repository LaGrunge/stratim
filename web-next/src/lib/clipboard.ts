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

// Copying text, and the transient "Copied" of the button that did it.
import { useCallback, useEffect, useRef, useState } from 'react';

/** Copies text: the async clipboard API, else a hidden textarea and execCommand. */
export async function copyText(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    return;
  } catch {
    // no clipboard API (an insecure origin) or no permission: the old way
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  // under an open sheet nothing can be selected
  ([...document.querySelectorAll('dialog[open]')].at(-1) ?? document.body).append(ta);
  ta.select();
  const ok = document.execCommand('copy');
  ta.remove();
  if (!ok) throw new Error('copy refused');
}

/** Copies a text that is still to come: asked for within the press, as Safari wants it. */
async function copyLater(text: Promise<string>): Promise<void> {
  try {
    const blob = text.then((t) => new Blob([t], { type: 'text/plain' }));
    await navigator.clipboard.write([new ClipboardItem({ 'text/plain': blob })]);
  } catch {
    await copyText(await text);
  }
}

/**
 * copy(key, text) copies and marks `key` copied for a moment (or failed);
 * `state(key)` tells which, for the button's label.
 */
export function useCopy(ms = 1600) {
  const [done, setDone] = useState<{ key: string; ok: boolean } | undefined>();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const copy = useCallback(
    async (key: string, text: string | (() => Promise<string> | string)) => {
      let ok = true;
      try {
        const t = typeof text === 'string' ? text : text();
        await (typeof t === 'string' ? copyText(t) : copyLater(t));
      } catch {
        ok = false;
      }
      setDone({ key, ok });
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setDone(undefined), ms);
    },
    [ms],
  );
  const state = (key: string): 'copied' | 'failed' | undefined =>
    done?.key === key ? (done.ok ? 'copied' : 'failed') : undefined;
  return { copy, state };
}
