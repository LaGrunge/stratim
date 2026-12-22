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

// Pull requests v0: the open pull requests of everybody in one table, the
// states of their CI as its tabs, a row opening into why it is red. CI only:
// reviews and whose move it is arrive with the PR sync (U5). One answer of
// the server feeds it; the search, the menus, the counts and the order are
// told here. Virtualised; j/k move, Enter opens, e unfolds, f searches.
import { useCallback, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate, useRouterState } from '@tanstack/react-router';
import { useVirtualizer } from '@tanstack/react-virtual';
import { q } from '../../lib/api/client';
import type { PullList } from '../../lib/api/types';
import { useClock, useMe, useShortcuts } from '../../lib/hooks';
import { useLive } from '../../lib/live/useLive';
import {
  forgeName,
  isFiltered,
  isWhole,
  listNames,
  listTroubles,
  matchPulls,
  orderPulls,
  PULL_STATES,
  pullItems,
  repoName,
  SORT_META,
  STATE_META,
  stateCounts,
  type PullItem,
  type PullSort,
  type PullsSearch,
  type PullState,
} from '../../lib/model/pullList';
import { mark, markPainted } from '../../lib/perf';
import { useChosenScope } from '../../lib/prefs';
import { askedRepos, useKeep } from '../../lib/routeData';
import { useScope } from '../../lib/scope';
import { Glyph, Icon } from '../glyphs';
import { causeLink, pullLink } from './links';
import { PullsFilters, SortMenu } from './PullsFilters';
import { PullsRow } from './PullsRow';
import './PullsPage.css';

const route = getRouteApi('/pulls');

/** A list longer than this is not kept for the next reload: writing it takes longer than it saves. */
const MAX_KEPT = 500;
/** A row, and about what its details add. */
const ROW_PX = 61;
const DETAILS_PX = 290;
/** The tabs and the names of the columns, which stay over the rows. */
const HEAD_PX = 82;

export function PullsPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const repo = useChosenScope() ?? askedRepos();
  const pullsQ = useQuery(q.pulls({ repo }));
  const list = pullsQ.data;
  useKeep(q.pulls({ repo }).queryKey, list && list.items.length <= MAX_KEPT ? list : undefined, pullsQ.dataUpdatedAt);
  const live = useLive();
  const me = useMe();
  const now = useClock(30_000);
  const href = useRouterState({ select: (s) => s.location.pathname + s.location.searchStr });
  const input = useRef<HTMLInputElement>(null);

  const eventId = list?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);
  const hasData = list !== undefined;
  // empty while a repository is not read: how many there are is not known
  const told = hasData && (list.items.length > 0 || isWhole(list));
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('pulls:commit');
    markPainted('pulls:content');
  }, [hasData]);

  // what is typed shows at once; the URL follows it, and leads when it
  // changes by itself (back, a link)
  const [text, setText] = useState(search.q ?? '');
  const written = useRef(search.q ?? '');
  useEffect(() => {
    if ((search.q ?? '') === written.current) return;
    written.current = search.q ?? '';
    setText(written.current);
  }, [search.q]);
  const go = useCallback(
    (next: PullsSearch, replace = false) => {
      written.current = next.q ?? '';
      void navigate({ to: '/pulls', search: next, replace });
    },
    [navigate],
  );
  const onText = (t: string) => {
    setText(t);
    go({ ...search, q: t.trim() || undefined }, true);
  };
  const set = (patch: Partial<PullsSearch>) => go({ ...search, q: text.trim() || undefined, ...patch });
  const clear = () => {
    setText('');
    if (isFiltered({ ...search, q: text.trim() })) go({ sort: search.sort });
  };

  const typed = useDeferredValue(text);
  const sort: PullSort = search.sort ?? 'ci';
  const items = useMemo(() => pullItems(list?.items ?? []), [list]);
  const matched = useMemo(() => matchPulls(items, { ...search, q: typed }), [items, search, typed]);
  const counts = useMemo(() => stateCounts(matched), [matched]);
  const shown = useMemo(() => orderPulls(matched, search.state, sort), [matched, search.state, sort]);

  return (
    <div className="pulls">
      <div className="phd">
        <h1>Pull requests</h1>
        {list && (
          <p aria-live="polite">
            <Total items={items} list={list} />
          </p>
        )}
        <div className="keys" aria-hidden="true">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
          <kbd>e</kbd>
          <span>details</span>
          <kbd>f</kbd>
          <span>filter</span>
        </div>
      </div>
      <PullsFilters
        items={items}
        search={search}
        text={text}
        me={me}
        href={href}
        inputRef={input}
        onText={onText}
        onChange={set}
        onEscape={clear}
      />
      <Table
        // another tab, filter or order starts at its top
        view={[search.state, typed, search.repo, search.author, search.into, sort].join('\n')}
        rows={shown}
        me={me}
        now={now}
        sort={sort}
        notes={list && <Notes list={list} />}
        head={
          <div className="tabs">
            <div className="tabs-l" role="radiogroup" aria-label="State of CI">
              <Tab
                label="All"
                n={told ? counts.all : undefined}
                on={!search.state}
                onPick={() => set({ state: undefined })}
              />
              {PULL_STATES.map((s) => (
                <Tab
                  key={s}
                  state={s}
                  label={STATE_META[s].label}
                  n={told ? counts[s] : undefined}
                  on={search.state === s}
                  onPick={() => set({ state: s })}
                />
              ))}
            </div>
            <SortMenu sort={sort} onSort={(s) => set({ sort: s === 'ci' ? undefined : s })} />
          </div>
        }
        onFilter={() => input.current?.select()}
        onEscape={clear}
      >
        {!list ? (
          pullsQ.isError ? (
            <None icon="pr" title="The pull requests could not be read" text={pullsQ.error.message} alert>
              <button type="button" className="btn sm" onClick={() => void pullsQ.refetch()}>
                Try again
              </button>
            </None>
          ) : (
            <Skeleton />
          )
        ) : items.length ? (
          <None
            icon="search"
            title="No open pull request matches"
            text={
              (search.state && matched.length
                ? `${matched.length} outside the ${STATE_META[search.state].label} tab ${matched.length > 1 ? 'do' : 'does'}. `
                : '') + 'Closed and merged ones are not in this list.'
            }
          >
            <button type="button" className="btn sm" onClick={clear}>
              Clear filters <kbd>esc</kbd>
            </button>
          </None>
        ) : (
          <NoneOpen list={list} />
        )}
      </Table>
    </div>
  );
}

/** 23 open from 6 people in 2 repositories */
function Total({ items, list }: { items: readonly PullItem[]; list: PullList }) {
  if (!items.length) return isWhole(list) ? <>none open</> : null;
  const people = new Set(items.map((it) => it.author).filter(Boolean)).size;
  const repos = new Set(items.map((it) => it.p.repo));
  return (
    <>
      <b>{items.length} open</b>
      {people > 0 && ` from ${people} ${people === 1 ? 'person' : 'people'}`} in{' '}
      {repos.size === 1 ? repoName(items[0]!.p.repo) : `${repos.size} repositories`}
    </>
  );
}

function Tab({
  state,
  label,
  n,
  on,
  onPick,
}: {
  state?: PullState;
  label: string;
  n: number | undefined;
  on: boolean;
  onPick: () => void;
}) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={on}
      className={'tb' + (on ? ' on' : '') + (n === 0 ? ' zero' : '')}
      onClick={onPick}
      data-tab={state ?? 'all'}
    >
      {state && <Glyph kind={STATE_META[state].kind} />}
      {label}
      {n !== undefined && <span className="c">{n}</span>}
    </button>
  );
}

/** The repositories whose list is not whole, and why. */
function Notes({ list }: { list: PullList }) {
  const { warming, stale, down } = listTroubles(list);
  const forge = forgeName(list.items[0]?.url) ?? 'The forge';
  const names = (repos: string[]) => listNames(repos.map(repoName));
  return (
    <>
      {down.length > 0 && (
        <div className="note" role="status" data-testid="pulls-down">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(down)} {down.length > 1 ? 'are' : 'is'} not listed.
            </b>{' '}
            {forge} does not answer, and there is no earlier list to show.
          </span>
          <Link className="lnk" to="/pipelines" search={{ repo: [...down].sort(), event: ['pull_request'] }}>
            {down.length > 1 ? 'Their' : 'Its'} pull request runs
          </Link>
        </div>
      )}
      {stale.length > 0 && (
        <div className="note" role="status" data-testid="pulls-stale">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(stale)} {stale.length > 1 ? 'are' : 'is'} as last read.
            </b>{' '}
            {forge} has not answered for over 10 minutes: pull requests opened, closed or pushed to since then are not
            seen.
          </span>
        </div>
      )}
      {warming.length > 0 && (
        <div className="note" role="status" data-testid="pulls-warming">
          <Glyph kind="pend" size={14} />
          <span>Reading the pull requests of {names(warming)}…</span>
        </div>
      )}
    </>
  );
}

/** Nothing to list: nothing is open, or it is not known yet. */
function NoneOpen({ list }: { list: PullList }) {
  const { warming, down } = listTroubles(list);
  const scope = useScope({ auto: false }).repos;
  if (warming.length) return <Skeleton />;
  if (down.length)
    return (
      <None
        icon="pr"
        title="No list to show yet"
        text="Whether pull requests are open is not known until the forge answers."
      />
    );
  const where =
    scope.length === 0
      ? 'your repositories'
      : scope.length > 3
        ? `${scope.length} repositories`
        : listNames(scope.map(repoName));
  return (
    <None
      icon="pr"
      title="No open pull requests"
      text={`Nothing is open in ${where}. A new one appears here as its first run starts.`}
    >
      <Link to="/pipelines" className="btn sm">
        Open pipelines
      </Link>
    </None>
  );
}

function None({
  icon,
  title,
  text,
  alert,
  children,
}: {
  icon: 'pr' | 'search';
  title: string;
  text: string;
  alert?: boolean;
  children?: React.ReactNode;
}) {
  return (
    <div className="none" role={alert ? 'alert' : undefined} data-testid="pulls-none">
      <Icon name={icon} size={22} />
      <b>{title}</b>
      <p>{text}</p>
      {children && <div className="acts">{children}</div>}
    </div>
  );
}

function Skeleton() {
  return (
    <div className="sk" aria-hidden="true" data-testid="pulls-loading">
      {[62, 48, 70, 55, 40, 66].map((w, i) => (
        <div key={i} className="rw">
          <i style={{ maxWidth: `${w}%` }} />
        </div>
      ))}
    </div>
  );
}

/** The table: its head stays, its rows are drawn as they come into view; children in their place when there are none. */
function Table({
  view,
  rows,
  me,
  now,
  sort,
  notes,
  head,
  children,
  onFilter,
  onEscape,
}: {
  view: string;
  rows: readonly PullItem[];
  me: string | undefined;
  now: number;
  sort: PullSort;
  notes: React.ReactNode;
  head: React.ReactNode;
  children: React.ReactNode;
  onFilter: () => void;
  onEscape: () => void;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const [cursor, setCursor] = useState<string | undefined>();
  const [open, setOpen] = useState<string | undefined>();
  const at = cursor === undefined ? -1 : rows.findIndex((it) => it.key === cursor);
  /** the notes and the head are over the rows, in the same scroller */
  const [margin, setMargin] = useState(0);
  useLayoutEffect(() => setMargin(body.current?.offsetTop ?? 0));
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    estimateSize: (i) => ROW_PX + (rows[i]?.key === open ? DETAILS_PX : 0),
    getItemKey: (i) => rows[i]!.key,
    scrollMargin: margin,
    scrollPaddingStart: HEAD_PX,
    scrollPaddingEnd: 12,
    overscan: 8,
  });

  useEffect(() => {
    scroller.current?.scrollTo({ top: 0 });
  }, [view]);

  const see = (i: number) => {
    if (i === 0) v.scrollToOffset(0);
    else v.scrollToIndex(i, { align: 'auto' });
  };
  const move = (d: number) => {
    if (!rows.length) return;
    const i = at < 0 ? (d > 0 ? 0 : rows.length - 1) : Math.min(rows.length - 1, Math.max(0, at + d));
    setCursor(rows[i]!.key);
    // the button of a row left behind does not take the next Enter
    if (body.current?.contains(document.activeElement)) (document.activeElement as HTMLElement).blur();
    see(i);
  };
  const toggle = useCallback((key: string) => {
    setCursor(key);
    setOpen((o) => (o === key ? undefined : key));
  }, []);
  const openAt = open === undefined ? -1 : rows.findIndex((it) => it.key === open);
  useEffect(() => {
    if (open === undefined || openAt < 0) return;
    // once the details are measured: all of them in view, as far as they fit
    const raf = requestAnimationFrame(() => {
      const el = body.current?.querySelector('.it.open')?.getBoundingClientRect();
      const box = scroller.current?.getBoundingClientRect();
      if (!el || !box || el.bottom <= box.bottom) return;
      scroller.current!.scrollTop += Math.min(el.bottom - box.bottom + 12, el.top - box.top - HEAD_PX);
    });
    return () => cancelAnimationFrame(raf);
  }, [open]);

  useShortcuts({
    j: () => move(1),
    k: () => move(-1),
    ArrowDown: () => move(1),
    ArrowUp: () => move(-1),
    Enter: () => {
      const it = rows[at];
      if (it) void navigate(pullLink(it.p.repo, it.p.number));
    },
    e: () => {
      const it = rows[at];
      if (it) toggle(it.key);
    },
    c: () => {
      const cause = rows[at] && causeLink(rows[at]);
      if (cause) void navigate(cause);
    },
    f: onFilter,
    Escape: onEscape,
  });

  return (
    <div className="sc" ref={scroller} data-testid="pulls-scroll">
      {notes}
      <div className="tbl">
        <div className="thd">
          <div>
            {head}
            {rows.length > 0 && (
              <div className="cols rw" aria-hidden="true">
                <span />
                <span>Number</span>
                <span>Pull request</span>
                <span>Branch</span>
                <span className="au">Author</span>
                <span>Checks</span>
                <span className="r">{SORT_META[sort].column}</span>
                <span />
              </div>
            )}
          </div>
        </div>
        {rows.length === 0 ? (
          children
        ) : (
          <div
            className="rows"
            role="list"
            aria-label="Open pull requests"
            ref={body}
            style={{ height: v.getTotalSize() }}
          >
            {v.getVirtualItems().map((vi) => {
              const it = rows[vi.index]!;
              return (
                <div
                  key={vi.key}
                  data-index={vi.index}
                  ref={v.measureElement}
                  role="listitem"
                  aria-setsize={rows.length}
                  aria-posinset={vi.index + 1}
                  className={'vr' + (vi.index === 0 ? ' first' : '') + (vi.index === rows.length - 1 ? ' last' : '')}
                  style={{ transform: `translateY(${vi.start - margin}px)` }}
                >
                  <PullsRow
                    it={it}
                    me={me}
                    now={now}
                    sort={sort}
                    selected={vi.index === at}
                    open={it.key === open}
                    onToggle={toggle}
                  />
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
