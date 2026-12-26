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
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { addAgent, changeAgent, deleteAgent } from '../../lib/api/agents';
import type { Went } from '../../lib/api/changeHeld';
import type { Place } from '../../lib/api/held';
import type { Agent } from '../../lib/api/types';
import { count } from '../../lib/format';
import { useClock } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { useRoomy } from '../../lib/room';
import { runLink } from '../../lib/links';
import {
  addedWord,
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
import { Why } from '../SignedOut';
import type { AgentFormProps } from './AgentForm';
import { AgentToken } from './AgentToken';
import { SectionHead } from './Frame';
import type { HeldProps } from './HeldCard';
import { Ask, RowMenu } from './Ask';
import { CardEnd, How, NotDone } from './HeldParts';
import { useAgents } from './level';
import { OnlyOwn } from './OnlyOwn';
import { useAddress, useCard } from './useCard';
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
        ) : may === false ? (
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

/** The fields of one, and of one as it is typed. */
const ofAgent = (a: Agent) => ({ ...fieldsOf(a) });
const ofDraft = (d: AgentDraft) => ({ ...typedOf(d) });

function Card({
  level,
  name,
  place,
  all,
  text,
  old,
}: HeldProps & { place: Place; all: readonly Agent[]; text: string; old: boolean }) {
  const qc = useQueryClient();
  const roomy = useRoomy();
  const phone = useLayout() === 'phone';
  const now = useClock(10_000);
  const by = (key: string | number | undefined) => all.find((a) => a.id === Number(key));

  const the = useCard<Agent, AgentDraft>({
    ...{ level, name, section: 'agents', attr: 'agent', find: by },
    ...{ draft: draftOf, worth: typedOf, fields: ofAgent, typed: ofDraft },
    keyOf: (a) => String(a.id),
    lost: () => 'It is gone already.',
  });
  const { open, of, draft, still, busy, aside, went, asking, aimed, close, setSaid } = the;
  const faults = faultsOf(draft);
  /** whether it is asked to turn it off, and not to delete it */
  const [off, setOff] = useState(false);
  /** the one that is turned on or off from its row */
  const [turned, setTurned] = useState('');
  /** what went wrong with it, when no form and no question is there to tell it */
  const failed = went?.is === 'failed' && !open && !asking ? went : undefined;
  /** just added: its token is what comes next */
  const [made, setMade] = useState<{ id: number; name: string }>();
  const show = (was?: Agent) => {
    setMade(undefined);
    the.show({ of: was });
  };

  const save = async () => {
    if (the.sending.current || !open) return;
    if (faults.name || faults.filters) return the.setTried((n) => n + 1);
    const to = typedOf(draft);
    const was = open.of;
    const r = await the.does(to.name, () => (was ? changeAgent(qc, place, was, to) : addAgent(qc, place, to)));
    if (!r) return;
    if (r.is === 'met') the.meet(was!, r.now);
    if (r.is !== 'done') return the.setWent(r);
    close();
    if (was) setSaid(`${to.name} is saved.`);
    else if (r.id) {
      the.next.current = undefined;
      setMade({ id: r.id, name: to.name });
    }
  };
  const turn = async (a: Agent, to: boolean) => {
    const called = nameOf(a);
    setTurned(called);
    const r = await the.does(called, () => changeAgent(qc, place, a, { no_schedule: to }));
    if (!r) return;
    if (r.is === 'failed') return the.setWent(r);
    // the button is another one now
    ignoreSecondClick();
    if (asking) the.answered(asking);
    setSaid(
      r.is === 'gone'
        ? `${called} was deleted meanwhile.`
        : to
          ? `${called} is turned off: it is given no more work${a.running ? ', and ends what it runs' : ''}.`
          : `${called} is turned on.`,
    );
  };
  const remove = async (a: Agent) => {
    const r = await the.does(nameOf(a), () => deleteAgent(qc, place, a.id));
    if (!r) return;
    if (r.is === 'failed') return the.setWent(r);
    the.answered();
    if (made?.id === a.id) setMade(undefined);
    setSaid(`${nameOf(a)} is deleted.`);
  };
  const ask = (a: Agent, toOff: boolean) => {
    setOff(toOff);
    the.ask(String(a.id));
  };

  const hash = useAddress(still, (to, fresh) => {
    if (fresh && !to) return show();
    if (!to || !Number.isInteger(Number(to))) return;
    if (by(to)) the.setAimed(to);
    else setSaid('The agent this address is of is not here any more.');
  });
  const token = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!made) return;
    token.current?.scrollIntoView({ block: 'nearest' });
    // a sheet that closes gives the focus back after this
    const t = setTimeout(() => token.current?.querySelector('button')?.focus({ preventScroll: true }));
    return () => clearTimeout(t);
  }, [made]);

  const [typed, setTyped] = useState('');
  const [onlyAway, setOnlyAway] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const away = all.filter(isAway);
  const narrowed = !!typed.trim() || (onlyAway && !!away.length);
  const { own, pools } = useMemo(() => apart(all), [all]);
  /** what is asked or typed of is in view */
  const isHeld = (a: Agent) => asking === String(a.id) || a.id === open?.of?.id;
  const isShown = (a: Agent) =>
    aimed === String(a.id) || isHeld(a) || (matches(a, typed) && (!onlyAway || !away.length || isAway(a)));

  const [runs, setRuns] = useState<readonly number[]>([]);
  const toggle = (id: number) => setRuns((is) => (is.includes(id) ? is.filter((x) => x !== id) : [...is, id]));

  const formTitle = open?.of ? nameOf(open.of) : 'Add an agent';
  const form = open && !aside && (
    <AgentForm
      title={formTitle}
      place={place}
      of={of}
      gone={the.gone}
      draft={draft}
      set={the.set}
      faults={the.tried ? faults : {}}
      busy={busy}
      told={went && <How went={went} now={(key, a) => nowWord([key], fieldsOf(a))} fresh={!open.of} />}
      onSave={() => void save()}
      onCancel={close}
      onAside={the.putAside}
    />
  );

  const line = (a: Agent) => {
    if (!phone && !aside && open?.of?.id === a.id) return <li key={a.id}>{form}</li>;
    const called = nameOf(a);
    const labels = labelsWord(a);
    const more = stateMore(a, now);
    const taken = runsWord(a);
    const unfolded = runs.includes(a.id);
    const asked = asking === String(a.id);
    const turnIt = () => (a.pool && !a.turned_off ? ask(a, true) : void turn(a, !a.turned_off));
    return (
      <li key={a.id} className={'h-r a-r' + (aimed === String(a.id) ? ' aim' : '')} data-agent={a.id}>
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
              {!a.org.name ? (
                'only for an organization that is deleted'
              ) : (
                <>
                  only for{' '}
                  <Link
                    className="lnk"
                    {...orgSettingsLink(
                      a.org.name,
                      'agents',
                      undefined,
                      a.org.other_forge ? a.org.forge_id : undefined,
                    )}
                  >
                    {a.org.name}
                  </Link>
                  {a.org.other_forge && ', of another forge'}
                </>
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
          {roomy && (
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
                {!roomy && <Item onClick={shut(() => show(a))}>Edit</Item>}
                <Item onClick={shut(turnIt)}>
                  {a.turned_off ? (a.pool ? 'Keep it: turn it on' : 'Turn on') : `Turn off${a.pool ? '…' : ''}`}
                </Item>
                <div className="pop-sep" role="separator" />
                <Item bad onClick={shut(() => ask(a, false))}>
                  Delete…
                </Item>
              </>
            )}
          </RowMenu>
        </div>
        {unfolded && taken && <Runs of={a} />}
        {asked && off && (
          <Ask
            title={`Turn off ${called}?`}
            yes="Turn off"
            doing="Turning off…"
            bad
            busy={busy}
            failed={went?.is === 'failed' && <NotDone went={went} what="turned off" />}
            onYes={() => void turn(a, true)}
            onNo={the.keep}
          >
            The autoscaler made it, and removes the machine of one that is turned off once that has nothing to do. If
            there is work it may turn it on again instead.
          </Ask>
        )}
        {asked && !off && <Delete of={a} busy={busy} went={went} onDelete={remove} onOff={turn} onNo={the.keep} />}
      </li>
    );
  };

  const shownOwn = own.filter(isShown);
  /** they have what is searched, and are left out as they are at work */
  const hidden = onlyAway ? all.filter((a) => matches(a, typed)).length : 0;
  const shownPools = pools.map((p) => ({ ...p, shown: p.agents.filter(isShown) })).filter((p) => p.shown.length);
  const add = (kind = 'btn pri') => (
    <button type="button" className={kind} aria-disabled={still} onClick={() => !still && show()}>
      Add an agent
    </button>
  );
  return (
    <section>
      <SectionHead title="Agents" action={!!all.length && add()}>
        {text}
      </SectionHead>
      <div className="card held agents" ref={the.card} onFocus={the.onFocus} data-testid="agents">
        {level !== 'server' && <OnlyOwn place={place} agents={all} aim={hash === ONLY} />}
        {!!all.length && (
          <div className="h-f">
            {all.length >= MANY && (
              <Find
                text={typed}
                label="Find an agent"
                inputRef={input}
                onText={(t) => {
                  the.setAimed(undefined);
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
              <b>{made.name} is added.</b> {addedWord(by(made.id), old)}
            </p>
            {(old || by(made.id)) && <AgentToken place={place} agent={made.id} />}
            <button
              type="button"
              className="btn"
              onClick={() => {
                the.next.current = String(made.id);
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
          onKeyDown={(e) => e.key === 'Escape' && !e.defaultPrevented && asking && the.keep()}
        >
          {!!shownOwn.length && <ul aria-label="Agents">{shownOwn.map(line)}</ul>}
          {shownPools.map(({ shown, ...pool }) => (
            <PoolRows
              key={pool.name}
              pool={pool}
              // what is searched, asked or typed of is in view
              held={narrowed || shown.some(isHeld)}
              aimed={shown.some((a) => aimed === String(a.id)) ? aimed : undefined}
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
        {!!all.length && !shownOwn.length && !shownPools.length && (
          <div className="none">
            {hidden ? (
              <>
                <p>
                  {hidden === 1 ? 'One has' : `${hidden} have`} “{typed.trim()}”, but not of the {awayWord(away)}.
                </p>
                <button type="button" className="btn" onClick={() => setOnlyAway(false)}>
                  Look in all
                </button>
              </>
            ) : (
              <p>None has “{typed.trim()}”.</p>
            )}
          </div>
        )}
        {failed && (
          <p className="foot bad" role="alert">
            <span>
              <b>{failed.known ? `${turned} is as it was.` : `It is not known what became of ${turned}.`}</b>{' '}
              <Why text={failed.why} />
            </span>
          </p>
        )}
        <CardEnd the={the} called={draft.name.trim()} one="agent" />
      </div>
      {phone && form && (
        <Sheet aria-label={formTitle} onClose={the.putAside}>
          <SheetHead title={formTitle} onClose={the.putAside} />
          {form}
        </Sheet>
      )}
    </section>
  );
}

/** The agents of a pool, behind a line that tells how they do. */
function PoolRows({
  pool,
  held,
  aimed,
  children,
}: {
  pool: Pool;
  held: boolean;
  /** one of them the address leads to: it opens for that, and may be folded then */
  aimed?: string;
  children: ReactNode;
}) {
  // as it is found: it does not fold by itself as they come and go
  const [open, setOpen] = useState(pool.agents.length <= FEW);
  const [led, setLed] = useState<string>();
  if (led !== aimed) {
    setLed(aimed);
    if (aimed) setOpen(true);
  }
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
        <li key={r.id}>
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
  went?: Went<Agent>;
  onDelete: (a: Agent) => Promise<void>;
  onOff: (a: Agent, off: boolean) => Promise<void>;
  onNo: () => void;
}) {
  const called = nameOf(of);
  const failed = went?.is === 'failed' ? went : undefined;
  if (of.running)
    return (
      <Ask
        // the button is another one, once it has ended them
        key="off"
        title={`${called} runs ${count(of.running, 'workflow')}.`}
        yes="Turn off"
        doing="Turning off…"
        bad
        busy={busy}
        failed={failed && <NotDone went={failed} what="turned off" />}
        onYes={of.turned_off ? undefined : () => void onOff(of, true)}
        onNo={onNo}
      >
        {of.turned_off
          ? 'It is turned off, and can be deleted once it runs nothing.'
          : 'An agent is deleted only when it runs nothing. Turned off, it ends what it runs and is given no more; then delete it.'}
      </Ask>
    );
  return (
    <Ask
      title={`Delete ${called}?`}
      yes="Delete"
      doing="Deleting…"
      bad
      busy={busy}
      failed={failed && <NotDone went={failed} what="deleted" />}
      onYes={() => void onDelete(of)}
      onNo={onNo}
    >
      {of.pool
        ? 'The autoscaler made it: it removes the machine too, and makes another one if there is work.'
        : of.shared_token
          ? 'It added itself with the token that agents share with the server: started anew without the id it keeps, it adds itself again.'
          : 'Its token stops to work, and its machine cannot connect any more. To have it back, add an agent and give the machine the new token.'}
    </Ask>
  );
}
