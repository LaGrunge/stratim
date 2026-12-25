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

// The page a login of the command line opens: who is signed in here lets the
// CLI on this computer have their token, or not.
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { APP_BASE } from '../../lib/base';
import { AnotherUser, cliPort, decline, logins, signIn, whoIsIn } from '../../lib/api/cliLogin';
import { HttpError } from '../../lib/api/client';
import { whyNot } from '../../lib/api/tokens';
import { Unread } from '../Unread';
import './CliAuth.css';

type State = 'asks' | 'sends' | 'done' | 'failed' | 'declined';

export function CliAuth({ asked }: { asked: unknown }) {
  const port = cliPort(asked);
  return (
    <div className="cli">
      <main>
        <div className="cli-b">
          <img src={APP_BASE + 'logo.svg'} width={32} height={32} alt="" />
          Stratim
        </div>
        {port ? (
          <Ask port={port} />
        ) : (
          <Say title="This link is not whole">
            <p>
              It does not tell where the CLI waits. Start <span className="mono">woodpecker-cli setup</span> again: it
              opens the right page.
            </p>
          </Say>
        )}
      </main>
    </div>
  );
}

/** A state of the page: who does not see it hears its title. */
function Say({ title, children }: { title: string; children: ReactNode }) {
  const head = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    document.title = `${title} · Stratim`;
    head.current?.focus();
  }, [title]);
  return (
    <>
      <h1 ref={head} tabIndex={-1}>
        {title}
      </h1>
      {children}
    </>
  );
}

function Ask({ port }: { port: number }) {
  const qc = useQueryClient();
  const who = useQuery({ queryKey: ['cli-login', 'who'], queryFn: ({ signal }) => whoIsIn(signal), retry: false });
  const [state, setState] = useState<State>('asks');
  const [why, setWhy] = useState<string>();

  if (state === 'done')
    return (
      <Say title="The CLI is signed in">
        <p>You can now close this tab and return to the CLI.</p>
      </Say>
    );
  if (state === 'declined')
    return (
      <Say title="The CLI is not signed in">
        <p>It got no token. You can now close this tab.</p>
      </Say>
    );
  if (who.data === undefined)
    return who.error && !who.isFetching ? (
      <Unread title="Who you are could not be read." error={who.error} onRetry={() => void who.refetch()} />
    ) : (
      <p aria-busy="true">Reading who you are…</p>
    );
  if (who.data === null) return <Logins port={port} />;

  const busy = state === 'sends';
  const send = async () => {
    if (busy) return;
    setState('sends');
    setWhy(undefined);
    try {
      setState((await signIn(qc, port, who.data?.user?.id)) ? 'done' : 'failed');
    } catch (e) {
      // signed out meanwhile: the logins take the place of the question; another user: they are asked
      if (e instanceof AnotherUser || (e instanceof HttpError && e.status === 401)) await who.refetch();
      setWhy(whyNot(e));
      setState('asks');
    }
  };
  const failed = state === 'failed';
  return (
    <Say title={failed ? 'The CLI did not take it' : 'Sign in to the CLI?'}>
      {failed ? (
        <p>
          It does not wait any more, or the browser may not reach it. Try again, or start{' '}
          <span className="mono">woodpecker-cli setup</span> anew.
        </p>
      ) : (
        <>
          <p>
            A command line on this computer asks for it. It then may do all that <b>{who.data.user?.login}</b> may.
          </p>
          <p>If you did not start it, do not go on.</p>
        </>
      )}
      {why && (
        <p role="alert">
          <b>It was not signed in.</b> {why}
        </p>
      )}
      <div className="cli-do">
        <button
          type="button"
          className="btn"
          aria-disabled={busy}
          onClick={() => {
            if (busy) return;
            setState('declined');
            // a tab the CLI opened may be closed by its page; else it tells it is over
            void decline(port).then(() => window.close());
          }}
        >
          Do not sign in
        </button>
        <button type="button" className="btn pri" aria-disabled={busy} onClick={() => void send()}>
          {busy ? 'Signing in…' : failed ? 'Try again' : 'Sign in'}
        </button>
      </div>
    </Say>
  );
}

function Logins({ port }: { port: number }) {
  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ['cli-login', 'forges', port],
    queryFn: ({ signal }) => logins(port, signal),
    retry: false,
  });
  if (error && !data && !isFetching)
    return <Unread title="The logins could not be read." error={error} onRetry={() => void refetch()} />;
  return (
    <Say title="Sign in first">
      <p>You come back here after it, and are asked whether the CLI may be signed in.</p>
      <div className="cli-do" aria-busy={!data}>
        {data?.map(({ id, name, url }) => (
          <a key={id} className="btn pri" href={url}>
            Sign in with {name}
          </a>
        ))}
      </div>
    </Say>
  );
}
