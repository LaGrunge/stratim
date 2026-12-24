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

import { lazy, Suspense, useEffect, useState, type ComponentType, type ReactNode } from 'react';
import { CatchBoundary, type ErrorComponentProps } from '@tanstack/react-router';
import { Unread } from './Unread';

/**
 * A part of an open page with code of its own, read when it is first shown. When that does not come
 * it is told in its place, or over the page (over: one with onClose, there once), and only the button
 * loads the page again: something may be typed in it. ahead() reads it before it is shown: then it is there at once.
 */
export function lazyPart<P extends object>(
  title: string,
  read: () => Promise<{ default: ComponentType<P> }>,
  wait?: ReactNode,
  over?: boolean,
) {
  let ready: ComponentType<P> | undefined;
  const readIt = async () => {
    const part = await read();
    ready = part.default;
    return part;
  };
  let Part: ComponentType<P>;
  const renew = () => void (Part = lazy(readIt) as ComponentType<P>);
  renew();
  // the same as long as it is shown, whatever is read meanwhile
  const Now = (props: P) => {
    const [Shown] = useState(() => ready ?? Part);
    return <Shown {...props} />;
  };
  let onClose: (() => void) | undefined;

  function Failed({ error, reset }: ErrorComponentProps) {
    // what readPart of index.html tells of a file that did not come
    const { part } = error as { part?: string };
    // of a new version nothing else helps, nor in Safari with a script that another one imports
    const reload = !!part && part !== 'away' && 'Load the page again';
    const retry = () => {
      renew();
      reset();
    };
    useEffect(() => {
      const failed = Part;
      const end = whenBack(error, retry, onClose);
      return () => {
        end();
        // closed: shown again, it is read again
        if (Part === failed) renew();
      };
    }, []);
    return (
      <div className={over ? 'over-page' : undefined}>
        <Unread title={title} error={error} button={reload} onRetry={() => reopen(reload && error, retry)}>
          {over && (
            <button type="button" className="btn sm quiet" onClick={onClose}>
              Close
            </button>
          )}
        </Unread>
      </div>
    );
  }

  const Whole = (props: P) => {
    if (over) ({ onClose } = props as { onClose?: () => void });
    return (
      <CatchBoundary getResetKey={() => 0} errorComponent={Failed}>
        <Suspense fallback={wait}>
          <Now {...props} />
        </Suspense>
      </CatchBoundary>
    );
  };
  // one that fails is told when it is shown
  return Object.assign(Whole, { ahead: () => void (ready ?? readIt().catch(() => {})) });
}
