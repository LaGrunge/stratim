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

// A pull request in the list of them all: its state, what it is, what CI says
// of it in one line, its branches, author and checks, and since when. Opened,
// its details follow under it. No moves here: those are on Actions and on the
// page of the pull request.
import { memo } from 'react';
import { Link, useNavigate } from '@tanstack/react-router';
import type { Pipeline, PullCheck } from '../../lib/api/types';
import { human, kindOf, repoTag, splitTicket } from '../../lib/model/pipeline';
import { firstCause } from '../../lib/model/pipelines';
import { SORT_META, STATE_META, type PullItem, type PullSort } from '../../lib/model/pullList';
import { shortAge } from '../../lib/time';
import { Avatar } from '../avatar';
import { Glyph, Icon } from '../glyphs';
import { KIND_WORD, pullLink } from './links';
import { PullDetails } from './PullDetails';

/** Checks that fit in their column; the worst are first, the title tells the others. */
const CHECKS_SHOWN = 7;

export const PullsRow = memo(function PullsRow({
  it,
  me,
  now,
  sort,
  selected,
  open,
  onToggle,
}: {
  it: PullItem;
  me: string | undefined;
  now: number;
  sort: PullSort;
  selected: boolean;
  open: boolean;
  onToggle: (key: string) => void;
}) {
  const navigate = useNavigate();
  const { p } = it;
  const [ticket, title] = splitTicket(p.title);
  const toPull = pullLink(p.repo, p.number);
  return (
    <div
      className={'it' + (selected ? ' sel' : '') + (open ? ' open' : '')}
      data-pull={it.key}
      data-testid={'pull-' + p.number}
      aria-current={selected ? 'true' : undefined}
    >
      <div
        className="rw"
        onClick={(e) => {
          // the row opens the pull request; its links and its button do their own
          if ((e.target as HTMLElement).closest('a,button')) return;
          void navigate(toPull);
        }}
      >
        <Glyph kind={it.kind} size={16} label={it.state ? STATE_META[it.state].label : p.bucket} />
        <span className="id">
          <span className={'tag' + (repoTag(p.repo) === 'col' ? '' : ' n')} title={p.repo}>
            {repoTag(p.repo)}
          </span>
          #{p.number}
        </span>
        <div className="m">
          <div className="a">
            <Link {...toPull} className="tt" title={p.title}>
              {ticket && <span className="k">{ticket} </span>}
              {title}
            </Link>
            {p.draft && <span className="df">draft</span>}
          </div>
          <div className="s">
            <Says it={it} />
          </div>
        </div>
        <div className="br">
          <div title={it.source}>{it.source}</div>
          {it.target && (
            <div className="to" title={'into ' + it.target}>
              → {it.target}
            </div>
          )}
        </div>
        <div className="au">
          <Avatar login={it.author} me={me} size={24} src={it.avatar} />
          <span className="nm">{it.author}</span>
        </div>
        <div>
          <Checks checks={p.workflows} />
          <div className="sh">
            {it.sha.slice(0, 7)}
            {p.attempt > 1 && ` · try ${p.attempt}`}
          </div>
        </div>
        <span className="ag">{shortAge(p[SORT_META[sort].time], now)}</span>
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
      {open && <PullDetails it={it} now={now} />}
    </div>
  );
});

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
  const rest = checks.slice(shown.length);
  return (
    <div className="ck">
      {shown.map((w) => (
        <span key={w.name} title={word(w)}>
          <Glyph kind={kindOf(w.status)} label={word(w)} />
        </span>
      ))}
      {rest.length > 0 && (
        <span className="i3" title={rest.map(word).join('\n')}>
          …
        </span>
      )}
    </div>
  );
}

/** What CI says of the head, in one line. */
function Says({ it }: { it: PullItem }) {
  const head = it.p.head;
  if (!head) return <span>{it.state === 'norun' ? 'No run on the head commit yet' : it.p.bucket}</span>;
  if (it.configError)
    return (
      <>
        <span className="cl bad">Config error</span>
        <span className="mono why" title={it.configError}>
          {it.configError}
        </span>
      </>
    );
  switch (it.state) {
    case 'failing':
      return <Failure head={head} />;
    case 'stopped':
      return (
        <span>
          #{head.number} was {head.status === 'killed' ? 'stopped' : head.status} before it finished
        </span>
      );
    case 'approve':
      return <span>#{head.number} waits for a maintainer to approve it</span>;
    case 'running':
      return <Progress head={head} />;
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

function Failure({ head }: { head: Pipeline }) {
  const first = firstCause(head);
  if (!first)
    return head.error ? (
      <>
        <span className="cl bad">Failed</span>
        <span className="mono why" title={head.error}>
          {head.error}
        </span>
      </>
    ) : (
      <span>#{head.number} failed, cause not found yet</span>
    );
  const { step, cause, more } = first;
  const path = `${step.workflow} › ${step.name}`;
  return (
    <>
      <Glyph kind="cause" />
      <span className="cl">{cause?.kind ?? (step.exit_code === undefined ? 'failed' : `exit ${step.exit_code}`)}</span>
      <span className={'mono path' + (cause ? ' opt' : '')}>{path}</span>
      <span className="why" title={cause ? `${path}: ${cause.title}` : path}>
        {cause ? cause.title : 'cause not found yet'}
      </span>
      {more > 0 && <span className="more">+{more} more</span>}
    </>
  );
}

function Progress({ head }: { head: Pipeline }) {
  if (kindOf(head.status) === 'pend') return <span>#{head.number} waits for an agent</span>;
  const share = head.steps_total ? head.steps_ok / head.steps_total : 0;
  return (
    <>
      <span>
        {head.steps_ok} of {head.steps_total} steps passed
      </span>
      <span className="pb" aria-hidden="true">
        <i style={{ width: `${Math.round(share * 100)}%` }} />
      </span>
      {head.eta_s ? <span>ETA {human(head.eta_s).replace(/ \d+s$/, '')}</span> : null}
      {head.steps_failed > 0 && <span className="bad">{head.steps_failed} failed already</span>}
    </>
  );
}
