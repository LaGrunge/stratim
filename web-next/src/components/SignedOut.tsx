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
import { useEffect, useRef, useSyncExternalStore } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useRouterState } from '@tanstack/react-router';
import { q, toLogin } from '../lib/api/client';
import { loginUrl } from '../lib/login';
import { onSignedOut, SIGNED_OUT, signedIn, signedOut } from '../lib/signedOut';

/** Why something failed, with the login when it is for that. */
export function Why({ text }: { text: string }) {
  const [before, after] = text.split(SIGNED_OUT);
  if (after === undefined) return text;
  return (
    <span className="signed-out">
      {before}You are signed out: <SignIn />, then try again here.{after}
    </span>
  );
}

const SignIn = () => (
  <a className="lnk" href={loginUrl()} target="_blank" rel="noreferrer">
    sign in again in another tab
  </a>
);

/** Over a page that does not tell it itself (index.html). */
export function SignedOut() {
  const qc = useQueryClient();
  const met = useSyncExternalStore(onSignedOut, signedOut, signedOut);
  const path = useRouterState({ select: (s) => s.location.pathname });
  const was = useRef(path);
  useEffect(() => {
    if (was.current === path) return;
    was.current = path;
    if (!signedOut()) return;
    // the next page has nothing typed: it is read once somebody is signed in, who is led back at once
    signedIn();
    toLogin();
  }, [path]);
  // back from the other tab: whether somebody signed in there
  useEffect(() => {
    if (!met) return;
    const ask = () => void qc.fetchQuery({ ...q.whoami(), staleTime: 0 }).then(signedIn, () => undefined);
    window.addEventListener('focus', ask);
    return () => window.removeEventListener('focus', ask);
  }, [met, qc]);
  if (!met) return null;
  return (
    <div className="over-page over-out">
      <div className="card unread" role="alert">
        <p>
          <b>You are signed out.</b> What is on this page stays: <SignIn />, then try again here.
        </p>
      </div>
    </div>
  );
}
