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

// What the cards of the settings do alike, of secrets, registries and agents: one
// form at a time, whose typed text is lost to nothing; a change that goes on
// without its page; and where the focus goes when what had it is gone.
import { useContext, useCallback, useEffect, useRef, useState } from 'react';
import { useBlocker, useRouterState } from '@tanstack/react-router';
import { useQueryClient } from '@tanstack/react-query';
import type { Went } from '../../lib/api/changeHeld';
import { otherUser } from '../../lib/api/client';
import { tellLost } from '../../lib/left';
import { changedIn, type Fields } from '../../lib/model/heldForm';
import type { Level } from '../../lib/model/settings';
import { forChange } from '../../lib/signedOut';
import { OrgForge } from './level';

export interface Open<T> {
  /** the one that is changed; none of a new one */
  of?: T;
  /** the inherited one it takes the place of */
  over?: T;
  first?: string;
  /** the row it stands in the place of till it is closed, though that one goes; a new one is above them */
  at?: T;
}

export interface Of<T, D> {
  level: Level;
  /** of the repository or the organization */
  name: string;
  section: string;
  /** a row has its key in the attribute data-… of this name */
  attr: string;
  keyOf: (of: T) => string;
  /** one that can be changed here, as it is now */
  find: (key: string) => T | undefined;
  /** the names of its fields are those of what is sent */
  draft: (of?: T) => D;
  /** what of a draft is worth to be kept */
  worth?: (d: D) => unknown;
  fields: (of: T) => Fields;
  typed: (d: D) => Fields;
  /** told when the one a question is about is gone */
  lost: (key: string) => string;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

const WHY = {
  gone: 'Somebody else deleted it.',
  taken: 'Somebody else made one of the name meanwhile.',
  unsure: 'No answer came. One of the name is there: save it again there to be sure.',
  met: 'Somebody else changed it too.',
};

export function useCard<T, D extends object>(k: Of<T, D>) {
  const { draft: draftOf, fields, typed, worth = (d: D) => d as unknown } = k;
  const [open, setOpen] = useState<Open<T>>();
  const [draft, setDraft] = useState(() => draftOf());
  /** as the form was opened: what differs is not saved yet */
  const [start, setStart] = useState(draft);
  /** closed, with what is typed kept */
  const [aside, setAside] = useState(false);
  /** Save was pressed: what is wrong is told from then on */
  const [tried, setTried] = useState(0);
  const [went, setWent] = useState<Went<T>>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const [said, setSaid] = useState('');
  /** the one a question is about */
  const [asking, setAsking] = useState<string>();
  const [aimed, setAimed] = useState<string>();
  const dirty = !!open && !same(worth(draft), worth(start));
  // one form at a time: what is typed in it is not lost to another
  const still = dirty || busy;
  const of = open?.of && k.find(k.keyOf(open.of));

  const card = useRef<HTMLDivElement>(null);
  const rowOf = (key: string) => card.current?.querySelector<HTMLElement>(`[data-${k.attr}="${CSS.escape(key)}"]`);
  /** what gets the focus when what had it is gone: a row by its key, else the list */
  const next = useRef<string>(undefined);
  useEffect(() => {
    // not of a render before what had it went
    if (next.current === undefined || (open && !aside) || asking) return;
    const row = rowOf(next.current);
    next.current = undefined;
    // Safari gives it to the list when a button within is pressed
    const has = document.activeElement;
    if (has && has !== document.body && !has.matches('.h-l')) return;
    (row?.querySelector<HTMLElement>('.dos button') ?? card.current?.querySelector<HTMLElement>('.h-l'))?.focus();
  });

  /** keep: what is typed already */
  const show = (to: Open<T>, keep?: Partial<D>) => {
    const from = draftOf(to.of ?? to.over);
    next.current = undefined;
    setStart(from);
    setDraft({ ...from, ...keep });
    setOpen({ ...to, at: to.of ?? to.over });
    setAside(false);
    setTried(0);
    setWent(undefined);
    setSaid('');
    setAsking(undefined);
  };
  const close = () => {
    if (sending.current) return;
    next.current = open?.at ? k.keyOf(open.at) : '';
    setOpen(undefined);
    // a value that was typed is kept nowhere
    const none = draftOf();
    setStart(none);
    setDraft(none);
    setAside(false);
    setWent(undefined);
  };
  const putAside = () => {
    if (!still) return close();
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
  const meet = (was: T, now: T) => {
    const before = fields(was);
    const mine = changedIn(before, typed(draft));
    const theirs = changedIn(before, fields(now));
    const keys = theirs.filter((f) => mine.includes(f) && changedIn(fields(now), typed(draft)).includes(f));
    const from = draftOf(now) as Record<string, unknown>;
    const take = Object.fromEntries(theirs.filter((f) => !mine.includes(f)).map((f) => [f, from[f]]));
    setStart(from as D);
    setDraft((d) => ({ ...d, ...take }));
    setOpen((o) => o && { ...o, of: now });
    if (keys.length) setWent({ is: 'met', now, keys });
  };
  useEffect(() => {
    if (busy || !of || !open?.of || same(of, open.of)) return;
    if (changedIn(fields(open.of), fields(of)).length) meet(open.of, of);
    else setOpen({ ...open, of });
  });

  const forge = useContext(OrgForge);
  const alive = useRef(true);
  /** another page was asked for meanwhile: this one is there till that is loaded, but nobody reads it */
  const going = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  /** One change at a time; how it went is told over the page that is open by then, if this one is left. */
  const qc = useQueryClient();
  const does = async (title: string, what: () => Promise<Went<T>>) => {
    if (sending.current) return;
    sending.current = true;
    setBusy(true);
    setWent(undefined);
    setSaid('');
    const r = await forChange(async () => {
      // before what is there now is read, which another user may be told nothing of
      const other = await otherUser(qc);
      return other ? { is: 'failed' as const, known: true, why: other } : what();
    });
    sending.current = false;
    if ((!alive.current || going.current) && r.is !== 'done')
      tellLost({
        at: k.level,
        name: k.name,
        forge,
        section: k.section,
        title,
        known: r.is === 'failed' ? r.known : r.is !== 'unsure',
        why: r.is === 'failed' ? r.why : WHY[r.is],
      });
    going.current = false;
    if (!alive.current) return;
    setBusy(false);
    return r;
  };

  const ask = (key: string) => {
    if (still) return;
    next.current = undefined;
    setOpen(undefined);
    setWent(undefined);
    setSaid('');
    setAsking(key);
  };
  /** what it asks of stays as it is */
  const keep = () => {
    if (busy) return;
    next.current = asking;
    setAsking(undefined);
    setWent(undefined);
  };
  /** what was asked is done; to: the row that is left */
  const answered = (to = '') => {
    next.current = to;
    setAsking(undefined);
  };
  const lost = !busy && !!asking && !k.find(asking);
  useEffect(() => {
    if (!lost) return;
    answered();
    setWent(undefined);
    setSaid(k.lost(asking!));
  }, [lost, asking]);

  useEffect(() => {
    if (aimed) rowOf(aimed)?.scrollIntoView({ block: 'nearest' });
  }, [aimed]);
  useEffect(() => {
    // on a phone it is in a sheet, beside the card
    if (tried) document.querySelector<HTMLElement>('.stg .fm :is([aria-invalid="true"], .er button)')?.focus();
  }, [tried]);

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
  /** where the focus was last in the form */
  const typedIn = useRef<HTMLElement>(null);
  const stay = () => {
    leaving.reset?.();
    if (typedIn.current?.isConnected) typedIn.current.focus();
  };
  const onFocus = ({ target }: { target: EventTarget & Element }) => {
    if (target.matches('.fm :is(input, textarea)')) typedIn.current = target as HTMLElement;
  };

  return {
    ...{ open, setOpen, of, gone: !!open?.of && !of, draft, start, setStart, set, dirty, still, busy, sending },
    ...{ aside, setAside, tried, setTried, went, setWent, said, setSaid, asking, aimed, setAimed },
    ...{ card, next, show, close, putAside, meet, does, ask, keep, answered, leaving, stay, onFocus },
  };
}

/** The one the address names, or a new one (?new), once for each address. */
export function useAddress(still: boolean, lead: (hash: string, fresh: boolean) => void) {
  const hash = useRouterState({ select: (s) => s.location.hash });
  const fresh = useRouterState({ select: (s) => 'new' in s.location.search });
  const led = useRef<string>(undefined);
  useEffect(() => {
    const to = `${fresh}#${hash}`;
    if (led.current === to) return;
    led.current = to;
    if (!still) lead(hash, fresh);
  }, [hash, fresh]);
  return hash;
}
