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

// The user's own token: for the command line and the API. Its value is asked
// for only when it is to be seen or copied, and is let go of with the page.
import { useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { apiDocsQ, ownToken, resetOwnToken, whyNot } from '../../lib/api/tokens';
import { apiPath, APP_BASE } from '../../lib/base';
import { useCopy } from '../../lib/clipboard';
import { isUnknown } from '../../lib/reason';
import { count } from '../../lib/format';
import { clearSnapshots } from '../../lib/snapshot';
import { Icon } from '../glyphs';
import { SectionHead } from './Frame';
import { Ask } from './Ask';
import { Code } from './tokenParts';

const CLI = 'https://github.com/woodpecker-ci/woodpecker/releases';

/** The address of this server, as a command takes it. */
export const serverAddress = () => window.location.origin + APP_BASE.replace(/\/+$/, '');

export function OwnToken({ bots }: { bots: number }) {
  const qc = useQueryClient();
  const docs = useQuery(apiDocsQ()).data;
  const { copy, state } = useCopy();
  const [value, setValue] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState(false);
  const [failed, setFailed] = useState<string>();
  const alive = useRef(true);
  const anew = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  const server = serverAddress();
  const copied = state('own');

  const show = async () => {
    if (value !== undefined) return setValue(undefined);
    if (busy) return;
    setBusy(true);
    setFailed(undefined);
    try {
      const token = await ownToken(qc);
      if (alive.current) setValue(token);
    } catch (e) {
      if (alive.current) setFailed('It could not be read. ' + whyNot(e));
    }
    if (alive.current) setBusy(false);
  };
  const reset = async () => {
    setBusy(true);
    setFailed(undefined);
    try {
      await resetOwnToken(qc);
      // this login ended with it
      clearSnapshots();
      window.location.assign(apiPath('logout'));
    } catch (e) {
      if (!alive.current) return;
      setBusy(false);
      setFailed(
        isUnknown(e)
          ? 'It is not known whether it was made anew: no answer came. If it was, you are asked to sign in at the next click.'
          : 'It was not made anew. ' + whyNot(e),
      );
    }
  };
  return (
    <section className="own-token" id="own">
      <SectionHead title="Your own token" sub>
        For the command line and the API. It may do all that you may, and does not end.
      </SectionHead>
      <div className="card held">
        <div className="pt">
          <h3>Command line</h3>
          <a className="lnk" href={CLI} target="_blank" rel="noreferrer">
            Download it <Icon name="ext" size={13} />
          </a>
          <Code text={`woodpecker-cli setup --server ${server}`} what="the command" />
          <p>It opens a page here that asks you, and gets the token by itself.</p>
        </div>
        <div className="pt">
          <h3>API</h3>
          {docs && (
            <a className="lnk" href={`${APP_BASE}swagger/index.html`} target="_blank" rel="noreferrer">
              What the API has <Icon name="ext" size={13} />
            </a>
          )}
          <Code
            text={`export WOODPECKER_SERVER="${server}"\nexport WOODPECKER_TOKEN="${value ?? '…'}"\n\ncurl -i -H "Authorization: Bearer \${WOODPECKER_TOKEN}" "\${WOODPECKER_SERVER}/api/user"`}
            what="the example"
          />
          <p>
            {value === undefined
              ? 'Once it is shown, the token is in the example.'
              : 'The token is in the example: keep it to yourself.'}
          </p>
        </div>
        {asking ? (
          <div className="pt">
            <Ask
              title="Make your own token anew?"
              yes="Make it anew"
              doing="Making it…"
              bad
              busy={busy}
              failed={failed}
              onYes={() => void reset()}
              onNo={() => {
                setAsking(false);
                setFailed(undefined);
                setTimeout(() => anew.current?.focus());
              }}
            >
              What uses the old one stops at once.{' '}
              {bots
                ? `${count(bots, 'token')} for bots and agents ${bots === 1 ? 'is' : 'are'} revoked too, and you`
                : 'You'}{' '}
              are signed out everywhere, here as well.
            </Ask>
          </div>
        ) : (
          <div className="foot">
            <span role={failed ? 'alert' : undefined} className={failed ? 'er' : undefined}>
              {failed ?? 'Made anew, the old one stops at once.'}
            </span>
            <button type="button" className="btn" aria-disabled={busy} onClick={() => void show()}>
              {value === undefined ? 'Show the token' : 'Hide the token'}
            </button>
            <button type="button" className="btn" onClick={() => void copy('own', () => value ?? ownToken(qc))}>
              <span role="status">
                {copied === 'copied' ? 'Copied' : copied === 'failed' ? 'Not copied' : 'Copy the token'}
              </span>
            </button>
            <button
              type="button"
              className="btn quiet"
              ref={anew}
              aria-disabled={busy}
              onClick={() => {
                if (busy) return;
                setValue(undefined);
                setFailed(undefined);
                setAsking(true);
              }}
            >
              Make it anew…
            </button>
          </div>
        )}
      </div>
    </section>
  );
}
