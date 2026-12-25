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

// What the lists of the settings ask, and the menu of a row of theirs.
import { useEffect, useRef, type ReactNode } from 'react';
import type { Went } from '../../lib/api/changeHeld';
import { useSecondClick } from '../../lib/secondClick';
import { Menu } from '../crons/CronMenu';
import type { useCard } from './useCard';

export function RowMenu({ children, ...rest }: Pick<Parameters<typeof Menu>[0], 'name' | 'busy' | 'children'>) {
  const button = useRef<HTMLButtonElement>(null);
  return (
    <Menu {...rest} button={button}>
      {children}
    </Menu>
  );
}

/** what: the one it is about, to be deleted; title, act: when something else is asked. */
export function Question({
  what,
  title = `Delete ${what}?`,
  act = 'Delete',
  doing = 'Deleting…',
  failure = 'deleted',
  no: keep = 'Keep',
  busy,
  failed,
  onYes,
  onNo,
  children,
}: {
  what: string;
  title?: string;
  act?: string;
  doing?: string;
  /** what is told not to be done */
  failure?: string;
  /** the button that leaves it as it is */
  no?: string;
  busy: boolean;
  failed?: { known: boolean; why: string };
  /** none: it cannot be done now */
  onYes?: () => void;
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
      aria-label={title}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        e.stopPropagation();
        onNo();
      }}
    >
      <div>
        <p>
          <b>{title}</b> {children}
        </p>
        {failed && (
          <p className="er" role="alert">
            <b>{failed.known ? `It was not ${failure}.` : `It is not known whether it was ${failure}.`}</b> {failed.why}
          </p>
        )}
      </div>
      <button type="button" className="btn sm" ref={no} aria-disabled={busy} onClick={onNo}>
        {keep}
      </button>
      {onYes && (
        <button type="button" className="btn sm bad" aria-disabled={busy} onClick={onYes}>
          {busy ? doing : act}
        </button>
      )}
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

/** How the last try went. */
export function How<T>({ went, now, fresh }: { went: Went<T>; now: (key: string, of: T) => string; fresh: boolean }) {
  switch (went.is) {
    case 'met':
      return (
        <>
          <b>Somebody else changed it too:</b> {went.keys.map((key) => now(key, went.now)).join('; ')}. Save again to
          have yours.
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

/** The end of a card: what was said last, and what is asked of a form that is not saved. */
export function CardEnd({
  the: { said, leaving, stay, aside, busy, setAside, close },
  called,
  one,
}: {
  the: Pick<ReturnType<typeof useCard>, 'said' | 'leaving' | 'stay' | 'aside' | 'busy' | 'setAside' | 'close'>;
  called: string;
  /** a secret */
  one: string;
}) {
  return (
    <>
      <p role="status" className={said ? 'foot h-s' : 'vh'}>
        {said}
      </p>
      {leaving.status === 'blocked' ? (
        <Bar title="Leave without saving?" no="Stay" yes="Leave" esc onNo={stay} onYes={leaving.proceed}>
          What you typed of {called || `a new ${one}`} is lost.
        </Bar>
      ) : (
        aside && (
          <Bar
            title={`${called || `A new ${one}`} is not saved.`}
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
    </>
  );
}
