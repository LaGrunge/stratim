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

// That a change met the end of the session, with the login in another tab: see lib/signedOut.ts.
import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useRouterState } from '@tanstack/react-router';
import { q, toLogin } from '../lib/api/client';
import { apiPath } from '../lib/base';
import { loginUrl } from '../lib/login';
import { onSignedOut, otherThan, signedIn, signedOut } from '../lib/signedOut';

const LINK = /^(.*?)(sign (in again|out) in another tab)(.*)$/s;

/** What is told, with its words of the login or the logout as a link. */
function Linked({ text }: { text: string }) {
  const [, before, link, does, after] = LINK.exec(text) ?? [];
  if (!link) return text;
  return (
    <>
      {before}
      <a className="lnk" href={does === 'out' ? apiPath('logout') : loginUrl()} target="_blank" rel="noreferrer">
        {link}
      </a>
      {after}
    </>
  );
}

/** Why something failed; a page that tells it is not told it by SignedOut besides. */
export const Why = ({ text }: { text: string }) =>
  LINK.test(text) ? (
    <span className="signed-out">
      <Linked text={text} />
    </span>
  ) : (
    text
  );

/** Over a page that does not tell it itself (index.html). */
export function SignedOut() {
  const qc = useQueryClient();
  const met = useSyncExternalStore(onSignedOut, signedOut, signedOut);
  // once the page that was left is gone, with its form
  const path = useRouterState({ select: (s) => s.resolvedLocation?.pathname });
  const was = useRef(path);
  useEffect(() => {
    if (was.current === path) return;
    was.current = path;
    if (!signedOut()) return;
    // the next page has nothing typed: it is read once somebody is signed in, who is led back at once
    signedIn();
    toLogin(true);
  }, [path]);
  // back from the other tab: whether somebody signed in there
  useEffect(() => {
    if (!met) return;
    const ask = () =>
      void qc.fetchQuery({ ...q.whoami(), staleTime: 0 }).then(
        (w) => otherThan(w.user) ?? signedIn(),
        () => undefined,
      );
    window.addEventListener('focus', ask);
    return () => window.removeEventListener('focus', ask);
  }, [met, qc]);
  // what the page did not read meanwhile
  const away = !!met;
  useEffect(() => {
    if (away) return () => void qc.refetchQueries({ type: 'active' });
  }, [away, qc]);
  return <Notice />;
}

/** In a sheet too, which is over all else (Sheet.tsx). */
export function Notice() {
  const met = useSyncExternalStore(onSignedOut, signedOut, signedOut);
  const ref = useRef<HTMLDivElement>(null);
  // not over the field somebody types in: under it then
  useLayoutEffect(() => {
    if (!met) return;
    const clear = () => {
      const [note, field] = [ref.current, document.activeElement];
      if (!note) return;
      // of a sheet its head stays free: it has the button to close it
      const head = note.closest('dialog')?.querySelector('.sh-h')?.getBoundingClientRect().bottom;
      note.style.top = head === undefined ? '' : `${Math.max(head, 0) + 8}px`;
      if (!field?.matches('input, textarea, select')) return;
      const [n, f] = [note.getBoundingClientRect(), field.getBoundingClientRect()];
      if (n.bottom > f.top && n.top < f.bottom) note.style.top = `${f.bottom + 8}px`;
    };
    clear();
    document.addEventListener('focusin', clear);
    return () => document.removeEventListener('focusin', clear);
  }, [met]);
  if (!met) return null;
  return (
    <div className="over-page over-out" ref={ref}>
      <div className="card unread" role="alert">
        <p>
          <b>What is on this page stays.</b> <Linked text={met} />
        </p>
      </div>
    </div>
  );
}
