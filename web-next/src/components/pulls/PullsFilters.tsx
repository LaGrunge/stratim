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

// The search and the menus over the open pull requests: Repo, Author, Into,
// and the order of the list. They change the URL only; the list follows it.
import type { ReactNode, RefObject } from 'react';
import { usePopover } from '../../lib/hooks';
import { repoTag } from '../../lib/model/kind';
import { MAX_TEXT } from '../../lib/model/pipelines';
import { optionsOf, SORT_META, type FilterOption, type PullItem } from '../../lib/model/pullList';
import { PULL_SORTS, type PullSort, type PullsSearch } from '../../lib/model/pullsSearch';
import { Avatar } from '../avatar';
import { Trigger } from '../filters/Trigger';
import { Icon, type IconName } from '../glyphs';

export function PullsFilters({
  items,
  search,
  text,
  me,
  href,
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
  /** the address of the list as it stands, to show that filters live in it */
  href: string;
  inputRef: RefObject<HTMLInputElement | null>;
  onText: (text: string) => void;
  onChange: (patch: Partial<PullsSearch>) => void;
  onEscape: () => void;
}) {
  const avatars = new Map(items.map((it) => [it.author, it.avatar]));
  return (
    <div className="filter-bar" role="toolbar" aria-label="Filters">
      <label className="find">
        <Icon name="search" size={15} />
        <input
          ref={inputRef}
          value={text}
          maxLength={MAX_TEXT}
          placeholder="Title, author, branch, number or cause"
          aria-label="Search the open pull requests"
          spellCheck={false}
          onChange={(e) => onText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Escape') return;
            e.preventDefault();
            e.currentTarget.blur();
            onEscape();
          }}
        />
      </label>
      <Pick
        label="Repo"
        icon="repo"
        value={search.repo}
        any="all"
        total={items.length}
        options={optionsOf(items, (it) => it.p.repo, search.repo)}
        show={repoTag}
        onPick={(repo) => onChange({ repo })}
      />
      <Pick
        label="Author"
        icon="team"
        value={search.author}
        any="anyone"
        total={items.length}
        options={optionsOf(items, (it) => it.author, search.author)}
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
      <span className="fb-url" title={href}>
        <Icon name="filter" size={14} />
        <span className="u">{href}</span>
      </span>
    </div>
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

/** A menu that sets one value, each with how many pull requests have it; with any, one that sets none. */
function Pick({
  label,
  icon,
  value,
  any,
  total,
  options,
  show = (v) => v,
  mark,
  isSet = !!value,
  end = false,
  onPick,
}: {
  label: string;
  icon?: IconName;
  value: string | undefined;
  any?: string;
  total?: number;
  options: (Omit<FilterOption, 'count'> & { count?: number })[];
  /** the value on the button, shorter than in the menu */
  show?: (v: string) => string;
  mark?: (v: string) => ReactNode;
  isSet?: boolean;
  end?: boolean;
  onPick: (v: string | undefined) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const all: { value: string | undefined; count?: number }[] =
    any === undefined ? options : [{ value: undefined, count: total }, ...options];
  return (
    <div className={'pop-anchor' + (end ? ' srt' : '')} ref={ref}>
      <Trigger
        label={label}
        icon={icon}
        shown={value ? show(value) : (any ?? '')}
        isSet={isSet}
        open={open}
        onClick={() => setOpen(!open)}
      />
      {open && (
        <div className={'pop' + (end ? ' end' : '')} role="dialog" aria-label={label}>
          {all.map((o) => (
            <button
              key={o.value ?? ''}
              type="button"
              role="menuitemradio"
              aria-checked={o.value === value}
              className={'pop-i' + (o.value === value ? ' on' : '')}
              onClick={() => {
                onPick(o.value);
                setOpen(false);
              }}
            >
              {o.value !== undefined && mark?.(o.value)}
              <span className="pop-t">{o.value === undefined ? any : any === undefined ? show(o.value) : o.value}</span>
              {o.count !== undefined && <span className="c">{o.count}</span>}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
