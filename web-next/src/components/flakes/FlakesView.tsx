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

// The flakes as drawn: the last week, the steps ranked or by days, and beside
// them the last flakes or the step that is open. What is chosen comes from
// the URL (FlakesPage).
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Link } from '@tanstack/react-router';
import { focusRow } from '../../lib/focus';
import { count } from '../../lib/format';
import {
  gapSaid,
  listed,
  named,
  nothing,
  reachSaid,
  type Asked,
  type Failed,
  type Flakes,
  type Nothing,
} from '../../lib/model/flakes';
import type { FlakesSearch } from '../../lib/model/flakesQuery';
import { ShowScope } from '../filters/OnlyRepos';
import { Icon } from '../glyphs';
import { Segments } from '../Segments';
import { HeatMap } from './HeatMap';
import { How } from './How';
import { Latest } from './Latest';
import { Ranking, StepName } from './Ranking';
import { StepPanel } from './StepPanel';
import { Week } from './Week';
import '../Report.css';
import './FlakesPage.css';

export interface FlakesViewProps {
  f: Flakes;
  search: FlakesSearch;
  /** the filters f was read with: while others are read, not those of the search */
  asked: Asked;
  now: number;
  onSearch: (patch: Partial<FlakesSearch>) => void;
  /** the repositories of the address were changed */
  onRepo: (repo: string[] | undefined) => void;
}

export function FlakesView({ f, search, asked, now, onSearch, onRepo }: FlakesViewProps) {
  const { view, step: open, sort } = search;
  const steps = useMemo(() => listed(f.steps, search.q, sort === 'lost'), [f.steps, search.q, sort]);
  const none = nothing(f, asked);
  // the server lists a hundred at most: what is not listed is not looked at
  const cut = f.stepsTotal > f.steps.length;
  const map = view === 'map';
  // a step opened here takes the focus, and gives it back to its row
  const [grab, setGrab] = useState(false);
  const back = useRef<number>(undefined);
  if (open !== undefined) back.current = open;
  useLayoutEffect(() => {
    if (open !== undefined || back.current === undefined) return;
    const at = document.activeElement;
    if (!at || at === document.body) focusRow(String(back.current));
    back.current = undefined;
  }, [open]);
  const onOpen = (id: number | undefined, day?: string, tab?: 'failures') => {
    setGrab(true);
    onSearch({ step: id, tab: day ? 'failures' : tab, day });
  };
  const gap = gapSaid(f);
  const props = { steps, dates: f.dates, counted: f.counted, open, now, onOpen };
  const side = open !== undefined ? 'open' : map || none ? 'wide' : '';
  return (
    <>
      {gap && none?.kind !== 'counting' && none?.kind !== 'unknown' && (
        <p className="rp-gap" role="status" data-testid="flakes-gap">
          <Icon name="clock" size={15} />
          {gap}
        </p>
      )}
      <div className={'fk-cols ' + side}>
        <div className="fk-m">
          {(!none || none.kind === 'none') && <Week f={f} />}
          {none ? (
            <Empty
              none={none}
              real={f.total.real}
              repo={search.repo}
              asked={asked}
              onSearch={onSearch}
              onRepo={onRepo}
            />
          ) : (
            <>
              <div className="sec-h">
                <h2>
                  Flaky steps{' '}
                  <span className="c">
                    {steps.length < f.steps.length ? `${steps.length} of ${f.steps.length}` : f.stepsTotal}
                  </span>
                </h2>
                <How of="steps" />
                <span className="hint">
                  {cut
                    ? `the ${f.steps.length} with the most flakes of ${f.stepsTotal}`
                    : sort === 'lost'
                      ? 'the most agent time lost first'
                      : 'the most flakes first'}
                </span>
                <Segments
                  label="View"
                  value={map ? 'map' : 'ranking'}
                  options={[
                    ['ranking', 'Ranking', 'pipes'],
                    ['map', 'Heat map', 'grid'],
                  ]}
                  onChange={(v) => onSearch({ view: v === 'map' ? v : undefined })}
                />
              </div>
              {!steps.length ? (
                <div className="card rp-e" data-testid="no-match">
                  <h2>
                    {cut ? `None of the ${f.steps.length} steps listed` : 'No flaky step'} has “{search.q}” in its name
                  </h2>
                  {cut && <p>There are {f.stepsTotal} in all: a repository or a workflow chosen above lists fewer.</p>}
                  <button type="button" className="btn sm mv" onClick={() => onSearch({ q: undefined })}>
                    Show all {f.steps.length}
                  </button>
                </div>
              ) : map ? (
                <HeatMap {...props} />
              ) : (
                <Ranking
                  {...props}
                  byLost={sort === 'lost'}
                  onSort={(v) => onSearch({ sort: v ? 'lost' : undefined })}
                />
              )}
            </>
          )}
          <NeverFlaked f={f} open={open} onOpen={(id) => onOpen(id, undefined, 'failures')} />
          {!none && <p className="reach">{reachSaid(f)}</p>}
        </div>
        {open !== undefined ? (
          <StepPanel
            id={open}
            days={{ days: f.dates.length, manual: search.manual }}
            tab={search.tab ?? 'overview'}
            day={search.day}
            known={[...f.steps, ...f.failed].find((s) => s.id === open)}
            grab={grab}
            onTab={(tab, day) => onSearch({ tab: tab === 'overview' ? undefined : tab, day })}
            onClose={() => onOpen(undefined)}
          />
        ) : (
          !side && <Latest latest={f.latest.filter((x) => named(search.q)(x.name))} now={now} onOpen={onOpen} />
        )}
      </div>
    </>
  );
}

function Empty({
  none,
  real,
  repo,
  asked: { workflow, manual },
  onSearch,
  onRepo,
}: { none: Nothing; real: number; repo?: string[] } & Pick<FlakesViewProps, 'asked' | 'onSearch' | 'onRepo'>) {
  return (
    <section
      className={'card rp-e' + (none.kind === 'none' ? ' under' : '')}
      role={none.kind === 'counting' ? 'status' : undefined}
      data-testid="flakes-empty"
      data-kind={none.kind}
    >
      <h2>{none.title}</h2>
      <p>{none.text}</p>
      {real > 0 && none.kind !== 'unknown' && <p>{count(real, 'failure')} of steps had no pass on the same code.</p>}
      <div className="acts">
        <Link to="/pipelines" search={{ repo, status: ['failure'] }} className="btn sm mv">
          <Icon name="pipes" size={14} />
          Failed pipelines
        </Link>
        <ShowScope repos={repo} onChange={onRepo} />
        {workflow && (
          <button type="button" className="btn sm" onClick={() => onSearch({ workflow: undefined })}>
            All workflows
          </button>
        )}
        {!manual && (
          <button type="button" className="btn sm" onClick={() => onSearch({ manual: true })}>
            With manual runs
          </button>
        )}
      </div>
    </section>
  );
}

/** The steps that only failed: behind a line, as nothing tells they are flaky. */
function NeverFlaked({ f, open, onOpen }: { f: Flakes; open?: number; onOpen: (id: number | undefined) => void }) {
  const [shown, setShown] = useState(false);
  if (!f.failed.length) return null;
  return (
    <>
      <button type="button" className="rest" aria-expanded={shown} onClick={() => setShown(!shown)}>
        <Icon name="chev-r" size={14} />
        <b>{count(f.failedTotal, f.steps.length ? 'more step' : 'step')} failed, no flake seen</b>
        <span>no code is known that they both failed and passed on</span>
      </button>
      {shown && (
        <div className="card nf" data-testid="never-flaked">
          {f.failed.map((s: Failed) => (
            <button
              key={s.id}
              type="button"
              className={'r' + (s.id === open ? ' on' : '')}
              aria-expanded={s.id === open}
              data-row={s.id}
              onClick={() => onOpen(s.id === open ? undefined : s.id)}
            >
              <StepName s={s} />
              <span className="i2">
                {[
                  s.real && count(s.real, 'real failure'),
                  s.unknownFailures && `${s.unknownFailures} on code not known`,
                ]
                  .filter(Boolean)
                  .join(', ')}
              </span>
            </button>
          ))}
          {f.failedTotal > f.failed.length && <p className="fk-n">The {f.failed.length} that failed most.</p>}
        </div>
      )}
    </>
  );
}
