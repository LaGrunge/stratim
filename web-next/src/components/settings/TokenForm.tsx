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

// The form of a new token for a bot or an agent.
import { useEffect, useId, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { MOST_REPOS, settingsQ } from '../../lib/api/settings';
import { makeToken, ValueLost, whyNot } from '../../lib/api/tokens';
import type { BotToken, BotTokenMade } from '../../lib/api/types';
import { newToken, SCOPES, tokenFaults, withScope, type TokenDraft } from '../../lib/model/tokens';
import { useSecondClick } from '../../lib/secondClick';
import { Find } from '../filters/Find';
import { Icon } from '../glyphs';
import { Unread } from '../Unread';
import { Why } from '../SignedOut';
import { SectionHead } from './Frame';
import { Days, Leaving } from './tokenParts';

/** With fewer to pick from there is nothing to search. */
const MANY = 8;

export function TokenForm({
  admin,
  onMade,
  onLost,
  onCancel,
}: {
  /** of the server */
  admin: boolean;
  onMade: (made: BotTokenMade) => void;
  onLost: (made: BotToken, why: string) => void;
  onCancel: () => void;
}) {
  const qc = useQueryClient();
  const id = useId();
  const [draft, setDraft] = useState<TokenDraft>(newToken);
  const [asked, setAsked] = useState(0);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();
  /** it is left on purpose, or done */
  const over = useRef(false);
  const form = useRef<HTMLFormElement>(null);
  const alive = useRef(true);
  const faults = tokenFaults(draft, admin);
  const told = asked ? faults : {};
  useSecondClick();
  useEffect(() => {
    alive.current = true;
    form.current?.querySelector('input')?.focus();
    return () => void (alive.current = false);
  }, []);
  useEffect(() => {
    if (asked) form.current?.querySelector<HTMLElement>('[data-bad] :is(input, button)')?.focus();
  }, [asked]);
  const set = (to: Partial<TokenDraft>) => {
    if (busy) return;
    setFailed(undefined);
    setDraft((d) => ({ ...d, ...to }));
  };
  const send = async () => {
    if (busy) return;
    if (Object.keys(faults).length) return setAsked((n) => n + 1);
    setBusy(true);
    setFailed(undefined);
    try {
      const made = await makeToken(qc, draft);
      if (!alive.current) return;
      over.current = true;
      onMade(made);
    } catch (e) {
      if (!alive.current) return;
      if (e instanceof ValueLost) {
        over.current = true;
        return onLost(e.made, whyNot(e));
      }
      setFailed(whyNot(e));
      setBusy(false);
    }
  };
  return (
    <section>
      <SectionHead title="Make a token">For a bot or an agent. It never may more than you.</SectionHead>
      <div className="card">
        <form
          className="fm tkf"
          ref={form}
          noValidate
          aria-label="Make a token"
          aria-busy={busy}
          onSubmit={(e) => {
            e.preventDefault();
            void send();
          }}
        >
          <div className="fd" data-bad={told.name && ''}>
            <label htmlFor={id}>Name</label>
            <input
              id={id}
              className={told.name ? 'in bad' : 'in'}
              aria-invalid={!!told.name}
              aria-describedby={told.name && id + 'n'}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              readOnly={busy}
              value={draft.name}
              onChange={(e) => set({ name: e.target.value })}
            />
            {told.name && (
              <p id={id + 'n'} className="er" role="alert">
                {told.name}
              </p>
            )}
          </div>
          <div
            className="fd"
            role="group"
            aria-label="What it may do"
            aria-describedby={id + 's'}
            data-bad={told.scopes && ''}
          >
            <span className="lb">What it may do</span>
            {SCOPES.map(([scope, about]) => (
              <div className="sc" key={scope}>
                <label className="ck">
                  <input
                    type="checkbox"
                    aria-describedby={id + scope}
                    checked={draft.scopes.includes(scope)}
                    onChange={() => set({ scopes: withScope(draft.scopes, scope) })}
                  />
                  <span className="mono">{scope}</span>
                </label>
                <p id={id + scope}>{about}.</p>
              </div>
            ))}
            <p key={told.scopes} id={id + 's'} className={told.scopes ? 'er' : 'hp'} role={told.scopes && 'alert'}>
              {told.scopes ??
                'Never with a token: the value of a secret, Access, Extensions, an organization, the server, other tokens.'}
            </p>
          </div>
          <div
            className="fd"
            role="group"
            aria-label="In which repositories"
            aria-describedby={id + 'r'}
            data-bad={told.repos && ''}
          >
            <span className="lb">In which repositories</span>
            <Repos picked={draft.repos} onPick={(repos) => set({ repos })} />
            <p key={told.repos} id={id + 'r'} className={told.repos ? 'er' : 'hp'} role={told.repos && 'alert'}>
              {told.repos ??
                (draft.repos.length
                  ? ''
                  : admin
                    ? 'You are an admin of the server: name those it is for.'
                    : 'None is picked: it is for all that you may see, new ones too.')}
            </p>
          </div>
          <div className="fd">
            <span className="lb">Until</span>
            <Days name="Until" value={draft.days} onPick={(days) => set({ days })} />
          </div>
          {failed && (
            <p className="er" role="alert">
              <b>No token was shown.</b> <Why text={failed} />
            </p>
          )}
          <div className="bt">
            <span>It is shown once, after this.</span>
            <button
              type="button"
              className="btn quiet"
              aria-disabled={busy}
              onClick={() => {
                if (busy) return;
                over.current = true;
                onCancel();
              }}
            >
              Cancel
            </button>
            <button type="submit" className="btn pri" aria-disabled={busy}>
              {busy ? 'Making it…' : 'Make it'}
            </button>
          </div>
        </form>
        <Leaving
          title={busy ? 'Leave while it is made?' : 'Leave without making it?'}
          on={() => !over.current && (busy || JSON.stringify(draft) !== JSON.stringify(newToken))}
        >
          {busy ? 'Its value would be lost.' : 'What you typed is lost.'}
        </Leaving>
      </div>
    </section>
  );
}

function Repos({ picked, onPick }: { picked: TokenDraft['repos']; onPick: (to: TokenDraft['repos']) => void }) {
  const { data, error, isFetching, refetch } = useQuery(settingsQ.repos());
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const more = useRef<HTMLButtonElement>(null);
  const all = data?.items ?? [];
  const left = all.filter((r) => !picked.some((p) => p.id === r.id));
  const what = typed.trim().toLowerCase();
  const shown = left.filter((r) => r.full_name.toLowerCase().includes(what));
  return (
    <>
      <div className="cks">
        {picked.map((r) => (
          <button
            key={r.id}
            type="button"
            className="btn sm"
            aria-label={`Remove ${r.name}`}
            onClick={() => {
              onPick(picked.filter((p) => p !== r));
              more.current?.focus();
            }}
          >
            <span>{r.name}</span>
            <Icon name="x" size={12} />
          </button>
        ))}
        <button type="button" className="btn sm quiet" ref={more} aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? 'Done' : 'Add one'}
        </button>
      </div>
      {open &&
        (error && !data ? (
          !isFetching && (
            <Unread title="The repositories could not be read." error={error} onRetry={() => void refetch()} />
          )
        ) : (
          <div className="rp">
            {all.length >= MANY && (
              <Find
                text={typed}
                label="Find a repository"
                inputRef={input}
                onText={setTyped}
                onEscape={(e) => (typed ? setTyped('') : e.blur())}
              />
            )}
            <ul aria-label="Repositories to pick" aria-busy={!data}>
              {shown.map((r) => (
                <li key={r.id}>
                  <button
                    type="button"
                    onClick={(e) => {
                      const { nextElementSibling, previousElementSibling } = e.currentTarget.parentElement!;
                      const next = (nextElementSibling ?? previousElementSibling)?.querySelector('button');
                      onPick([...picked, { id: r.id, name: r.full_name }]);
                      (next ?? more.current)?.focus();
                    }}
                  >
                    {r.full_name}
                  </button>
                </li>
              ))}
            </ul>
            {data && !shown.length && <p>{what ? `None has “${typed.trim()}”.` : 'There is no other.'}</p>}
            {all.length === MOST_REPOS && <p>These are the newest {MOST_REPOS}.</p>}
          </div>
        ))}
    </>
  );
}
