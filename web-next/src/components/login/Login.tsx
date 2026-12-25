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

// The page of the login: the logins of the server, why the last sign-in failed, and the way back to where one was.
import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import { loginsQ, whoQ } from '../../lib/api/logins';
import { APP_BASE } from '../../lib/base';
import { ownAddress } from '../../lib/login';
import { failureOf, helpOf } from '../../lib/model/login';
import { clearSnapshots } from '../../lib/snapshot';
import { Door, Logins, Say } from '../Door';

/** The query of the address, as the server makes it (toLogin in login.go). */
export interface LoginSearch {
  error?: string;
  error_description?: string;
  error_uri?: string;
  login?: string;
  return_to?: string;
  signed_out?: string;
}

export function Login(asked: LoginSearch) {
  const back = ownAddress(asked.return_to);
  // both at once; who is signed in may have become so in another tab
  const who = useQuery({ ...whoQ(), refetchOnWindowFocus: 'always' });
  const forges = useQuery(loginsQ(back)).data;
  const signedIn = !!who.data;
  const nobody = who.data === null;
  useEffect(() => {
    // the page may be the server's, as that of a file
    if (signedIn) window.location.replace(back ?? APP_BASE);
  }, [signedIn, back]);
  useEffect(() => {
    // what this tab keeps is of who was signed in
    if (nobody) clearSnapshots();
  }, [nobody]);

  if (signedIn)
    return (
      <Door>
        <Say title="You are signed in">
          <p>
            <a href={back ?? APP_BASE}>Go on</a>
          </p>
        </Say>
      </Door>
    );
  const failure = asked.error ? failureOf(asked.error, asked.login) : undefined;
  // why one is here is known at once; that nobody is signed in, once the server tells it, or fails to
  if (!failure && !asked.signed_out && who.isPending)
    return (
      <Door>
        <p aria-busy="true">Reading who you are…</p>
      </Door>
    );
  return (
    <Door>
      <Say
        title={failure?.title ?? (asked.signed_out ? 'You are signed out' : 'Sign in to Stratim')}
        failed={failure?.text}
      >
        {failure?.forge && <Said {...asked} forges={forges?.map((f) => f.name) ?? []} />}
        {!failure && back && back !== APP_BASE && <p>You then come back to the page you were on.</p>}
        <Logins back={back} />
      </Say>
    </Door>
  );
}

/** The forge's own words: they come in the address, so they are told as its words, not as ours. */
function Said({ error_description: said, error_uri: uri, forges }: LoginSearch & { forges: string[] }) {
  const help = helpOf(uri, forges);
  if (!said && !uri) return null;
  return (
    <p>
      {said && <>The answer of the forge: “{said.slice(0, 300).replace(/\.$/, '')}”. </>}
      {help ? (
        <a href={help} target="_blank" rel="noreferrer">
          What it tells of this error
        </a>
      ) : (
        uri && <>It tells more at {uri.slice(0, 300)}</>
      )}
    </p>
  );
}
