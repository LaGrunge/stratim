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

// A pull request in the list of them all: whose it is and for how long it is
// so, its state, what it is, what CI says of it in one line, what it waits for,
// its branches where there is room, and its checks. Opened, its details follow
// under it. The moves are told here and made on Actions.
import { memo } from 'react';
import { Link } from '@tanstack/react-router';
import type { Pipeline, PullCheck } from '../../lib/api/types';
import { human, KIND_WORD } from '../../lib/model/words';
import { kindOf } from '../../lib/model/kind';
import { etaLeft, MAX_LISTED_CHECKS, SORT_META, STATE_META, type PullItem } from '../../lib/model/pullList';
import { type PullSort } from '../../lib/model/pullsSearch';
import type { HeadLine } from '../../lib/model/pulls';
import { elseOf, reminderOf, waitOf, type PullWait } from '../../lib/model/pullWaits';
import { isReady, READY, readyWhy } from '../../lib/model/ready';
import { shortAge } from '../../lib/time';
import { Avatar } from '../avatar';
import { FailingRun } from '../FailingRun';
import { Glyph, Icon } from '../glyphs';
import { RepoName, RepoTag } from '../RepoTag';
import { pullLink } from '../../lib/links';
import { openRow, PullTitle, RowTickets, Title } from '../PullTitle';
import { PullDetails } from './PullDetails';
import { Reviewers, ThreadsMark } from './ReviewMarks';
import { WaitsFor } from './WaitsFor';

/** Checks that fit in their column; the worst are first, the title tells the others. */
const CHECKS_SHOWN = 7;

export const PullsRow = memo(function PullsRow({
  it,
  me,
  names,
  now,
  readAt,
  sort,
  mayApprove,
  base,
  selected,
  open,
  onToggle,
}: {
  it: PullItem;
  me: string | undefined;
  /** of the repositories with one tag between them (sameTagged) */
  names: ReadonlyMap<string, string>;
  now: number;
  /** when the list was read, for what counts down from then: a running one's only */
  readAt: number;
  sort: PullSort;
  /** its run waits for the user to approve it */
  mayApprove: boolean;
  /** the default branch of its repository, once it is known */
  base: string | undefined;
  selected: boolean;
  open: boolean;
  onToggle: (key: string) => void;
}) {
  const { p } = it;
  // by the state of CI it is told how long each waits: another age beside that would confuse
  const { time, column } = SORT_META[sort];
  const age = sort === 'ci' ? '' : shortAge(p[time], now);
  const waits = waitOf(p, me, mayApprove);
  const says = alsoSays(waits, me);
  const also = says ? (
    <span className="also" title={says}>
      {says}
    </span>
  ) : undefined;
  return (
    <div
      className={'it' + (selected ? ' sel' : '') + (open ? ' open' : '')}
      data-pull={it.key}
      data-testid={'pull-' + p.number}
      aria-current={selected ? 'true' : undefined}
    >
      <div className="rw" onClick={openRow}>
        <div className="au">
          <Avatar login={it.author} me={me} size={28} src={it.avatar} />
          <div className="wo">
            <div className="nm" title={it.author}>
              {it.author}
            </div>
            <div className="un">
              {age && (
                <span className="ag" title={column}>
                  {age}
                </span>
              )}
              {!!p.reviewers?.length && <Reviewers of={p.reviewers} me={me} />}
            </div>
          </div>
        </div>
        <Glyph kind={it.kind} size={16} label={it.state ? STATE_META[it.state].label : p.bucket} />
        <span className="id">
          <RepoTag repo={p.repo} />#{p.number}
        </span>
        <div className="m">
          <div className="a">
            {base && it.target && it.target !== base ? (
              <>
                <RowTickets of={p.tickets ?? []} />
                <span className="tw">
                  <Link {...pullLink(p.repo, p.number)} className="tt ph-clamp" title={p.title}>
                    <Title p={p} />
                  </Link>
                  <span className="df into" title={'into ' + it.target}>
                    → {it.target}
                  </span>
                </span>
              </>
            ) : (
              <PullTitle p={p} to={pullLink(p.repo, p.number)} />
            )}
            {p.draft && <span className="df">draft</span>}
            <ThreadsMark n={p.threads_open} />
          </div>
          {it.line.t === 'failing' && p.head ? (
            <FailingRun line={it.line} head={p.head} eta={etaLeft(p.head.eta_s, readAt, now)} also={also}>
              <RepoName repo={p.repo} names={names} />
            </FailingRun>
          ) : (
            <div className="s">
              <RepoName repo={p.repo} names={names} />
              {isReady(p) && (
                <span className="rdy" title={readyWhy(p)} data-testid="ready">
                  {READY}
                </span>
              )}
              <Says it={it} readAt={readAt} now={now} />
              {also}
            </div>
          )}
        </div>
        <WaitsFor w={waits} now={now} />
        <div className="br">
          <div title={it.source}>{it.source}</div>
          {it.target && (
            <div className="to">
              <span title={'into ' + it.target}>→ {it.target}</span>
            </div>
          )}
        </div>
        <div>
          <Checks checks={p.workflows} />
          <div className="sh">
            {it.sha.slice(0, 7)}
            {p.attempt > 1 && ` · try ${p.attempt}`}
          </div>
        </div>
        {age && <span className="ag r">{age}</span>}
        <button
          type="button"
          className="xp"
          aria-expanded={open}
          aria-label={`Details of #${p.number}`}
          onClick={() => onToggle(it.key)}
        >
          <Icon name="chev-d" />
        </button>
      </div>
      {open && <PullDetails it={it} w={waits} me={me} now={now} />}
    </div>
  );
});

/** What else stands in its way, and whose the reminder is; empty when nothing does. */
function alsoSays(w: PullWait, me: string | undefined): string {
  const words = elseOf(w, me);
  return [words.length ? 'also ' + words.join(', ') : '', reminderOf(w.p, me)].filter(Boolean).join(' · ');
}

function Checks({ checks }: { checks: readonly PullCheck[] }) {
  const word = (w: PullCheck) => {
    const k = kindOf(w.status);
    return `${w.name}: ${k === 'unknown' ? w.status : KIND_WORD[k]}`;
  };
  if (!checks.length)
    return (
      <div className="ck">
        <Glyph kind="skip" label="No checks ran" />
      </div>
    );
  const shown = checks.length > CHECKS_SHOWN ? checks.slice(0, CHECKS_SHOWN - 1) : checks;
  const rest = checks.slice(shown.length).map(word);
  if (checks.length >= MAX_LISTED_CHECKS) rest.push(`These are the first ${MAX_LISTED_CHECKS}, the worst.`);
  return (
    <div className="ck">
      {shown.map((w, i) => (
        // a matrix gives several checks one name
        <span key={i} title={word(w)}>
          <Glyph kind={kindOf(w.status)} label={word(w)} />
        </span>
      ))}
      {rest.length > 0 && (
        <span className="i3" title={rest.join('\n')}>
          …
        </span>
      )}
    </div>
  );
}

/** What CI says of the head, in one line. */
function Says({ it, readAt, now }: { it: PullItem; readAt: number; now: number }) {
  const { line } = it;
  const head = it.p.head;
  if (!head && it.p.also?.includes('ci_outdated'))
    return (
      <span className="cl" title="The last run was on an older commit">
        no build of this commit
      </span>
    );
  if (!head) return <span>{line.t === 'norun' ? 'No run on the head commit yet' : it.p.bucket}</span>;
  switch (line.t) {
    case 'error':
      return (
        <>
          <span className="cl bad">{line.word === 'failed' ? 'Failed' : 'Did not run'}</span>
          <span className="mono why ph-clamp" title={line.error}>
            {line.error}
          </span>
        </>
      );
    case 'failed':
      return <Failure {...line} />;
    case 'red':
      return <span>#{head.number} failed, cause not found yet</span>;
    case 'stopped':
      return <span>{line.text}</span>;
    case 'approve':
      return <span>#{head.number} waits for a maintainer to approve it</span>;
    case 'queued':
      return <span>#{head.number} waits for an agent</span>;
    case 'running':
      return <Progress head={head} readAt={readAt} now={now} />;
    case 'passed':
      return <span>Passed in #{head.number}</span>;
    default:
      return (
        <span>
          #{head.number} {head.status}
        </span>
      );
  }
}

function Failure({ step, cause, more }: Extract<HeadLine, { t: 'failed' }>) {
  const path = `${step.workflow} › ${step.name}`;
  return (
    <>
      <Glyph kind="cause" />
      <span className="cl">{cause?.kind ?? (step.exit_code === undefined ? 'failed' : `exit ${step.exit_code}`)}</span>
      <span className={'mono path' + (cause ? ' opt' : '')}>{path}</span>
      <span className="why ph-clamp" title={cause ? `${path}: ${cause.title}` : path}>
        {cause ? cause.title : 'cause not found yet'}
      </span>
      {more && <span className="more">{more}</span>}
    </>
  );
}

function Progress({ head, readAt, now }: { head: Pipeline; readAt: number; now: number }) {
  const share = head.steps_total ? head.steps_ok / head.steps_total : 0;
  const eta = etaLeft(head.eta_s, readAt, now);
  return (
    <>
      <span>
        {head.steps_ok} of {head.steps_total} steps passed
      </span>
      <span className="pb" aria-hidden="true">
        <i style={{ width: `${Math.round(share * 100)}%` }} />
      </span>
      {eta > 0 && <span>ETA {human(eta).replace(/ \d+s$/, '')}</span>}
      {head.steps_failed > 0 && <span className="bad">{head.steps_failed} failed already</span>}
    </>
  );
}
