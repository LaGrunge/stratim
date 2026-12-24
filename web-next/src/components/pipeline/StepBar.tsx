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

// The step bar under the header: one segment per kind of step, its chips, and
// how far a running pipeline has got.
import { memo } from 'react';
import type { PipelineSummary } from '../../lib/api/types';
import { allCredited, endedBefore } from '../../lib/model/credited';
import { workflowKind, type Counts } from '../../lib/model/pipeline';
import { Glyph } from '../glyphs';
import './StepBar.css';

const SEGMENTS: [keyof Counts, string][] = [
  ['fail', 'failed'],
  ['killed', 'killed'],
  ['flaky', 'passed on retry'],
  ['skip', 'skipped'],
  ['run', 'running'],
  ['pend', 'pending'],
  ['unknown', 'other'],
  ['ok', 'passed'],
];
/** While it runs: what failed already, what runs, what passed, then what waits (mockup H). */
const SEGMENTS_RUNNING: [keyof Counts, string][] = [
  ['fail', 'failed already'],
  ['killed', 'killed'],
  ['run', 'running'],
  ['ok', 'passed'],
  ['flaky', 'passed on retry'],
  ['skip', 'skipped'],
  ['unknown', 'other'],
  ['pend', 'waiting'],
];

export const StepBar = memo(function StepBar({
  p,
  counts,
  compact = false,
  children,
  onBefore,
}: {
  p: PipelineSummary;
  counts: Counts;
  /** a step is open: the bar alone, thin, without its chips */
  compact?: boolean;
  /** after the chips: the tests entry */
  children?: React.ReactNode;
  /** opens the steps that ended in a run before */
  onBefore: () => void;
}) {
  const running = counts.run + counts.pend > 0 && !p.finished_at;
  const segments = running ? SEGMENTS_RUNNING : SEGMENTS;
  const label = segments
    .filter(([k]) => counts[k])
    .map(([k, w]) => `${counts[k]} ${w}`)
    .join(', ');
  const before = allCredited(p);
  const ran = counts.total - counts.skip;
  const done = counts.total - counts.run - counts.pend;
  const wfRunning = p.workflows.filter((w) => workflowKind(w) === 'run').length;
  return (
    <div className={'sum' + (compact ? ' compact' : '')} data-testid="step-bar">
      <div className="bar" role="img" aria-label={`${counts.total} steps: ${label}`}>
        {segments.map(([k]) =>
          counts[k] ? (
            <i
              key={k}
              className={k}
              style={{ flex: `${counts[k]} 0 ${k === 'ok' || k === 'pend' ? 0 : Math.max(10, counts[k] * 5)}px` }}
            />
          ) : null,
        )}
      </div>
      {!compact && (
        <div className="chips">
          {segments.map(([k, w]) =>
            counts[k] ? (
              <span key={k} className={'chip' + (k === 'fail' ? ' on' : '')}>
                <Glyph kind={k as 'ok'} size={12} />
                <b>{counts[k]}</b>
                {w}
              </span>
            ) : null,
          )}
          {endedBefore(before).map(({ n, words }) => (
            <button
              key={words}
              className="chip before"
              title="Show them in the tree of the steps"
              onClick={onBefore}
              data-testid="ended-before"
            >
              <Glyph kind="credit" size={12} />
              <span>
                <b>{n}</b> {words}
              </span>
            </button>
          ))}
          {children}
          <span className="r">
            {running ? (
              <>
                <b>
                  {done} of {counts.total}
                </b>{' '}
                done{before.length > 0 && ' here'} · {Math.floor((done / Math.max(1, counts.total)) * 100)}%
                {p.workflows.length > 1 && ` · ${wfRunning} of ${p.workflows.length} workflows running`}
              </>
            ) : before.length ? (
              <span className="ran">
                {ran} step{ran === 1 ? '' : 's'} ran here
              </span>
            ) : (
              `${counts.total} steps in ${p.workflows.length} workflow${p.workflows.length === 1 ? '' : 's'}`
            )}
          </span>
        </div>
      )}
    </div>
  );
});
