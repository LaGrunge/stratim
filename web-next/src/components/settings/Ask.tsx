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

// What the sections of the settings share: the question before something is done
// to a row, in its place, that at the end of a card, and the menu of a row.
import { useEffect, useRef, type ReactNode } from 'react';
import { useSecondClick } from '../../lib/secondClick';
import { Menu } from '../crons/CronMenu';

/** Asked in the row it is about; Escape and the first button leave all as it is. */
export function Ask({
  title,
  no = 'Keep',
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
  /** what leaves all as it is */
  no?: string;
  yes: string;
  /** the same while it is done */
  doing: string;
  bad?: boolean;
  busy: boolean;
  failed?: ReactNode;
  /** none: it cannot be done now */
  onYes?: () => void;
  onNo: () => void;
  children: ReactNode;
}) {
  const first = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLDivElement>(null);
  useSecondClick();
  useEffect(() => {
    // a menu that closes gives the focus back after this
    const t = setTimeout(() => first.current?.focus({ preventScroll: true }));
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
        e.stopPropagation();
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
      <button type="button" className="btn sm" ref={first} aria-disabled={busy} onClick={() => !busy && onNo()}>
        {no}
      </button>
      {onYes && (
        <button
          type="button"
          className={'btn sm ' + (bad ? 'bad' : 'pri')}
          aria-disabled={busy}
          onClick={() => !busy && onYes()}
        >
          {busy ? doing : yes}
        </button>
      )}
    </div>
  );
}

/** What is asked at the end of the card, in view wherever the page is. */
export function Bar({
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

/** What may be done with a row, behind its three dots. */
export function RowMenu({ children, ...rest }: Pick<Parameters<typeof Menu>[0], 'name' | 'busy' | 'children'>) {
  const button = useRef<HTMLButtonElement>(null);
  return (
    <Menu {...rest} button={button}>
      {children}
    </Menu>
  );
}
