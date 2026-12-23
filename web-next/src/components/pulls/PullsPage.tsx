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
// states of their CI as its tabs, a row opening into why it is red. CI only.
// One answer of the server feeds it; the search, the menus, the counts and the order are
// told here. Virtualised; j/k move, Enter opens, e unfolds, f searches.
import { useCallback, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate, useRouterState } from '@tanstack/react-router';
import { useVirtualizer } from '@tanstack/react-virtual';
import { pullsLeft, q } from '../../lib/api/client';
import type { PullList } from '../../lib/api/types';
import { useChosenInView, useClock, useListCursor, useMe, useRereadOnReturn, useShortcuts } from '../../lib/hooks';
import { useLayout, useStyled } from '../../lib/layout';
import { causeLink, pullLink } from '../../lib/links';
import { useLive } from '../../lib/live/useLive';
import { MAX_REPOS } from '../../lib/model/pipelines';
import {
  forgeOf,
  isFiltered,
  isWhole,
  listNames,
  listTroubles,
  matchPulls,
  orderPulls,
  pullItems,
  SORT_META,
  STATE_META,
  stateCounts,
  type PullItem,
} from '../../lib/model/pullList';
import { isOutside, PULL_STATES, type PullSort, type PullsSearch, type PullState } from '../../lib/model/pullsSearch';
import { mark, markPainted } from '../../lib/perf';
import { useChosenScope } from '../../lib/prefs';
import { askedRepos, useKeep } from '../../lib/routeData';
import { repoName } from '../../lib/model/kind';
import { useScope } from '../../lib/scope';
import { reasonOf } from '../../lib/reason';
import { useUrlText } from '../filters/Find';
import { Glyph, Icon } from '../glyphs';
import { useSameTagged } from '../RepoTag';
import { ScreenTitle } from '../Sign';
import { ShowScope } from '../filters/OnlyRepos';
import { PullsFilters, SortMenu } from './PullsFilters';
import { PullsRow } from './PullsRow';
import { PULL_ROW } from '../rowSizes';
import narrow from './PullsPhone.css?url';
import './PullsPage.css';

const route = getRouteApi('/pulls');
const NO_ROWS: PullItem[] = [];

/** A list longer than this is not kept for the next reload: writing it takes longer than it saves. */
const MAX_KEPT = 500;
export function PullsPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const repo = useChosenScope() ?? askedRepos();
  const scopeQ = useQuery({ ...q.pulls({ repo }), refetchInterval: pullsLeft });
  const inScope = scopeQ.data;
  useKeep(
    q.pulls({ repo }).queryKey,
    inScope && inScope.items.length <= MAX_KEPT ? inScope : undefined,
    scopeQ.dataUpdatedAt,
  );
  // a link may name a repository that is not in scope: asked for by itself
  const outside = isOutside(search.repo, repo, inScope);
  const outsideQ = useQuery({
    ...q.pulls({ repo: [search.repo ?? ''] }),
    refetchInterval: pullsLeft,
    enabled: outside,
  });
  // what the events of a stream that slept did not tell is often why the user was away
  useRereadOnReturn(scopeQ);
  useRereadOnReturn(outsideQ, outside);
  const pullsQ = outside ? outsideQ : scopeQ;
  const list = pullsQ.data;
  // the server answers with a repository's own name, the URL may have another
  // (of another case, from before a rename): what was asked for alone is not
  // looked for by name
  const only = outside ? undefined : search.repo;
  const styled = useStyled(narrow);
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
  // of a repository that is not read, or of none that is, how many there are is not known
  const told = hasData && (isWhole(list, only) || (!only && list.items.length > 0));
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('pulls:commit');
    markPainted('pulls:content');
  }, [hasData]);

  const { text, setText, wrote } = useUrlText(search.q);
  const go = useCallback(
    (next: PullsSearch, replace = false) => {
      wrote(next.q);
      void navigate({ to: '/pulls', search: next, replace });
    },
    [navigate, wrote],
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

  const tabs = useChosenInView<HTMLDivElement>(narrow, [search.state, told].join());
  const typed = useDeferredValue(text);
  const sort: PullSort = search.sort ?? 'ci';
  const items = useMemo(() => pullItems(list?.items ?? []), [list]);
  const names = useSameTagged(list?.items ?? []);
  const scopeItems = useMemo(() => pullItems(inScope?.items ?? []), [inScope]);
  const matched = useMemo(() => matchPulls(items, { ...search, repo: only, q: typed }), [items, search, only, typed]);
  const counts = useMemo(() => stateCounts(matched), [matched]);
  const shown = useMemo(() => orderPulls(matched, search.state, sort), [matched, search.state, sort]);
  const named = (outside && (list?.items[0] ?? list?.errors?.[0])?.repo) || search.repo;

  return (
    <div className="pulls">
      <div className="phd">
        <ScreenTitle icon="pr">Pull requests</ScreenTitle>
        {inScope && (
          <p aria-live="polite">
            <Total items={scopeItems} list={inScope} />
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
        items={outside ? [...scopeItems.filter((it) => it.p.repo !== named), ...items] : items}
        search={{ ...search, repo: named }}
        text={text}
        me={me}
        href={href}
        inputRef={input}
        onText={onText}
        onChange={set}
        onEscape={clear}
      />
      <Table
        // other repositories, another tab, filter or order start at the top
        view={[repo, search.state, typed, search.repo, search.author, search.into, sort].join('\n')}
        rows={styled ? shown : NO_ROWS}
        readAt={pullsQ.dataUpdatedAt}
        me={me}
        names={names}
        now={now}
        sort={sort}
        notes={list && <Notes list={list} auto={!repo.length && !outside} />}
        head={
          <div className="tabs">
            <div className="tabs-l ph-side" ref={tabs} role="radiogroup" aria-label="State of CI">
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
        {!list || !styled ? (
          pullsQ.isError && !list ? (
            <None icon="pr" title="The pull requests could not be read" text={reasonOf(pullsQ.error)} alert>
              <button type="button" className="btn sm" onClick={() => void pullsQ.refetch()}>
                Try again
              </button>
            </None>
          ) : (
            <Skeleton />
          )
        ) : !told ? (
          <Unknown list={list} repo={only} />
        ) : items.length || outside ? (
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
            <ShowScope repos={search.repo ? [search.repo] : undefined} onChange={() => set({ repo: undefined })} />
          </None>
        ) : (
          <NoneOpen />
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
  n: number | string | undefined;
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

/** What the list does not hold, and why; auto: no repositories are chosen, the server took the user's. */
function Notes({ list, auto }: { list: PullList; auto: boolean }) {
  const { warming, stale, reviews_stale: old, inactive, down } = listTroubles(list);
  const names = (repos: string[]) => listNames(repos.map(repoName));
  // the answer does not tell which it read: only those with pull requests, or in trouble
  const read = new Set([...list.items, ...(list.errors ?? [])].map((x) => x.repo)).size;
  return (
    <>
      {auto && read >= MAX_REPOS && (
        <div className="note" role="status" data-testid="pulls-most-repos">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>No more than {MAX_REPOS} of your repositories are listed,</b> those with the newest pipelines. Choose
            others in the rail.
          </span>
        </div>
      )}
      {inactive.length > 0 && (
        <div className="note" role="status" data-testid="pulls-inactive">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(inactive)} {inactive.length > 1 ? 'are' : 'is'} not active,
            </b>{' '}
            so {inactive.length > 1 ? 'their' : 'its'} pull requests are not read.
          </span>
        </div>
      )}
      {down.length > 0 && (
        <div className="note" role="status" data-testid="pulls-down">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>
              {names(down)} {down.length > 1 ? 'are' : 'is'} not listed.
            </b>{' '}
            The forge does not answer, and there is no earlier list to show.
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
            {forgeOf(list.items, stale) ?? 'The forge'} has not answered for over 15 minutes: pull requests opened,
            closed or pushed to since then are not seen.
          </span>
        </div>
      )}
      {old.length > 0 && (
        <div className="note" role="status" data-testid="pulls-reviews-stale">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>The reviews of {names(old)} are as last read.</b> {forgeOf(list.items, old) ?? 'The forge'} has not told
            them for over 15 minutes: verdicts, threads and conflicts may be others by now.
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

/** In place of the rows while it is not known whether there are any (of the repository, when one is chosen). */
function Unknown({ list, repo }: { list: PullList; repo: string | undefined }) {
  if (listTroubles(list, repo).warming.length) return <Skeleton />;
  return (
    <None
      icon="pr"
      title="No list to show yet"
      text="Whether pull requests are open is not known until the forge answers."
    />
  );
}

/** Nothing is open in the repositories in scope. */
function NoneOpen() {
  const scope = useScope({ auto: false }).repos;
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
          <i className="o" style={{ height: 28, width: 28 }} />
          <i className="t" style={{ maxWidth: `${w}%` }} />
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
  names,
  now,
  readAt,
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
  names: ReadonlyMap<string, string>;
  now: number;
  readAt: number;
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
  const [open, setOpen] = useState<string | undefined>();
  /** the notes and the head are over the rows, in the same scroller */
  const [margin, setMargin] = useState(0);
  useLayoutEffect(() => setMargin(body.current?.offsetTop ?? 0));
  const px = PULL_ROW[useLayout()];
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    estimateSize: (i) => px.row + (rows[i]?.key === open ? px.details : 0),
    getItemKey: (i) => rows[i]!.key,
    scrollMargin: margin,
    scrollPaddingStart: px.head,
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
  const rowKeys = useMemo(() => rows.map((it) => it.key), [rows]);
  const { at, select, shortcuts } = useListCursor(rowKeys, view, see);
  const toggle = useCallback(
    (key: string) => {
      select(key);
      setOpen((o) => (o === key ? undefined : key));
    },
    [select],
  );
  const openAt = open === undefined ? -1 : rows.findIndex((it) => it.key === open);
  useEffect(() => {
    if (open === undefined || openAt < 0) return;
    // once the details are measured: all of them in view, as far as they fit
    const raf = requestAnimationFrame(() => {
      const el = body.current?.querySelector('.it.open')?.getBoundingClientRect();
      const box = scroller.current?.getBoundingClientRect();
      if (!el || !box || el.bottom <= box.bottom) return;
      scroller.current!.scrollTop += Math.min(el.bottom - box.bottom + 12, el.top - box.top - px.head);
    });
    return () => cancelAnimationFrame(raf);
  }, [open, px]);

  useShortcuts({
    ...shortcuts,
    Enter: () => {
      const it = rows[at];
      if (it) void navigate(pullLink(it.p.repo, it.p.number));
    },
    e: () => {
      const it = rows[at];
      if (it) toggle(it.key);
    },
    c: () => {
      const cause = rows[at] && causeLink(rows[at].p);
      if (cause) void navigate(cause);
    },
    f: onFilter,
    Escape: onEscape,
  });

  return (
    <div className="sc ph-full" ref={scroller} data-testid="pulls-scroll">
      {notes}
      <div className="tbl">
        <div className="thd">
          <div>
            {head}
            {rows.length > 0 && (
              <div className="cols rw" aria-hidden="true">
                <span className="au">
                  Author<span className="opt"> · reviewers</span>
                </span>
                <span />
                <span>Number</span>
                <span>Pull request</span>
                <span>Branch</span>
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
                    names={names}
                    now={now}
                    // only a running one counts down: the others are not drawn again for it
                    readAt={it.line.t === 'running' ? readAt : 0}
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
