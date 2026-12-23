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

// The statistics as drawn: the answer with its days and where the time goes
// on the left, whether the waits get better and the dearest pull requests on
// the right. What is chosen comes from the URL (StatsPage).
import { useLayoutEffect, useRef } from 'react';
import { Link } from '@tanstack/react-router';
import { ShowScope } from '../filters/OnlyRepos';
import { Icon } from '../glyphs';
import { focusRow } from '../../lib/focus';
import { dayName } from '../../lib/format';
import { gapWords, type Stats } from '../../lib/model/stats';
import type { StatsSearch } from '../../lib/model/statsQuery';
import { daysSaid, WEEK } from '../../lib/model/weeks';
import { Answer } from './Answer';
import { Expensive } from './Expensive';
import { Waits } from './Waits';
import { rowsOf, Where } from './Where';
import '../Report.css';
import './StatsPage.css';

export interface StatsViewProps {
  s: Stats;
  search: StatsSearch;
  onSearch: (patch: Partial<StatsSearch>) => void;
  /** a tall window: more rows at once */
  tall?: boolean;
  /** where the time goes as a map */
  map?: boolean;
  onMap?: (map: boolean) => void;
}

export function StatsView({ s, search, onSearch, tall = false, map = false, onMap = () => {} }: StatsViewProps) {
  const { by = 'workflow', open } = search;
  const superseded = search.mode === 'superseded';
  // everything is shown again: the focus goes to the row that was open, once it is drawn
  const back = useRef<{ key?: string }>(undefined);
  useLayoutEffect(() => {
    if (!back.current || open !== undefined || superseded) return;
    focusRow(back.current.key);
    back.current = undefined;
  }, [open, superseded]);
  const ran = s.total.pipelines.some((n) => n > 0);
  if (s.counting && s.counted >= s.dates.length) return <Counting from={s.historyFrom} repo={search.repo} />;
  const words = gapWords(s);
  const gap = words && (
    <p className="rp-gap" role="status" data-testid="stats-gap">
      <Icon name="clock" size={15} />
      {words}
    </p>
  );
  if (!ran)
    return (
      <>
        {gap}
        <Empty s={s} repo={search.repo} onRepo={(repo) => onSearch({ repo, open: undefined })} />
      </>
    );
  const row = open === undefined ? undefined : rowsOf(s, by, superseded).find((r) => r.key === open);
  return (
    <>
      {gap}
      <div className="st-cols">
        <div>
          <Answer
            s={s}
            row={row}
            superseded={superseded}
            onClear={() => {
              back.current = { key: row?.key };
              onSearch({ open: undefined, mode: undefined });
            }}
          />
          <Where
            s={s}
            by={by}
            superseded={superseded}
            map={map}
            onMap={onMap}
            open={row?.key}
            limit={tall ? 9 : 8}
            onCut={(v) => onSearch({ by: v === 'workflow' ? undefined : v, open: undefined })}
            onMode={(v) => onSearch({ mode: v ? 'superseded' : undefined })}
            onOpen={(key) => onSearch({ open: key })}
          />
        </div>
        <div className="st-r">
          <Waits s={s} />
          <Expensive s={s} limit={tall ? 7 : 5} superseded={superseded} />
        </div>
      </div>
    </>
  );
}

const PipelinesLink = ({ repo }: { repo: string[] | undefined }) => (
  <Link to="/pipelines" search={{ repo }} className="btn sm mv">
    <Icon name="pipes" size={14} />
    Open Pipelines
  </Link>
);

function Counting({ from, repo }: { from?: string; repo: string[] | undefined }) {
  return (
    <div className="card rp-e" role="status" data-testid="stats-counting">
      <h2>The last weeks are being counted</h2>
      <p>
        {from && `Stats go back to ${dayName(from)}. `}The pipelines from before today are counted now, the newest
        first. The first full day appears here by itself; a week is compared once the one before it is counted in full.
      </p>
      <PipelinesLink repo={repo} />
    </div>
  );
}

function Empty({
  s,
  repo,
  onRepo,
}: {
  s: Stats;
  repo: string[] | undefined;
  onRepo: (repo: string[] | undefined) => void;
}) {
  const n = s.dates.length;
  return (
    <div className="card rp-e" data-testid="stats-empty">
      <h2>No pipeline has ended in {daysSaid(s)}</h2>
      <p>
        Stats count a pipeline once all of it has ended, on the day it was created; today is not in them yet. The first
        one shows its agent time here; after 14 days a week can be compared with the one before.
      </p>
      <PipelinesLink repo={repo} /> <ShowScope repos={repo} onChange={onRepo} />
      <div className="st-ax" aria-hidden="true">
        {Array.from({ length: n / WEEK }, (_, i) => i * WEEK).map((first) => (
          <span key={first}>
            {dayName(s.dates[first]!)}
            {n <= 28 && ` – ${dayName(s.dates[first + WEEK - 1]!)}`}
          </span>
        ))}
      </div>
    </div>
  );
}
