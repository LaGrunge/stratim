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
import { useMemo, useRef, useState, type ComponentType, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { drop, save, type Change } from '../../lib/api/changeHeld';
import { useLayout } from '../../lib/layout';
import { byName, sameName, type Held, type HeldList } from '../../lib/model/held';
import { aimOf, hidesWord, orgOf, type Fields } from '../../lib/model/heldForm';
import type { Level } from '../../lib/model/settings';
import { useRoomy } from '../../lib/room';
import { settingsLink } from '../../lib/settingsLinks';
import { Item } from '../crons/CronMenu';
import { Find } from '../filters/Find';
import { Sheet, SheetHead } from '../Sheet';
import { From } from './From';
import { Ask, RowMenu } from './Ask';
import { CardEnd, How, NotDone } from './HeldParts';
import { useAddress, useCard } from './useCard';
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
  const roomy = useRoomy();
  const phone = useLayout() === 'phone';
  const rows = list.items;
  const org = orgOf(level, name);
  const own = (n: string) =>
    rows.find((r) => r.mine && sameName(r.name, n)) ?? rows.find((r) => r.mine && kind.same(r.name, n));

  const the = useCard<T, D>({
    ...{ level, name, section: change.kind, attr: 'name', find: own },
    ...{ draft: kind.draft, fields: kind.fields, typed: kind.typed },
    keyOf: (r) => r.name,
    lost: (gone) => `Somebody else has deleted ${gone}.`,
  });
  const { open, of, draft, start, still, busy, aside, went, asking, aimed, show, close, setSaid } = the;
  const faults = open ? kind.faults(draft, !of) : {};
  const made = open && !open.of ? own(kind.name(draft)) : undefined;
  const title = open?.of?.name ?? (open?.over ? `Another ${open.over.name} here` : `Add a ${kind.one}`);

  const c: Change<T> = { ...change, qc, fields: kind.fields };
  const changed = () =>
    Object.fromEntries(
      Object.entries(draft).filter(([key, to]) => !same(to, (start as Record<string, unknown>)[key])),
    ) as Partial<D>;

  const send = async () => {
    if (the.sending.current || !open) return;
    if (made || Object.keys(faults).length) return the.setTried((n) => n + 1);
    const called = kind.name(draft);
    const r = await the.does(called, () =>
      save(c, { was: of, name: kind.named(draft), to: kind.typed(draft), value: kind.value(draft) }),
    );
    if (!r) return;
    if (r.is === 'done') {
      close();
      the.setAimed(called);
      setSaid(`${called} is saved. Pipelines get it from their next start on.`);
      return;
    }
    if (r.is === 'met') the.meet(of!, r.now);
    if (r.is === 'unsure') {
      // from here on it is a change of that one
      the.setStart(kind.draft(r.now));
      the.setOpen({ of: r.now, at: open.at });
    }
    the.setWent(r);
  };
  const remove = async (row: T) => {
    const r = await the.does(row.name, () => drop(c, row.name));
    if (!r) return;
    if (r.is === 'failed') return the.setWent(r);
    the.answered();
    setSaid(`${row.name} is deleted.`);
  };
  useAddress(still, (hash, fresh) => {
    const aim = aimOf(
      hash,
      rows.map((r) => r.name),
      Object.keys(draft),
    );
    if (!aim) return fresh ? show({}) : undefined;
    if (aim.gone !== undefined) return setSaid(`There is no ${aim.gone} here.`);
    the.setAimed(aim.name);
    const row = rows.find((r) => r.name === aim.name)!;
    if (aim.field !== undefined) show({ [row.mine ? 'of' : 'over']: row, first: aim.field });
  });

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
    the.setAimed(undefined);
    setTyped(t);
  };

  const form = open && !aside && (
    <Form
      title={title}
      level={level}
      name={name}
      draft={draft}
      set={the.set}
      of={of}
      over={open.over ?? rows.find((r) => !r.mine && kind.same(r.name, kind.name(draft)))}
      fixed={!!(open.of ?? open.over)}
      taken={made && (() => show({ of: made }, { ...changed(), ...kind.named(kind.draft(made)) }))}
      faults={the.tried ? faults : {}}
      first={open.first}
      gone={the.gone}
      busy={busy}
      told={went && <How went={went} now={kind.now} fresh={!of} />}
      onSave={() => void send()}
      onCancel={close}
      onAside={the.putAside}
    />
  );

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
    if (roomy)
      return (
        <>
          {button(word, row, edit)}
          {row.mine && button('Delete', row, () => the.ask(row.name))}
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
                <Item bad onClick={shut(() => the.ask(row.name))}>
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
          <Ask
            title={`Delete ${row.name}?`}
            yes="Delete"
            doing="Deleting…"
            bad
            busy={busy}
            failed={went?.is === 'failed' && <NotDone went={went} what="deleted" />}
            onYes={() => void remove(row)}
            onNo={the.keep}
          >
            {loses(row)}
          </Ask>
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
      <div className="card held" ref={the.card} data-testid="held" onFocus={the.onFocus}>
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
          onKeyDown={(e) => e.key === 'Escape' && !e.defaultPrevented && asking && the.keep()}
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
        <CardEnd the={the} called={kind.name(draft)} one={kind.one} />
      </div>
      {phone && form && (
        <Sheet aria-label={title} onClose={the.putAside}>
          <SheetHead title={title} onClose={the.putAside} />
          {form}
        </Sheet>
      )}
    </>
  );
}
