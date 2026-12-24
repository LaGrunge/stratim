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

import { useEffect, type ReactNode } from 'react';
import { useRouter, type ErrorComponentProps } from '@tanstack/react-router';
import { reasonOf } from '../lib/reason';

/** In place of what could not be read: what, why, and a way to try again. */
export function Unread({
  title,
  error,
  onRetry,
  button,
  children,
}: {
  title: string;
  error: unknown;
  onRetry: () => void;
  /** in place of Try again */
  button?: string | false;
  children?: ReactNode;
}) {
  return (
    <div className="card unread" role="alert">
      <p>
        <b>{title}</b> {reasonOf(error)}
      </p>
      <button type="button" className="btn sm" onClick={onRetry}>
        {button || 'Try again'}
      </button>
      {children}
    </div>
  );
}

/** A page read before what it looks like in a narrow window: its title and the place of the rest. */
export const Unstyled = ({ title }: { title: string }) => (
  <div aria-busy="true">
    <div className="head">
      <h1>{title}</h1>
    </div>
    <div className="card" style={{ height: 320, marginTop: 16 }} />
  </div>
);

/**
 * A page whose loader failed, or that could not be drawn. One of a new version loads by
 * itself: the address is the new page's, and nothing is on it yet. The parts of an open
 * page tell it themselves (lazyPart).
 */
export function PageError({ error, reset }: ErrorComponentProps) {
  const router = useRouter();
  // what readPart of index.html tells of a file that did not come
  const { part } = error as { part?: string };
  const retry = () => {
    reset();
    void router.invalidate();
  };
  const again = () => reopen(part && error, retry);
  useEffect(() => {
    if (part === 'new') reloadOnce();
    return whenBack(error, again);
  }, [error]);
  return <Unread title="This page could not be opened." error={error} onRetry={again} />;
}
