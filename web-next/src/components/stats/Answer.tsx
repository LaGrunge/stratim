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

// The first card: how much agent time the last 7 days took, whether by more
// runs or by dearer ones, what slowed most, and the days it is made of.
import { useMemo } from 'react';
import { answer, slowedWords, type Row, type Stats } from '../../lib/model/stats';
import { DayChart } from './DayChart';
import { How } from './How';
import { RepoTag } from './parts';

export interface AnswerProps {
  s: Stats;
  /** the row opened below: its part is told apart by day */
  row?: Row;
  superseded: boolean;
  onClear: () => void;
}

export function Answer({ s, row, superseded, onClear }: AnswerProps) {
  const a = useMemo(() => answer(s), [s]);
  const part = useMemo(() => {
    if (superseded)
      return {
        name: row ? row.name + ', superseded' : 'superseded',
        s: (row ?? s.total).superseded,
        superseded: true,
      };
    return row && { name: row.name, s: row.agent, superseded: false };
  }, [s, row, superseded]);
  return (
    <section className="card ans" aria-label="Agent time">
      <div className="ans-t">
        <div className="ans-n" data-testid="answer-value">
          {a.value}
          <small>{a.unit}</small>
        </div>
        <div className="ans-w">
          <h2>
            <span data-testid="answer">{a.title}</span> <How of="time" days={s.dates.length} />
          </h2>
          <p className="ans-m" data-testid="answer-cost">
            <b>{a.pipelines.now}</b> {a.pipelines.now === 1 ? 'pipeline' : 'pipelines'}
            {a.pipelines.before !== undefined && `, was ${a.pipelines.before}`}.
            {a.each && (
              <>
                {' '}
                One costs <b>{a.each.now}</b> of agents{a.each.before && `, was ${a.each.before}`}
                {a.each.said && (
                  <>
                    : <span className={'d-' + a.each.said.tone}>{a.each.said.text}</span>
                  </>
                )}
                .
              </>
            )}
          </p>
          <SlowedMost s={s} />
        </div>
      </div>
      <DayChart
        dates={s.dates}
        counted={s.counted}
        agent={s.total.agent}
        superseded={s.total.superseded}
        pipelines={s.total.pipelines}
        part={part}
      />
      <div className="lg">
        {part ? (
          <>
            <span className="nm">
              <i className={superseded ? 'h' : undefined} />
              <span>{part.name}</span>
            </span>
            <span>
              <i className="r" />
              everything else
            </span>
            <button type="button" className="end" onClick={onClear}>
              Show everything
            </button>
          </>
        ) : (
          <>
            <span>
              <i />
              last 7 days
            </span>
            <span>
              <i className="p" />
              before
            </span>
            <span>
              <i className="h" />
              superseded
            </span>
            <span className="end xx">whole days, UTC · today not counted yet</span>
          </>
        )}
      </div>
    </section>
  );
}

function SlowedMost({ s }: { s: Stats }) {
  const w = slowedWords(s);
  if (!w) {
    // without the week before in full nothing can be said to have slowed
    const compared = s.counted <= s.dates.length - 14;
    return (
      <p className="ans-m">
        {compared ? 'No workflow slowed noticeably.' : 'No whole week before to compare with yet.'}
      </p>
    );
  }
  const twice = s.workflows.filter((x) => x.name === w.workflow).length > 1;
  return (
    <p className="ans-m" data-testid="slowed-most">
      Slowed most: {twice && <RepoTag repo={s.slowed!.repo} />}
      <span className="mono" title={s.slowed!.repo}>
        {w.workflow}
      </span>
      {w.step && (
        <>
          , its <span className="mono">{w.step}</span>
        </>
      )}{' '}
      <span className="nb">
        takes <b>{w.now}</b>, was {w.before}.
      </span>
    </p>
  );
}
