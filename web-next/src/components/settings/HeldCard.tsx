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

// A list of what is set by name, as the secrets of a level: which holds, where
// it is from and what it hides. The form of one stands in its place, on a
// phone in a sheet; what is typed waits for Save, and is lost to nothing else.
import { useCallback, useEffect, useMemo, useRef, useState, type ComponentType, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useRouterState } from '@tanstack/react-router';
import { drop, save, type Change, type Went } from '../../lib/api/changeHeld';
import { useLayout } from '../../lib/layout';
import { tellLost } from '../../lib/left';
import { byName, sameName, type Held, type HeldList } from '../../lib/model/held';
import { aimOf, changedIn, hidesWord, orgOf, type Fields } from '../../lib/model/heldForm';
import type { Level } from '../../lib/model/settings';
import { useSecondClick } from '../../lib/secondClick';
import { settingsLink } from '../../lib/settingsLinks';
import { Item, Menu } from '../crons/CronMenu';
import { Find } from '../filters/Find';
import { Sheet, SheetHead } from '../Sheet';
import { From } from './From';
import './Held.css';

/** What there is to know of a kind; D: one as it is typed, by the names of its fields. */
export interface Kind<T extends Held, D> {
  one: string;
  title: string;
  /** of the one there is, else a new one, perhaps in place of an inherited one */
  draft: (of?: T) => D;
  /** the name is what an address, a request and a person call it by */
  name: (d: D) => string;
  /** the same as it is sent */
  named: (d: D) => Fields;
  fields: (of: T) => Fields;
  typed: (d: D) => Fields;
  /** what is stored and shown to nobody, when it is typed */
  value: (d: D) => Fields;
  faults: (d: D, fresh: boolean) => Partial<Record<string, string>>;
  /** whether two names are of one: the nearer holds */
  same: (a: string, b: string) => boolean;
  /** a field of it as it is now, in words */
  now: (key: string, of: T) => string;
}

export interface FormProps<T extends Held, D> {
  title: string;
  level: Level;
  /** of the repository or the organization */
  name: string;
  draft: D;
  set: (to: Partial<D>) => void;
  /** the one that is changed */
  of?: T;
  /** the inherited one it takes the place of */
  over?: T;
  /** its name is given */
  fixed: boolean;
  /** there is one of the name here already: it is changed instead */
  taken?: () => void;
  /** by the field; told once Save was pressed */
  faults: Partial<Record<string, string>>;
  /** the field that has the focus first */
  first?: string;
  /** somebody else deleted the one that was opened */
  gone: boolean;
  busy: boolean;
  /** how the last try went */
  told?: ReactNode;
  onSave: () => void;
  onCancel: () => void;
  /** closed with what is typed kept */
  onAside: () => void;
}

/** What the lists of all kinds are given. */
export interface HeldProps {
  level: Level;
  /** of the repository or the organization */
  name: string;
}

interface Open<T> {
  of?: T;
  over?: T;
  first?: string;
  /** the row it stands in the place of till it is closed, though that one goes; a new one is above them */
  at?: T;
}

/** With fewer rows there is nothing to search. */
const MANY = 8;

interface Props<T extends Held, D> {
  level: Level;
  name: string;
  list: HeldList<T>;
  kind: Kind<T, D>;
  change: Omit<Change<T>, 'qc' | 'fields'>;
  Form: ComponentType<FormProps<T, D>>;
  /** the words of a row besides its name */
  cells: (row: T) => ReactNode;
  note?: (row: T) => string;
  /** what a search looks in, besides the name */
  text: (row: T) => string;
  /** what is lost with it */
  loses: (row: T) => ReactNode;
  /** those to look at, with what they are called after their number */
  odd?: { is: (row: T) => boolean; word: string };
  notes?: ReactNode;
  head: (add: ReactNode) => ReactNode;
  empty: ReactNode;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

export function HeldCard<T extends Held, D extends object>({
  level,
  name,
  list,
  kind,
  change,
  Form,
  cells,
  note,
  text,
  loses,
  odd,
  notes,
  head,
  empty,
}: Props<T, D>) {
  const qc = useQueryClient();
  const layout = useLayout();
  const phone = layout === 'phone';
  const rows = list.items;
  const org = orgOf(level, name);
  const own = (n: string) =>
    rows.find((r) => r.mine && sameName(r.name, n)) ?? rows.find((r) => r.mine && kind.same(r.name, n));

  const [open, setOpen] = useState<Open<T>>();
  const [draft, setDraft] = useState(() => kind.draft());
  /** as the form was opened: what differs is not saved yet */
  const [start, setStart] = useState(draft);
  /** closed, with what is typed kept */
  const [aside, setAside] = useState(false);
  /** Save was pressed: what is wrong is told from then on */
  const [asked, setAsked] = useState(0);
  const [went, setWent] = useState<Went<T>>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const [said, setSaid] = useState('');
  const [asking, setAsking] = useState<string>();
  const [aimed, setAimed] = useState<string>();
  const dirty = !!open && !same(draft, start);
  // one form at a time: what is typed in it is not lost to another
  const still = dirty || busy;

  const of = open?.of && own(open.of.name);
  const gone = !!open?.of && !of;
  const faults = open ? kind.faults(draft, !of) : {};
  const made = open && !open.of ? own(kind.name(draft)) : undefined;
  const title = open?.of?.name ?? (open?.over ? `Another ${open.over.name} here` : `Add a ${kind.one}`);

  const card = useRef<HTMLDivElement>(null);
  /** what gets the focus when what had it is gone */
  const next = useRef<string>(undefined);
  useEffect(() => {
    // not of a render before what had it went
    if (next.current === undefined || (open && !aside) || asking) return;
    const to = next.current;
    next.current = undefined;
    // Safari gives it to the list when a button within is pressed
    const has = document.activeElement;
    if (has && has !== document.body && !has.matches('.h-l')) return;
    const row = [...(card.current?.querySelectorAll<HTMLElement>('[data-name]') ?? [])].find(
      (e) => e.dataset.name === to,
    );
    (row?.querySelector<HTMLElement>('.dos button') ?? card.current?.querySelector<HTMLElement>('.h-l'))?.focus();
  }, [open, aside, asking, rows]);

  const show = (to: Open<T>, keep?: Partial<D>) => {
    const from = kind.draft(to.of ?? to.over);
    next.current = undefined;
    setStart(from);
    setDraft({ ...from, ...keep, ...kind.named(from) });
    setOpen({ ...to, at: to.of ?? to.over });
    setAside(false);
    setAsked(0);
    setWent(undefined);
    setSaid('');
    setAsking(undefined);
  };
  const close = useCallback(() => {
    if (sending.current) return;
    next.current = open?.at?.name ?? '';
    setOpen(undefined);
    // a value that was typed is kept nowhere
    const none = kind.draft();
    setStart(none);
    setDraft(none);
    setAside(false);
    setWent(undefined);
  }, [open, kind]);
  const putAside = () => {
    if (!dirty && !busy) return close();
    next.current = '';
    setAside(true);
  };
  const set = (to: Partial<D>) => {
    // what is typed while it is saved would not be in it
    if (sending.current) return;
    setWent(undefined);
    setDraft((d) => ({ ...d, ...to }));
  };

  /** Somebody else changed it: what is not touched here is as it is now, and what both changed is told. */
  const meet = useCallback(
    (was: T, now: T) => {
      const before = kind.fields(was);
      const mine = changedIn(before, kind.typed(draft));
      const theirs = changedIn(before, kind.fields(now));
      const keys = theirs.filter((k) => mine.includes(k) && changedIn(kind.fields(now), kind.typed(draft)).includes(k));
      const from = kind.draft(now) as Record<string, unknown>;
      const take = Object.fromEntries(theirs.filter((k) => !mine.includes(k)).map((k) => [k, from[k]]));
      setStart(from as D);
      setDraft((d) => ({ ...d, ...take }));
      setOpen((o) => o && { ...o, of: now });
      if (keys.length) setWent({ is: 'met', now, keys });
    },
    [kind, draft],
  );
  useEffect(() => {
    if (busy || !of || !open?.of || same(of, open.of)) return;
    if (changedIn(kind.fields(open.of), kind.fields(of)).length) meet(open.of, of);
    else setOpen({ ...open, of });
  }, [busy, of, open, kind, meet]);

  const alive = useRef(true);
  /** another page was asked for meanwhile: this one is there till that is loaded, but nobody reads it */
  const going = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  /** Told over the page that is open by now. */
  const left = (called: string, r: Went<T>) => {
    const why = {
      gone: 'Somebody else deleted it.',
      taken: 'Somebody else made one of the name meanwhile.',
      unsure: 'No answer came. One of the name is there: save it again there to be sure.',
    };
    if (r.is !== 'done')
      tellLost({
        at: level,
        name,
        section: change.kind,
        title: called,
        known: r.is === 'failed' ? r.known : r.is !== 'unsure',
        why: r.is === 'failed' ? r.why : r.is === 'met' ? 'Somebody else changed it too.' : why[r.is],
      });
  };
  const c: Change<T> = { ...change, qc, fields: kind.fields };
  const changed = () =>
    Object.fromEntries(
      Object.entries(draft).filter(([key, to]) => !same(to, (start as Record<string, unknown>)[key])),
    ) as Partial<D>;
  const does = async (called: string, what: () => Promise<Went<T>>) => {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setWent(undefined);
    const r = await what();
    sending.current = false;
    if (!alive.current || going.current) left(called, r);
    going.current = false;
    if (!alive.current) return;
    setBusy(false);
    return r;
  };

  const send = async () => {
    if (sending.current || !open) return;
    if (made || Object.keys(faults).length) return setAsked((n) => n + 1);
    const called = kind.name(draft);
    const r = await does(called, () =>
      save(c, { was: of, name: kind.named(draft), to: kind.typed(draft), value: kind.value(draft) }),
    );
    if (!r) return;
    if (r.is === 'done') {
      close();
      setAimed(called);
      setSaid(`${called} is saved. Pipelines get it from their next start on.`);
      return;
    }
    if (r.is === 'met') meet(of!, r.now);
    if (r.is === 'unsure') {
      // from here on it is a change of that one
      setStart(kind.draft(r.now));
      setOpen({ of: r.now, at: open.at });
    }
    setWent(r);
  };
  const remove = async (row: T) => {
    const r = await does(row.name, () => drop(c, row.name));
    if (!r) return;
    if (r.is === 'failed') return setWent(r);
    next.current = '';
    setAsking(undefined);
    setSaid(`${row.name} is deleted.`);
  };
  const ask = (row: T) => {
    if (still) return;
    next.current = undefined;
    setOpen(undefined);
    setWent(undefined);
    setSaid('');
    setAsking(row.name);
  };

  const keep = () => {
    if (busy) return;
    next.current = asking;
    setAsking(undefined);
    setWent(undefined);
  };
  const lost = !busy && !!asking && !own(asking);
  useEffect(() => {
    if (!lost) return;
    next.current = '';
    setAsking(undefined);
    setWent(undefined);
    setSaid(`Somebody else has deleted ${asking}.`);
  }, [lost, asking]);

  // the one the address names, or a new one (?new), once for each address
  const hash = useRouterState({ select: (s) => s.location.hash });
  const fresh = useRouterState({ select: (s) => 'new' in s.location.search });
  const led = useRef<string>(undefined);
  useEffect(() => {
    const to = `${fresh}#${hash}`;
    if (led.current === to) return;
    led.current = to;
    if (still) return;
    const aim = aimOf(
      hash,
      rows.map((r) => r.name),
      Object.keys(draft),
    );
    if (!aim) return fresh ? show({}) : undefined;
    if (aim.gone !== undefined) return setSaid(`There is no ${aim.gone} here.`);
    setAimed(aim.name);
    const row = rows.find((r) => r.name === aim.name)!;
    if (aim.field !== undefined) show({ [row.mine ? 'of' : 'over']: row, first: aim.field });
  }, [hash, fresh]);
  useEffect(() => {
    if (!aimed) return;
    [...(card.current?.querySelectorAll('[data-name]') ?? [])]
      .find((e) => (e as HTMLElement).dataset.name === aimed)
      ?.scrollIntoView({ block: 'nearest' });
  }, [aimed]);

  const [typed, setTyped] = useState('');
  const [onlyOdd, setOnlyOdd] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const odds = odd ? rows.filter(odd.is).length : 0;
  const at = open?.at;
  /** the row its form is in the place of */
  const place = phone || aside ? undefined : at;
  const stands =
    at && (rows.find((r) => sameName(r.name, at.name)) ?? rows.find((r) => kind.same(r.name, at.name)) ?? at);
  const shown = useMemo(() => {
    const what = typed.trim().toLowerCase();
    const all = rows.filter(
      (r) =>
        r === stands ||
        r.name === aimed ||
        ((!what || `${r.name} ${text(r)}`.toLowerCase().includes(what)) && (!onlyOdd || !odds || odd!.is(r))),
    );
    return place && stands && !all.includes(stands) ? byName([...all, stands]) : all;
  }, [rows, typed, onlyOdd, odds, odd, stands, place, aimed, text]);
  const find = (t: string) => {
    setAimed(undefined);
    setTyped(t);
  };

  const live = useRef({ dirty, busy });
  useEffect(() => void (live.current = { dirty, busy }));
  const holds = useCallback(() => live.current.dirty, []);
  // one on its way goes on without the page, and is told elsewhere if it fails
  const leaves = useCallback(({ current, next: to }: { current: { pathname: string }; next: { pathname: string } }) => {
    const away = current.pathname !== to.pathname;
    if (away && live.current.busy) going.current = true;
    return away && live.current.dirty && !live.current.busy;
  }, []);
  const leaving = useBlocker({ shouldBlockFn: leaves, enableBeforeUnload: holds, withResolver: true });

  const form = open && !aside && (
    <Form
      title={title}
      level={level}
      name={name}
      draft={draft}
      set={set}
      of={of}
      over={open.over ?? rows.find((r) => !r.mine && kind.same(r.name, kind.name(draft)))}
      fixed={!!(open.of ?? open.over)}
      taken={made && (() => show({ of: made }, changed()))}
      faults={asked ? faults : {}}
      first={open.first}
      gone={gone}
      busy={busy}
      told={went && <How went={went} kind={kind} fresh={!of} />}
      onSave={() => void send()}
      onCancel={close}
      onAside={putAside}
    />
  );
  useEffect(() => {
    // on a phone it is in a sheet, beside the card
    if (asked) document.querySelector<HTMLElement>('.stg .fm :is([aria-invalid="true"], .er button)')?.focus();
  }, [asked]);

  /** where the focus was last in the form */
  const typedIn = useRef<HTMLElement>(null);
  const stay = () => {
    leaving.reset?.();
    if (typedIn.current?.isConnected) typedIn.current.focus();
  };

  const waits = {
    'aria-disabled': still,
    title: still ? 'Save what is typed first, or cancel it.' : undefined,
  };
  const button = (word: string, row: T, does: () => void) => (
    <button
      type="button"
      className="btn sm quiet"
      aria-label={`${word} ${row.name}`}
      {...waits}
      onClick={() => !still && does()}
    >
      {word}
    </button>
  );
  const actions = (row: T) => {
    const edit = () => show(row.mine ? { of: row } : { over: row });
    const word = row.mine ? 'Edit' : 'Replace';
    if (layout === 'wide')
      return (
        <>
          {button(word, row, edit)}
          {row.mine && button('Delete', row, () => ask(row))}
        </>
      );
    return (
      <RowMenu name={row.name} busy={still}>
        {(shut) => (
          <>
            <Item onClick={shut(edit)}>{row.mine ? 'Edit' : 'Replace it here'}</Item>
            {row.mine && (
              <>
                <div className="pop-sep" role="separator" />
                <Item bad onClick={shut(() => ask(row))}>
                  Delete…
                </Item>
              </>
            )}
          </>
        )}
      </RowMenu>
    );
  };
  const line = (row: T) => {
    const hides = hidesWord(row, org);
    const about = note?.(row);
    return (
      <li key={row.name.toLowerCase()} className={'h-r' + (row.name === aimed ? ' aim' : '')} data-name={row.name}>
        <div className="nm">
          <Link
            {...settingsLink(level, name, change.kind, row.name)}
            replace
            resetScroll={false}
            hashScrollIntoView={false}
            title="The address of this one"
          >
            {row.name}
          </Link>
          {about && (
            <small className="nt" title={about}>
              {about}
            </small>
          )}
        </div>
        <div className="ab">{cells(row)}</div>
        <div className="src">
          {row.mine ? (
            <>
              <b className="here">Set here</b>
              {hides && ` · ${hides}`}
            </>
          ) : row.source === 'org' ? (
            <>
              From <From name={org} to={[change.kind, row.name]} />
            </>
          ) : row.source === 'server' ? (
            'From the server'
          ) : (
            <>
              From the server’s file<small>only read here</small>
            </>
          )}
        </div>
        <div className="dos">{actions(row)}</div>
        {asking === row.name && (
          <Question
            what={row.name}
            busy={busy}
            failed={went?.is === 'failed' ? went : undefined}
            onYes={() => void remove(row)}
            onNo={keep}
          >
            {loses(row)}
          </Question>
        )}
      </li>
    );
  };

  const add = (kindOf = 'btn pri') => (
    <button type="button" className={kindOf} {...waits} onClick={() => !still && show({})}>
      Add a {kind.one}
    </button>
  );
  const mine = rows.filter((r) => r.mine).length;
  return (
    <>
      {head(!!rows.length && add())}
      <div
        className="card held"
        ref={card}
        data-testid="held"
        onFocus={({ target }) => {
          if (target.matches('.fm :is(input, textarea)')) typedIn.current = target;
        }}
      >
        {!!rows.length && (
          <div className="h-f">
            {rows.length >= MANY && (
              <Find
                text={typed}
                label={`Find a ${kind.one}`}
                inputRef={input}
                onText={find}
                onEscape={(e) => (typed ? find('') : e.blur())}
              />
            )}
            <span>
              {mine === rows.length
                ? `${mine}, all set here`
                : `${rows.length}, ${mine ? `of them ${mine}` : 'none'} set here`}
            </span>
            {!!odds && (
              <button type="button" className="btn sm" aria-pressed={onlyOdd} onClick={() => setOnlyOdd(!onlyOdd)}>
                {odds} {odd!.word}
              </button>
            )}
          </div>
        )}
        {notes}
        {!phone && !at && form}
        <ul
          className="h-l"
          tabIndex={-1}
          aria-label={kind.title}
          onKeyDown={(e) => e.key === 'Escape' && !e.defaultPrevented && asking && keep()}
        >
          {shown.map((row) => (place && row === stands ? <li key={place.name.toLowerCase()}>{form}</li> : line(row)))}
        </ul>
        {!rows.length && !form && (
          <div className="none">
            {empty}
            {add('btn')}
          </div>
        )}
        {!!rows.length && !shown.length && (
          <p className="none">{typed.trim() ? `None has “${typed.trim()}”.` : 'There is none.'}</p>
        )}
        <p role="status" className={said ? 'foot h-s' : 'vh'}>
          {said}
        </p>
        {leaving.status === 'blocked' ? (
          <Bar title="Leave without saving?" no="Stay" yes="Leave" esc onNo={stay} onYes={leaving.proceed}>
            What you typed of {kind.name(draft) || `a new ${kind.one}`} is lost.
          </Bar>
        ) : (
          aside && (
            <Bar
              title={`${kind.name(draft) || `A new ${kind.one}`} is not saved.`}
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
        <Sheet aria-label={title} onClose={putAside}>
          <SheetHead title={title} onClose={putAside} />
          {form}
        </Sheet>
      )}
    </>
  );
}

function RowMenu({ children, ...rest }: Pick<Parameters<typeof Menu>[0], 'name' | 'busy' | 'children'>) {
  const button = useRef<HTMLButtonElement>(null);
  return (
    <Menu {...rest} button={button}>
      {children}
    </Menu>
  );
}

/** How the last try went. */
function How<T extends Held, D>({ went, kind, fresh }: { went: Went<T>; kind: Kind<T, D>; fresh: boolean }) {
  switch (went.is) {
    case 'met':
      return (
        <>
          <b>Somebody else changed it too:</b> {went.keys.map((key) => kind.now(key, went.now)).join('; ')}. Save again
          to have yours.
        </>
      );
    case 'taken':
      return <b>Not saved: somebody else made one of this name meanwhile.</b>;
    case 'unsure':
      return (
        <>
          <b>It is not known whether it was saved.</b> No answer came. One of this name is there now with the same
          fields, and it may be of somebody else. Save again: then it has what you typed.
        </>
      );
    case 'gone':
      return <b>Not saved: somebody else deleted it meanwhile.</b>;
    case 'failed':
      return went.known ? (
        <>
          <b>It was not saved.</b> {went.why}
        </>
      ) : (
        <>
          <b>It is not known whether it was saved.</b> {went.why}{' '}
          {fresh ? 'See the list before you save it again.' : 'Save again: it changes nothing twice.'}
        </>
      );
    default:
      return null;
  }
}

function Question({
  what,
  busy,
  failed,
  onYes,
  onNo,
  children,
}: {
  what: string;
  busy: boolean;
  failed?: { known: boolean; why: string };
  onYes: () => void;
  onNo: () => void;
  children: ReactNode;
}) {
  const no = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLDivElement>(null);
  useSecondClick();
  useEffect(() => {
    // a menu that closes gives the focus back after this
    const t = setTimeout(() => no.current?.focus({ preventScroll: true }));
    box.current?.scrollIntoView({ block: 'nearest' });
    return () => clearTimeout(t);
  }, []);
  return (
    <div
      className="h-q"
      ref={box}
      role="group"
      aria-label={`Delete ${what}?`}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        e.stopPropagation();
        onNo();
      }}
    >
      <div>
        <p>
          <b>Delete {what}?</b> {children}
        </p>
        {failed && (
          <p className="er" role="alert">
            <b>{failed.known ? 'It was not deleted.' : 'It is not known whether it was deleted.'}</b> {failed.why}
          </p>
        )}
      </div>
      <button type="button" className="btn sm" ref={no} aria-disabled={busy} onClick={onNo}>
        Keep
      </button>
      <button type="button" className="btn sm bad" aria-disabled={busy} onClick={onYes}>
        {busy ? 'Deleting…' : 'Delete'}
      </button>
    </div>
  );
}

/** What is asked at the end of the card, in view wherever the page is. */
function Bar({
  title,
  no,
  yes,
  busy,
  esc,
  onNo,
  onYes,
  children,
}: {
  title: string;
  no: string;
  yes: string;
  busy?: boolean;
  /** Escape is No */
  esc?: boolean;
  onNo: () => void;
  onYes: () => void;
  children: ReactNode;
}) {
  const button = useRef<HTMLButtonElement>(null);
  useSecondClick();
  useEffect(() => button.current?.focus({ preventScroll: true }), [title]);
  return (
    <div
      className="foot chg h-b"
      role="group"
      aria-label={title}
      onKeyDown={(e) => {
        if (!esc || e.key !== 'Escape') return;
        e.preventDefault();
        onNo();
      }}
    >
      <span>
        <b>{title}</b> {children}
      </span>
      <button type="button" className="btn quiet" aria-disabled={busy} onClick={() => !busy && onYes()}>
        {yes}
      </button>
      <button type="button" className="btn" ref={button} onClick={onNo}>
        {no}
      </button>
    </div>
  );
}
