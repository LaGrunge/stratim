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

// The agents of a level: which is at work, which is silent or turned off, and what
// each runs. Those of the autoscaler come and go by themselves: they stand apart,
// a line for each pool till it is opened.
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useRouterState } from '@tanstack/react-router';
import { addAgent, changeAgent, deleteAgent, type AgentWent } from '../../lib/api/agents';
import type { Place } from '../../lib/api/held';
import type { Agent } from '../../lib/api/types';
import { count } from '../../lib/format';
import { useClock } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { tellLost } from '../../lib/left';
import { runLink } from '../../lib/links';
import {
  apart,
  draftOf,
  faultsOf,
  labelsWord,
  machineWord,
  matches,
  nameOf,
  nowWord,
  fieldsOf,
  poolWord,
  runsWord,
  standOf,
  stateMore,
  stateWord,
  sumWord,
  typedOf,
  type AgentDraft,
  type Pool,
} from '../../lib/model/agents';
import { awayWord, isAway } from '../../lib/model/agentsMark';
import { repoName } from '../../lib/model/kind';
import type { Level } from '../../lib/model/settings';
import { ignoreSecondClick } from '../../lib/secondClick';
import { ONLY, orgSettingsLink, settingsLink } from '../../lib/settingsLinks';
import { Item } from '../crons/CronMenu';
import { Find } from '../filters/Find';
import { Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { Sheet, SheetHead } from '../Sheet';
import { Unread } from '../Unread';
import type { AgentFormProps } from './AgentForm';
import { AgentToken } from './AgentToken';
import { SectionHead } from './Frame';
import type { HeldProps } from './HeldCard';
import { Bar, Question, RowMenu } from './HeldParts';
import { useAgents } from './level';
import { OnlyOwn } from './OnlyOwn';
import './Held.css';
import './Agents.css';

const AgentForm = lazyPart<AgentFormProps>(
  'The form could not be shown.',
  () => import('./AgentForm'),
  <p className="fm" aria-busy="true" />,
);

/** With fewer there is nothing to search. */
const MANY = 8;
/** A pool of no more is open from the start. */
const FEW = 3;

const about = (level: Level, name: string) =>
  level === 'server'
    ? 'Machines that run the pipelines. One of the server runs those of every repository, one of an organization or a user only theirs.'
    : level === 'org'
      ? `Machines that run the pipelines of the repositories of ${name} only.`
      : 'Machines that run the pipelines of your own repositories only.';

export default function Agents({ level, name }: HeldProps) {
  const { place, read, may, refused } = useAgents(level, name, true);
  const text = about(level, name);
  if (refused || !may || !read.data || !place)
    return (
      <section>
        <SectionHead title="Agents">{text}</SectionHead>
        {refused ? (
          <p className="ro">
            <Icon name="how" size={14} />
            Only admins of the organization see its agents.
          </p>
        ) : !may && place ? (
          <p className="ro">
            <Icon name="how" size={14} />
            On this server only its admins add agents.
          </p>
        ) : read.error && !read.isFetching ? (
          <Unread title="The agents could not be read." error={read.error} onRetry={() => void read.refetch()} />
        ) : (
          <div className="card wait" aria-busy="true" />
        )}
      </section>
    );
  return <Card level={level} name={name} place={place} all={read.data.items} text={text} old={!!read.error} />;
}

type Failed = Extract<AgentWent, { is: 'failed' }>;
interface Asked {
  id: number;
  what: 'delete' | 'off';
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

function Card({
  level,
  name,
  place,
  all,
  text,
  old,
}: HeldProps & { place: Place; all: readonly Agent[]; text: string; old: boolean }) {
  const qc = useQueryClient();
  const layout = useLayout();
  const phone = layout === 'phone';
  const now = useClock(10_000);
  const by = (id: number | undefined) => all.find((a) => a.id === id);

  /** the one its form is of, as it was opened; a new one has none */
  const [open, setOpen] = useState<{ was?: Agent }>();
  const [draft, setDraft] = useState<AgentDraft>(() => draftOf());
  const [start, setStart] = useState(draft);
  /** closed, with what is typed kept */
  const [aside, setAside] = useState(false);
  /** Save was pressed: what is wrong is told from then on */
  const [tried, setTried] = useState(0);
  const [went, setWent] = useState<AgentWent>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const [asked, setAsked] = useState<Asked>();
  const [said, setSaid] = useState('');
  /** what went wrong with one that has no form and no question open */
  const [failed, setFailed] = useState<Failed & { of: string }>();
  /** just added: its token is what comes next */
  const [made, setMade] = useState<{ id: number; name: string }>();
  const [aimed, setAimed] = useState<number>();
  const dirty = !!open && !same(typedOf(draft), typedOf(start));
  // one form at a time: what is typed in it is not lost to another
  const still = dirty || busy;
  const of = by(open?.was?.id);
  const faults = faultsOf(draft);

  const card = useRef<HTMLDivElement>(null);
  /** what gets the focus when what had it is gone: a row by its id, else the list */
  const next = useRef<number>(undefined);
  const rowOf = (id: number) => card.current?.querySelector<HTMLElement>(`[data-agent="${id}"]`);
  useEffect(() => {
    if (next.current === undefined || (open && !aside) || asked) return;
    const row = rowOf(next.current);
    next.current = undefined;
    const has = document.activeElement;
    if (has && has !== document.body && !has.matches('.h-l')) return;
    (row?.querySelector<HTMLElement>('.dos button') ?? card.current?.querySelector<HTMLElement>('.h-l'))?.focus();
  }, [open, aside, asked, all, made]);

  const quiet = () => {
    setWent(undefined);
    setFailed(undefined);
    setSaid('');
  };
  const show = (was?: Agent) => {
    next.current = undefined;
    const from = draftOf(was);
    setStart(from);
    setDraft(from);
    setOpen({ was });
    setAside(false);
    setTried(0);
    setAsked(undefined);
    setMade(undefined);
    quiet();
  };
  const close = () => {
    if (sending.current) return;
    next.current = open?.was?.id ?? 0;
    setOpen(undefined);
    setAside(false);
    setWent(undefined);
  };
  const putAside = () => {
    if (!dirty && !busy) return close();
    next.current = 0;
    setAside(true);
  };

  const alive = useRef(true);
  /** another page was asked for meanwhile */
  const going = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);
  /** One change at a time; how it went is told over the page that is open by then, if this one is left. */
  const does = async (called: string, what: () => Promise<AgentWent>) => {
    if (sending.current) return undefined;
    sending.current = true;
    setBusy(true);
    quiet();
    const r = await what();
    sending.current = false;
    if ((!alive.current || going.current) && r.is !== 'done')
      tellLost({
        at: level,
        name,
        section: 'agents',
        title: called,
        known: r.is === 'failed' ? r.known : true,
        why:
          r.is === 'failed' ? r.why : r.is === 'gone' ? 'It was deleted meanwhile.' : 'Somebody else changed it too.',
      });
    going.current = false;
    if (!alive.current) return undefined;
    setBusy(false);
    return r;
  };

  const save = async () => {
    if (sending.current || !open) return;
    if (faults.name || faults.filters) return setTried((n) => n + 1);
    const to = typedOf(draft);
    const { was } = open;
    const r = await does(to.name, () => (was ? changeAgent(qc, place, was, to) : addAgent(qc, place, to)));
    if (!r) return;
    if (r.is !== 'done') {
      setWent(r);
      // from here on it is a change of the one there is now
      if (r.is === 'met') setOpen({ was: r.now });
      return;
    }
    close();
    if (was) setSaid(`${to.name} is saved.`);
    else if (r.id) {
      next.current = undefined;
      setMade({ id: r.id, name: to.name });
    }
  };
  const turn = async (a: Agent, off: boolean) => {
    const called = nameOf(a);
    const r = await does(called, () => changeAgent(qc, place, a, { no_schedule: off }));
    if (!r) return;
    if (r.is === 'failed') {
      if (!asked) setFailed({ ...r, of: called });
      return setWent(r);
    }
    // the button is another one now
    ignoreSecondClick();
    if (asked) next.current = a.id;
    setAsked(undefined);
    setSaid(
      r.is === 'gone'
        ? `${called} was deleted meanwhile.`
        : off
          ? `${called} is turned off: it is given no more work${a.running ? ', and ends what it runs' : ''}.`
          : `${called} is turned on.`,
    );
  };
  const remove = async (a: Agent) => {
    const r = await does(nameOf(a), () => deleteAgent(qc, place, a.id));
    if (!r) return;
    if (r.is === 'failed') return setWent(r);
    next.current = 0;
    setAsked(undefined);
    if (made?.id === a.id) setMade(undefined);
    setSaid(`${nameOf(a)} is deleted.`);
  };
  const ask = (a: Agent, what: Asked['what']) => {
    if (still) return;
    next.current = undefined;
    setOpen(undefined);
    quiet();
    setAsked({ id: a.id, what });
  };
  const keep = () => {
    if (busy) return;
    next.current = asked?.id;
    setAsked(undefined);
    setWent(undefined);
  };
  // the one it is asked of is gone by itself
  const lost = !!asked && !busy && !by(asked.id);
  useEffect(() => {
    if (!lost) return;
    next.current = 0;
    setAsked(undefined);
    setSaid('It is gone already.');
  }, [lost]);

  // the one the address names, or a new one (?new), once for each address
  const hash = useRouterState({ select: (s) => s.location.hash });
  const fresh = useRouterState({ select: (s) => 'new' in s.location.search });
  const led = useRef<string>(undefined);
  useEffect(() => {
    const to = `${fresh}#${hash}`;
    if (led.current === to) return;
    led.current = to;
    if (still) return;
    if (fresh && !hash) return show();
    const id = Number(hash);
    if (!hash || !Number.isInteger(id)) return;
    if (by(id)) setAimed(id);
    else setSaid('The agent this address is of is not here any more.');
  }, [hash, fresh]);
  useEffect(() => {
    if (aimed) rowOf(aimed)?.scrollIntoView({ block: 'nearest' });
  }, [aimed]);
  const token = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!made) return;
    token.current?.scrollIntoView({ block: 'nearest' });
    // a sheet that closes gives the focus back after this
    const t = setTimeout(() => token.current?.querySelector('button')?.focus({ preventScroll: true }));
    return () => clearTimeout(t);
  }, [made]);
  useEffect(() => {
    // on a phone it is in a sheet, beside the card
    if (tried) document.querySelector<HTMLElement>('.stg .fm [aria-invalid="true"]')?.focus();
  }, [tried]);

  const live = useRef({ dirty, busy });
  useEffect(() => void (live.current = { dirty, busy }));
  const holds = useCallback(() => live.current.dirty, []);
  const leaves = useCallback(({ current, next: to }: { current: { pathname: string }; next: { pathname: string } }) => {
    const away = current.pathname !== to.pathname;
    if (away && live.current.busy) going.current = true;
    return away && live.current.dirty && !live.current.busy;
  }, []);
  const leaving = useBlocker({ shouldBlockFn: leaves, enableBeforeUnload: holds, withResolver: true });

  const [typed, setTyped] = useState('');
  const [onlyAway, setOnlyAway] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const away = all.filter(isAway);
  const narrowed = !!typed.trim() || (onlyAway && !!away.length);
  const { own, pools } = useMemo(() => apart(all), [all]);
  const isShown = (a: Agent) =>
    a.id === aimed ||
    a.id === asked?.id ||
    a.id === open?.was?.id ||
    (matches(a, typed) && (!onlyAway || !away.length || isAway(a)));

  const [runs, setRuns] = useState<readonly number[]>([]);
  const toggle = (id: number) => setRuns((is) => (is.includes(id) ? is.filter((x) => x !== id) : [...is, id]));

  const formTitle = open?.was ? nameOf(open.was) : 'Add an agent';
  const form = open && !aside && (
    <AgentForm
      title={formTitle}
      place={place}
      of={of}
      gone={!!open.was && !of}
      draft={draft}
      set={(to) => {
        // what is typed while it is saved would not be in it
        if (sending.current) return;
        setWent(undefined);
        setDraft((d) => ({ ...d, ...to }));
      }}
      faults={tried ? faults : {}}
      busy={busy}
      told={went && <How went={went} fresh={!open.was} />}
      onSave={() => void save()}
      onCancel={close}
      onAside={putAside}
    />
  );

  const line = (a: Agent) => {
    if (!phone && !aside && open?.was?.id === a.id) return <li key={a.id}>{form}</li>;
    const called = nameOf(a);
    const labels = labelsWord(a);
    const more = stateMore(a, now);
    const taken = runsWord(a);
    const unfolded = runs.includes(a.id);
    const what = asked?.id === a.id ? asked.what : undefined;
    const turnIt = () => (a.pool && !a.turned_off ? ask(a, 'off') : void turn(a, !a.turned_off));
    return (
      <li key={a.id} className={'h-r a-r' + (a.id === aimed ? ' aim' : '')} data-agent={a.id}>
        <div className="nm">
          <Link
            {...settingsLink(level, name, 'agents', String(a.id))}
            replace
            resetScroll={false}
            hashScrollIntoView={false}
            title="The address of this one"
          >
            {called}
          </Link>
          {a.org && level === 'server' && (
            <small>
              {a.org.name ? (
                <>
                  only for{' '}
                  <Link className="lnk" {...orgSettingsLink(a.org.name, 'agents')}>
                    {a.org.name}
                  </Link>
                </>
              ) : (
                'only for an organization that is deleted'
              )}
            </small>
          )}
          {labels && <small>{labels}</small>}
        </div>
        <div className="ab">
          {machineWord(a)}
          {a.version && <small>version {a.version}</small>}
        </div>
        <div className={'st s-' + standOf(a)}>
          <b>
            <i aria-hidden="true" />
            {stateWord(a, now)}
          </b>
          {taken ? (
            <button type="button" className="lnk" aria-expanded={unfolded} onClick={() => toggle(a.id)}>
              {taken}
            </button>
          ) : (
            more && <small>{more}</small>
          )}
        </div>
        <div className="dos">
          {layout === 'wide' && (
            <button
              type="button"
              className="btn sm quiet"
              aria-label={`Edit ${called}`}
              aria-disabled={still}
              title={still ? 'Save what is typed first, or cancel it.' : undefined}
              onClick={() => !still && show(a)}
            >
              Edit
            </button>
          )}
          <RowMenu name={called} busy={still}>
            {(shut) => (
              <>
                {layout !== 'wide' && <Item onClick={shut(() => show(a))}>Edit</Item>}
                <Item onClick={shut(turnIt)}>
                  {a.turned_off ? (a.pool ? 'Keep it: turn it on' : 'Turn on') : `Turn off${a.pool ? '…' : ''}`}
                </Item>
                <div className="pop-sep" role="separator" />
                <Item bad onClick={shut(() => ask(a, 'delete'))}>
                  Delete…
                </Item>
              </>
            )}
          </RowMenu>
        </div>
        {unfolded && taken && <Runs of={a} />}
        {what === 'off' && (
          <Question
            what={called}
            title={`Turn off ${called}?`}
            act="Turn off"
            doing="Turning off…"
            failure="turned off"
            busy={busy}
            failed={went?.is === 'failed' ? went : undefined}
            onYes={() => void turn(a, true)}
            onNo={keep}
          >
            The autoscaler made it, and removes the machine of one that is turned off once that has nothing to do. If
            there is work it may turn it on again instead.
          </Question>
        )}
        {what === 'delete' && <Delete of={a} busy={busy} went={went} onDelete={remove} onOff={turn} onNo={keep} />}
      </li>
    );
  };

  const shownOwn = own.filter(isShown);
  const shownPools = pools.map((p) => ({ ...p, shown: p.agents.filter(isShown) })).filter((p) => p.shown.length);
  const add = (kind = 'btn pri') => (
    <button type="button" className={kind} aria-disabled={still} onClick={() => !still && show()}>
      Add an agent
    </button>
  );
  const isNew = made && by(made.id)?.state === 'new';
  return (
    <section>
      <SectionHead title="Agents" action={!!all.length && add()}>
        {text}
      </SectionHead>
      <div className="card held agents" ref={card} data-testid="agents">
        {level !== 'server' && <OnlyOwn place={place} agents={all} aim={hash === ONLY} />}
        {!!all.length && (
          <div className="h-f">
            {all.length >= MANY && (
              <Find
                text={typed}
                label="Find an agent"
                inputRef={input}
                onText={(t) => {
                  setAimed(undefined);
                  setTyped(t);
                }}
                onEscape={(e) => (typed ? setTyped('') : e.blur())}
              />
            )}
            <span>{sumWord(all)}</span>
            {old && <span className="er">could not be read again: this may be old</span>}
            {!!away.length && (
              <button type="button" className="btn sm" aria-pressed={onlyAway} onClick={() => setOnlyAway(!onlyAway)}>
                {awayWord(away)}
              </button>
            )}
          </div>
        )}
        {made && (
          <div className="h-n a-n" ref={token} role="group" aria-label={`${made.name} is added`}>
            <p>
              <b>{made.name} is added.</b>{' '}
              {isNew || !by(made.id)
                ? 'Start an agent on its machine with this token as WOODPECKER_AGENT_SECRET, and the address of the server as WOODPECKER_SERVER.'
                : 'It has connected.'}
            </p>
            <AgentToken place={place} agent={made.id} />
            <button
              type="button"
              className="btn"
              onClick={() => {
                next.current = made.id;
                setMade(undefined);
              }}
            >
              Done
            </button>
          </div>
        )}
        {/* of a new one, or of one whose row is gone */}
        {!phone && !of && form}
        <div
          className="h-l"
          tabIndex={-1}
          onKeyDown={(e) => e.key === 'Escape' && !e.defaultPrevented && asked && keep()}
        >
          {!!shownOwn.length && <ul aria-label="Agents">{shownOwn.map(line)}</ul>}
          {shownPools.map(({ shown, ...pool }) => (
            <PoolRows
              key={pool.name}
              pool={pool}
              // what is searched, asked or typed of is in view
              held={narrowed || shown.some((a) => [aimed, asked?.id, open?.was?.id].includes(a.id))}
            >
              {shown.map(line)}
            </PoolRows>
          ))}
        </div>
        {!all.length && !form && (
          <div className="none">
            <p>
              No agents yet.{' '}
              {level === 'server'
                ? 'Nothing runs without one.'
                : 'The pipelines run on those of the server, if it has some for them.'}
            </p>
            {add('btn')}
          </div>
        )}
        {!!all.length && !shownOwn.length && !shownPools.length && <p className="none">None has “{typed.trim()}”.</p>}
        {failed && (
          <p className="foot bad" role="alert">
            <span>
              <b>{failed.known ? `${failed.of} is as it was.` : `It is not known what became of ${failed.of}.`}</b>{' '}
              {failed.why}
            </span>
          </p>
        )}
        <p role="status" className={said ? 'foot h-s' : 'vh'}>
          {said}
        </p>
        {leaving.status === 'blocked' ? (
          <Bar title="Leave without saving?" no="Stay" yes="Leave" esc onNo={leaving.reset} onYes={leaving.proceed}>
            What you typed of {draft.name.trim() || 'a new agent'} is lost.
          </Bar>
        ) : (
          aside && (
            <Bar
              title={`${draft.name.trim() || 'A new agent'} is not saved.`}
              no="Go on"
              yes="Throw it away"
              busy={busy}
              onNo={() => setAside(false)}
              onYes={close}
            >
              What you typed is kept while this page is open.
            </Bar>
          )
        )}
      </div>
      {phone && form && (
        <Sheet aria-label={formTitle} onClose={putAside}>
          <SheetHead title={formTitle} onClose={putAside} />
          {form}
        </Sheet>
      )}
    </section>
  );
}

/** The agents of a pool, behind a line that tells how they do. */
function PoolRows({ pool, held, children }: { pool: Pool; held: boolean; children: ReactNode }) {
  // as it is found: it does not fold by itself as they come and go
  const [open, setOpen] = useState(pool.agents.length <= FEW);
  const away = pool.agents.filter(isAway);
  const is = open || held;
  const word = poolWord(pool.agents);
  return (
    <section className="pool" aria-label={`Pool ${pool.name}`}>
      <button type="button" aria-expanded={is} aria-disabled={held} onClick={() => !held && setOpen(!open)}>
        <Icon name={is ? 'chev-d' : 'chev-r'} size={14} />
        <span>
          <b>Pool {pool.name}</b>
          <small>The autoscaler adds and removes these as there is work.</small>
        </span>
        <span>
          {away.length > 0 && <b className="no">{awayWord(away)}</b>}
          {away.length > 0 && word && ', '}
          {word}
        </span>
      </button>
      {is && <ul aria-label={`Agents of the pool ${pool.name}`}>{children}</ul>}
    </section>
  );
}

/** The workflows it runs: those the reader may see by their names. */
function Runs({ of: { runs, running } }: { of: Agent }) {
  const hidden = running - runs.length;
  return (
    <ul className="a-w" aria-label="What it runs">
      {runs.map((r) => (
        <li key={`${r.repo}#${r.pipeline}/${r.workflow}`}>
          <code>{r.workflow}</code>{' '}
          <Link className="lnk" {...runLink(r.repo, r.pipeline)}>
            {repoName(r.repo)} #{r.pipeline}
          </Link>
        </li>
      ))}
      {hidden > 0 && (
        <li>{runs.length ? `and ${hidden} more` : count(hidden, 'workflow')} in repositories you do not see</li>
      )}
    </ul>
  );
}

function Delete({
  of,
  busy,
  went,
  onDelete,
  onOff,
  onNo,
}: {
  of: Agent;
  busy: boolean;
  went?: AgentWent;
  onDelete: (a: Agent) => Promise<void>;
  onOff: (a: Agent, off: boolean) => Promise<void>;
  onNo: () => void;
}) {
  const called = nameOf(of);
  const failed = went?.is === 'failed' ? went : undefined;
  if (of.running)
    return (
      <Question
        // the button is another one, once it has ended them
        key="off"
        what={called}
        title={`${called} runs ${count(of.running, 'workflow')}.`}
        act="Turn off"
        doing="Turning off…"
        failure="turned off"
        busy={busy}
        failed={failed}
        onYes={of.turned_off ? undefined : () => void onOff(of, true)}
        onNo={onNo}
      >
        {of.turned_off
          ? 'It is turned off, and can be deleted once it runs nothing.'
          : 'An agent is deleted only when it runs nothing. Turned off, it ends what it runs and is given no more; then delete it.'}
      </Question>
    );
  return (
    <Question what={called} busy={busy} failed={failed} onYes={() => void onDelete(of)} onNo={onNo}>
      {of.pool
        ? 'The autoscaler made it: it removes the machine too, and makes another one if there is work.'
        : of.shared_token
          ? 'It added itself with the token that agents share with the server: started anew without the id it keeps, it adds itself again.'
          : 'Its token stops to work, and its machine cannot connect any more. To have it back, add an agent and give the machine the new token.'}
    </Question>
  );
}

/** How the last try to save went. */
function How({ went, fresh }: { went: AgentWent; fresh: boolean }) {
  switch (went.is) {
    case 'met':
      return (
        <>
          <b>Somebody else changed it too:</b> {nowWord(went.keys, fieldsOf(went.now))}. Save again to have yours.
        </>
      );
    case 'gone':
      return <b>Not saved: it was deleted meanwhile.</b>;
    case 'failed':
      return (
        <>
          <b>{went.known ? 'It was not saved.' : 'It is not known whether it was saved.'}</b> {went.why}{' '}
          {!went.known && (fresh ? 'See the list before you save it again.' : 'Save again: it changes nothing twice.')}
        </>
      );
    default:
      return null;
  }
}
