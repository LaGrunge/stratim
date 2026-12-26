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

// The right column's run details and the runs of the pull request (or the
// branch) of a pipeline.
import { memo } from 'react';
import { Avatar } from '../avatar';
import { Link } from '@tanstack/react-router';
import type { Pipeline, PipelineSummary } from '../../lib/api/types';
import { deployment } from '../../lib/model/actions';
import { allCredited, beforeText } from '../../lib/model/credited';
import { countSteps, queuedAt, runPhrase } from '../../lib/model/pipeline';
import { ago } from '../../lib/model/days';
import { human, spanSeconds } from '../../lib/model/words';
import { kindOf } from '../../lib/model/kind';
import { repoParams } from '../../lib/model/pipelines';
import { Began } from '../Began';
import { Glyph, Icon } from '../glyphs';

const TRIGGER_WORD: Record<string, string> = {
  push: 'Push',
  pull_request: 'Pull request',
  pull_request_closed: 'Pull request closed',
  pull_request_metadata: 'Pull request edited',
  tag: 'Tag',
  release: 'Release',
  deployment: 'Deployment',
  cron: 'Cron',
  manual: 'Manual',
};

/** Why more ran than the changed files of the push ask for. */
function pathScope(s: NonNullable<PipelineSummary['path_scope']>, branch = 'the default branch'): string {
  switch (s.everything) {
    case undefined: {
      const since = s.since ?? [];
      const told = since.slice(0, 5).map((n) => '#' + n);
      const more = since.length - told.length;
      if (more > 0) told.push(`${more} more`);
      if (s.unrun) told.push(`${s.unrun} without a pipeline`);
      return `also count the files of ${told.join(', ')}: no push to ${branch} passed since`;
    }
    case 'none_passed':
      return `all match: no push to ${branch} that counted all changes before it passed yet`;
    case 'too_many_pipelines':
      return `all match: no push to ${branch} passed in the last 50 pipelines`;
    case 'too_many_files':
      return `all match: over 5000 files changed since a push to ${branch} passed`;
    default:
      return `all match: not all pushes to ${branch} since one passed, or their files, are known`;
  }
}

/** What the API tells of the run: rows without data are left out. */
export const RunDetails = memo(function RunDetails({ p, now }: { p: PipelineSummary; now: number }) {
  const c = countSteps(p);
  const before = allCredited(p);
  const wait = spanSeconds(queuedAt(p), p.started_at, now);
  const ran = spanSeconds(p.started_at, p.finished_at, now);
  const timing = [
    ran !== undefined && (p.finished_at ? `ran ${human(ran)}` : `running ${human(ran)}`),
    !p.finished_at && p.eta_s !== undefined && `about ${human(p.eta_s)} to go`,
    // one not started yet: how long is told by since when
    wait !== undefined && p.started_at && `waited ${human(wait)} for agents`,
    !p.started_at &&
      p.created_at &&
      `${p.approval && p.status !== 'pending' ? 'made' : 'queued'} ${ago(p.status === 'pending' ? queuedAt(p) : p.created_at, now)}`,
  ].filter(Boolean);
  const trigger = TRIGGER_WORD[p.trigger] ?? p.trigger;
  const rows: [string, React.ReactNode][] = [];
  if (timing.length) rows.push(['Timing', timing.join(' · ')]);
  rows.push([
    'Changes',
    <>
      {p.commit_url ? (
        <a className="mono lnk" href={p.commit_url} target="_blank" rel="noopener noreferrer">
          {p.commit.slice(0, 7)}
        </a>
      ) : (
        <span className="mono">{p.commit.slice(0, 7)}</span>
      )}
      {p.author && (
        <>
          {' by '}
          <Avatar login={p.author} src={p.author_avatar} size={18} /> {p.author}
        </>
      )}
      {p.title && ` · ${p.title}`}
    </>,
  ]);
  rows.push([
    'Trigger',
    p.deploy ? (
      <span className="whole">
        {deployment(p.deploy)}
        {p.author && ` by ${p.author}`}
        {p.deploy.task && ` · task ${p.deploy.task}`}
      </span>
    ) : p.pull_request ? (
      `${trigger} #${p.pull_request}${p.target_branch ? ` into ${p.target_branch}` : ''}`
    ) : (
      `${trigger}${p.branch ? ` on ${p.branch}` : ''}`
    ),
  ]);
  if (p.approval?.by)
    rows.push([
      p.status === 'declined' ? 'Declined' : 'Approved',
      `by ${p.approval.by}${p.approval.at ? ` · ${ago(p.approval.at, now)}` : ''}`,
    ]);
  if (p.path_scope) rows.push(['Path filters', pathScope(p.path_scope, p.branch)]);
  rows.push([
    'Steps',
    [
      `${c.ok + c.flaky} of ${c.total - c.skip} passed${before.length ? ' here' : ''}`,
      c.fail && `${c.fail} failed`,
      c.killed && `${c.killed} killed`,
      c.flaky && `${c.flaky} on retry`,
      c.run && `${c.run} running`,
      c.pend && `${c.pend} waiting`,
      c.skip && `${c.skip} skipped`,
      beforeText(before),
    ]
      .filter(Boolean)
      .join(' · '),
  ]);
  return (
    <section className="sec det">
      <h2>Run details</h2>
      <div className="rows">
        {rows.map(([k, v]) => (
          <div className="row" key={k}>
            <span className="k">{k}</span>
            <span className="v">{v}</span>
          </div>
        ))}
      </div>
    </section>
  );
});

export const Runs = memo(function Runs({
  p,
  runs,
  scope,
  now,
}: {
  p: PipelineSummary;
  runs: Pipeline[];
  scope: 'pr' | 'branch';
  now: number;
}) {
  return (
    <section className="sec runs" data-testid="runs">
      <h2>
        {scope === 'pr' ? (
          'Runs of this pull request'
        ) : (
          <>
            Recent runs on <span className="mono">{p.branch}</span>
          </>
        )}{' '}
        <span className="c">{runs.length}</span>
      </h2>
      <div className="rows">
        {runs.map((r) => {
          const cur = r.id === p.id;
          return (
            <Link
              key={r.id}
              to="/r/$owner/$repo/p/$number"
              params={{ ...repoParams(r.repo), number: String(r.number) }}
              className={'row' + (cur ? ' sel' : '')}
              aria-current={cur ? 'page' : undefined}
              data-testid={'run-' + r.number}
            >
              <Began run={r} now={now} />
              <Glyph kind={kindOf(r.status)} size={14} label={r.status} />
              <span className="num">#{r.number}</span>
              <span className="t">
                <span className="mono i3">{r.commit.slice(0, 7)}</span> · {runPhrase(r, now)}
                {cur && <span className="i3"> · this run</span>}
              </span>
              <span className="chev">
                <Icon name="chev-r" />
              </span>
            </Link>
          );
        })}
      </div>
    </section>
  );
});
