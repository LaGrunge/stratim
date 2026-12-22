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

// Flakes: the steps that failed and passed on the same code, how often, since
// when and why. By whole UTC days up to today; one answer of the server feeds
// the page, a step opened reads its own.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { moveRow } from '../../lib/focus';
import { useClock, useShortcuts } from '../../lib/hooks';
import { useLive } from '../../lib/live/useLive';
import { readFlakes } from '../../lib/model/flakes';
import type { FlakesSearch } from '../../lib/model/flakesQuery';
import { MAX_TEXT } from '../../lib/model/pipelines';
import { DEFAULT_DAYS } from '../../lib/model/statsQuery';
import { mark, markPainted } from '../../lib/perf';
import { useChosenScope } from '../../lib/prefs';
import { useKeepReport } from '../../lib/routeData';
import { Pick } from '../filters/Pick';
import { Period, Repos } from '../filters/ReportMenus';
import { Icon } from '../glyphs';
import { ReadError, Stale } from '../Report';
import { FlakesView } from './FlakesView';
import { How } from './How';

const route = getRouteApi('/flakes');

export function FlakesPage() {
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const scope = useChosenScope();
  const { days = DEFAULT_DAYS, workflow, manual } = search;
  const options = q.flakes({ repo: search.repo ?? scope ?? [], days, workflow, manual });
  const { data, dataUpdatedAt, error, isPlaceholderData, isFetching, refetch } = useQuery(options);
  // what stands in for another query's answer is not kept as its own
  useKeepReport(options.queryKey, isPlaceholderData ? undefined : data, dataUpdatedAt);
  const f = useMemo(() => data && readFlakes(data), [data]);
  const now = useClock(30_000);
  const live = useLive();
  // for the counts of the rail; the flakes are read again by the minute
  useEffect(() => live.start(), [live]);

  const hasData = f !== undefined;
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('flakes:commit');
    markPainted('flakes:content');
  }, [hasData]);

  // the button goes once the answer is in: the focus is on the page meanwhile
  const body = useRef<HTMLDivElement>(null);
  const again = () => {
    body.current?.focus();
    void refetch();
  };
  const onSearch = (patch: Partial<FlakesSearch>) =>
    void navigate({ search: (was) => ({ ...was, ...patch }), replace: true });
  const input = useRef<HTMLInputElement>(null);
  useShortcuts({
    j: () => moveRow(1),
    k: () => moveRow(-1),
    ArrowDown: () => moveRow(1),
    ArrowUp: () => moveRow(-1),
    m: () => onSearch({ view: search.view ? undefined : 'map' }),
    f: () => input.current?.focus(),
    Escape: () => search.step !== undefined && onSearch({ step: undefined, tab: undefined, day: undefined }),
  });

  return (
    <div className="fk">
      <header className="phd">
        <h1>Flakes</h1>
        <p>Steps that failed and passed on the same code</p>
        <How of="rule" />
        <div className="keys" aria-hidden="true">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
          <kbd>m</kbd>
          <span>heat map</span>
        </div>
      </header>
      <div className="filter-bar" role="toolbar" aria-label="Filters">
        <Period days={days} onChange={(d) => onSearch({ days: d, day: undefined })} />
        <Repos
          value={search.repo}
          shown={scope ?? []}
          onChange={(repo) => onSearch({ repo, workflow: undefined, step: undefined, tab: undefined, day: undefined })}
        />
        <Pick
          label="Workflow"
          value={workflow}
          any="any"
          options={[...new Set([...(f?.workflows ?? []), ...(workflow ? [workflow] : [])])]
            .sort()
            .map((value) => ({ value }))}
          onPick={(w) => onSearch({ workflow: w })}
        />
        <NameFilter value={search.q} onChange={(q) => onSearch({ q })} inputRef={input} />
        <span className="sep" />
        <button
          type="button"
          role="switch"
          aria-checked={!!manual}
          className={'fl ck' + (manual ? ' set' : '')}
          title="Off: pull requests, pushes, crons and the like. A pipeline started by hand often tries what is known to be broken."
          onClick={() => onSearch({ manual: manual ? undefined : true })}
        >
          <span className="box">{manual && <Icon name="check" size={12} />}</span>
          <b>With manual runs</b>
        </button>
      </div>
      <div
        className={'fk-body' + (isPlaceholderData ? ' was' : '')}
        aria-busy={isPlaceholderData || (!f && !error)}
        ref={body}
        tabIndex={-1}
        data-testid="flakes"
      >
        {f ? (
          <>
            {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={again} />}
            <FlakesView f={f} search={search} now={now} onSearch={onSearch} />
          </>
        ) : error ? (
          <ReadError what="The flakes" error={error} busy={isFetching} onRetry={again} />
        ) : (
          <Skeleton open={search.step !== undefined} />
        )}
      </div>
    </div>
  );
}

/** Narrows the list to the steps whose name has the text: what is typed shows at once, the URL follows. */
function NameFilter({
  value = '',
  onChange,
  inputRef,
}: {
  value?: string;
  onChange: (q: string | undefined) => void;
  inputRef: React.RefObject<HTMLInputElement | null>;
}) {
  const [text, setText] = useState(value);
  const written = useRef(value);
  // the URL leads when it changes by itself: back, a link, a filter cleared
  useEffect(() => {
    if (value === written.current) return;
    written.current = value;
    setText(value);
  }, [value]);
  const type = (t: string) => {
    setText(t);
    written.current = t;
    onChange(t || undefined);
  };
  return (
    <label className="find">
      <Icon name="search" size={15} />
      <input
        ref={inputRef}
        value={text}
        maxLength={MAX_TEXT}
        placeholder="Filter steps by name"
        aria-label="Filter steps by name"
        spellCheck={false}
        onChange={(e) => type(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Escape') return;
          e.preventDefault();
          if (text) type('');
          else e.currentTarget.blur();
        }}
      />
    </label>
  );
}

/** The cards at their places until the answer is in. */
function Skeleton({ open }: { open: boolean }) {
  return (
    <div className={'fk-cols' + (open ? ' open' : '')} data-testid="flakes-loading">
      <div>
        <div className="card rp-sk" style={{ height: 178 }}>
          <i style={{ width: 90, height: 44 }} />
          <i style={{ width: '45%' }} />
        </div>
        <div className="card rp-sk" style={{ height: 640, marginTop: 56 }} />
      </div>
      <div className="card rp-sk" style={{ height: 780 }} />
      <span className="vh" role="status">
        Reading the flakes
      </span>
    </div>
  );
}
