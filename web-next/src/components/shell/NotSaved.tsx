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

// What of the settings failed after its page was left, over the one that is open.
import { useEffect, useRef, useSyncExternalStore } from 'react';
import { Link, useRouter, useRouterState } from '@tanstack/react-router';
import { forget, lostNow, onLost, type Lost } from '../../lib/left';
import { orgSettingsLink, settingsLink } from '../../lib/settingsLinks';

export function NotSaved() {
  const lost = useSyncExternalStore(onLost, lostNow, lostNow);
  const router = useRouter();
  // of the router: the address of the window comes a moment later
  const path = useRouterState({ select: (s) => s.location.pathname });
  /** the one whose page was asked for: it is told until that is open, as who leaves may stay after all */
  const opening = useRef<{ one: Lost; to: string }>(undefined);
  const opened = () => {
    const { one, to } = opening.current ?? {};
    if (!one || to !== path) return;
    opening.current = undefined;
    forget(one);
  };
  useEffect(opened, [path]);
  if (!lost.length) return null;
  return (
    <div className="over-page">
      {lost.map((l, i) => {
        const what = `“${l.title}”`;
        const close = () => forget(l);
        const to =
          l.at === 'org' ? orgSettingsLink(l.name, l.section, l.key, l.forge) : settingsLink(l.at, l.name, l.section);
        return (
          <div className="card unread" role="alert" key={i}>
            <p>
              <b>
                {l.what ??
                  `${l.known ? `${what} was not changed` : `It is not known whether ${what} was changed`} in ${l.name}.`}
              </b>{' '}
              {l.why}
            </p>
            <Link
              {...to}
              hash={l.key}
              className="btn sm"
              onClick={() => {
                opening.current = { one: l, to: router.buildLocation(to).pathname };
                // it may be open already
                opened();
              }}
            >
              Open it
            </Link>
            <button type="button" className="btn sm quiet" onClick={close}>
              Close
            </button>
          </div>
        );
      })}
    </div>
  );
}
