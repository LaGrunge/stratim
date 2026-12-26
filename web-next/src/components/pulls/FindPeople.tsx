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

// The search of the pull requests. Once what is typed begins somebody's login,
// they are offered under it, as a reviewer and as an author: the arrows go over
// them, Enter takes the chosen one, which is a filter then in place of the text.
import { useId, useState, type KeyboardEvent, type RefObject } from 'react';
import { withModifier } from '../../lib/focus';
import { findPeople, type Found } from '../../lib/model/pullWaits';
import type { PullItem } from '../../lib/model/pullList';
import type { PullsSearch } from '../../lib/model/pullsSearch';
import { Avatar } from '../avatar';
import { Find } from '../filters/Find';

type As = 'reviewer' | 'author';

export function FindPeople({
  items,
  search,
  text,
  me,
  inputRef,
  onText,
  onPick,
  onEscape,
}: {
  items: readonly PullItem[];
  search: PullsSearch;
  text: string;
  me?: string;
  inputRef: RefObject<HTMLInputElement | null>;
  onText: (text: string) => void;
  onPick: (patch: Partial<PullsSearch>) => void;
  onEscape: (input: HTMLInputElement) => void;
}) {
  const id = useId();
  const [here, setHere] = useState(false);
  /** the text for which they were sent away */
  const [closed, setClosed] = useState<string>();
  /** the one an arrow has chosen: Enter in a text is not of a person before */
  const [at, setAt] = useState<number>();
  const all =
    here && closed !== text
      ? findPeople(
          items.map((it) => it.p),
          text,
        ).flatMap((who) => [
          ...(who.reviews && search.reviewer !== who.login ? [{ who, as: 'reviewer' as As, n: who.reviews }] : []),
          ...(who.wrote && search.author !== who.login ? [{ who, as: 'author' as As, n: who.wrote }] : []),
        ])
      : [];
  const open = all.length > 0;
  const chosen = at === undefined || !open ? undefined : Math.min(at, all.length - 1);
  const take = ({ who, as }: { who: Found; as: As }) => {
    onPick({ [as]: who.login, q: undefined });
    inputRef.current?.blur();
  };
  const keys = (e: KeyboardEvent) => {
    if (!open || withModifier(e) || e.nativeEvent.isComposing) return;
    if (e.key === 'ArrowDown') setAt(chosen === undefined ? 0 : (chosen + 1) % all.length);
    else if (e.key === 'ArrowUp') setAt(((chosen ?? 0) + all.length - 1) % all.length);
    else if (e.key === 'Enter') {
      if (chosen === undefined) inputRef.current?.blur();
      else take(all[chosen]!);
    } else if (e.key === 'Escape') setClosed(text);
    else return;
    e.preventDefault();
    e.stopPropagation();
  };
  return (
    <div className="fp" onKeyDownCapture={keys} onFocus={() => setHere(true)} onBlur={() => setHere(false)}>
      <Find
        text={text}
        label="Search the open pull requests"
        placeholder="Title, person, branch or cause"
        inputRef={inputRef}
        combo={{
          role: 'combobox',
          autoComplete: 'off',
          'aria-autocomplete': 'list',
          'aria-expanded': open,
          'aria-controls': open ? id : undefined,
          'aria-activedescendant': chosen === undefined ? undefined : `${id}-${chosen}`,
        }}
        onText={(t) => {
          setAt(undefined);
          setClosed(undefined);
          onText(t);
        }}
        onEscape={onEscape}
      />
      {open && (
        <div className="pop" role="listbox" id={id} aria-label="People">
          {all.map((x, i) => (
            <div
              key={x.who.login + x.as}
              id={`${id}-${i}`}
              role="option"
              aria-selected={i === chosen}
              className={'pop-i' + (i === chosen ? ' on' : '')}
              // the search keeps the focus, and them open, until the click
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => take(x)}
            >
              <Avatar login={x.who.login} me={me} size={20} src={x.who.avatar} />
              <span className="pop-t">
                <b>{x.who.login}</b> as {x.as}
              </span>
              <span className="c">{x.n}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
