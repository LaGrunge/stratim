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
import { useEffect, useRef, useSyncExternalStore } from 'react';
import { getRouteApi } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { moveRow } from '../../lib/focus';
import { useShortcuts } from '../../lib/hooks';
import { readStats } from '../../lib/model/stats';
import { DEFAULT_DAYS } from '../../lib/model/reportQuery';
import type { StatsSearch } from '../../lib/model/statsQuery';
import { useChosenScope } from '../../lib/prefs';
import { useReport } from '../../lib/useReport';
import { OnlyRepos } from '../filters/OnlyRepos';
import { Period } from '../filters/Period';
import { ReportBody } from '../Report';
import { ScreenTitle } from '../Sign';
import { getStatsMap, setStatsMap, useStatsMap } from './mapPref';
import { StatsView } from './StatsView';
import { readMap } from './Where';
import narrow from './StatsPhone.css?url';
import './StatsPage.css';

const route = getRouteApi('/stats');
// beside the numbers, not after them
if (getStatsMap()) void readMap().catch(() => undefined);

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
  const report = useReport('stats', q.stats({ repo: search.repo ?? scope ?? [], days }), readStats);
  const tall = useSyncExternalStore(subscribeTall, () => window.matchMedia(TALL).matches);
  const map = useStatsMap();
  const onSearch = (patch: Partial<StatsSearch>) =>
    // how deep one is in the map goes with what is open, not with the period
    void navigate({ search: (was) => ({ ...was, ...patch }), state: 'open' in patch ? {} : true, replace: true });
  // the row opened is of the repositories before
  const scopeKey = scope?.join();
  const wasScope = useRef(scopeKey);
  useEffect(() => {
    if (wasScope.current === scopeKey) return;
    wasScope.current = scopeKey;
    // and so is how deep one is in the map
    onSearch({ open: undefined });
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
          <kbd>v</kbd>
          <span>list or map</span>
        </div>
      </header>
      <ReportBody report={report} what="The statistics" css={narrow} loading={<Skeleton />} className="st-body">
        {(s) => <StatsView s={s} search={search} onSearch={onSearch} tall={tall} map={map} onMap={setStatsMap} />}
      </ReportBody>
    </div>
  );
}

/** The cards at their places until the answer is in. */
function Skeleton() {
  return (
    <div className="st-cols" data-testid="stats-loading">
      <div>
        <div className="card rp-sk" style={{ height: 338 }}>
          <i style={{ width: 120, height: 44 }} />
          <i style={{ width: '45%' }} />
        </div>
        <div className="card rp-sk" style={{ height: 520, marginTop: 64 }} />
      </div>
      <div className="st-r">
        <div className="card rp-sk" style={{ height: 400 }} />
        <div className="card rp-sk" style={{ height: 420, marginTop: 50 }} />
      </div>
      <span className="vh" role="status">
        Reading the statistics
      </span>
    </div>
  );
}
