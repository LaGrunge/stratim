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

// A list of the server, as its users: with a search and a count above, so many rows at first.
import { useRef, useState, type ReactNode } from 'react';
import type { UseQueryResult } from '@tanstack/react-query';
import { Find } from '../filters/Find';
import { Unread } from '../Unread';
import { SectionHead } from './Frame';
import type { useRows } from './useRows';
import './Held.css';
import './Server.css';

/** With fewer rows there is nothing to search. */
const MANY = 8;
/** So many are drawn at once. */
const PAGE = 100;

/** The section while there is no list yet. */
export function Unlisted({
  title,
  about,
  read,
}: {
  title: string;
  about: string;
  read: Pick<UseQueryResult, 'error' | 'isFetching' | 'refetch'>;
}) {
  return (
    <section>
      <SectionHead title={title}>{about}</SectionHead>
      {read.error && !read.isFetching ? (
        <Unread
          title={`The ${title.toLowerCase()} could not be read.`}
          error={read.error}
          onRetry={() => void read.refetch()}
        />
      ) : (
        <div className="card wait" aria-busy="true" />
      )}
    </section>
  );
}

export function ServerList<T extends { id: number }>({
  title,
  one,
  about,
  action,
  all,
  sum,
  has,
  odd,
  old,
  the,
  top,
  empty,
  row,
}: {
  title: string;
  one: string;
  about: string;
  action?: ReactNode;
  all: readonly T[];
  /** how many there are, in words */
  sum: string;
  has: (of: T, text: string) => boolean;
  /** those a person is to look at */
  odd?: { is: (of: T) => boolean; word: (n: number) => string };
  /** the last read failed */
  old: boolean;
  the: Pick<ReturnType<typeof useRows<string>>, 'asked' | 'aimed' | 'said' | 'card'>;
  /** above the rows, as a form */
  top?: ReactNode;
  empty: string;
  row: (of: T) => ReactNode;
}) {
  const [text, setText] = useState('');
  const [only, setOnly] = useState(false);
  const [most, setMost] = useState(PAGE);
  const input = useRef<HTMLInputElement>(null);
  const odds = odd ? all.filter(odd.is).length : 0;
  const narrowed = only && !!odds;
  const { asked, aimed, said, card } = the;
  // what is asked about stays in view, and what the address is of till something is searched
  const isHeld = (r: T) => r.id === asked?.id || (r.id === aimed && !text.trim() && !narrowed);
  const found = all.filter((r) => isHeld(r) || ((!text.trim() || has(r, text)) && (!narrowed || odd!.is(r))));
  const shown = found.filter((r, i) => i < most || isHeld(r));
  const more = found.length - shown.length;
  return (
    <section>
      <SectionHead title={title} action={action}>
        {about}
      </SectionHead>
      <div className={`card held server ${title.toLowerCase()}`} ref={card} data-testid={title.toLowerCase()}>
        {!!all.length && (
          <div className="h-f">
            {all.length >= MANY && (
              <Find
                text={text}
                label={`Find ${/^[aeio]/.test(one) ? 'an' : 'a'} ${one}`}
                inputRef={input}
                onText={setText}
                onEscape={(e) => (text ? setText('') : e.blur())}
              />
            )}
            <span>{sum}</span>
            {old && <span className="er">could not be read again: this may be old</span>}
            {odd && !!odds && (
              <button type="button" className="btn sm" aria-pressed={only} onClick={() => setOnly(!only)}>
                {odd.word(odds)}
              </button>
            )}
          </div>
        )}
        {top}
        <div className="h-l" tabIndex={-1}>
          {!!shown.length && (
            <ul aria-label={title}>
              {shown.map((r) => (
                <li key={r.id} data-id={r.id} className={'h-r' + (r.id === aimed ? ' aim' : '')}>
                  {row(r)}
                </li>
              ))}
            </ul>
          )}
        </div>
        {!found.length && <p className="none">{all.length ? `None has “${text.trim()}”.` : empty}</p>}
        {more > 0 && (
          <div className="foot">
            <span>{more} more</span>
            <button type="button" className="btn sm" onClick={() => setMost(most + PAGE)}>
              Show {Math.min(more, PAGE)} more
            </button>
          </div>
        )}
        <p role="status" className={said ? 'foot h-s' : 'vh'}>
          {said}
        </p>
      </div>
    </section>
  );
}
