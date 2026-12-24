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

// A row of the pipelines list: when it began, status, number, repository,
// title, what triggered it and who, the first cause of a failure, its steps
// and its duration. Memoised on its pipeline object: an event re-renders only its row;
// running rows alone take the 1 s clock.
import { memo, type ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import type { Pipeline } from '../../lib/api/types';
import { clock, splitTicket, spanSeconds, human } from '../../lib/model/words';
import { kindOf, repoTag } from '../../lib/model/kind';
import { agoLong, hhmm } from '../../lib/model/days';
import { firstCause } from '../../lib/model/firstCause';
import { DEFAULT_BRANCH, type Section } from '../../lib/model/pipelineList';
import { repoParams } from '../../lib/model/pipelines';
import { useClock } from '../../lib/hooks';
import { mark } from '../../lib/perf';
import { shortAge, shortAgo } from '../../lib/time';
import { RepoName } from '../RepoTag';
import { StoppedCause } from '../StoppedCause';
import { Glyph, Icon, type IconName } from '../glyphs';
import './PipelineRow.css';

const TRIGGER: Record<string, [IconName, string]> = {
  pull_request: ['pr', 'Pull request'],
  pull_request_closed: ['pr', 'Pull request closed'],
  pull_request_metadata: ['pr', 'Pull request edited'],
  push: ['push', 'Push'],
  tag: ['push', 'Tag'],
  release: ['push', 'Release'],
  deployment: ['push', 'Deployment'],
  cron: ['cron', 'Cron'],
  manual: ['manual', 'Manual'],
};

export interface RowProps {
  p: Pipeline;
  section: Section;
  selected: boolean;
  /** the row above is selected: this one drops its top line */
  afterSelected: boolean;
  /** the first repository of the scope gets the accent tag, the others a calm one */
  accentRepo: string | undefined;
  /** of the repositories with one tag between them (sameTagged) */
  names: ReadonlyMap<string, string>;
  inLine?: number;
}

export const PipelineRow = memo(function PipelineRow({
  p,
  section,
  selected,
  afterSelected,
  accentRepo,
  names,
  inLine,
}: RowProps) {
  const kind = kindOf(p.status);
  const running = kind === 'run';
  const held = section === 'held';
  const queued = held || section === 'queued';
  // running rows tick every second; the others say "N min ago" and move once a minute
  const now = useClock(running ? 1000 : 60_000);
  const [key, rest] = splitTicket(p.title);
  const [icon, word] = TRIGGER[p.trigger] ?? ['push', p.trigger];
  const pr = p.trigger.startsWith('pull_request') && p.pull_request;
  const branch = pr
    ? `${p.source_branch ? p.source_branch + ' ' : ''}→ ${p.target_branch ?? p.branch ?? ''}`
    : p.branch;
  const fc = firstCause(p);
  // a red run of a default branch is everyone's problem: its row is tinted
  const red = kind === 'fail' && !pr && DEFAULT_BRANCH.test(p.branch ?? '');
  const cls = ['prow', selected && 'sel', afterSelected && 'asel', queued && 'q', red && 'red']
    .filter(Boolean)
    .join(' ');
  return (
    <Link
      to="/r/$owner/$repo/p/$number"
      params={{ ...repoParams(p.repo), number: String(p.number) }}
      className={cls}
      data-testid={'pipeline-' + p.number}
      data-id={p.id}
      aria-current={selected ? 'true' : undefined}
      onClick={() => mark('nav:start')}
    >
      <When p={p} now={now} section={section} inLine={inLine} />
      <Glyph kind={kind} size={16} label={p.status} />
      <span className="num">#{p.number}</span>
      <div className="m">
        <div className="a ph-clamp">
          <span className={'tag' + (p.repo === accentRepo ? '' : ' n')} title={p.repo}>
            {repoTag(p.repo)}
          </span>
          <span className="tt">
            {key && <span className="k">{key} </span>}
            {rest || p.commit.slice(0, 7)}
          </span>
        </div>
        <div className="s">
          <RepoName repo={p.repo} names={names} />
          <Icon name={icon} size={14} />
          <span>
            <span className={p.trigger === 'pull_request' ? 'pw' : undefined}>{word}</span>
            {pr && <b> #{pr}</b>}
          </span>
          {branch && (
            <>
              <span className="d">·</span>
              <span className="mono br">{branch}</span>
            </>
          )}
          <span className="d cm">·</span>
          <span className="mono cm">{p.commit.slice(0, 7)}</span>
          {p.author && (
            <>
              <span className="d">·</span>
              <span className="who">{p.author}</span>
            </>
          )}
        </div>
        {!fc && p.error && (
          <div className="cz" data-testid="pipeline-error">
            <StoppedCause error={p.error} glyph />
          </div>
        )}
        {fc && (
          <div className={'cz' + (running ? ' early' : '')}>
            {running ? <Glyph kind="fail" size={12} /> : <Glyph kind="cause" size={12} />}
            <span className="cl">{running ? 'Already failing' : (fc.cause?.kind ?? 'failed')}</span>
            <span className="mono path">
              {fc.step.workflow} › {fc.step.name}
            </span>
            <span className="why ph-clamp">
              {fc.cause ? fc.cause.title : `exit ${fc.step.exit_code ?? '?'}, cause not known yet`}
            </span>
            {running ? (
              <span className="more">the run will be red</span>
            ) : fc.more > 0 ? (
              <span className="more">
                +{fc.more} more cause{fc.more > 1 ? 's' : ''}
              </span>
            ) : null}
          </div>
        )}
      </div>
      <Steps p={p} queued={queued} held={held} />
      <Duration p={p} now={now} queued={queued} />
      <span className="chev">
        <Icon name="chev-r" />
      </span>
    </Link>
  );
});

function Steps({ p, queued, held }: { p: Pipeline; queued: boolean; held: boolean }) {
  if (queued) return <div className="stp wait">{held ? 'waits for approval' : 'waiting for an agent'}</div>;
  const total = Math.max(p.steps_total, p.steps_ok + p.steps_failed, 1);
  const done = p.steps_ok + p.steps_failed;
  const running = kindOf(p.status) === 'run';
  return (
    <div className="stp">
      <span className="pbar" aria-hidden="true">
        {p.steps_ok > 0 && <i className="ok" style={{ flex: `${p.steps_ok} 0 0px` }} />}
        {p.steps_failed > 0 && <i className="fail" style={{ flex: `${p.steps_failed} 0 4px` }} />}
        {running && <i className="run" style={{ flex: `0 0 4px` }} />}
        <i style={{ flex: `${Math.max(0, total - done)} 0 0px` }} />
      </span>
      <span className="t">
        {done} of {p.steps_total}
        {p.steps_failed > 0 ? (
          <>
            {' · '}
            <b>{p.steps_failed} failed</b>
          </>
        ) : running ? (
          <>
            {' · '}
            <span className="rn">running</span>
          </>
        ) : done >= p.steps_total ? (
          ' passed'
        ) : null}
      </span>
    </div>
  );
}

function Duration({ p, now, queued }: { p: Pipeline; now: number; queued: boolean }) {
  if (queued)
    return (
      <div className="du">
        —<small>not started</small>
      </div>
    );
  const running = kindOf(p.status) === 'run';
  const s = spanSeconds(p.started_at, running ? undefined : p.finished_at, now);
  return (
    <div className={'du' + (running ? ' live' : '')}>
      {clock(s) || '—'}
      {running && p.eta_s ? <small>ETA {human(p.eta_s).replace(/ \d+s$/, '')}</small> : null}
    </div>
  );
}

/**
 * When it began, by the clock, and how long ago. A day's row whose start came
 * on another day has the time of its group's day, when it was created. One in
 * the queue: when it was queued, or how long it is there, and its place; one that
 * waits for an approval has none.
 */
function When({ p, now, section, inLine }: { p: Pipeline; now: number; section: Section; inLine?: number }) {
  const { created_at: created, started_at: started } = p;
  const day = (iso?: string) => iso && new Date(iso).toDateString();
  const ago = (word: string, iso?: string) => `${word} ${hhmm(iso)}, ${agoLong(iso, now)}`;
  const finished = p.finished_at && `finished ${agoLong(p.finished_at, now)}`;
  let at: ReactNode = hhmm(started ?? created);
  let sub = shortAgo(started ?? created, now);
  let title = finished;
  if (section === 'queued' || section === 'held') {
    const word = section === 'held' ? 'waits' : 'queued';
    if (created && day(created) !== day(new Date(now).toISOString())) {
      at = (
        <span className="lng">
          {word} {shortAge(created, now)}
        </span>
      );
      if (section === 'held') sub = 'for approval';
    } else at = hhmm(created);
    if (inLine) sub = `#${inLine} in line`;
    title = ago(section === 'held' ? 'waits since' : 'queued', created);
  } else if (section === 'day' && started && created && day(started) !== day(created)) {
    at = hhmm(created);
    sub = `started ${shortAge(started, now)}`;
    title = [ago('queued', created), ago('started', started), finished].filter(Boolean).join('; ');
  }
  return (
    <div className="wh" title={title}>
      {at}
      <small>{sub}</small>
    </div>
  );
}
