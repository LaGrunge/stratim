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

// The filters of the pipelines list (Repo, Branch, Event, Author, Status)
// and its quick scopes (All, Mine, Failed today, Default branches, Crons).
// They change the URL only; the list follows the URL.
import { useState, type ReactNode, type RefObject } from 'react';
import { Glyph, Icon, type IconName } from '../glyphs';
import { usePopover } from '../../lib/hooks';
import { repoTag } from '../../lib/model/pipeline';
import {
  EVENT_LABEL,
  EVENTS,
  MAX_REPOS,
  REPO_RE,
  STATUS_LABEL,
  STATUSES,
  type ListCounts,
  type ListSearch,
  type Scope,
} from '../../lib/model/pipelines';
import './FilterBar.css';

export interface FilterBarProps {
  search: ListSearch;
  /** The repositories in scope: the list's repositories when the URL names none. */
  scope: readonly string[];
  counts: ListCounts;
  /** The address of the list as it stands, to show that filters live in it. */
  href: string;
  firstRef: RefObject<HTMLButtonElement | null>;
  onChange: (next: ListSearch) => void;
}

const SCOPE_LABEL: [Scope | undefined, string][] = [
  [undefined, 'All'],
  ['mine', 'Mine'],
  ['failed-today', 'Failed today'],
  ['default', 'Default branches'],
  ['crons', 'Crons'],
];

const joinTags = (repos: readonly string[]) => repos.map(repoTag).join(' + ');

export function FilterBar({ search, scope, counts, href, firstRef, onChange }: FilterBarProps) {
  const set = (patch: Partial<ListSearch>) => {
    const next: ListSearch = { ...search, ...patch };
    for (const k of Object.keys(next) as (keyof ListSearch)[]) {
      const v = next[k];
      if (v === undefined || v === '' || (Array.isArray(v) && !v.length)) delete next[k];
    }
    onChange(next);
  };
  const repos = [...new Set([...scope, ...(search.repo ?? [])])].sort();
  const scopeCount: Partial<Record<Scope, number>> = { mine: counts.mine, 'failed-today': counts.failedToday };
  return (
    <div className="fb" role="toolbar" aria-label="Filters">
      <Multi
        label="Repo"
        icon="repo"
        btnRef={firstRef}
        value={search.repo}
        empty={joinTags(scope) || 'none'}
        options={repos.map((r) => [r, r])}
        show={(v) => joinTags(v)}
        onChange={(repo) => set({ repo })}
        extra={(close) => (
          <AddText
            placeholder="owner/name"
            label="Add a repository"
            ok={(v) => REPO_RE.test(v) && (search.repo?.length ?? 0) < MAX_REPOS}
            onAdd={(v) => {
              set({ repo: [...new Set([...(search.repo ?? []), v])].sort() });
              close();
            }}
          />
        )}
      />
      <Text
        label="Branch"
        icon="pr"
        value={search.branch}
        empty="any"
        placeholder="branch name"
        onChange={(branch) => set({ branch })}
      />
      <Multi
        label="Event"
        icon="push"
        value={search.event}
        empty="any"
        options={EVENTS.map((e) => [e, EVENT_LABEL[e] ?? e])}
        show={(v) => v.map((e) => EVENT_LABEL[e] ?? e).join(', ')}
        onChange={(event) => set({ event })}
      />
      <Text
        label="Author"
        icon="team"
        value={search.author}
        empty="anyone"
        placeholder="login"
        onChange={(author) => set({ author })}
      />
      <Multi
        label="Status"
        glyph
        value={search.status}
        empty="any"
        options={STATUSES.map((s) => [s, STATUS_LABEL[s] ?? s])}
        show={(v) => v.map((s) => STATUS_LABEL[s] ?? s).join(', ')}
        onChange={(status) => set({ status })}
      />
      <span className="fb-sep" aria-hidden="true" />
      <div className="fb-seg" role="radiogroup" aria-label="Quick scope">
        {SCOPE_LABEL.map(([s, label]) => {
          const on = search.scope === s;
          const n = s ? scopeCount[s] : undefined;
          return (
            <button
              key={label}
              type="button"
              role="radio"
              aria-checked={on}
              className={on ? 'on' : undefined}
              onClick={() => set({ scope: on ? undefined : s })}
            >
              {label}
              {n ? <span className="c">{n}</span> : null}
            </button>
          );
        })}
      </div>
      <span className="fb-url" title={href}>
        <Icon name="filter" size={14} />
        <span className="u">{href}</span>
        <span className="h">filters live in the URL</span>
      </span>
    </div>
  );
}

/** The button of a filter: its name and what it is set to. */
export function Trigger({
  label,
  icon,
  glyph,
  shown,
  isSet,
  open,
  onClick,
  btnRef,
}: {
  label: string;
  icon?: IconName;
  glyph?: boolean;
  shown: string;
  isSet: boolean;
  open: boolean;
  onClick: () => void;
  btnRef?: RefObject<HTMLButtonElement | null>;
}) {
  return (
    <button
      ref={btnRef}
      type="button"
      className={'fl' + (isSet ? ' set' : '')}
      aria-expanded={open}
      aria-haspopup="dialog"
      onClick={onClick}
      data-filter={label.toLowerCase()}
    >
      {glyph ? <Glyph kind="ok" size={12} /> : icon ? <Icon name={icon} size={15} /> : null}
      {label} <b>{shown}</b>
      <Icon name="chev-d" size={12} />
    </button>
  );
}

function Multi({
  label,
  icon,
  glyph,
  value,
  empty,
  options,
  show,
  onChange,
  extra,
  btnRef,
}: {
  label: string;
  icon?: IconName;
  glyph?: boolean;
  value: string[] | undefined;
  empty: string;
  options: [string, string][];
  show: (v: string[]) => string;
  onChange: (v: string[] | undefined) => void;
  extra?: (close: () => void) => ReactNode;
  btnRef?: RefObject<HTMLButtonElement | null>;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const chosen = new Set(value ?? []);
  const toggle = (v: string) => {
    const next = new Set(chosen);
    if (next.has(v)) next.delete(v);
    else next.add(v);
    onChange(next.size ? [...next].sort() : undefined);
  };
  return (
    <div className="pop-anchor" ref={ref}>
      <Trigger
        label={label}
        icon={icon}
        glyph={glyph}
        shown={value?.length ? show(value) : empty}
        isSet={!!value?.length}
        open={open}
        onClick={() => setOpen(!open)}
        btnRef={btnRef}
      />
      {open && (
        <div className="pop fb-pop" role="dialog" aria-label={label}>
          <button type="button" className={'pop-i' + (chosen.size ? '' : ' on')} onClick={() => onChange(undefined)}>
            <span className="pop-t">Any</span>
            {!chosen.size && <Icon name="check" size={14} />}
          </button>
          {options.map(([v, text]) => (
            <button
              key={v}
              type="button"
              role="menuitemcheckbox"
              aria-checked={chosen.has(v)}
              className={'pop-i' + (chosen.has(v) ? ' on' : '')}
              onClick={() => toggle(v)}
            >
              <span className="pop-t">{text}</span>
              {chosen.has(v) && <Icon name="check" size={14} />}
            </button>
          ))}
          {extra?.(() => setOpen(false))}
        </div>
      )}
    </div>
  );
}

function Text({
  label,
  icon,
  value,
  empty,
  placeholder,
  onChange,
}: {
  label: string;
  icon: IconName;
  value: string | undefined;
  empty: string;
  placeholder: string;
  onChange: (v: string | undefined) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  return (
    <div className="pop-anchor" ref={ref}>
      <Trigger
        label={label}
        icon={icon}
        shown={value || empty}
        isSet={!!value}
        open={open}
        onClick={() => setOpen(!open)}
      />
      {open && (
        <div className="pop fb-pop" role="dialog" aria-label={label}>
          <AddText
            placeholder={placeholder}
            label={label}
            initial={value}
            action="Apply"
            ok={(v) => v.length <= 200}
            onAdd={(v) => {
              onChange(v || undefined);
              setOpen(false);
            }}
          />
          {value && (
            <button
              type="button"
              className="pop-i"
              onClick={() => {
                onChange(undefined);
                setOpen(false);
              }}
            >
              <span className="pop-t">Clear: {empty}</span>
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function AddText({
  placeholder,
  label,
  initial,
  action = 'Add',
  ok,
  onAdd,
}: {
  placeholder: string;
  label: string;
  initial?: string;
  action?: string;
  ok: (v: string) => boolean;
  onAdd: (v: string) => void;
}) {
  const [text, setText] = useState(initial ?? '');
  const v = text.trim();
  return (
    <form
      className="pop-add"
      onSubmit={(e) => {
        e.preventDefault();
        if (ok(v)) onAdd(v);
      }}
    >
      <input
        autoFocus
        value={text}
        onChange={(e) => setText(e.target.value)}
        placeholder={placeholder}
        aria-label={label}
        spellCheck={false}
      />
      <button type="submit" className="btn sm mv" disabled={!ok(v)}>
        {action}
      </button>
    </form>
  );
}
