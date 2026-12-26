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

// The search and the menus over the open pull requests: Waits for, Author and
// Into, the reviewer the search has found, and the order of the list. They change the URL only; the list follows it.
import { useMemo, type RefObject } from 'react';
import { MARK_KINDS, kindsOf, WAIT_KINDS, waitKind } from '../../lib/model/pullWaits';
import { personKey } from '../../lib/model/team';
import { authorsOf, optionsOf, SORT_META, type PullItem } from '../../lib/model/pullList';
import { PULL_SORTS, type PullSort, type PullsSearch } from '../../lib/model/pullsSearch';
import { Avatar } from '../avatar';
import { Address } from '../filters/Address';
import { OnlyRepos } from '../filters/OnlyRepos';
import { Pick } from '../filters/Pick';
import { Icon } from '../glyphs';
import { FindPeople } from './FindPeople';

export function PullsFilters({
  items,
  search,
  text,
  me,
  inputRef,
  onText,
  onChange,
  onEscape,
}: {
  items: readonly PullItem[];
  search: PullsSearch;
  /** what is typed in the search, before the URL has it */
  text: string;
  me?: string;
  inputRef: RefObject<HTMLInputElement | null>;
  onText: (text: string) => void;
  onChange: (patch: Partial<PullsSearch>) => void;
  onEscape: () => void;
}) {
  const avatars = new Map(items.map((it) => [it.author, it.avatar]));
  const named = useMemo(() => authorsOf(items), [items]);
  const author = search.author && named(search.author);
  return (
    <div className="filter-bar" role="toolbar" aria-label="Filters">
      <FindPeople
        items={items}
        search={search}
        text={text}
        me={me}
        inputRef={inputRef}
        onText={onText}
        onPick={onChange}
        onEscape={(input) => {
          input.blur();
          onEscape();
        }}
      />
      <OnlyRepos repos={search.repo ? [search.repo] : undefined} onChange={() => onChange({ repo: undefined })} />
      <WaitsPick items={items} value={waitKind(search.waits)?.code} onPick={(waits) => onChange({ waits })} />
      <Pick
        label="Author"
        icon="team"
        value={author}
        any="anyone"
        total={items.length}
        options={optionsOf(items, (it) => named(it.author), author)}
        mark={(login) => <Avatar login={login} me={me} size={20} src={avatars.get(login)} />}
        onPick={(author) => onChange({ author })}
      />
      <Pick
        label="Into"
        icon="pr"
        value={search.into}
        any="any branch"
        total={items.length}
        options={optionsOf(items, (it) => it.target, search.into)}
        onPick={(into) => onChange({ into })}
      />
      {search.reviewer && (
        <Reviewer login={search.reviewer} items={items} me={me} onRemove={() => onChange({ reviewer: undefined })} />
      )}
      <Address />
    </div>
  );
}

/** By what they wait for, in the words of the rows; those that none waits for are not offered. */
function WaitsPick({
  items,
  value,
  onPick,
}: {
  items: readonly PullItem[];
  value: string | undefined;
  onPick: (code: string | undefined) => void;
}) {
  const options = useMemo(() => {
    const n = new Map<string, number>();
    for (const { p } of items) for (const code of kindsOf(p)) n.set(code, (n.get(code) ?? 0) + 1);
    const some = (kinds: typeof WAIT_KINDS) =>
      kinds
        .filter((k) => n.has(k.code) || k.code === value)
        .map((k) => ({ value: k.code, label: k.label, count: n.get(k.code) ?? 0 }));
    const [waits, marks] = [some(WAIT_KINDS), some(MARK_KINDS)];
    return [...waits, ...marks.map((o, i) => ({ ...o, apart: i === 0 }))];
  }, [items, value]);
  return (
    <Pick
      label="Waits for"
      icon="clock"
      value={value}
      any="anything"
      total={items.length}
      options={options}
      show={(code) => waitKind(code)?.label ?? code}
      mark={(code) => <i className={'sq mv-' + (waitKind(code)?.tone ?? 'none')} aria-hidden="true" />}
      note="one pull request may wait for two things"
      onPick={onPick}
    />
  );
}

/** The reviewer whose pull requests are listed: pressing it lists those of all again. */
function Reviewer({
  login,
  items,
  me,
  onRemove,
}: {
  login: string;
  items: readonly PullItem[];
  me?: string;
  onRemove: () => void;
}) {
  const is = items.flatMap((it) => it.p.reviewers ?? []).find((r) => personKey(r.login) === personKey(login));
  return (
    <button
      type="button"
      className="fl set rvr"
      aria-label={`Remove reviewer ${login}`}
      onClick={(e) => {
        // it goes away with the focus: to the filter before it
        e.currentTarget.previousElementSibling?.querySelector('button')?.focus();
        onRemove();
      }}
    >
      <Avatar login={login} me={me} size={18} src={is?.avatar} />
      Reviewer <b>{login}</b>
      <Icon name="x" size={12} />
    </button>
  );
}

export function SortMenu({ sort, onSort }: { sort: PullSort; onSort: (s: PullSort) => void }) {
  return (
    <Pick
      label="Sort"
      value={sort}
      isSet={false}
      options={PULL_SORTS.map((s) => ({ value: s }))}
      show={(s) => SORT_META[s as PullSort].label}
      end
      onPick={(s) => onSort(s as PullSort)}
    />
  );
}
