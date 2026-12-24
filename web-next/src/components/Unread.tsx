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

import type { ReactNode } from 'react';
import { useRouter, type ErrorComponentProps } from '@tanstack/react-router';
import { reasonOf } from '../lib/reason';

export const HELD_UNREAD = 'What waits for your approval could not be read.';

/** In place of what could not be read: what, why, and a way to try again. */
export function Unread({
  title,
  error,
  onRetry,
  children,
}: {
  title: string;
  error: Error;
  onRetry: () => void;
  children?: ReactNode;
}) {
  return (
    <div className="card unread" role="alert">
      <p>
        <b>{title}</b> {reasonOf(error)}
      </p>
      <button type="button" className="btn sm" onClick={onRetry}>
        Try again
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

/** A page whose loader failed, or that could not be drawn. */
export function PageError({ error, reset }: ErrorComponentProps) {
  const router = useRouter();
  return (
    <Unread
      title="This page could not be opened."
      error={error instanceof Error ? error : new Error(String(error))}
      onRetry={() => {
        reset();
        void router.invalidate();
      }}
    />
  );
}
