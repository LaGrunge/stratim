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

// What the pages have that nobody needs to be signed in for: one card, without the menu, and the logins of the server.
import { useEffect, useRef, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { APP_BASE } from '../lib/base';
import { loginsQ } from '../lib/api/logins';
import { Unread } from './Unread';
import './Door.css';

export const Door = ({ children }: { children: ReactNode }) => (
  <div className="door">
    <main>
      <div className="door-b">
        <img src={APP_BASE + 'logo.svg'} width={32} height={32} alt="" />
        Stratim
      </div>
      {children}
    </main>
  </div>
);

/** A state of the page: who does not see it hears its title, and what failed. */
export function Say({ title, failed, children }: { title: string; failed?: string; children?: ReactNode }) {
  const head = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    document.title = title.endsWith('Stratim') ? title : `${title} · Stratim`;
    head.current?.focus();
  }, [title]);
  return (
    <>
      <div role={failed ? 'alert' : undefined}>
        <h1 ref={head} tabIndex={-1}>
          {title}
        </h1>
        {failed && <p>{failed}</p>}
      </div>
      {children}
    </>
  );
}

/** A button for each forge; each leads back to the address when there is one. */
export function Logins({ back }: { back?: string }) {
  const { data, error, isFetching, refetch } = useQuery(loginsQ(back));
  if (error && !data && !isFetching)
    return <Unread title="The logins could not be read." error={error} onRetry={() => void refetch()} />;
  if (data?.length === 0)
    return <p>There is no forge to sign in with: an administrator of the server is to add one.</p>;
  return (
    <div className="door-do" aria-busy={!data}>
      {data?.map(({ id, name, url }) => (
        <a key={id} className="btn pri" href={url}>
          Sign in with {name}
        </a>
      ))}
    </div>
  );
}
