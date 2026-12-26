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

// The filters of the pipelines list (Branch, Event, Author, Status)
// and its quick scopes (All, Mine, Failed today, Default branches, Crons).
// They change the URL only; the list follows the URL. The repositories are
// those of the switcher in the rail, unless the URL names some.
import { useState, type RefObject } from 'react';
import { useRouterState } from '@tanstack/react-router';
import { OnlyRepos } from '../filters/OnlyRepos';
import { Trigger } from '../filters/Trigger';
import { Icon, type IconName } from '../glyphs';
import { Pop, Sheet, SheetHead } from '../Sheet';
import { useChosenInView, usePopover } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { EVENT_LABEL, EVENTS, STATUS_LABEL, STATUSES, type ListSearch, type Scope } from '../../lib/model/pipelines';
import { type ListCounts } from '../../lib/model/pipelineList';
import './FilterBar.css';

export interface FilterBarProps {
  /** the address of the styles of a narrow window */
  css: string;
  search: ListSearch;
  counts: ListCounts;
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

/** The filters of the sheet, none of them set. */
const NONE: Partial<ListSearch> = {
  branch: undefined,
  branch_contains: undefined,
  event: undefined,
  author: undefined,
  status: undefined,
};

export function FilterBar({ css, search, counts, firstRef, onChange }: FilterBarProps) {
  const set = (patch: Partial<ListSearch>) => {
    const next: ListSearch = { ...search, ...patch };
    for (const k of Object.keys(next) as (keyof ListSearch)[]) {
      const v = next[k];
      if (v === undefined || v === '' || (Array.isArray(v) && !v.length)) delete next[k];
    }
    onChange(next);
  };
  const scopeCount: Partial<Record<Scope, number>> = { mine: counts.mine, 'failed-today': counts.failedToday };
  const phone = useLayout() === 'phone';
  const [sheet, setSheet] = useState(false);
  if (sheet && !phone) setSheet(false);
  const scopes = useChosenInView<HTMLDivElement>(css, search.scope, !!(counts.mine || counts.failedToday));
  const setCount = [search.branch ?? search.branch_contains, search.event, search.author, search.status].filter(
    Boolean,
  ).length;
  const filters = (
    <>
      <Text
        label="Branch"
        icon="pr"
        btnRef={firstRef}
        value={search.branch_contains ?? search.branch}
        shown={search.branch && `= ${search.branch}`}
        empty="any"
        placeholder="part of the name"
        hint="Pushes to the branches with it in their name, and pull requests from them."
        onChange={(branch_contains) => set({ branch_contains, branch: undefined })}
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
    </>
  );
  return (
    <div className="filter-bar" role="toolbar" aria-label="Filters">
      <OnlyRepos repos={search.repo} onChange={(repo) => set({ repo })} />
      {phone ? (
        <button
          ref={firstRef}
          type="button"
          className={'fl fb-open' + (setCount ? ' set' : '')}
          aria-haspopup="dialog"
          aria-expanded={sheet}
          onClick={() => setSheet(true)}
        >
          <Icon name="filter" />
          <b>Filters{setCount > 0 && ` ${setCount}`}</b>
        </button>
      ) : (
        filters
      )}
      {sheet && (
        <Sheet className="fb-more" aria-label="Filters" onClose={() => setSheet(false)}>
          <SheetHead title="Filters" onClose={() => setSheet(false)}>
            {setCount > 0 && (
              <button type="button" className="btn quiet" onClick={() => set(NONE)}>
                Clear
              </button>
            )}
          </SheetHead>
          {filters}
        </Sheet>
      )}
      <div className="fb-seg ph-side" ref={scopes} role="radiogroup" aria-label="Quick scope">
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
      <Address />
    </div>
  );
}

/** The address of the list as it stands, to show that filters live in it. It alone is drawn again as another page is opened. */
function Address() {
  const href = useRouterState({ select: (s) => s.location.pathname + s.location.searchStr });
  return (
    <span className="fb-url" title={href}>
      <Icon name="filter" size={14} />
      <span className="u">{href}</span>
      <span className="h">filters live in the URL</span>
    </span>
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
}: {
  label: string;
  icon?: IconName;
  glyph?: boolean;
  value: string[] | undefined;
  empty: string;
  options: [string, string][];
  show: (v: string[]) => string;
  onChange: (v: string[] | undefined) => void;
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
      />
      {open && (
        <Pop className="fb-pop" onClose={() => setOpen(false)} role="dialog" name={label}>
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
        </Pop>
      )}
    </div>
  );
}

function Text({
  label,
  icon,
  value,
  shown = value,
  empty,
  placeholder,
  hint,
  onChange,
  btnRef,
}: {
  label: string;
  icon: IconName;
  value: string | undefined;
  /** the value on the button, where it is not told as it is */
  shown?: string;
  empty: string;
  placeholder: string;
  /** what the text finds */
  hint?: string;
  onChange: (v: string | undefined) => void;
  btnRef?: RefObject<HTMLButtonElement | null>;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  return (
    <div className="pop-anchor" ref={ref}>
      <Trigger
        label={label}
        icon={icon}
        shown={shown || empty}
        isSet={!!value}
        open={open}
        onClick={() => setOpen(!open)}
        btnRef={btnRef}
      />
      {open && (
        <Pop className="fb-pop" onClose={() => setOpen(false)} role="dialog" name={label}>
          <AddText
            placeholder={placeholder}
            label={label}
            initial={value}
            ok={(v) => v.length <= 200}
            onAdd={(v) => {
              onChange(v || undefined);
              setOpen(false);
            }}
          />
          {hint && <p className="fb-hint">{hint}</p>}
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
        </Pop>
      )}
    </div>
  );
}

function AddText({
  placeholder,
  label,
  initial,
  ok,
  onAdd,
}: {
  placeholder: string;
  label: string;
  initial?: string;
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
        data-first
        value={text}
        onChange={(e) => setText(e.target.value)}
        placeholder={placeholder}
        aria-label={label}
        spellCheck={false}
      />
      <button type="submit" className="btn sm mv" disabled={!ok(v)}>
        Apply
      </button>
    </form>
  );
}
