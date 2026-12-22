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

// The panel of a flaky step: its last runs and why it flakes, every failure
// of it, and the task for an agent. Titles of causes and lines of logs are
// text of the build: shown as text, never as markup.
import { useEffect, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import { q, type StepDays } from '../../lib/api/client';
import { count } from '../../lib/format';
import {
  failuresOf,
  failuresStamp,
  percent,
  rangeSaid,
  readStep,
  sumOf,
  when,
  type Step,
  type StepReport,
} from '../../lib/model/flakes';
import type { StepTab } from '../../lib/model/flakesQuery';
import { daysSaid } from '../../lib/model/weeks';
import { Glyph, Icon } from '../glyphs';
import { ReadError, Stale } from '../Report';
import { RepoTag } from '../RepoTag';
import { Tabs } from '../Tabs';
import { Brief } from './Brief';
import { Causes } from './Causes';
import { FailureRow, Failures } from './Failures';
import { RunStrip } from './RunStrip';
import './StepPanel.css';

export interface StepPanelProps {
  id: number;
  days: StepDays;
  tab: StepTab;
  /** the only day its failures are told of */
  day?: string;
  /** what the list knows of the step: its head until it is read */
  known?: Pick<Step, 'name' | 'workflow' | 'repo'>;
  /** the focus goes to the panel: it was opened, not found open */
  grab: boolean;
  onTab: (tab: StepTab, day?: string) => void;
  onClose: () => void;
}

export function StepPanel({ id, days, tab, day, known, grab, onTab, onClose }: StepPanelProps) {
  const query = useQuery({ ...q.flakyStep(id, days), select: readStep });
  const { data: r, error, dataUpdatedAt, isFetching } = query;
  const box = useRef<HTMLElement>(null);
  useEffect(() => {
    if (grab) box.current?.focus({ preventScroll: true });
  }, [grab, id]);
  const again = () => {
    box.current?.focus();
    void query.refetch();
  };
  const s = r?.step;
  const head = s ?? known;
  const gap = r && rangeSaid(r);
  return (
    <section
      className="panel fp"
      id="flaky-step"
      aria-label={head ? `Step ${head.name}` : 'Step'}
      aria-busy={!r && !error}
      data-under={id}
      data-testid="step-panel"
      tabIndex={-1}
      ref={box}
    >
      <div className="ph">
        <Glyph kind="flaky" size={16} />
        <div className="ti">
          <h2 className="a" title={head?.name}>
            {head?.name ?? 'Step'}
          </h2>
          <div className="s">
            {head && <RepoTag repo={head.repo} />}
            <span title={head?.workflow}>{head?.workflow}</span>
            {s && (
              <span className="n">
                · {`${count(s.flakes, 'flake')} in ${count(s.runs, 'run')}, ${percent(s.flakes, s.runs)}`}
              </span>
            )}
          </div>
        </div>
        <button type="button" className="btn sm quiet" aria-label="Close" onClick={onClose}>
          <Icon name="x" size={15} />
          <kbd>Esc</kbd>
        </button>
      </div>
      <Tabs
        label="Of the step"
        id="step"
        value={tab}
        onPick={(t) => onTab(t)}
        tabs={[
          ['overview', 'Overview'],
          [
            'failures',
            <>
              Every failure
              {s && <span className="i3">{failuresOf(s)}</span>}
            </>,
          ],
          ['brief', 'Brief for an agent'],
        ]}
      />
      <div className="tp" role="tabpanel" id="step-tabpanel" aria-labelledby={'step-tab-' + tab}>
        {tab === 'brief' ? (
          <Brief id={id} days={days} stamp={r && failuresStamp(r)} />
        ) : r ? (
          <div className="pb" key={tab}>
            {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={again} />}
            {gap && <p className="fk-n">{gap}</p>}
            {tab === 'failures' ? (
              <Failures r={r} days={days} day={day} onDay={() => onTab('failures')} />
            ) : (
              <Overview key={id} r={r} onTab={onTab} />
            )}
          </div>
        ) : error ? (
          <div className="pb">
            <ReadError what="The step" error={error} busy={isFetching} onRetry={again} />
          </div>
        ) : (
          <p className="fk-n" role="status">
            Reading the step…
          </p>
        )}
      </div>
    </section>
  );
}

function Overview({ r, onTab }: { r: StepReport; onTab: (tab: StepTab) => void }) {
  const { step: s, first, recent, latest } = r;
  const days = daysSaid(r);
  const failures = failuresOf(s);
  return (
    <>
      <h3>
        {recent.length === 1 ? 'The last run' : `Last ${recent.length} runs`}
        {first && (
          <span>
            first flake {sumOf(r)}: {when(first.at)[0]}, <span className="mono">{first.commit.slice(0, 7)}</span>
          </span>
        )}
      </h3>
      {recent.length ? <RunStrip runs={recent} repo={s.repo} /> : <p className="fk-n">No run of it is kept.</p>}
      {s.flakes > 0 ? (
        <Causes r={r} />
      ) : (
        <p className="fk-n">
          No flake of it was seen in {days}.
          {s.unknownRuns > 0 && ` The code of ${count(s.unknownRuns, 'run')} is not known: no flake is told in those.`}
        </p>
      )}
      {failures > 0 && (
        <>
          <h3>
            {latest.length > 0 ? 'Latest flakes' : 'Failures'}
            <button type="button" className="lnk end" onClick={() => onTab('failures')}>
              Every failure, {failures}
            </button>
          </h3>
          {latest.map((f) => (
            <FailureRow key={f.failed.step} f={f} />
          ))}
        </>
      )}
    </>
  );
}
