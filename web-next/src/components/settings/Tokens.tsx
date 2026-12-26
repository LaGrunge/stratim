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

// The tokens of the user: those of bots and agents, with what each may do,
// till when and what it called, and their own.
import { useEffect, useRef, useState } from 'react';
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate, useRouterState } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { settingsQ } from '../../lib/api/settings';
import { tokensQ } from '../../lib/api/tokenList';
import { callsQ, renewToken, revokeToken, ValueLost, whyNot } from '../../lib/api/tokens';
import type { BotToken, BotTokenMade } from '../../lib/api/types';
import { useClock } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { calledAt, daysOf, endWord, usedWord } from '../../lib/model/tokens';
import { endsSoon, isLive } from '../../lib/model/tokensMark';
import { ownSettingsLink } from '../../lib/settingsLinks';
import { Item } from '../crons/CronMenu';
import { Unread } from '../Unread';
import { Why } from '../SignedOut';
import { Ask, RowMenu } from './Ask';
import { SectionHead } from './Frame';
import type { HeldProps } from './HeldCard';
import { OwnToken, serverAddress } from './OwnToken';
import { TokenForm } from './TokenForm';
import { Code, Days, Leaving } from './tokenParts';
import './Held.css';
import './Tokens.css';

const HERE = ownSettingsLink('you', 'tokens');
const names = new Map<number, string>();

export default function Tokens(_: HeldProps) {
  const navigate = useNavigate();
  const fresh = useRouterState({ select: (s) => 'new' in s.location.search });
  const whoQ = useQuery(q.whoami());
  const who = whoQ.data;
  const [made, setMade] = useState<{ token: BotTokenMade; renewed: boolean }>();
  const [lost, setLost] = useState<string>();
  const close = () => void navigate({ ...HERE, replace: true });
  if (fresh && !made)
    return who ? (
      <TokenForm
        admin={!!who.user?.admin}
        onMade={(token) => {
          setMade({ token, renewed: false });
          close();
        }}
        onLost={({ name }, why) => {
          setLost(`${name}: ${why}`);
          close();
        }}
        onCancel={close}
      />
    ) : whoQ.error && !whoQ.isFetching ? (
      <Unread title="Who you are could not be read." error={whoQ.error} onRetry={() => void whoQ.refetch()} />
    ) : (
      <div className="card wait" aria-busy="true" />
    );
  return (
    <>
      {made && <Made key={made.token.id} {...made} onDone={() => setMade(undefined)} />}
      <List
        blocked={!!made}
        lost={lost}
        onLost={setLost}
        onRenewed={(token) => {
          setLost(undefined);
          setMade({ token, renewed: true });
        }}
      />
    </>
  );
}

/** The value of a token just made: here, this once. */
function Made({ token, renewed, onDone }: { token: BotTokenMade; renewed: boolean; onDone: () => void }) {
  /** whether the last try to copy it went well, and whether one ever did */
  const [last, setLast] = useState<boolean>();
  const [copied, setCopied] = useState(false);
  const [asking, setAsking] = useState(false);
  const done = useRef<HTMLButtonElement>(null);
  const over = useRef(false);
  const box = useRef<HTMLElement>(null);
  useEffect(() => {
    box.current?.querySelector('button')?.focus({ preventScroll: true });
    box.current?.scrollIntoView({ block: 'nearest' });
  }, []);
  const finish = () => {
    over.current = true;
    onDone();
  };
  return (
    <section className="made" ref={box} aria-label={`The value of ${token.name}`}>
      <div className="card held">
        <div className="pt">
          <h3>
            {token.name} is {renewed ? 'renewed' : 'made'}
          </h3>
          <p>
            <b>Copy the token now: it is not shown again.</b>
            {renewed && ' The one before works for a day more, or till its own end: put this one in its place by then.'}
          </p>
          <Code
            text={token.token}
            what="the token"
            main
            onCopied={(ok) => {
              setLast(ok);
              if (!ok) return;
              setCopied(true);
              setAsking(false);
            }}
          />
          <p>To try it, with the token in STRATIM_BOT_TOKEN:</p>
          <Code
            text={`curl -H "X-Stratim-Token: $STRATIM_BOT_TOKEN" "${serverAddress()}/api/v2/whoami"`}
            what="the example"
          />
        </div>
        {asking ? (
          <div className="pt">
            <Ask
              title="Do you have the token?"
              no="Back"
              yes="I have it"
              doing=""
              busy={false}
              onYes={finish}
              onNo={() => {
                setAsking(false);
                setTimeout(() => done.current?.focus());
              }}
            >
              It was not copied here, and is not shown again.
            </Ask>
          </div>
        ) : (
          <div className="foot">
            <span role={last === false ? 'alert' : undefined} className={last === false ? 'er' : undefined}>
              {last === false
                ? 'It could not be copied: select it above and copy it yourself.'
                : copied
                  ? 'It is copied.'
                  : 'It is not copied yet.'}
            </span>
            <button type="button" className="btn" ref={done} onClick={() => (copied ? finish() : setAsking(true))}>
              Done
            </button>
          </div>
        )}
        <Leaving title="Leave without the token?" on={() => !over.current && !copied}>
          It is not copied yet, and is not shown again.
        </Leaving>
      </div>
    </section>
  );
}

interface Act {
  id: number;
  is: 'renew' | 'revoke';
}

function List({
  blocked,
  lost,
  onLost,
  onRenewed,
}: {
  /** a value is shown, and would make room for another */
  blocked: boolean;
  lost?: string;
  onLost: (why: string | undefined) => void;
  onRenewed: (token: BotTokenMade) => void;
}) {
  const qc = useQueryClient();
  const wide = useLayout() === 'wide';
  const now = useClock(60_000);
  const { data, error, isFetching, refetch } = useQuery(tokensQ());
  const admin = useQuery(q.whoami()).data?.user?.admin;
  const repos = useQuery(settingsQ.repos()).data?.items;
  const hash = useRouterState({ select: (s) => s.location.hash });
  const [act, setAct] = useState<Act>();
  const [calls, setCalls] = useState<number>();
  const [days, setDays] = useState(30);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();
  const [said, setSaid] = useState('');
  const [old, setOld] = useState(false);
  const card = useRef<HTMLDivElement>(null);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  const live = data?.filter((t) => isLive(t, now)) ?? [];
  const over = data?.filter((t) => !isLive(t, now)) ?? [];
  const aimed = data?.find((t) => String(t.id) === hash);
  const aimedOver = !!aimed && over.includes(aimed);
  useEffect(() => {
    if (aimedOver) setOld(true);
  }, [aimedOver]);
  useEffect(() => {
    if (!data) return;
    (hash === 'own' ? document.getElementById('own') : card.current?.querySelector('.aim'))?.scrollIntoView({
      block: 'nearest',
    });
  }, [!data, hash, old]);

  const focusRow = (id: number) =>
    setTimeout(() => card.current?.querySelector<HTMLElement>(`[data-id="${id}"] .dos button`)?.focus());
  const ask = (to: Act | undefined) => {
    if (busy) return;
    if (!to && act) focusRow(act.id);
    setAct(to);
    setFailed(undefined);
    setSaid('');
    onLost(undefined);
  };
  const does = async (what: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setFailed(undefined);
    try {
      await what();
      if (alive.current) setAct(undefined);
    } catch (e) {
      if (!alive.current) return;
      if (e instanceof ValueLost) {
        setAct(undefined);
        onLost(`${e.made.name}: ${whyNot(e)}`);
      } else setFailed(whyNot(e));
    }
    if (alive.current) setBusy(false);
  };
  const renew = (t: BotToken) =>
    does(async () => {
      const token = await renewToken(qc, t, days);
      if (alive.current) onRenewed(token);
    });
  const revoke = (t: BotToken) =>
    does(async () => {
      await revokeToken(qc, t.id);
      if (!alive.current) return;
      setSaid(`${t.name} is revoked.`);
      card.current?.querySelector<HTMLElement>('.h-l')?.focus();
    });

  for (const r of repos ?? []) names.set(r.id, r.full_name);
  const nameOf = (id: number) => names.get(id) ?? `repository ${id}`;

  const row = (t: BotToken) => {
    const works = isLive(t, now);
    const canRenew = !t.revoked_at && !t.renewed_by;
    const where = t.repo_ids.length ? t.repo_ids.map(nameOf).join(', ') : 'all your repositories';
    const todo = [
      { word: 'Calls', on: () => setCalls(calls === t.id ? undefined : t.id) },
      canRenew && {
        word: 'Renew',
        on: () => {
          setDays(daysOf(t));
          ask({ id: t.id, is: 'renew' });
        },
        held: blocked,
      },
      works && { word: 'Revoke', on: () => ask({ id: t.id, is: 'revoke' }), bad: true },
    ].filter((x) => !!x);
    return (
      <li key={t.id} className={'h-r tk' + (t === aimed ? ' aim' : '') + (works ? '' : ' gone')} data-id={t.id}>
        <div className="nm">
          <Link {...HERE} hash={String(t.id)} replace resetScroll={false} title="The address of this one">
            {t.name}
          </Link>
          <small className="mono">{t.prefix}…</small>
        </div>
        <div className="ab">
          {t.scopes.join(', ')}
          <small className="nt" title={where}>
            {where}
          </small>
        </div>
        <div className="src">
          {usedWord(t, now)}
          <small className={endsSoon(t, now) ? 'soon' : undefined}>
            {works && !!t.renewed_by && 'renewed, '}
            {endWord(t, now)}
          </small>
        </div>
        <div className="dos">
          {wide ? (
            todo.map(({ word, on, held }) => (
              <button
                key={word}
                type="button"
                className="btn sm quiet"
                aria-label={`${word} ${t.name}`}
                aria-expanded={word === 'Calls' ? calls === t.id : undefined}
                aria-disabled={busy || !!held}
                title={held ? 'Copy the token above first, and press Done.' : undefined}
                onClick={() => !busy && !held && on()}
              >
                {word}
              </button>
            ))
          ) : (
            <RowMenu name={t.name} busy={busy}>
              {(shut) =>
                todo
                  .filter((x) => !x.held)
                  .map(({ word, on, bad }) => (
                    <Item key={word} bad={bad} onClick={shut(on)}>
                      {word === 'Calls' ? (calls === t.id ? 'Hide its calls' : 'Calls') : word + '…'}
                    </Item>
                  ))
              }
            </RowMenu>
          )}
        </div>
        {act?.id === t.id &&
          (act.is === 'renew' ? (
            <Ask
              title={`Renew ${t.name}?`}
              yes="Renew"
              doing="Renewing…"
              busy={busy}
              failed={failed && <Why text={failed} />}
              onYes={() => void renew(t)}
              onNo={() => ask(undefined)}
            >
              A new one is made, with the same rights and repositories.{' '}
              {works && 'This one works for a day more, or till its own end, so nothing stops meanwhile.'}
              <Days name={`${t.name} is to live`} value={days} onPick={setDays} />
            </Ask>
          ) : (
            <Ask
              title={`Revoke ${t.name}?`}
              yes="Revoke"
              doing="Revoking…"
              bad
              busy={busy}
              failed={failed && <Why text={failed} />}
              onYes={() => void revoke(t)}
              onNo={() => ask(undefined)}
            >
              What uses it stops at once: it was {usedWord(t, now)}. This cannot be undone.
            </Ask>
          ))}
        {calls === t.id && <Calls of={t} now={now} nameOf={nameOf} />}
      </li>
    );
  };

  const add = (kind: string) => (
    <Link {...HERE} search={{ new: '1' }} className={kind} disabled={blocked || busy}>
      Make a token
    </Link>
  );
  return (
    <>
      <section>
        <SectionHead title="Tokens for bots and agents" action={!!data?.length && !blocked && add('btn pri')}>
          Each has its own rights, repositories and end. The token itself is shown once. A renewed one keeps its rights;
          the old one lives a day longer.
        </SectionHead>
        {lost && (
          <p className="card foot bad" role="alert">
            {lost}
          </p>
        )}
        {!data ? (
          error && !isFetching ? (
            <Unread title="The tokens could not be read." error={error} onRetry={() => void refetch()} />
          ) : (
            <div className="card wait" aria-busy="true" />
          )
        ) : (
          <div className="card held" ref={card} data-testid="tokens">
            {admin && live.some((t) => !t.repo_ids.length) && (
              <p className="h-n">
                <b>One for all repositories is refused:</b> you are an admin of the server, whose tokens have to name
                them.
              </p>
            )}
            <ul className="h-l" tabIndex={-1} aria-label="Tokens">
              {live.map(row)}
            </ul>
            {!live.length && (
              <div className="none">
                <p>
                  {over.length ? 'None works now.' : 'No tokens yet.'} A bot or an agent reads the pipelines with one,
                  and does what you let it.
                </p>
                {!blocked && !over.length && add('btn')}
              </div>
            )}
            {!!over.length && (
              <>
                <button type="button" className="ovr" aria-expanded={old} onClick={() => setOld(!old)}>
                  {old ? 'Hide' : 'Show'} {over.length} that ended or {over.length === 1 ? 'was' : 'were'} revoked
                </button>
                {old && <ul aria-label="Tokens that ended">{over.map(row)}</ul>}
              </>
            )}
            <Leaving title="Leave without the new token?" on={() => busy && act?.is === 'renew'}>
              It is on its way. Its value is shown here once, and would be lost.
            </Leaving>
            <p role="status" className={said ? 'foot h-s' : 'vh'}>
              {said}
            </p>
          </div>
        )}
      </section>
      <OwnToken bots={live.length} />
    </>
  );
}

/** What was asked of the server with a token, the latest first. */
function Calls({ of, now, nameOf }: { of: BotToken; now: number; nameOf: (repo: number) => string }) {
  const { data, error, isFetching, refetch, hasNextPage, fetchNextPage } = useInfiniteQuery(callsQ(of.id));
  const all = data?.pages.flatMap((p) => p.items);
  return (
    <div className="cl" role="group" aria-label={`Calls of ${of.name}`}>
      {all?.length === 0 && <p>No call is kept. Older ones are let go of after a while.</p>}
      {!!all?.length && (
        <ul>
          {all.map((c) => (
            <li key={c.id} className={c.http_status >= 400 ? 'bad' : undefined}>
              <span>{calledAt(c.created_at, now)}</span>
              <b>{c.http_status}</b>
              <span className="mono">
                {c.method} {c.route}
              </span>
              <small>
                {[c.reason, of.repo_ids.length !== 1 && c.repo_id && nameOf(c.repo_id), c.ip]
                  .filter(Boolean)
                  .join(' · ')}
              </small>
            </li>
          ))}
        </ul>
      )}
      {error && !isFetching ? (
        <Unread
          title="The calls could not be read."
          error={error}
          onRetry={() => void (data ? fetchNextPage() : refetch())}
        />
      ) : !data ? (
        <p aria-busy="true">Reading…</p>
      ) : (
        hasNextPage && (
          <button
            type="button"
            className="btn sm quiet"
            aria-disabled={isFetching}
            onClick={() => !isFetching && void fetchNextPage()}
          >
            {isFetching ? 'Reading…' : 'Show older ones'}
          </button>
        )
      )}
    </div>
  );
}
