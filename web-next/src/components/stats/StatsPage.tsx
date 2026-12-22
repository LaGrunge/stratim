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

// Stats: how much agent time the pipelines took, where it went, and whether
// the waits get better. By whole days up to yesterday, so no event of the
// stream has it read again.
import { useEffect, useLayoutEffect, useMemo, useRef, useSyncExternalStore } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { moveRow } from '../../lib/focus';
import { useShortcuts } from '../../lib/hooks';
import { useLive } from '../../lib/live/useLive';
import { readStats } from '../../lib/model/stats';
import { DEFAULT_DAYS, type StatsSearch } from '../../lib/model/statsQuery';
import { mark, markPainted } from '../../lib/perf';
import { useChosenScope } from '../../lib/prefs';
import { useKeepReport } from '../../lib/routeData';
import { ScreenTitle } from '../Sign';
import { OnlyRepos } from '../filters/OnlyRepos';
import { Period } from './Menus';
import { Stale } from './parts';
import { StatsView } from './StatsView';
import './StatsPage.css';

const route = getRouteApi('/stats');

const TALL = '(min-height: 1001px)';
function subscribeTall(l: () => void) {
  const m = window.matchMedia(TALL);
  m.addEventListener('change', l);
  return () => m.removeEventListener('change', l);
}

export function StatsPage() {
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const scope = useChosenScope();
  const days = search.days ?? DEFAULT_DAYS;
  const options = q.stats({ repo: search.repo ?? scope ?? [], days });
  const { data, dataUpdatedAt, error, isPlaceholderData, isFetching, refetch } = useQuery(options);
  // what stands in for another query's answer is not kept as its own
  useKeepReport(options.queryKey, isPlaceholderData ? undefined : data, dataUpdatedAt);
  const s = useMemo(() => data && readStats(data), [data]);
  const tall = useSyncExternalStore(subscribeTall, () => window.matchMedia(TALL).matches);
  const live = useLive();
  // for the counts of the rail; nothing here follows it
  useEffect(() => live.start(), [live]);

  const hasData = s !== undefined;
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('stats:commit');
    markPainted('stats:content');
  }, [hasData]);

  // the button goes once the answer is in: the focus is on the page meanwhile
  const body = useRef<HTMLDivElement>(null);
  const again = () => {
    body.current?.focus();
    void refetch();
  };
  const onSearch = (patch: Partial<StatsSearch>) =>
    void navigate({ search: (was) => ({ ...was, ...patch }), replace: true });
  // the row opened is of the repositories before
  const scopeKey = scope?.join();
  const wasScope = useRef(scopeKey);
  useEffect(() => {
    if (wasScope.current === scopeKey) return;
    wasScope.current = scopeKey;
    if (search.open !== undefined) onSearch({ open: undefined });
  });
  useShortcuts({
    j: () => moveRow(1),
    k: () => moveRow(-1),
    ArrowDown: () => moveRow(1),
    ArrowUp: () => moveRow(-1),
  });

  return (
    <div className="stats">
      <header className="phd st-hd">
        <ScreenTitle icon="stats">Stats</ScreenTitle>
        <Period days={days} onChange={(d) => onSearch({ days: d })} />
        <OnlyRepos repos={search.repo} onChange={(repo) => onSearch({ repo, open: undefined })} />
        <div className="keys" aria-hidden="true">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
        </div>
      </header>
      <div
        className={'st-body' + (isPlaceholderData ? ' was' : '')}
        aria-busy={isPlaceholderData || (!s && !error)}
        ref={body}
        tabIndex={-1}
      >
        {s ? (
          <>
            {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={again} />}
            <StatsView s={s} search={search} onSearch={onSearch} tall={tall} />
          </>
        ) : error ? (
          <div className="card st-e" role="alert" data-testid="stats-error">
            <h2>The statistics could not be read</h2>
            <p>{error.message}</p>
            <button type="button" className="btn sm mv" disabled={isFetching} onClick={again}>
              Try again
            </button>
          </div>
        ) : (
          <Skeleton />
        )}
      </div>
    </div>
  );
}

/** The cards at their places until the answer is in. */
function Skeleton() {
  return (
    <div className="st-cols" data-testid="stats-loading">
      <div>
        <div className="card st-sk" style={{ height: 338 }}>
          <i style={{ width: 120, height: 44 }} />
          <i style={{ width: '45%' }} />
        </div>
        <div className="card st-sk" style={{ height: 520, marginTop: 64 }} />
      </div>
      <div className="st-r">
        <div className="card st-sk" style={{ height: 400 }} />
        <div className="card st-sk" style={{ height: 420, marginTop: 50 }} />
      </div>
      <span className="vh" role="status">
        Reading the statistics
      </span>
    </div>
  );
}
