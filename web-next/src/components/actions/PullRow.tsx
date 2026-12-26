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

// A pull request on Actions: the next move, one line of what it is, one of
// what CI says (the first cause under a red one), its checks, its head and
// attempt, its author, and how long it has waited.
import { memo } from 'react';
import { Link } from '@tanstack/react-router';
import { useLost, type Lost } from '../../lib/api/restart';
import type { PullView } from '../../lib/api/types';
import { human, STATUS_WORD } from '../../lib/model/words';
import { kindOf } from '../../lib/model/kind';
import { causeLink } from '../../lib/causeLink';
import { pullLink, runLink, startLink } from '../../lib/links';
import { BUCKET_META, type MoveTone } from '../../lib/model/moves';
import { headLine, nextMove } from '../../lib/model/pulls';
import { isReady, readyWhy } from '../../lib/model/ready';
import { shortAge } from '../../lib/time';
import type { Bucket } from '../../lib/api/types';
import { Glyph, Icon } from '../glyphs';
import { RepoName, RepoTag } from '../RepoTag';
import { Avatar } from '../avatar';
import { openRow, PullTitle } from '../PullTitle';
import { FailingRun } from '../FailingRun';
import { StoppedCause } from '../StoppedCause';

export const pullKey = (p: { repo: string; number: number }) => `${p.repo}#${p.number}`;

/** The title of a row: what its move, which comes before it, is of. */
const titleId = (p: PullView) => 'title-' + pullKey(p);

/** What a restart of a row did. */
export type RowAction =
  | { t: 'busy' }
  | { t: 'done'; number: number }
  | { t: 'error'; message: string; /** the pipeline that was not restarted */ head: number };

const BUCKET_GLYPH: Record<string, Parameters<typeof Glyph>[0]['kind']> = {
  fix_ci: 'fail',
  rerun_ci: 'killed',
  approve: 'pend',
  running: 'run',
  green: 'ok',
};

export const PullRow = memo(function PullRow({
  p,
  names,
  me,
  now,
  selected,
  action: acted,
  onRestart,
}: {
  p: PullView;
  /** of the repositories whose tag is another's too */
  names: ReadonlyMap<string, string>;
  me: string;
  now: number;
  selected: boolean;
  action: RowAction | undefined;
  onRestart: (p: PullView) => void;
}) {
  const tone: MoveTone = BUCKET_META[p.bucket as Bucket]?.tone ?? 'idle';
  // of a newer head it tells nothing
  const action = acted?.t === 'error' && acted.head !== p.head?.id ? undefined : acted;
  const m = nextMove(p);
  // by r the row that offers its cause is restarted too
  const kept = useLost(['restart', 'cause'].includes(m.t) ? p.head?.id : undefined, m.t !== 'restart' || m.failedOnly);
  const lost = m.t === 'restart' || kept?.again ? kept : undefined;
  const told = action?.t === 'error' ? action.message : !action && lost?.text;
  return (
    <div
      role="listitem"
      className={'pr' + (selected ? ' sel' : '')}
      data-pull={pullKey(p)}
      data-testid={'pull-' + p.number}
      aria-current={selected ? 'true' : undefined}
      onClick={openRow}
    >
      <Move p={p} tone={tone} action={action} lost={lost} onRestart={onRestart} />
      <Glyph
        kind={BUCKET_GLYPH[p.bucket] ?? 'unknown'}
        size={16}
        label={BUCKET_META[p.bucket as Bucket]?.title ?? p.bucket}
      />
      <div className="t">
        <div className="a">
          <span className="id">
            <RepoTag repo={p.repo} />#{p.number}
          </span>
          <PullTitle p={p} to={pullLink(p.repo, p.number)} id={titleId(p)} />
          {p.draft && <span className="draft">draft</span>}
        </div>
        {told ? (
          <div className="s told" role="alert">
            {told}
          </div>
        ) : (
          <Sub p={p} names={names} me={me} />
        )}
      </div>
      <span className="cks">
        <span className="ck" aria-label="Checks of the head">
          {p.workflows.map((w) => {
            const k = kindOf(w.status);
            return (
              <span key={w.name} title={`${w.name}: ${STATUS_WORD[k] ?? w.status}`}>
                <Glyph kind={k} size={12} />
              </span>
            );
          })}
        </span>
        <span className="h">
          {p.head_sha.slice(0, 7)}
          {p.attempt > 0 && ` · try ${p.attempt}`}
        </span>
      </span>
      <span className="rv">
        <Avatar login={p.author} me={me} size={24} src={p.author_avatar} />
      </span>
      <span className="age" title="Waiting since">
        {shortAge(p.since, now)}
      </span>
    </div>
  );
});

function Sub({ p, names, me }: { p: PullView; names: ReadonlyMap<string, string>; me: string }) {
  const by = (
    <>
      <RepoName repo={p.repo} names={names} />
      {p.author && p.author !== me ? <span className="by">by {p.author} ·</span> : null}
    </>
  );
  const head = p.head;
  const line = headLine(p);
  switch (line.t) {
    case 'error':
      return (
        <div className="s" data-testid="pull-error">
          {by}
          <StoppedCause error={line.error} word={line.word} />
        </div>
      );
    case 'failing':
      return (
        <FailingRun line={line} head={head!} eta={head!.eta_s}>
          {by}
        </FailingRun>
      );
    case 'red':
      return (
        <div className="s">
          {by}
          <span>
            #{head?.number} failed · {head?.steps_failed ?? 0} step{head?.steps_failed === 1 ? '' : 's'}, cause not
            known
          </span>
        </div>
      );
    case 'failed':
      return (
        <div className="s">
          {by}
          <span className="cl">{line.cause?.kind ?? 'failed'}</span>
          <span className="mono path">
            {line.step.workflow} › {line.step.name}
            {line.cause ? ': ' : ''}
          </span>
          {line.cause && <span className="mono why ph-clamp">{line.cause.title}</span>}
          {!line.cause && <span>exit {line.step.exit_code ?? '?'}, cause not known yet</span>}
          {line.more && <span className="i3 more">{line.more}</span>}
        </div>
      );
    case 'norun':
      return (
        <div className="s">
          {by}
          <span>
            No run on the head <span className="mono">{p.head_sha.slice(0, 7)}</span> yet
          </span>
        </div>
      );
    case 'stopped':
      return (
        <div className="s">
          {by}
          <span>{line.text}</span>
        </div>
      );
    case 'approve':
      return (
        <div className="s">
          {by}
          <span>#{head?.number} waits for a maintainer to approve it</span>
        </div>
      );
    case 'queued':
    case 'running': {
      if (!head) return <div className="s">{by}</div>;
      const share = head.steps_total ? head.steps_ok / head.steps_total : 0;
      const queued = line.t === 'queued';
      return (
        <div className="s">
          {by}
          <span>
            {queued ? 'Queued' : 'Running'} · {head.steps_ok} of {head.steps_total} ok
          </span>
          {!queued && (
            <span className="pb" aria-hidden="true">
              <i style={{ width: `${Math.round(share * 100)}%` }} />
            </span>
          )}
          {head.eta_s ? <span>ETA {human(head.eta_s).replace(/ \d+s$/, '')}</span> : null}
          {head.steps_failed > 0 && <b className="fail">{head.steps_failed} failed already</b>}
        </div>
      );
    }
    case 'passed':
      return (
        <div className="s">
          {by}
          <span>
            {p.workflows.length} check{p.workflows.length === 1 ? '' : 's'} green
            {head ? ` in #${head.number}` : ''}
          </span>
        </div>
      );
    default:
      return <div className="s">{by}</div>;
  }
}

function Move({
  p,
  tone,
  action,
  lost,
  onRestart,
}: {
  p: PullView;
  tone: MoveTone;
  action: RowAction | undefined;
  lost: Lost | undefined;
  onRestart: (p: PullView) => void;
}) {
  const m = nextMove(p);
  const head = p.head;
  const move = { className: 'btn sm mv mv-' + tone, 'aria-describedby': titleId(p) };
  if (action?.t === 'busy')
    return (
      <span className="who" aria-live="polite">
        Restarting…
      </span>
    );
  if (action?.t === 'done')
    return (
      <Link {...move} {...runLink(p.repo, action.number)} data-testid="restarted">
        Restarted: #{action.number}
      </Link>
    );
  if (action?.t === 'error') return <span className="who err">Not restarted</span>;
  if (lost)
    return (
      <button type="button" {...move} onClick={() => onRestart(p)} data-testid="restart-again">
        <Icon name="restart" size={14} />
        {lost.again ? 'Press again' : m.t === 'restart' && !m.failedOnly ? 'Full restart' : 'Restart from failed'}
      </button>
    );
  switch (m.t) {
    case 'cause':
      return (
        <Link {...move} className={move.className + ' solid'} {...causeLink(p)!} data-testid="open-cause">
          {m.label}
        </Link>
      );
    case 'error':
      // the pipeline's page, whose overview tells its errors
      return (
        <Link
          {...move}
          className={move.className + ' solid'}
          {...runLink(p.repo, head!.number)}
          data-testid="open-error"
        >
          {m.label}
        </Link>
      );
    case 'restart':
      return (
        <button type="button" {...move} onClick={() => onRestart(p)} data-testid="restart-failed">
          <Icon name="restart" size={14} />
          {m.label}
        </button>
      );
    case 'run':
      return (
        <Link {...move} {...startLink(p.repo, { branch: p.source_branch })} data-testid="run-ci">
          {m.label}
        </Link>
      );
    case 'approve':
      // its page tells why it waits, and has the buttons
      return (
        <Link {...move} {...runLink(p.repo, head!.number)} data-testid="open-approval">
          {m.label}
        </Link>
      );
    default:
      if (isReady(p))
        return (
          <span className="who ok rdy" title={readyWhy(p)} data-testid="ready">
            {m.label}
          </span>
        );
      return (
        <span className={'who' + (p.bucket === 'running' ? ' run' : p.bucket === 'green' ? ' ok' : '')}>{m.label}</span>
      );
  }
}
