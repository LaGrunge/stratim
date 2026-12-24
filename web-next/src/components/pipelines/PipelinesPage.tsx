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

// The pipelines list (mockup H): live counts, the filters (all in the URL),
// then what the user is to approve, Running and Queued and a card a day, newest first,
// loading older pages as it scrolls. Virtualised; j/k move, Enter opens, f filters.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { getRouteApi, useNavigate, useRouterState } from '@tanstack/react-router';
import { useVirtualizer } from '@tanstack/react-virtual';
import { q } from '../../lib/api/client';
import type { PipelinesQuery } from '../../lib/api/types';
import { useClock, useMe, typing } from '../../lib/hooks';
import { useLayout, useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import {
  listCounts,
  listRows,
  moveSelection,
  noneText,
  scopeFilter,
  toApprove,
  uniqueItems,
  type ListRow,
} from '../../lib/model/pipelineList';
import { listQuery, repoParams, type ListSearch } from '../../lib/model/pipelines';
import { mark, markPainted } from '../../lib/perf';
import { useChosenScope } from '../../lib/prefs';
import { askedRepos } from '../../lib/routeData';
import { defaultBranches, useScope } from '../../lib/scope';
import { unfoldTo, useUnfolded } from '../../lib/unfold';
import { useSameTagged } from '../RepoTag';
import { RunButton } from '../RunButton';
import { ScreenTitle } from '../Sign';
import { HELD_UNREAD } from '../../lib/model/words';
import { Unread } from '../Unread';
import { pipelineRow } from '../rowSizes';
import { ShowScope } from '../filters/OnlyRepos';
import { FilterBar } from './FilterBar';
import { PipelineRow } from './PipelineRow';
import narrow from './PipelinesPhone.css?url';
import './PipelinesPage.css';

const route = getRouteApi('/pipelines');
const NO_QUERY: Omit<PipelinesQuery, 'cursor'> = { repo: [] };

/** Rows from the end at which the next page is asked for. */
const LOAD_AHEAD = 8;

export function PipelinesPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const scopeState = useScope({ auto: search.repo === undefined, list: search.scope === 'default' });
  const scope = scopeState.repos;
  const defaults = useMemo(() => defaultBranches(scopeState.mine), [scopeState.mine]);
  const me = useMe(search.scope === 'mine');
  const live = useLive();
  const query = listQuery(search, scope, me);
  const list = useInfiniteQuery({ ...q.pipelines(query ?? NO_QUERY), enabled: query !== undefined });
  // as Actions and the rail read them, so that all tell one number
  const chosen = useChosenScope() ?? askedRepos();
  const approvals = useQuery({ ...q.approvals(search.repo ?? chosen), enabled: query !== undefined });
  const who = useQuery({ ...q.whoami(), enabled: false });
  // what the list waits for is read before it: the login, the user's repositories
  const unread: { error: Error | null; retry: () => void } =
    query !== undefined
      ? { error: list.error, retry: () => void list.refetch() }
      : search.scope === 'mine' && who.error
        ? { error: who.error, retry: () => void who.refetch() }
        : scopeState;
  const waits =
    query === undefined &&
    ((search.repo === undefined && scopeState.auto && !scopeState.mine) || (search.scope === 'mine' && !who.data));
  const now = useClock(30_000);
  const href = useRouterState({ select: (s) => s.location.pathname + s.location.searchStr });
  const filterRef = useRef<HTMLButtonElement>(null);
  const phone = useLayout() === 'phone';
  const styled = useStyled(narrow);

  const firstEvent = list.data?.pages[0]?.event_id;
  useEffect(() => {
    if (firstEvent !== undefined) live.start(firstEvent);
  }, [live, firstEvent]);

  const all = useMemo(() => uniqueItems(list.data?.pages ?? []), [list.data]);
  const keep = useMemo(() => scopeFilter(search, now, defaults), [search, now, defaults]);
  const items = useMemo(() => (keep ? all.filter(keep) : all), [all, keep]);
  const mine = useMemo(
    () => toApprove(approvals.data, listQuery(search, scope, me), keep, all),
    [approvals.data, search, scope, me, keep, all],
  );
  const [unfolded, unfold] = useUnfolded('pipelines');
  const loading = list.isFetchingNextPage || list.isLoading;
  const rows = useMemo(
    () => listRows(items, now, { hasMore: !!list.hasNextPage, loading, unfolded }, mine),
    [items, now, list.hasNextPage, loading, unfolded, mine],
  );
  const names = useSameTagged(useMemo(() => [...mine.items, ...all], [mine, all]));
  const counts = useMemo(() => listCounts(all, now, me), [all, now, me]);

  const hasData = list.data !== undefined;
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('list:commit');
    markPainted('list:content');
  }, [hasData]);

  const setSearch = useCallback((next: ListSearch) => void navigate({ to: '/pipelines', search: next }), [navigate]);

  return (
    <div className="pls">
      <div className="phd pls-hd">
        <ScreenTitle icon="pipes">Pipelines</ScreenTitle>
        {hasData && (
          <p aria-live="polite">
            <span className="run">{counts.running} running</span> · {mine.total > 0 && `${mine.total} to approve · `}
            {counts.queued} queued · <b>{counts.finishedToday}</b> finished today
            {counts.redToday ? `, ${counts.redToday} red` : ''}
          </p>
        )}
        <div className="keys" aria-hidden="true">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
          <kbd>f</kbd>
          <span>filter</span>
        </div>
        <RunButton repos={search.repo ?? scope} />
      </div>
      <FilterBar css={narrow} search={search} counts={counts} href={href} firstRef={filterRef} onChange={setSearch} />
      {unread.error ? (
        <Unread title="The pipelines could not be read." error={unread.error} onRetry={unread.retry}>
          <ShowScope repos={search.repo} onChange={(repo) => setSearch({ ...search, repo })} />
        </Unread>
      ) : query === undefined && !waits && search.scope !== 'mine' ? (
        <div className="pls-empty">
          <b>No repositories in scope.</b> {scopeState.auto ? 'You have no active repositories yet. ' : ''}Add one with
          the repository switcher {phone ? 'under More' : 'at the bottom of the rail'}.
        </div>
      ) : (
        <>
          {approvals.error && !approvals.data && (
            <Unread title={HELD_UNREAD} error={approvals.error} onRetry={() => void approvals.refetch()} />
          )}
          <ListBody
            rows={rows}
            // what comes first is not put in above the rows later
            loading={waits || list.isLoading || approvals.isLoading || !styled}
            view={JSON.stringify([search, query])}
            accentRepo={(search.repo ?? scope)[0]}
            names={names}
            more={() => {
              if (list.hasNextPage && !list.isFetchingNextPage) void list.fetchNextPage();
            }}
            onUnfold={unfold}
            onFilter={() => filterRef.current?.focus()}
            none={
              <>
                {noneText(search)}
                <ShowScope repos={search.repo} onChange={(repo) => setSearch({ ...search, repo })} />
              </>
            }
          />
        </>
      )}
    </div>
  );
}

function Skeleton() {
  return (
    <div className="card sk" aria-hidden="true">
      {[62, 48, 70, 55, 40, 66, 52, 60].map((w, i) => (
        <div key={i} className="prow">
          <i style={{ width: 44 }} />
          <i className="o" style={{ width: 16, height: 16 }} />
          <i />
          <i style={{ width: `${w}%` }} />
          <i />
          <i />
        </div>
      ))}
    </div>
  );
}

const estimate = (r: ListRow | undefined, { row, more }: { row: number; more: number }) =>
  !r
    ? 60
    : r.t === 'head'
      ? r.first
        ? 56
        : 36
      : r.t === 'tail' || r.t === 'fold'
        ? 64
        : row + (r.p.failed_steps?.length || r.p.error ? more : 0);

/** Stays while other repositories are read: its keys work, and the selection is kept. */
function ListBody({
  rows,
  loading,
  view,
  accentRepo,
  names,
  more,
  onUnfold,
  onFilter,
  none,
}: {
  rows: ListRow[];
  loading: boolean;
  /** which list it is: another one begins at its top, more of the same or live rows leave it where it is */
  view: string;
  accentRepo: string | undefined;
  names: ReadonlyMap<string, string>;
  more: () => void;
  onUnfold: () => void;
  onFilter: () => void;
  /** in place of the rows when there are none */
  none: ReactNode;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const [sel, setSel] = useState<number | undefined>();
  const size = pipelineRow(useLayout());
  const v = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    estimateSize: (i) => estimate(rows[i], size),
    getItemKey: (i) => rows[i]!.key,
    overscan: 8,
  });
  // one read before is there at once, with no skeleton between
  useLayoutEffect(() => {
    scroller.current?.scrollTo({ top: 0 });
  }, [view]);
  const vitems = v.getVirtualItems();
  const lastIndex = vitems.length ? vitems[vitems.length - 1]!.index : 0;

  useEffect(() => {
    if (lastIndex >= rows.length - LOAD_AHEAD) more();
  }, [lastIndex, rows.length, more]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || typing(e) || e.defaultPrevented) return;
      if (document.querySelector('[aria-modal="true"]')) return;
      if (e.key === 'j' || e.key === 'k') {
        e.preventDefault();
        if (loading) return;
        // else Enter opened the row with the focus, not the one selected
        const focused = document.activeElement;
        if (focused instanceof HTMLElement && focused.matches('a, button')) focused.blur();
        const next = moveSelection(rows, sel, e.key === 'j' ? 1 : -1);
        setSel(next);
        const i = rows.findIndex((r) => r.t === 'pipe' && r.p.id === next);
        if (i >= 0) v.scrollToIndex(i, { align: 'auto' });
      } else if (e.key === 'Enter') {
        if ((e.target as HTMLElement).closest('button, a')) return;
        const r = rows.find((x) => x.t === 'pipe' && x.p.id === sel);
        if (r?.t !== 'pipe') return;
        e.preventDefault();
        mark('nav:start');
        void navigate({
          to: '/r/$owner/$repo/p/$number',
          params: { ...repoParams(r.p.repo), number: String(r.p.number) },
        });
      } else if (e.key === 'f') {
        e.preventDefault();
        onFilter();
      } else if (e.key === 'Escape') {
        setSel(undefined);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [rows, loading, sel, v, navigate, onFilter]);

  return (
    <div className="pls-body ph-full" ref={scroller} data-testid="list-scroll">
      {loading ? (
        <Skeleton />
      ) : (
        <div className="pls-inner" style={{ height: v.getTotalSize() }}>
          {vitems.map((it) => {
            const r = rows[it.index]!;
            const prev = rows[it.index - 1];
            const next = rows[it.index + 1];
            const cardStart = r.t === 'head' && r.first;
            const cardEnd =
              (r.t === 'pipe' || r.t === 'fold') && r.last && next?.t !== 'pipe' && (next?.t !== 'head' || next.first);
            return (
              <div
                key={it.key}
                data-index={it.index}
                ref={v.measureElement}
                className={'vr' + (cardStart && it.index > 0 ? ' gap' : '')}
                style={{ transform: `translateY(${it.start}px)` }}
              >
                <div
                  className={
                    'cs-seg' + (cardStart ? ' cs' : '') + (cardEnd ? ' ce' : '') + (r.t === 'tail' ? ' tl' : '')
                  }
                >
                  {r.t === 'head' ? (
                    <div className={'grp' + (r.first ? ' first' : '')}>
                      <b>{r.label}</b>
                      {r.count !== undefined && <span>{r.count}</span>}
                      {r.sub && <span>{r.sub}</span>}
                      {r.note && <span className="r">{r.note}</span>}
                    </div>
                  ) : r.t === 'pipe' ? (
                    <PipelineRow
                      p={r.p}
                      section={r.section}
                      selected={r.p.id === sel}
                      afterSelected={prev?.t === 'pipe' && prev.p.id === sel}
                      accentRepo={accentRepo}
                      names={names}
                      inLine={r.inLine}
                    />
                  ) : r.t === 'fold' ? (
                    <div className="tail">
                      <button
                        className="btn sm"
                        onClick={() =>
                          unfoldTo(onUnfold, () => scroller.current?.querySelector(`[data-index="${it.index}"]`))
                        }
                      >
                        Show {r.more} more
                      </button>
                    </div>
                  ) : (
                    <div className="tail">
                      {r.state === 'loading'
                        ? 'Loading…'
                        : r.state === 'more'
                          ? 'Older pipelines load as you scroll'
                          : r.state === 'end'
                            ? 'That is all of them'
                            : none}
                    </div>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
