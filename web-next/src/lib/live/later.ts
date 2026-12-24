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

// The event stream before its code is there: that is loaded once a page has
// read what the stream is to keep current, so that it does not hold up the
// first paint. Nothing is lost between: the stream starts from the event the
// oldest of these answers is as of, as it does after it was cut off.
import type { QueryClient } from '@tanstack/react-query';
import { asOf } from './asOf';
import type { LiveState, LiveStream } from './stream';

/** Between asking for a file that the server has, which did not come. */
const AGAIN_MS = 10_000;

export interface LaterDeps {
  load: () => Promise<LiveStream>;
  setTimer?: (fn: () => void, ms: number) => unknown;
  /** Calls once the server, which was away, is back (index.html); gives what ends that. */
  back?: (error: unknown, again: () => void) => () => void;
}

export function createLiveLater(qc: QueryClient, deps: LaterDeps): LiveStream {
  const { load, setTimer = (fn, ms) => setTimeout(fn, ms), back = whenBack } = deps;
  const opened = Date.now();
  let live: LiveStream | undefined;
  let asked = false;
  let since = Infinity;
  let focused: number | undefined;
  let lost = false;
  let closed = false;
  let failures = 0;
  /** why the page is not kept current, and will not be by itself, or not soon */
  let failed: { part?: string } | undefined;
  const listeners = new Set<() => void>();
  const tell = () => listeners.forEach((l) => l());

  /** The event to start from: a page may have told none, and others have read theirs meanwhile. */
  function from(): number | undefined {
    for (const { state } of qc.getQueryCache().getAll()) {
      // what an earlier visit kept is read again anyway
      if (state.dataUpdatedAt < opened) continue;
      since = Math.min(since, asOf(state.data) ?? Infinity);
    }
    return since === Infinity ? undefined : since;
  }

  function read() {
    load().then(
      (l) => {
        if (closed) return l.close();
        live = l;
        failed = undefined;
        l.subscribe(tell);
        if (focused === undefined) l.start(from());
        else l.focus(focused, from());
        tell();
      },
      (error: { part?: string } | undefined) => {
        // what readPart of index.html tells of a file that did not come, after it asked again
        const part = error?.part;
        lost = part === 'away';
        if (lost) {
          const end = back(error, () => {
            end();
            if (!closed) read();
          });
        } else {
          // the same one as long as it is the same reason: what tells it waits on it
          if ((part === 'new' || failures++) && (!failed || failed.part !== part)) failed = error ?? {};
          // a new version has other files
          if (part !== 'new') setTimer(() => !closed && read(), AGAIN_MS);
        }
        tell();
      },
    );
  }

  function want(at?: number) {
    if (at) since = Math.min(since, at);
    if (asked) return;
    asked = true;
    read();
  }

  return {
    start: (at) => (live ? live.start(at) : want(at)),
    focus(id, at) {
      if (live) return live.focus(id, at);
      focused = id;
      want(at);
    },
    state: (): LiveState => live?.state() ?? (lost ? 'down' : 'connecting'),
    failed: () => failed,
    subscribe(l) {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    close() {
      closed = true;
      live?.close();
    },
  };
}
