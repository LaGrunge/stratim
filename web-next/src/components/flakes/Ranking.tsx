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

// The flaky steps, the most flakes first or the most time lost: how often
// each flaked, on which days, and what that took.
import { memo } from 'react';
import { count, dayName } from '../../lib/format';
import { cellOf, lost, percent, type Step } from '../../lib/model/flakes';
import { WEEK } from '../../lib/model/weeks';
import { shortAge } from '../../lib/time';
import { useTip } from './useTip';
import { Icon } from '../glyphs';
import { RepoTag } from '../RepoTag';
import { Meter } from './parts';

export interface StepsProps {
  steps: readonly Step[];
  dates: readonly string[];
  counted: number;
  /** the id of the step that is open */
  open?: number;
  now: number;
  onOpen: (id: number | undefined, day?: string) => void;
}

export function Ranking({
  steps,
  dates,
  counted,
  open,
  now,
  onOpen,
  byLost,
  onSort,
}: StepsProps & { byLost: boolean; onSort: (byLost: boolean) => void }) {
  const most = Math.max(...steps.map((s) => (s.runs ? s.flakes / s.runs : 0)));
  const { tip, handlers } = useTip(steps, dates, counted);
  return (
    <div className="card rk" data-testid="ranking" {...handlers}>
      <div className="r h">
        <span>Step</span>
        <Sort name="Flakes" on={!byLost} onClick={() => onSort(false)} />
        <span className="c-days">
          {dayName(dates[0]!)} – {dayName(dates.at(-1)!)}, by day
        </span>
        <span className="num c-real">Real</span>
        <span className="num">PRs</span>
        <span className="num c-lost">
          <Sort name="Lost" on={byLost} onClick={() => onSort(true)} />
        </span>
        <span className="num c-last">Last</span>
      </div>
      {steps.map((s) => {
        const on = s.id === open;
        return (
          <button
            key={s.id}
            type="button"
            className={'r' + (on ? ' on' : '')}
            aria-expanded={on}
            aria-label={stepSaid(s, now)}
            data-row={s.id}
            onClick={() => onOpen(on ? undefined : s.id)}
          >
            <StepName s={s} />
            <span className="rate">
              <b>{s.flakes}</b>
              <Meter part={most ? s.flakes / s.runs / most : 0} />
              <span className="of">
                <b>{percent(s.flakes, s.runs)}</b> of {s.runs}
              </span>
            </span>
            <span className="c-days">
              <Days s={s} n={dates.length} counted={counted} />
            </span>
            <span className={'num c-real' + (s.real ? '' : ' i3')}>{s.real}</span>
            <span className={'num' + (s.pulls ? '' : ' i3')}>{s.pulls}</span>
            <span className={'num c-lost' + (s.lost ? '' : ' i3')}>{lost(s.lost)}</span>
            <span className="num c-last">{shortAge(s.lastAt, now)}</span>
          </button>
        );
      })}
      {tip}
    </div>
  );
}

function Sort({ name, on, onClick }: { name: string; on: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      className={'so' + (on ? ' on' : '')}
      aria-pressed={on}
      title={`The most ${name.toLowerCase()} first`}
      onClick={onClick}
    >
      {name}
      {on && <Icon name="chev-d" size={13} />}
    </button>
  );
}

export function StepName({ s }: { s: Pick<Step, 'name' | 'workflow' | 'repo'> }) {
  return (
    <span className="nm" title={`${s.name}\n${s.workflow} · ${s.repo}`}>
      <b>{s.name}</b>
      <small>
        <RepoTag repo={s.repo} />
        <span>{s.workflow}</span>
      </small>
    </span>
  );
}

/** What a row says as a whole. */
export function stepSaid(s: Step, now: number): string {
  return [
    `${s.name}, ${s.workflow}: ${count(s.flakes, 'flake')} in ${count(s.runs, 'run')}`,
    count(s.real, 'real failure'),
    `${count(s.pulls, 'pull request')} hit`,
    `${lost(s.lost)} of agent time lost`,
    s.lastAt && `last ${shortAge(s.lastAt, now)} ago`,
  ]
    .filter(Boolean)
    .join(', ');
}

const Days = memo(function Days({ s, n, counted }: { s: Step; n: number; counted: number }) {
  return (
    <span className={'dd' + (n > 28 ? ' many' : '')} aria-hidden="true">
      {Array.from({ length: n }, (_, d) => (
        <i
          key={d}
          className={'c-' + cellOf(s, d, counted).look + (d && d % WEEK === 0 ? ' w' : '')}
          data-cell={`${s.id}.${d}`}
        />
      ))}
    </span>
  );
});
