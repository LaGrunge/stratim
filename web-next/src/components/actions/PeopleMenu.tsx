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

// Whose queue to look at: the people of Team, by name. Read when it is opened.
import { useMemo, useState, type KeyboardEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { count } from '../../lib/format';
import { useLayout } from '../../lib/layout';
import { useChosenScope } from '../../lib/prefs';
import { peopleOf, personKey } from '../../lib/model/team';
import { Avatar } from '../avatar';
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';
import { Unread } from '../Unread';
import '../filters/filters.css';
import './PeopleMenu.css';

/** How well a login matches what is typed: whole, by its beginning, or inside. */
const rank = (key: string, typed: string) => (key === typed ? 0 : key.startsWith(typed) ? 1 : 2);
const idOf = (i: number) => 'person-' + i;

export function PeopleMenu({ me, shown, onClose }: { me: string; shown: string; onClose: () => void }) {
  const repo = useChosenScope() ?? [];
  const peopleQ = useQuery(q.people(repo));
  // who has an old pull request open is of the team, and not among those of lately
  const pullsQ = useQuery(q.pulls({ repo }));
  const navigate = useNavigate();
  const phone = useLayout() === 'phone';
  const [text, setText] = useState('');
  const read = !peopleQ.isPending && !pullsQ.isPending;
  const mine = personKey(me);
  const typed = personKey(text.trim());
  const all = useMemo(() => peopleOf(pullsQ.data?.items ?? [], peopleQ.data, me), [pullsQ.data, peopleQ.data, me]);
  const found = typed
    ? all.filter((p) => p.key.includes(typed)).sort((a, b) => rank(a.key, typed) - rank(b.key, typed))
    : [...all].sort((a, b) => Number(b.key === mine) - Number(a.key === mine));
  // the one that Enter takes: the best match, or where the arrows went
  const [on, setOn] = useState<string>();
  const went = found.findIndex((p) => p.key === on);
  const cur = went < 0 && typed ? 0 : went;
  const chosen = read ? found[cur] : undefined;
  const failed = peopleQ.error ?? pullsQ.error;
  const pick = (login: string) => {
    onClose();
    void navigate({ to: '/', search: personKey(login) === mine ? {} : { as: login } });
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const by = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    if (!by || !read || !found.length) return;
    e.preventDefault();
    e.stopPropagation();
    const to = cur < 0 && by < 0 ? found.length - 1 : (cur + by + found.length) % found.length;
    setOn(found[to]!.key);
    document.getElementById(idOf(to))?.scrollIntoView({ block: 'nearest' });
  };
  return (
    <Pop className="end people" onClose={onClose} role="dialog" name="View as">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (chosen) pick(chosen.login);
        }}
      >
        <label className="find">
          <Icon name="search" size={15} />
          <input
            // on a phone its keyboard would cover the names
            autoFocus={!phone}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setOn(undefined);
            }}
            onKeyDown={onKeyDown}
            placeholder="Find a person"
            role="combobox"
            aria-label="Find a person"
            aria-autocomplete="list"
            aria-expanded="true"
            aria-controls="people-list"
            aria-activedescendant={chosen && idOf(cur)}
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
          />
        </label>
      </form>
      <p className={read && found.length ? 'vh' : 'pop-h'} role="status">
        {!read
          ? 'Reading the people…'
          : !found.length
            ? 'Nobody in these repositories is called that.'
            : typed && count(found.length, 'match', 'matches')}
      </p>
      {read && failed && (
        <Unread
          title="Not all of the people could be read."
          error={failed}
          onRetry={() => void Promise.all([peopleQ.refetch(), pullsQ.refetch()])}
        />
      )}
      {/* a press in it leaves the focus in the field */}
      <div role="listbox" id="people-list" aria-label="People" onMouseDown={(e) => e.preventDefault()}>
        {read &&
          found.map((p, i) => {
            const is = p.key === personKey(shown);
            return (
              <button
                key={p.key}
                id={idOf(i)}
                type="button"
                role="option"
                tabIndex={-1}
                aria-selected={is}
                className={'pop-i' + (is ? ' on' : '') + (i === cur ? ' cur' : '')}
                onClick={() => pick(p.login)}
              >
                <span className="face" aria-hidden="true">
                  <Avatar login={p.login} me={me} size={20} src={p.avatar} />
                </span>
                <span className="pop-t" title={p.login}>
                  {p.login}
                </span>
                {p.key === mine && <span className="you">you</span>}
                {is && <Icon name="check" size={14} />}
                {i === cur && !phone && <kbd aria-hidden="true">↵</kbd>}
              </button>
            );
          })}
      </div>
    </Pop>
  );
}
