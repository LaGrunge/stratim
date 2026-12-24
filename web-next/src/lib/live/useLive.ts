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

import { useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useRouter } from '@tanstack/react-router';
import type { LiveState, LiveStream } from './stream';

/** The event stream of the tab, owned by the router's context. */
export function useLive(): LiveStream {
  return useRouter().options.context.live;
}

/** The state of the stream, for the "live" mark. */
export function useLiveState(): LiveState {
  const live = useLive();
  return useSyncExternalStore(live.subscribe, live.state);
}

/** Why the page is not kept current by itself any more. */
export function useNotLive(): unknown {
  const live = useLive();
  return useSyncExternalStore(live.subscribe, () => live.failed?.());
}

/** The browser tries a lost stream again by itself and does not tell for how long: this long is a loss. */
const LOST_MS = 5000;

/** Whether the connection is lost: told till the stream is back, not anew at each try. */
export function useLost(): boolean {
  const state = useLiveState();
  const [lost, setLost] = useState(false);
  const had = useRef(false);
  useEffect(() => {
    if (state !== 'connecting') {
      had.current ||= state === 'live';
      setLost(state === 'down');
    } else if (had.current) {
      const t = setTimeout(() => setLost(true), LOST_MS);
      return () => clearTimeout(t);
    }
  }, [state]);
  useEffect(() => {
    const off = () => setLost(true);
    // a stream that did not notice is still there
    const on = () => setLost(state !== 'live');
    window.addEventListener('offline', off);
    window.addEventListener('online', on);
    return () => {
      window.removeEventListener('offline', off);
      window.removeEventListener('online', on);
    };
  }, [state]);
  return lost;
}
