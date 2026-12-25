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

// What the section Tokens is made of: a question in a row, a value with its
// button to copy it, and what is asked before something is lost.
import { useEffect, useRef, type ReactNode } from 'react';
import { useBlocker } from '@tanstack/react-router';
import { useCopy } from '../../lib/clipboard';
import { DAYS } from '../../lib/model/tokens';
import { useSecondClick } from '../../lib/secondClick';

/** Asked in the row it is about; Escape and the first button leave all as it is. */
export function Ask({
  title,
  yes,
  doing,
  bad,
  busy,
  failed,
  onYes,
  onNo,
  children,
}: {
  title: string;
  yes: string;
  /** the same while it is done */
  doing: string;
  bad?: boolean;
  busy: boolean;
  failed?: string;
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
      className={'h-q' + (bad ? '' : ' calm')}
      ref={box}
      role="group"
      aria-label={title}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        if (!busy) onNo();
      }}
    >
      <div>
        <p>
          <b>{title}</b> {children}
        </p>
        {failed && (
          <p className="er" role="alert">
            {failed}
          </p>
        )}
      </div>
      <button type="button" className="btn sm" ref={no} aria-disabled={busy} onClick={() => !busy && onNo()}>
        Keep
      </button>
      <button
        type="button"
        className={'btn sm ' + (bad ? 'bad' : 'pri')}
        aria-disabled={busy}
        onClick={() => !busy && onYes()}
      >
        {busy ? doing : yes}
      </button>
    </div>
  );
}

/** How long a token is to live. */
export const Days = ({ name, value, onPick }: { name: string; value: number; onPick: (days: number) => void }) => (
  <span className="cks" role="radiogroup" aria-label={name}>
    {DAYS.map(([days, word]) => (
      <label key={days} className="ck">
        <input type="radio" name={name} checked={days === value} onChange={() => onPick(days)} />
        {word}
      </label>
    ))}
  </span>
);

/** Something to copy, with its button. */
export function Code({
  text,
  what,
  main,
  onCopied,
}: {
  text: string;
  what: string;
  main?: boolean;
  onCopied?: () => void;
}) {
  const { copy, state } = useCopy();
  const is = state('it');
  useEffect(() => {
    if (is === 'copied') onCopied?.();
  }, [is]);
  return (
    <div className="cd">
      <pre>{text}</pre>
      <button
        type="button"
        className={'btn' + (main ? ' pri' : '')}
        aria-label={`Copy ${what}`}
        onClick={() => void copy('it', text)}
      >
        <span role="status">{is === 'copied' ? 'Copied' : is === 'failed' ? 'Not copied' : 'Copy'}</span>
      </button>
    </div>
  );
}

/** Holds who leaves while something would be lost with the page, and asks. */
export function Leaving({ on, title, children }: { on: () => boolean; title: string; children: ReactNode }) {
  const lost = useRef(on);
  useEffect(() => void (lost.current = on));
  const leaving = useBlocker({
    shouldBlockFn: () => lost.current(),
    enableBeforeUnload: () => lost.current(),
    withResolver: true,
  });
  const stay = useRef<HTMLButtonElement>(null);
  const asks = leaving.status === 'blocked';
  useSecondClick(asks);
  useEffect(() => {
    if (asks) stay.current?.focus();
  }, [asks]);
  if (!asks) return null;
  return (
    <div
      className="foot chg h-b"
      role="group"
      aria-label={title}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        leaving.reset();
      }}
    >
      <span>
        <b>{title}</b> {children}
      </span>
      <button type="button" className="btn quiet" onClick={leaving.proceed}>
        Leave
      </button>
      <button type="button" className="btn" ref={stay} onClick={leaving.reset}>
        Stay
      </button>
    </div>
  );
}
