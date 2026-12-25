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

// The forges of the server: where the repositories are, and the logins come
// from. The first is set by the environment of the server, and mostly read here;
// others are added, changed and deleted.
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useRouterState } from '@tanstack/react-router';
import { forgesQ } from '../../lib/api/forgeList';
import { addForge, changeForge, deleteForge, type ForgeWent } from '../../lib/api/forges';
import type { Forge, ForgeList } from '../../lib/api/types';
import { useLayout } from '../../lib/layout';
import { tellLost } from '../../lib/left';
import {
  draftOf,
  faultsOf,
  fieldsOf,
  hostOf,
  isTouched,
  lacksWord,
  nowWord,
  secretsOf,
  titleOf,
  typedOf,
  usesWord,
  type ForgeDraft,
} from '../../lib/model/forges';
import { ownSettingsLink } from '../../lib/settingsLinks';
import { Item } from '../crons/CronMenu';
import { lazyPart } from '../lazyPart';
import { Sheet, SheetHead } from '../Sheet';
import { Unread } from '../Unread';
import type { ForgeFormProps } from './ForgeForm';
import { SectionHead } from './Frame';
import type { HeldProps } from './HeldCard';
import { Bar, Question, RowMenu } from './HeldParts';
import './Held.css';
import './Forges.css';

const ForgeForm = lazyPart<ForgeFormProps>(
  'The form could not be shown.',
  () => import('./ForgeForm'),
  <p className="fm" aria-busy="true" />,
);

const ABOUT = 'Where the repositories are. People log in with their accounts there.';

export default function Forges({ name }: HeldProps) {
  const { data, error, isFetching, refetch } = useQuery(forgesQ());
  if (data) return <Card name={name} list={data} />;
  return (
    <section>
      <SectionHead title="Forges">{ABOUT}</SectionHead>
      {error && !isFetching ? (
        <Unread title="The forges could not be read." error={error} onRetry={() => void refetch()} />
      ) : (
        <div className="card wait" aria-busy="true" />
      )}
    </section>
  );
}

function Card({ name, list }: { name: string; list: ForgeList }) {
  const qc = useQueryClient();
  const layout = useLayout();
  const phone = layout === 'phone';
  const all = list.items;
  const by = (id: number | undefined) => all.find((f) => f.id === id);

  /** the one its form is of, as it was opened; a new one has none */
  const [open, setOpen] = useState<{ was?: Forge }>();
  const [draft, setDraft] = useState<ForgeDraft>(() => draftOf());
  const [start, setStart] = useState(draft);
  /** closed, with what is typed kept */
  const [aside, setAside] = useState(false);
  /** Save was pressed: what is wrong is told from then on */
  const [tried, setTried] = useState(0);
  const [went, setWent] = useState<ForgeWent>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const [asked, setAsked] = useState<number>();
  const [said, setSaid] = useState('');
  const [aimed, setAimed] = useState<number>();
  const dirty = !!open && isTouched(start, draft);
  // one form at a time: what is typed in it is not lost to another
  const still = dirty || busy;
  const of = by(open?.was?.id);
  const faults = faultsOf(draft, open?.was);

  const card = useRef<HTMLDivElement>(null);
  /** what gets the focus when what had it is gone: a row by its id, else the list */
  const next = useRef<number>(undefined);
  const rowOf = (id: number) => card.current?.querySelector<HTMLElement>(`[data-forge="${id}"]`);
  useEffect(() => {
    if (next.current === undefined || (open && !aside) || asked) return;
    const row = rowOf(next.current);
    next.current = undefined;
    const has = document.activeElement;
    if (has && has !== document.body && !has.matches('.h-l')) return;
    (row?.querySelector<HTMLElement>('.dos button') ?? card.current?.querySelector<HTMLElement>('.h-l'))?.focus();
  }, [open, aside, asked, all]);

  const show = (was?: Forge) => {
    next.current = undefined;
    const from = draftOf(was);
    setStart(from);
    setDraft(from);
    setOpen({ was });
    setAside(false);
    setTried(0);
    setAsked(undefined);
    setWent(undefined);
    setSaid('');
  };
  const close = () => {
    if (sending.current) return;
    next.current = open?.was?.id ?? 0;
    setOpen(undefined);
    // a secret that was typed is kept nowhere
    setDraft(start);
    setAside(false);
    setWent(undefined);
  };
  const putAside = () => {
    if (!dirty && !busy) return close();
    next.current = 0;
    setAside(true);
  };

  const alive = useRef(true);
  /** another page was asked for meanwhile */
  const going = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  /** One change at a time; how it went is told over the page that is open by then, if this one is left. */
  const does = async (called: string, what: () => Promise<ForgeWent>) => {
    if (sending.current) return undefined;
    sending.current = true;
    setBusy(true);
    setWent(undefined);
    setSaid('');
    const r = await what();
    sending.current = false;
    if ((!alive.current || going.current) && r.is !== 'done')
      tellLost({
        at: 'server',
        name,
        section: 'forges',
        title: called,
        known: r.is === 'failed' ? r.known : true,
        why:
          r.is === 'failed' ? r.why : r.is === 'gone' ? 'It was deleted meanwhile.' : 'Somebody else changed it too.',
      });
    going.current = false;
    if (!alive.current) return undefined;
    setBusy(false);
    return r;
  };

  const called = open?.was?.from_env ? hostOf(open.was) : hostOf({ type: draft.type, url: draft.url.trim() });
  const save = async () => {
    if (sending.current || !open) return;
    if (Object.keys(faults).length) return setTried((n) => n + 1);
    const { was } = open;
    const secrets = secretsOf(draft);
    // of one of the environment only this is set here
    const to = was?.from_env ? { ...fieldsOf(was), orgs: typedOf(draft).orgs } : typedOf(draft, was);
    const r = await does(called, () => (was ? changeForge(qc, was, to, secrets) : addForge(qc, to, secrets)));
    if (!r) return;
    if (r.is !== 'done') {
      setWent(r);
      // from here on it is a change of the one there is now
      if (r.is === 'met') setOpen({ was: r.now });
      return;
    }
    close();
    if (r.id) next.current = r.id;
    setAimed(was?.id ?? r.id);
    setSaid(was ? `${called} is saved, and holds from now on.` : `${called} is added. People can log in with it now.`);
  };
  const remove = async (f: Forge) => {
    const r = await does(hostOf(f), () => deleteForge(qc, f.id));
    if (!r) return;
    if (r.is === 'failed') return setWent(r);
    next.current = 0;
    setAsked(undefined);
    setSaid(`${hostOf(f)} is deleted.`);
  };
  const ask = (f: Forge) => {
    if (still) return;
    next.current = undefined;
    setOpen(undefined);
    setWent(undefined);
    setSaid('');
    setAsked(f.id);
  };
  const keep = () => {
    if (busy) return;
    next.current = asked;
    setAsked(undefined);
    setWent(undefined);
  };
  const lost = !!asked && !busy && !by(asked);
  useEffect(() => {
    if (!lost) return;
    next.current = 0;
    setAsked(undefined);
    setSaid('Somebody else has deleted it.');
  }, [lost]);

  // the one the address names, or a new one (?new), once for each address
  const hash = useRouterState({ select: (s) => s.location.hash });
  const fresh = useRouterState({ select: (s) => 'new' in s.location.search });
  const led = useRef<string>(undefined);
  useEffect(() => {
    const to = `${fresh}#${hash}`;
    if (led.current === to) return;
    led.current = to;
    if (still) return;
    if (fresh && !hash) return show();
    if (!hash) return;
    if (by(Number(hash))) setAimed(Number(hash));
    else setSaid('The forge this address is of is not here.');
  }, [hash, fresh]);
  useEffect(() => {
    if (aimed) rowOf(aimed)?.scrollIntoView({ block: 'nearest' });
  }, [aimed]);
  useEffect(() => {
    // on a phone it is in a sheet, beside the card
    if (tried) document.querySelector<HTMLElement>('.stg .fm [aria-invalid="true"]')?.focus();
  }, [tried]);

  const live = useRef({ dirty, busy });
  useEffect(() => void (live.current = { dirty, busy }));
  const holds = useCallback(() => live.current.dirty, []);
  const leaves = useCallback(({ current, next: to }: { current: { pathname: string }; next: { pathname: string } }) => {
    const away = current.pathname !== to.pathname;
    if (away && live.current.busy) going.current = true;
    return away && live.current.dirty && !live.current.busy;
  }, []);
  const leaving = useBlocker({ shouldBlockFn: leaves, enableBeforeUnload: holds, withResolver: true });

  const formTitle = open?.was ? hostOf(open.was) : 'Add a forge';
  const form = open && !aside && (
    <ForgeForm
      title={formTitle}
      of={open.was}
      gone={!!open.was && !of}
      redirect={list.redirect_url}
      draft={draft}
      set={(to) => {
        // what is typed while it is saved would not be in it
        if (sending.current) return;
        setWent(undefined);
        setDraft((d) => ({ ...d, ...to }));
      }}
      faults={tried ? faults : {}}
      busy={busy}
      told={went && <How went={went} fresh={!open.was} />}
      onSave={() => void save()}
      onCancel={close}
      onAside={putAside}
    />
  );

  const line = (f: Forge) => {
    if (!phone && !aside && open?.was?.id === f.id) return <li key={f.id}>{form}</li>;
    const host = hostOf(f);
    const lacks = lacksWord(f);
    return (
      <li key={f.id} className={'h-r f-r' + (f.id === aimed ? ' aim' : '')} data-forge={f.id}>
        <div className="nm">
          <Link
            {...ownSettingsLink('server', 'forges', String(f.id))}
            replace
            resetScroll={false}
            hashScrollIntoView={false}
            title="The address of this one"
          >
            {host}
          </Link>
          <small>{titleOf(f.type)}</small>
        </div>
        <div className="ab">
          {usesWord(f) || 'nothing is of it yet'}
          {lacks && <small className="no">{lacks}</small>}
        </div>
        <div className="src">
          {f.from_env ? (
            <>
              By the environment<small>of the server</small>
            </>
          ) : (
            <b className="here">Set here</b>
          )}
        </div>
        <div className="dos">
          {layout === 'wide' || f.from_env ? (
            <>
              <button
                type="button"
                className="btn sm quiet"
                aria-label={`${f.from_env ? 'Open' : 'Edit'} ${host}`}
                aria-disabled={still}
                title={still ? 'Save what is typed first, or cancel it.' : undefined}
                onClick={() => !still && show(f)}
              >
                {f.from_env ? 'Open' : 'Edit'}
              </button>
              {!f.from_env && (
                <button
                  type="button"
                  className="btn sm quiet"
                  aria-label={`Delete ${host}`}
                  aria-disabled={still}
                  title={still ? 'Save what is typed first, or cancel it.' : undefined}
                  onClick={() => ask(f)}
                >
                  Delete
                </button>
              )}
            </>
          ) : (
            <RowMenu name={host} busy={still}>
              {(shut) => (
                <>
                  <Item onClick={shut(() => show(f))}>Edit</Item>
                  <div className="pop-sep" role="separator" />
                  <Item bad onClick={shut(() => ask(f))}>
                    Delete…
                  </Item>
                </>
              )}
            </RowMenu>
          )}
        </div>
        {asked === f.id && (
          <Delete
            of={f}
            busy={busy}
            failed={went?.is === 'failed' ? went : undefined}
            onYes={() => void remove(f)}
            onNo={keep}
          />
        )}
      </li>
    );
  };

  const isNew = !open?.was;
  return (
    <section>
      <SectionHead
        title="Forges"
        action={
          <button type="button" className="btn pri" aria-disabled={still} onClick={() => !still && show()}>
            Add a forge
          </button>
        }
      >
        {ABOUT}
      </SectionHead>
      <div className="card held" ref={card} data-testid="forges">
        {/* of a new one, or of one whose row is gone */}
        {!phone && !of && form}
        <ul
          className="h-l"
          tabIndex={-1}
          aria-label="Forges"
          onKeyDown={(e) => e.key === 'Escape' && !e.defaultPrevented && asked && keep()}
        >
          {all.map(line)}
        </ul>
        <p role="status" className={said ? 'foot h-s' : 'vh'}>
          {said}
        </p>
        {leaving.status === 'blocked' ? (
          <Bar title="Leave without saving?" no="Stay" yes="Leave" esc onNo={leaving.reset} onYes={leaving.proceed}>
            What you typed of {isNew ? 'a new forge' : called} is lost.
          </Bar>
        ) : (
          aside && (
            <Bar
              title={`${isNew ? 'A new forge' : called} is not saved.`}
              no="Go on"
              yes="Throw it away"
              busy={busy}
              onNo={() => setAside(false)}
              onYes={close}
            >
              What you typed is kept while this page is open.
            </Bar>
          )
        )}
      </div>
      {phone && form && (
        <Sheet aria-label={formTitle} onClose={putAside}>
          <SheetHead title={formTitle} onClose={putAside} />
          {form}
        </Sheet>
      )}
    </section>
  );
}

/** What is of a forge is lost with it for good: then its address is typed first. */
function Delete({
  of,
  busy,
  failed,
  onYes,
  onNo,
}: {
  of: Forge;
  busy: boolean;
  failed?: { known: boolean; why: string };
  onYes: () => void;
  onNo: () => void;
}) {
  const id = useId();
  const [typed, setTyped] = useState('');
  const host = hostOf(of);
  const uses = usesWord(of);
  const sure = !uses || typed.trim().toLowerCase() === host.toLowerCase();
  return (
    <Question what={host} busy={busy} failed={failed} onYes={sure ? onYes : undefined} onNo={onNo}>
      {uses ? (
        <>
          {of.repos + of.users === 1 ? `The ${uses} of it stays` : `The ${uses} of it stay`} in the list of the server,
          but no pipeline starts there any more and nobody logs in with it. The same forge added again does not bring
          them back.
          <label htmlFor={id}>To delete it, type {host}</label>
          <input
            id={id}
            className="in"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            readOnly={busy}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
        </>
      ) : (
        'No repository and no user is of it. Its OAuth application stays on the forge.'
      )}
    </Question>
  );
}

/** How the last try to save went. */
function How({ went, fresh }: { went: ForgeWent; fresh: boolean }) {
  switch (went.is) {
    case 'met':
      return (
        <>
          <b>Somebody else changed it too:</b> {nowWord(went.keys, fieldsOf(went.now))}. Save again to have yours.
        </>
      );
    case 'gone':
      return <b>Not saved: somebody else deleted it meanwhile.</b>;
    case 'failed':
      return (
        <>
          <b>{went.known ? 'It was not saved.' : 'It is not known whether it was saved.'}</b> {went.why}{' '}
          {!went.known && (fresh ? 'See the list before you save it again.' : 'Save again: it changes nothing twice.')}
        </>
      );
    default:
      return null;
  }
}
