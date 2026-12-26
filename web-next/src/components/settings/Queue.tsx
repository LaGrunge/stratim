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
// What waits in the queue of the server and why, in the words the page of a
// pipeline has, and what runs where. An admin pauses it here, and puts a pipeline first.
import { Fragment, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { first, setPaused, type QueueWent } from '../../lib/api/queue';
import { isShut, queueQ } from '../../lib/api/queueRead';
import type { QueueRun, QueueRunning, QueueView, QueueWait } from '../../lib/api/types';
import { count } from '../../lib/format';
import { useClock } from '../../lib/hooks';
import { tellLost } from '../../lib/left';
import { runLink, workflowLink } from '../../lib/links';
import { ago } from '../../lib/model/days';
import { repoName } from '../../lib/model/kind';
import { freeWord, inOrder, isOf, isStuck, keyed, leftOut, namesOf, sinceWord, whereWord } from '../../lib/model/queue';
import { ignoreSecondClick } from '../../lib/secondClick';
import { ownSettingsLink } from '../../lib/settingsLinks';
import { Find } from '../filters/Find';
import { WaitPlace } from '../pipeline/WaitPlace';
import { Why } from '../SignedOut';
import { Unread } from '../Unread';
import { Ask } from './Ask';
import { SectionHead } from './Frame';
import './Held.css';
import './Queue.css';

/** So many rows of a list at first, and more with each press: a long queue does not hold the page up. */
const SOME = 50;
/** With fewer rows there is nothing to search. */
const MANY = 8;
/** At most so many workflows of a row are named till the others are asked for. */
const NAMED = 3;

export default function Queue() {
  const read = useQuery(queueQ(true));
  if (isShut(read.error))
    return (
      <section>
        <Head />
        <div className="card unread" role="alert">
          <p>
            <b>You are no admin of the server any more.</b> Only they see its queue.
          </p>
        </div>
      </section>
    );
  if (read.data) return <Card q={read.data} at={read.dataUpdatedAt} old={!!read.error} />;
  return (
    <section>
      <Head />
      {read.error && !read.isFetching ? (
        <Unread title="The queue could not be read." error={read.error} onRetry={() => void read.refetch()} />
      ) : (
        <div className="card wait" aria-busy="true" />
      )}
    </section>
  );
}

const Head = ({ action }: { action?: ReactNode }) => (
  <SectionHead title="Queue" action={action}>
    What waits and why, and what runs, over all repositories.
  </SectionHead>
);

/** What is done: to the queue, or with a pipeline. */
type Doing = 'pause' | 'resume' | number;
type Failed = Extract<QueueWent, { is: 'failed' }> & { of: Doing; what: string };

function Card({ q, at, old }: { q: QueueView; at: number; old: boolean }) {
  const qc = useQueryClient();
  const clock = useClock(10_000);
  // its times are of the server, whatever the clock of this machine is
  const now = clock - at + Date.parse(q.now);
  const [asked, setAsked] = useState(false);
  const [doing, setDoing] = useState<Doing>();
  const [failed, setFailed] = useState<Failed>();
  const [went, setWent] = useState<{ text: string; paused?: boolean }>();
  // that it was paused is no news once somebody let it go on
  const said = went && (went.paused ?? q.paused) === q.paused ? went.text : '';
  const busy = doing !== undefined;
  const sending = useRef(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);

  const card = useRef<HTMLDivElement>(null);
  const pause = useRef<HTMLButtonElement>(null);
  /** what had the focus may be gone: the button of the queue, or the card, gets it */
  const next = useRef<'pause' | 'card'>(undefined);
  useEffect(() => {
    if (!next.current || asked || busy) return;
    const to = next.current === 'pause' ? (pause.current ?? card.current) : card.current;
    next.current = undefined;
    if (!document.activeElement || document.activeElement === document.body) to?.focus({ preventScroll: true });
  }, [asked, busy, q]);

  /** One at a time; how it went is told over the page that is open by then, if this one is left. */
  const does = async (of: Doing, called: string, what: string, does: () => Promise<QueueWent>, done: string) => {
    if (sending.current) return;
    sending.current = true;
    setDoing(of);
    setFailed(undefined);
    setWent(undefined);
    const how = await does();
    sending.current = false;
    if (!alive.current) {
      if (how.is === 'failed')
        tellLost({ at: 'server', name: 'Server', section: 'queue', title: called, known: how.known, why: how.why });
      return;
    }
    setDoing(undefined);
    if (how.is === 'failed') return setFailed({ ...how, of, what });
    // the button is another one now
    ignoreSecondClick();
    next.current = typeof of === 'number' ? 'card' : 'pause';
    setAsked(false);
    setWent({
      text: how.is === 'none' ? `Nothing of ${called} waits any more.` : done,
      paused: typeof of === 'number' ? undefined : of === 'pause',
    });
  };
  const turn = (to: boolean) =>
    void does(
      to ? 'pause' : 'resume',
      'The queue',
      to ? 'paused' : 'resumed',
      () => setPaused(qc, to),
      to ? 'The queue is paused.' : 'The queue runs again.',
    );
  const put = (w: QueueWait) => {
    const called = `${repoName(w.repo)} #${w.pipeline}`;
    const done = `${called} is first: all that waits of it is handed out before the rest.`;
    void does(w.pipeline_id, called, 'put first', () => first(qc, w.pipeline_id), done);
  };
  const keep = () => {
    next.current = 'pause';
    setAsked(false);
    setFailed(undefined);
  };
  // somebody else paused it meanwhile, or let it go on
  useEffect(() => {
    if (sending.current) return;
    if (q.paused) setAsked(false);
    setFailed((was) => (typeof was?.of === 'number' ? was : undefined));
  }, [q.paused]);

  const told = failed && (
    <>
      <b>
        {failed.known
          ? `${typeof failed.of === 'number' ? 'The pipeline' : 'The queue'} was not ${failed.what}.`
          : `It is not known whether ${typeof failed.of === 'number' ? 'the pipeline' : 'the queue'} was ${failed.what}.`}
      </b>{' '}
      <Why text={failed.why} />
    </>
  );

  const [typed, setTyped] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const [showsAfter, setShowsAfter] = useState(false);
  const lists = useMemo(() => {
    const wait = (w: QueueWait) =>
      isOf(typed, ...w.workflows.map((x) => x.name), w.repo, `#${w.pipeline}`, ...(w.labels ?? []), w.waiting?.title);
    return {
      waits: keyed(inOrder(q.waits, now).filter(wait)),
      after: keyed(q.after_others.filter(wait)),
      runs: keyed(
        q.runs.filter((r) =>
          isOf(typed, r.repo, `#${r.pipeline}`, ...r.workflows.flatMap((w) => [w.name, w.agent, ...(w.labels ?? [])])),
        ),
      ),
    };
  }, [q, now, typed]);
  const narrowed = !!typed.trim();
  const free = freeWord(q);
  const row = ([key, w]: [string, QueueWait]) => (
    <Wait
      key={key}
      w={w}
      now={now}
      paused={q.paused}
      busy={busy}
      doing={doing === w.pipeline_id}
      onFirst={() => put(w)}
    />
  );
  return (
    <section>
      <Head
        action={
          !q.paused && (
            <button
              type="button"
              className="btn"
              ref={pause}
              aria-expanded={asked}
              aria-disabled={busy}
              onClick={() => {
                if (busy) return;
                setFailed(undefined);
                setWent(undefined);
                setAsked(true);
              }}
            >
              Pause the queue…
            </button>
          )
        }
      />
      {q.paused && (
        <div className="card qp" role="region" aria-label="The queue is paused">
          <p>
            <b>The queue is paused.</b> What runs goes on to its end; nothing else starts in any repository, also after
            a restart of the server, until it is resumed.
          </p>
          <button type="button" className="btn pri" ref={pause} aria-disabled={busy} onClick={() => turn(false)}>
            {doing === 'resume' ? 'Resuming…' : 'Resume'}
          </button>
        </div>
      )}
      <div className="card held q" ref={card} tabIndex={-1} data-testid="queue">
        {asked && !q.paused && (
          <div className="qa">
            <Ask
              title="Pause the queue?"
              no="Leave it running"
              yes="Pause it"
              doing="Pausing…"
              busy={busy}
              failed={failed?.of === 'pause' && told}
              onYes={() => turn(true)}
              onNo={keep}
            >
              Nothing more starts in any repository until an admin resumes it, also after a restart of the server.
              {q.running > 0 && ` What runs, ${count(q.running, 'workflow')}, goes on to its end.`}
            </Ask>
          </div>
        )}
        <dl className="qn">
          <Tally n={q.running}>{q.running === 1 ? 'runs' : 'run'}</Tally>
          <Tally n={q.waiting}>{q.waiting === 1 ? 'waits' : 'wait'}</Tally>
          <Tally n={q.after}>after others</Tally>
          <Tally n={free.n}>{free.text}</Tally>
        </dl>
        {(old || narrowed || q.waits.length + q.after_others.length + q.runs.length > MANY) && (
          <div className="h-f">
            <Find
              text={typed}
              label="Find in the queue"
              inputRef={input}
              onText={setTyped}
              onEscape={(i) => (typed ? setTyped('') : i.blur())}
            />
            {old && (
              <span className="er">Could not be read again, read last {ago(new Date(at).toISOString(), clock)}.</span>
            )}
          </div>
        )}
        <Rows
          title="Waiting"
          rows={lists.waits}
          none={narrowed ? 'Nothing that waits is found.' : 'Nothing waits for an agent.'}
          more={narrowed ? 0 : leftOut(q.waiting, q.waits)}
        >
          {row}
        </Rows>
        {!!q.after && (
          <>
            <h3>
              <button
                type="button"
                className="btn sm quiet"
                aria-expanded={showsAfter}
                onClick={() => setShowsAfter(!showsAfter)}
              >
                {showsAfter ? 'Hide' : 'Show'} {q.after === 1 ? 'the one that waits' : `the ${q.after} that wait`} for
                others of the pipeline
              </button>
            </h3>
            {showsAfter && (
              <Rows
                title="After others"
                rows={lists.after}
                none="None of them is found."
                more={narrowed ? 0 : leftOut(q.after, q.after_others)}
              >
                {row}
              </Rows>
            )}
          </>
        )}
        <h3>Running</h3>
        <Rows
          title="Running"
          rows={lists.runs}
          none={narrowed ? 'Nothing that runs is found.' : 'Nothing runs.'}
          more={narrowed ? 0 : leftOut(q.running, q.runs)}
        >
          {([key, r]) => <Run key={key} r={r} />}
        </Rows>
        {told && failed?.of !== 'pause' && (
          <p className="foot h-s bad" role="alert">
            <span>{told}</span>
          </p>
        )}
        {/* heard as its words come: it is there before them */}
        <p className={said ? 'foot h-s' : 'vh'} role="status">
          {said}
        </p>
      </div>
    </section>
  );
}

const Tally = ({ n, children }: { n: number; children: ReactNode }) => (
  <div>
    <dd>{n}</dd>
    <dt>{children}</dt>
  </div>
);

function Rows<T>({
  title,
  rows,
  none,
  more,
  children,
}: {
  title: string;
  rows: readonly T[];
  none: string;
  /** workflows the server tells no row of */
  more: number;
  children: (row: T) => ReactNode;
}) {
  const [shown, setShown] = useState(SOME);
  const rest = rows.length - shown;
  if (!rows.length) return <p className="none">{none}</p>;
  return (
    <>
      <ul aria-label={title}>{rows.slice(0, shown).map(children)}</ul>
      {rest > 0 ? (
        <p className="qm">
          <button type="button" className="btn sm" onClick={() => setShown(shown + SOME)}>
            Show {Math.min(rest, SOME)} more of {rows.length}
          </button>
        </p>
      ) : (
        more > 0 && <p className="qm">{count(more, 'more workflow')} further back.</p>
      )}
    </>
  );
}

/** The repository and the pipeline of a row. */
const Of = ({ of }: { of: Pick<QueueWait, 'repo' | 'pipeline'> }) => (
  <div className="ab">
    <span title={of.repo}>{repoName(of.repo)}</span>{' '}
    {of.pipeline ? (
      <Link className="lnk" {...runLink(of.repo, of.pipeline)} aria-label={`#${of.pipeline} of ${of.repo}`}>
        #{of.pipeline}
      </Link>
    ) : (
      'a deleted pipeline'
    )}
  </div>
);

/** The names of workflows, each with the way to it on the page of the pipeline. */
const Names = ({ of, names }: { of: Pick<QueueWait, 'repo' | 'pipeline'>; names: { pid: number; text: string }[] }) => (
  <b>
    {names.map(({ pid, text }, i) => (
      <Fragment key={pid}>
        {i > 0 && ', '}
        {of.pipeline ? (
          <Link className="wl" {...workflowLink(of.repo, of.pipeline, pid)}>
            {text}
          </Link>
        ) : (
          text
        )}
      </Fragment>
    ))}
  </b>
);

function Wait({
  w,
  now,
  paused,
  busy,
  doing,
  onFirst,
}: {
  w: QueueWait;
  now: number;
  paused: boolean;
  busy: boolean;
  doing: boolean;
  onFirst: () => void;
}) {
  const [all, setAll] = useState(false);
  const why = w.waiting;
  const names = namesOf(w.workflows);
  const stuck = isStuck(w, now);
  const others = why?.reason === 'workflow';
  return (
    <li className={'h-r' + (stuck ? ' bad' : '')}>
      <div className="nm">
        <Names of={w} names={all ? names : names.slice(0, NAMED)} />{' '}
        {names.length > NAMED && (
          <button type="button" className="lnk" aria-expanded={all} onClick={() => setAll(!all)}>
            {all ? 'fewer' : `and ${names.length - NAMED} more`}
          </button>
        )}
        {w.labels && <small>{w.labels.join(', ')}</small>}
      </div>
      <Of of={w} />
      <div className="wh">
        {/* that it is paused is told once, over all */}
        {why && !(paused && why.reason === 'queue_paused') && <b>{why.title}</b>}
        {!why && !others && !paused && 'It is about to start.'}
        {!others && (
          <small>
            {[sinceWord(why?.since, now), !paused && why?.message].filter(Boolean).join(' · ')}
            {stuck && why?.settings_of && (
              <>
                {' '}
                <WaitPlace why={why} owner={w.repo.slice(0, w.repo.lastIndexOf('/'))} />
              </>
            )}
          </small>
        )}
      </div>
      <div className="dos">
        {w.first ? (
          <span className="top">First</span>
        ) : (
          !!w.pipeline && (
            <button
              type="button"
              className="btn sm quiet"
              aria-label={`Put #${w.pipeline} of ${repoName(w.repo)} first`}
              title="All that waits of the pipeline is handed out before the rest"
              aria-disabled={busy}
              onClick={() => !busy && onFirst()}
            >
              {doing ? 'Putting…' : 'Put first'}
            </button>
          )
        )}
      </div>
    </li>
  );
}

const On = ({ w }: { w: QueueRunning }) =>
  w.agent ? (
    <>
      on{' '}
      <Link className="lnk" {...ownSettingsLink('server', 'agents', String(w.agent_id))}>
        {w.agent}
      </Link>
    </>
  ) : (
    'on an agent that is deleted'
  );

/** The workflows of a pipeline that run: told in a row, and each with its agent and labels once it is open. */
function Run({ r }: { r: QueueRun }) {
  const [open, setOpen] = useState(false);
  const names = namesOf(r.workflows);
  const [only] = r.workflows;
  const n = r.workflows.length;
  return (
    <li className="h-r">
      <div className="nm">
        <Names of={r} names={names.slice(0, NAMED)} />
        {names.length > NAMED && <small>and {names.length - NAMED} more</small>}
        {n === 1 && only?.labels && <small>{only.labels.join(', ')}</small>}
      </div>
      <Of of={r} />
      <div className="wh">{n === 1 && only ? <On w={only} /> : `${count(n, 'workflow')} ${whereWord(r)}`}</div>
      <div className="dos">
        {n > 1 && (
          <button
            type="button"
            className="btn sm quiet"
            aria-expanded={open}
            aria-label={`${open ? 'Hide' : 'Show'} the workflows of #${r.pipeline} of ${repoName(r.repo)}`}
            onClick={() => setOpen(!open)}
          >
            {open ? 'Hide' : 'Show'}
          </button>
        )}
      </div>
      {open && n > 1 && (
        <ul className="ea" aria-label={`Running of #${r.pipeline}`}>
          {r.workflows.map((w) => (
            <li key={w.pid}>
              <Names of={r} names={[{ pid: w.pid, text: w.name }]} />
              <span>
                <On w={w} />
              </span>
              {w.labels && <small>{w.labels.join(', ')}</small>}
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}
