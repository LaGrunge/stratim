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

// The token an agent connects with. It is read when somebody asks for it, and kept
// here only, till it is hidden or the page is left.
import { useEffect, useRef, useState } from 'react';
import { tokenOf } from '../../lib/api/agents';
import { whyOf } from '../../lib/api/changeHeld';
import type { Place } from '../../lib/api/held';
import { useCopy } from '../../lib/clipboard';
import { Why } from '../SignedOut';

export function AgentToken({ place, agent }: { place: Place; agent: number }) {
  const [token, setToken] = useState<string>();
  const [failed, setFailed] = useState<string>();
  const [busy, setBusy] = useState(false);
  const { copy, state } = useCopy();
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  const read = async () => {
    setFailed(undefined);
    setBusy(true);
    try {
      return await tokenOf(place, agent);
    } catch (e) {
      if (alive.current) setFailed(whyOf(e, place));
      throw e;
    } finally {
      if (alive.current) setBusy(false);
    }
  };
  const show = () => {
    if (busy) return;
    if (token) return setToken(undefined);
    read().then(
      (is) => alive.current && setToken(is),
      () => {},
    );
  };
  const is = state('token');
  return (
    <>
      <div className="tk">
        <code className={token ? 'in' : 'in no'}>{token ?? 'hidden'}</code>
        <button type="button" className="btn" aria-disabled={busy} onClick={show}>
          {token ? 'Hide' : 'Show the token'}
        </button>
        <button
          type="button"
          className="btn"
          aria-disabled={busy}
          onClick={() => !busy && void copy('token', token ?? read)}
        >
          {is === 'copied' ? 'Copied' : is === 'failed' ? 'Not copied' : 'Copy'}
        </button>
      </div>
      {failed && (
        <p className="er" role="alert">
          <b>The token could not be read.</b> <Why text={failed} />
        </p>
      )}
    </>
  );
}
