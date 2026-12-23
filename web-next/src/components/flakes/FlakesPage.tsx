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
import { useEffect, useRef } from 'react';
import { getRouteApi } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { moveRow } from '../../lib/focus';
import { useClock, useShortcuts } from '../../lib/hooks';
import { readFlakes, type Asked } from '../../lib/model/flakes';
import type { FlakesSearch } from '../../lib/model/flakesQuery';
import { DEFAULT_DAYS } from '../../lib/model/reportQuery';
import { useChosenScope } from '../../lib/prefs';
import { useReport } from '../../lib/useReport';
import { Find, useUrlText } from '../filters/Find';
import { Pick } from '../filters/Pick';
import { OnlyRepos } from '../filters/OnlyRepos';
import { Period } from '../filters/Period';
import { Icon } from '../glyphs';
import { ReportBody } from '../Report';
import { ScreenTitle } from '../Sign';
import { FlakesView } from './FlakesView';
import { How } from './How';
import narrow from './FlakesPhone.css?url';

const route = getRouteApi('/flakes');

/** What is chosen among the steps of some repositories. */
const NO_CHOICE = { workflow: undefined, step: undefined, tab: undefined, day: undefined };

/** The filters of the answer shown: those before while it stands for another, being read. */
function useAsked(filters: Asked, was: boolean): Asked {
  const shown = useRef(filters);
  if (!was) shown.current = filters;
  return shown.current;
}

export function FlakesPage() {
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const scope = useChosenScope();
  const { days = DEFAULT_DAYS, workflow, manual } = search;
  const report = useReport(
    'flakes',
    q.flakes({ repo: search.repo ?? scope ?? [], days, workflow, manual }),
    readFlakes,
  );
  const asked = useAsked({ workflow, manual }, report.was);
  const now = useClock(30_000);
  const onSearch = (patch: Partial<FlakesSearch>) =>
    void navigate({ search: (was) => ({ ...was, ...patch }), replace: true });
  const onRepo = (repo: string[] | undefined) => onSearch({ repo, ...NO_CHOICE });
  // the switcher of the rail chose others: what was chosen among those before is not of these
  const shown = useRef(scope);
  const named = search.repo !== undefined;
  useEffect(() => {
    if (shown.current === scope) return;
    shown.current = scope;
    if (!named) void navigate({ search: (was) => ({ ...was, ...NO_CHOICE }), replace: true });
  }, [scope, named, navigate]);
  const input = useRef<HTMLInputElement>(null);
  const { text, setText, wrote } = useUrlText(search.q);
  const onText = (t: string) => {
    setText(t);
    wrote(t);
    onSearch({ q: t || undefined });
  };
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
        <ScreenTitle icon="flakes">Flakes</ScreenTitle>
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
        <OnlyRepos repos={search.repo} onChange={onRepo} />
        <Pick
          label="Workflow"
          value={workflow}
          any="any"
          options={[...new Set([...(report.data?.workflows ?? []), ...(workflow ? [workflow] : [])])]
            .sort()
            .map((value) => ({ value }))}
          onPick={(w) => onSearch({ workflow: w })}
        />
        <Find
          text={text}
          label="Filter steps by name"
          inputRef={input}
          onText={onText}
          onEscape={(input) => (text ? onText('') : input.blur())}
        />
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
      <ReportBody
        report={report}
        what="The flakes"
        css={narrow}
        loading={<Skeleton open={search.step !== undefined} />}
        className="fk-body"
        testid="flakes"
      >
        {(f) => <FlakesView f={f} search={search} asked={asked} now={now} onSearch={onSearch} onRepo={onRepo} />}
      </ReportBody>
    </div>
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
