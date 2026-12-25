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

// A change that meets the end of the session does not lead to the login: what is typed on the
// page stays, and is sent once somebody signed in in another tab. The page tells so (SignedOut.tsx).

export const SIGNED_OUT = 'You are signed out: sign in again in another tab, then try again here.';

/** Changes on their way. */
let changing = 0;
/** One met it; until one comes through or the page is left. */
let met = false;
const listeners = new Set<() => void>();
function set(to: boolean) {
  met = to;
  listeners.forEach((l) => l());
}

export const signedOut = () => met;
export const onSignedOut = (l: () => void) => (listeners.add(l), () => void listeners.delete(l));
export const signedIn = () => set(false);

/** Whether a read that met the end of the session is to leave the page as it is. */
export function stays(): boolean {
  if (changing) set(true);
  return met;
}

/** Does a change, and the reads that belong to it. */
export async function forChange<T>(does: () => Promise<T>): Promise<T> {
  changing++;
  try {
    return await does();
  } finally {
    changing--;
  }
}
