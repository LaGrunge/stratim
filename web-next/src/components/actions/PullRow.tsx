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

// A pull request on Actions: one line of what it is, one of what CI says
// (the first cause under a red one), its checks, its head and attempt, its
// author, how long it has waited, and the next move.
import { memo } from 'react';
import { Link, useNavigate } from '@tanstack/react-router';
import type { PullView } from '../../lib/api/types';
import { APP_BASE } from '../../lib/base';
import { human, kindOf, repoTag, splitTicket, STATUS_WORD } from '../../lib/model/pipeline';
import { firstCause, repoParams } from '../../lib/model/pipelines';
import { BUCKET_META, nextMove, type MoveTone } from '../../lib/model/pulls';
import { shortAge } from '../../lib/time';
import type { Bucket } from '../../lib/api/types';
import { Glyph, Icon } from '../glyphs';
import { Avatar } from '../avatar';
import { StoppedCause } from '../StoppedCause';

export const pullKey = (p: { repo: string; number: number }) => `${p.repo}#${p.number}`;

/** What a restart of a row did. */
export type RowAction = { t: 'busy' } | { t: 'done'; number: number } | { t: 'error'; message: string };

const BUCKET_GLYPH: Record<string, Parameters<typeof Glyph>[0]['kind']> = {
  fix_ci: 'fail',
  rerun_ci: 'killed',
  approve: 'pend',
  running: 'run',
  green: 'ok',
};

export const PullRow = memo(function PullRow({
  p,
  me,
  now,
  selected,
  action,
  onRestart,
}: {
  p: PullView;
  me: string;
  now: number;
  selected: boolean;
  action: RowAction | undefined;
  onRestart: (p: PullView) => void;
}) {
  const navigate = useNavigate();
  const [key, title] = splitTicket(p.title);
  const { owner, repo } = repoParams(p.repo);
  const tone: MoveTone = BUCKET_META[p.bucket as Bucket]?.tone ?? 'idle';
  const toPull = { to: '/r/$owner/$repo/pull/$number' as const, params: { owner, repo, number: String(p.number) } };
  return (
    <div
      role="listitem"
      className={'pr' + (selected ? ' sel' : '')}
      data-pull={pullKey(p)}
      data-testid={'pull-' + p.number}
      aria-current={selected ? 'true' : undefined}
      onClick={(e) => {
        // the row opens the pull request; its links and buttons do their own
        if ((e.target as HTMLElement).closest('a,button')) return;
        void navigate(toPull);
      }}
    >
      <Glyph
        kind={BUCKET_GLYPH[p.bucket] ?? 'unknown'}
        size={16}
        label={BUCKET_META[p.bucket as Bucket]?.title ?? p.bucket}
      />
      <div className="t">
        <div className="a">
          <span className="id">
            <span className={'tag' + (repoTag(p.repo) === 'col' ? '' : ' n')} title={p.repo}>
              {repoTag(p.repo)}
            </span>
            #{p.number}
          </span>
          <Link {...toPull} className="tt">
            {key && <span className="k">{key} </span>}
            {title}
          </Link>
          {p.draft && <span className="draft">draft</span>}
        </div>
        <Sub p={p} me={me} />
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
      <Move p={p} tone={tone} action={action} onRestart={onRestart} />
    </div>
  );
});

function Sub({ p, me }: { p: PullView; me: string }) {
  const by = p.author && p.author !== me ? <span className="by">by {p.author} ·</span> : null;
  const head = p.head;
  switch (p.bucket) {
    case 'fix_ci': {
      const fc = head ? firstCause(head) : undefined;
      if (!fc && head?.error)
        return (
          <div className="s" data-testid="pull-error">
            {by}
            <StoppedCause error={head.error} />
          </div>
        );
      if (!fc)
        return (
          <div className="s">
            {by}
            <span>
              #{head?.number} failed · {head?.steps_failed ?? 0} step{head?.steps_failed === 1 ? '' : 's'}, cause not
              known
            </span>
          </div>
        );
      return (
        <div className="s">
          {by}
          <span className="cl">{fc.cause?.kind ?? 'failed'}</span>
          <span className="mono path">
            {fc.step.workflow} › {fc.step.name}
            {fc.cause ? ': ' : ''}
          </span>
          {fc.cause && <span className="mono why">{fc.cause.title}</span>}
          {!fc.cause && <span>exit {fc.step.exit_code ?? '?'}, cause not known yet</span>}
          {fc.more > 0 && <span className="i3 more">+{fc.more} more</span>}
        </div>
      );
    }
    case 'rerun_ci':
      return (
        <div className="s">
          {by}
          <span>
            {head ? (
              <>
                #{head.number} was {head.status === 'killed' ? 'stopped' : head.status} before it finished
              </>
            ) : (
              <>
                No run on the head <span className="mono">{p.head_sha.slice(0, 7)}</span> yet
              </>
            )}
          </span>
        </div>
      );
    case 'approve':
      return (
        <div className="s">
          {by}
          <span>#{head?.number} waits for a maintainer to approve it</span>
        </div>
      );
    case 'running': {
      if (!head) return <div className="s">{by}</div>;
      const share = head.steps_total ? head.steps_ok / head.steps_total : 0;
      const queued = head.status === 'pending';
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
    case 'green':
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
  onRestart,
}: {
  p: PullView;
  tone: MoveTone;
  action: RowAction | undefined;
  onRestart: (p: PullView) => void;
}) {
  const m = nextMove(p);
  const head = p.head;
  const cls = 'btn sm mv mv-' + tone;
  if (action?.t === 'busy')
    return (
      <span className="who" aria-live="polite">
        Restarting…
      </span>
    );
  if (action?.t === 'done')
    return (
      <Link
        className={cls}
        to="/r/$owner/$repo/p/$number"
        params={{ ...repoParams(p.repo), number: String(action.number) }}
        data-testid="restarted"
      >
        Restarted: #{action.number}
      </Link>
    );
  if (action?.t === 'error')
    return (
      <span className="who err" role="alert" title={action.message}>
        Not restarted
      </span>
    );
  switch (m.t) {
    case 'cause': {
      const step = head?.failed_steps?.find((s) => s.cause) ?? head?.failed_steps?.[0];
      return (
        <Link
          className={cls + ' solid'}
          to="/r/$owner/$repo/p/$number"
          params={{ ...repoParams(p.repo), number: String(head!.number) }}
          search={{ step: step?.id }}
          data-testid="open-cause"
        >
          {m.label}
        </Link>
      );
    }
    case 'error':
      // the pipeline's page, whose overview tells its errors
      return (
        <Link
          className={cls + ' solid'}
          to="/r/$owner/$repo/p/$number"
          params={{ ...repoParams(p.repo), number: String(head!.number) }}
          data-testid="open-error"
        >
          {m.label}
        </Link>
      );
    case 'restart':
      return (
        <button type="button" className={cls} onClick={() => onRestart(p)} data-testid="restart-failed">
          <Icon name="restart" size={14} />
          {m.label}
        </button>
      );
    case 'run':
      // no API starts a run yet: the old UI's manual run, on the pull request's branch
      return (
        <a className={cls} href={`${APP_BASE}legacy/repos/${p.repo_id}/manual`} title="Start a run in the old UI">
          {m.label}
          <Icon name="ext" size={13} />
        </a>
      );
    case 'approve':
      return (
        <a
          className={cls}
          href={`${APP_BASE}legacy/repos/${p.repo_id}/pipeline/${head?.number ?? ''}`}
          title="Approve in the old UI"
        >
          {m.label}
          <Icon name="ext" size={13} />
        </a>
      );
    default:
      return (
        <span className={'who' + (p.bucket === 'running' ? ' run' : p.bucket === 'green' ? ' ok' : '')}>{m.label}</span>
      );
  }
}
