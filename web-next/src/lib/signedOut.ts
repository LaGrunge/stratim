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

// A change that meets the end of the session does not lead to the login, nor does a read while
// something is typed: it stays on the page, and is sent once somebody signed in in another tab. The page tells so (SignedOut.tsx).

export const SIGNED_OUT = 'You are signed out: sign in again in another tab, then try again here.';
/** Where another signed in: what is typed is of the user the page was opened by, and is sent for nobody else. */
export const otherIn = (now: string, was: string) =>
  `Now ${now} is signed in, and this page is of ${was}: sign out in another tab and in as ${was}, then try again here.`;

/** Changes on their way. */
let changing = 0;
/** One met it, or another user: why it cannot be sent, until one comes through or the page is left. */
let met: string | undefined;
const listeners = new Set<() => void>();
function set(to: string | undefined) {
  met = to;
  listeners.forEach((l) => l());
}

export const signedOut = () => met;
export const onSignedOut = (l: () => void) => (listeners.add(l), () => void listeners.delete(l));
export const signedIn = () => set(undefined);

type User = { id?: number; login?: string };
/** Who the page is of: the first user whoami told since it was loaded. */
let owner: User | undefined;
/** whoami did not tell who it is: somebody else may have signed in before it does */
let unsure = false;
export function setOwner(to: User | undefined) {
  owner = to;
  unsure = false;
}
export const notTold = () => void (unsure ||= !owner);

/** A user whoami told. */
export const ownedFirst = (user: User | undefined) => void (unsure || (owner ??= user));

/**
 * Why nothing is sent for the user who is signed in; none for the one the page is of. Told of
 * a press, the page is of them from the next one on: what it asks by itself does not settle that.
 */
export function otherThan(now: User | undefined, press = false): string | undefined {
  if (!now?.id) return undefined;
  if (unsure) {
    if (press) setOwner(now);
    const why = `Now ${now.login} is signed in. If that is you, try again here.`;
    set(why);
    return why;
  }
  ownedFirst(now);
  if (!owner || owner.id === now.id) return undefined;
  const why = otherIn(now.login ?? '', owner.login ?? '');
  set(why);
  return why;
}

/** Whether something on the page would be lost with it: what its forms tell a browser that leaves (useBlocker). */
const unsaved = () =>
  typeof window !== 'undefined' && !window.dispatchEvent(new Event('beforeunload', { cancelable: true }));

/** Whether a read that met the end of the session is to leave the page as it is. */
export function stays(): boolean {
  if (changing || (!met && unsaved())) set(SIGNED_OUT);
  return !!met;
}

/** Whether the page reads nothing by itself: nobody is signed in, or another. */
export const rests = () => !!met && !changing;

/** Does a change, and the reads that belong to it. */
export async function forChange<T>(does: () => Promise<T>): Promise<T> {
  changing++;
  try {
    return await does();
  } finally {
    changing--;
  }
}
