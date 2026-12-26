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

// A repository as a whole: how it stands with its forge, whose access the
// server uses there, its badge, and what is done to all of it.
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import {
  connect,
  contentsQ,
  forgetRepo,
  move,
  remove,
  takeOver,
  turnOff,
  turnOnAgain,
  whyNot,
  type Went,
} from '../../lib/api/changeRepo';
import { repositoryQ, type RepoView } from '../../lib/api/repository';
import type { LevelSettings } from '../../lib/api/types';
import { apiPath } from '../../lib/base';
import { forgeName } from '../../lib/forge';
import { useClock, useMe } from '../../lib/hooks';
import { canConnect, forgeSays, forgeTitle, lossOf, repoNameIn } from '../../lib/model/repository';
import { isBroken } from '../../lib/model/repositoryMark';
import { ownOf } from '../../lib/model/settings';
import { reasonOf } from '../../lib/reason';
import { sayAt, useSaid } from '../../lib/said';
import { useSecondClick } from '../../lib/secondClick';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { forgetPlace } from '../../lib/settingsPlace';
import { clearSnapshots } from '../../lib/snapshot';
import { shortAgo } from '../../lib/time';
import { useAct, type Failed } from '../../lib/useAct';
import { Icon } from '../glyphs';
import { Unread } from '../Unread';
import { Why } from '../SignedOut';
import { Ask } from './Ask';
import { Badge } from './Badge';
import { SectionHead } from './Frame';
import type { HeldProps } from './HeldCard';
import { NotDone } from './NotDone';
import { Unfinished, untilOver } from './Unfinished';
import { useLevel } from './level';
import './Held.css';
import './Repository.css';

export default function Repository({ name }: HeldProps) {
  const read = useQuery(repositoryQ(name));
  const { settings } = useLevel('repo', name);
  const repo = read.data;
  const head = (
    <SectionHead title="Repository">
      How it is connected to its forge, its badge, and what is done to it as a whole.
    </SectionHead>
  );
  if (!repo)
    return (
      <section>
        {head}
        {read.error && !read.isFetching ? (
          <Unread title="The repository could not be read." error={read.error} onRetry={() => void read.refetch()} />
        ) : (
          <div className="card wait" aria-busy="true" />
        )}
      </section>
    );
  return (
    <section>
      {head}
      <Whole repo={repo} name={name} settings={settings} />
    </section>
  );
}

type Question = 'move' | 'off' | 'delete';

function Whole({ repo, name, settings }: { repo: RepoView; name: string; settings?: LevelSettings }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const me = useMe(true);
  const now = useClock(60_000);
  const { busy, failed, run, clear } = useAct();
  const came = useSaid(name);
  const [said, setSaid] = useState(came);
  const [asking, setAsking] = useState<Question>();
  const card = useRef<HTMLDivElement>(null);
  const told = useRef<HTMLParagraphElement>(null);
  const ends = useRef<HTMLDivElement>(null);

  const forge = forgeName(repo.forge_url) ?? 'the forge';
  const { forge: stands, rights } = repo;
  const on = repo.active !== false;
  const admin = !!rights?.admin;
  /** another login is what helps */
  const stale = stands?.state === 'no_access' && stands.acts_as !== me;
  const visibility = settings?.settings.visibility?.value ?? (repo.private ? 'private' : 'public');

  const does = async (
    of: string,
    lost: string,
    ask: () => Promise<Went>,
    then: (w: Went & { is: 'done' }) => string | void,
    unseen?: () => void,
  ) => {
    setSaid('');
    const r = await run(of, { repo: name, lost }, ask);
    if (!r) return;
    if (!r.here) return unseen?.();
    setAsking(undefined);
    const text = then(r.went);
    if (text) setSaid(text);
  };
  const ask = (q: Question | undefined) => {
    if (busy) return;
    const from = asking;
    clear();
    setSaid('');
    setAsking(q);
    if (!q && from) setTimeout(() => ends.current?.querySelector<HTMLElement>(`[data-ask="${from}"]`)?.focus());
  };
  // what had the focus may be gone with what was done, and the row it is told under may be out of view
  useEffect(() => {
    if (said) told.current?.scrollIntoView({ block: 'nearest' });
    if (said && document.activeElement === document.body) card.current?.focus({ preventScroll: true });
  }, [said]);

  const act = (of: string, word: string, doing: string, does: () => void, kind = 'btn') => (
    <button type="button" className={kind} aria-disabled={!!busy} onClick={() => !busy && does()}>
      {busy === of ? doing : word}
    </button>
  );
  /** asked: in a question, which tells it as an alert itself */
  const fail = (of: string, what: string, asked = false) =>
    failed?.of === of && <Fail failed={failed} what={what} asked={asked} />;

  const again = () =>
    does(
      'connect',
      `connected to ${forge}`,
      () => connect(qc, repo),
      () =>
        stands?.state === 'unchecked'
          ? `${name} has a new webhook: the next push shows whether it comes.`
          : `${name} is connected to ${forge} again.`,
    );
  const take = () =>
    does(
      'take',
      'handed over to you',
      async () => {
        const went = await takeOver(qc, repo, me!);
        const { connected } = went;
        if (connected?.is !== 'failed') return went;
        return { ...connected, what: 'Your login is used now, but the repository was not connected with it.' };
      },
      () => `The server works with ${forge} as you now.`,
    );
  const start = (anew: boolean) =>
    does(
      'on',
      'turned on',
      () => turnOnAgain(qc, repo, anew),
      () => `${name} is turned on: the next push starts a pipeline.`,
    );

  return (
    <>
      {!admin && (
        <p className="ro">
          <Icon name="how" size={14} />
          {rights?.state !== 'fresh'
            ? 'Your rights here are not known yet: until the forge tells them, you can only read this.'
            : rights.push
              ? 'You can read this. Only admins of the repository connect it, move it, turn it off or delete it.'
              : 'The badge is for everyone here. How the repository is connected is told to who may push to it, and only its admins change that.'}
        </p>
      )}
      <div className="card held rep" ref={card} tabIndex={-1} aria-label={name} role="group" data-testid="repository">
        {!on && (
          <Row
            title="Turned off"
            action={admin && act('on', 'Turn on', 'Turning on…', () => void start(false), 'btn pri')}
          >
            <p>No push starts a pipeline. Its pipelines, secrets and settings are kept.</p>
            {fail('on', 'turned on')}
            {failed?.of === 'on' && ![401, 403].includes(failed.status ?? 0) && (
              <p>
                If it was made anew on {forge}, it has to be connected to that one first.{' '}
                <button type="button" className="lnk" onClick={() => void start(true)}>
                  Connect it and turn it on
                </button>
              </p>
            )}
          </Row>
        )}
        {stands && (
          <Row
            title={forgeTitle(stands, forge, now)}
            bad={isBroken(stands)}
            action={
              admin &&
              canConnect(stands) &&
              act('connect', 'Connect again', 'Connecting…', () => void again(), stale ? 'btn' : 'btn pri')
            }
          >
            <p>
              {stands.reason} {forgeSays(stands, forge)}
              {canConnect(stands) && !admin && ' An admin of the repository can connect it again.'}
            </p>
            <small>
              {[
                stands.checked_at && `Checked ${shortAgo(stands.checked_at, now)}`,
                stands.state !== 'ok' && stands.last_event_at && `last event ${shortAgo(stands.last_event_at, now)}`,
              ]
                .filter(Boolean)
                .join(', ')}
            </small>
            {fail('connect', 'connected')}
          </Row>
        )}
        {stands && me && (
          <Row
            title="Whose login the server uses"
            action={
              admin &&
              (stands.acts_as !== me
                ? act('take', 'Use my login', 'Handing over…', () => void take(), stale ? 'btn pri' : 'btn')
                : stands.state === 'no_access' && (
                    // the forge gives a new access as one signs in; what this tab keeps is of who leaves
                    <a className="btn" href={apiPath('logout')} onClick={clearSnapshots}>
                      Log out to sign in again
                    </a>
                  ))
            }
          >
            <p>
              {stands.acts_as ? (
                <>
                  The server works with {forge} here as <b>{stands.acts_as === me ? 'you' : stands.acts_as}</b>:{' '}
                  {stands.state === 'no_access'
                    ? `that access does not work any more${stands.checked_at ? `, as of ${shortAgo(stands.checked_at, now)}` : ''}.`
                    : 'it reads the code and keeps the webhook with that access.'}
                </>
              ) : (
                `Nobody’s: who had turned it on is not here any more, so the server cannot ask ${forge} for anything.`
              )}
              {admin && stands.acts_as !== me && ' It can do so with yours.'}
            </p>
            {fail('take', 'handed over')}
          </Row>
        )}
        <Badge repo={repo} hidden={visibility !== 'public'} />
        <p role="status" ref={told} className={said ? 'foot h-s' : 'vh'}>
          {said}
        </p>
      </div>
      {admin && (
        <div className="ends" ref={ends}>
          <SectionHead title="Dangerous" sub>
            Each asks once more, and tells what it does.
          </SectionHead>
          <div className="card held rep">
            <Row
              title="Follow a rename"
              action={asking !== 'move' && <Open of="move" word="Rename…" busy={!!busy} onOpen={ask} />}
            >
              <p>The server follows one by itself. If it did not, tell it where the repository is on {forge} now.</p>
              {asking === 'move' && (
                <Move
                  name={name}
                  forge={forge}
                  busy={busy === 'move'}
                  failed={fail('move', 'moved')}
                  onNo={() => ask(undefined)}
                  onYes={(to) =>
                    void does(
                      'move',
                      `moved to ${to}`,
                      () => move(qc, repo, to),
                      (w) => {
                        const called = w.now?.full_name ?? to;
                        const text = w.but ?? `It is ${called} now. All that was here came with it.`;
                        if (called === name) return text;
                        sayAt(called, text);
                        void navigate({ ...repoSettingsLink(called, 'repository'), replace: true }).then(() =>
                          forgetRepo(qc, name),
                        );
                      },
                      () => forgetRepo(qc, name),
                    )
                  }
                />
              )}
            </Row>
            {on && (
              <Row
                title="Turn off"
                action={asking !== 'off' && <Open of="off" word="Turn off…" busy={!!busy} onOpen={ask} />}
              >
                <p>No pipelines from then on. Everything stays, and it can be turned on again.</p>
                {asking === 'off' && (
                  <TurnOff
                    repo={repo}
                    name={name}
                    forge={forge}
                    busy={busy === 'off'}
                    failed={fail('off', 'turned off', true)}
                    onNo={() => ask(undefined)}
                    onYes={() =>
                      void does(
                        'off',
                        'turned off',
                        () => turnOff(qc, repo),
                        () => `${name} is turned off: nothing starts from now on.`,
                      )
                    }
                  />
                )}
              </Row>
            )}
            <Row
              title="Delete"
              action={asking !== 'delete' && <Open of="delete" word="Delete…" busy={!!busy} onOpen={ask} bad />}
            >
              <p>All of it here, for good. The repository on {forge} stays.</p>
              {asking === 'delete' && (
                <Delete
                  repo={repo}
                  name={name}
                  forge={forge}
                  settings={settings ? ownOf(settings) : 0}
                  busy={busy === 'delete'}
                  failed={fail('delete', 'deleted', true)}
                  onNo={() => ask(undefined)}
                  onYes={() =>
                    void does(
                      'delete',
                      'deleted',
                      () => remove(qc, repo),
                      ({ but }) => {
                        sayAt('/settings', `${name} is deleted.${but ? ' ' + but : ''}`);
                        forgetPlace({ level: 'repo', name });
                        void navigate({ to: '/settings', replace: true }).then(() => forgetRepo(qc, name));
                      },
                      () => forgetRepo(qc, name),
                    )
                  }
                />
              )}
            </Row>
          </div>
        </div>
      )}
    </>
  );
}

function Row({
  title,
  bad,
  action,
  children,
}: {
  title: string;
  bad?: boolean;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="rw" role="group" aria-label={title}>
      <h3 className={bad ? 'bad' : undefined}>{title}</h3>
      {children}
      {action && <div className="do">{action}</div>}
    </div>
  );
}

const Open = ({
  of,
  word,
  busy,
  bad,
  onOpen,
}: {
  of: Question;
  word: string;
  busy: boolean;
  bad?: boolean;
  onOpen: (of: Question) => void;
}) => (
  <button
    type="button"
    className={'btn' + (bad ? ' bad' : '')}
    data-ask={of}
    aria-disabled={busy}
    onClick={() => onOpen(of)}
  >
    {word}
  </button>
);

/** Why it was not done: in view, and with the focus when what had it is gone. */
function Fail({ failed, what, asked }: { failed: Failed; what: string; asked: boolean }) {
  const at = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    at.current?.scrollIntoView({ block: 'nearest' });
    if (document.activeElement === document.body) at.current?.focus();
  }, []);
  return (
    <span className={asked ? undefined : 'er'} role={asked ? undefined : 'alert'} tabIndex={-1} ref={at}>
      {failed.what ? (
        <>
          <b>{failed.what}</b> <Why text={failed.why} />
        </>
      ) : (
        <NotDone went={failed} what={what} />
      )}
    </span>
  );
}

const field = { autoCapitalize: 'none', autoComplete: 'off', spellCheck: false } as const;

/** Where the repository is on its forge now. */
function Move({
  name,
  forge,
  busy,
  failed,
  onYes,
  onNo,
}: {
  name: string;
  forge: string;
  busy: boolean;
  failed: ReactNode;
  onYes: (to: string) => void;
  onNo: () => void;
}) {
  const [text, setText] = useState('');
  const [fault, setFault] = useState('');
  const input = useRef<HTMLInputElement>(null);
  useSecondClick();
  useEffect(() => input.current?.focus(), []);
  return (
    <form
      className="h-q calm mv"
      aria-label="Follow a rename"
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        onNo();
      }}
      onSubmit={(e) => {
        e.preventDefault();
        if (busy) return;
        const to = repoNameIn(text);
        if (to) return onYes(to);
        setFault('Give its owner and its name, as owner/name, or the address of its page.');
        input.current?.focus();
      }}
    >
      <div>
        <label htmlFor="move-to">Its name on {forge} now</label>
        <input
          {...field}
          id="move-to"
          className={'in' + (fault ? ' bad' : '')}
          ref={input}
          value={text}
          readOnly={busy}
          placeholder={name}
          aria-invalid={!!fault}
          aria-describedby="move-fault"
          onChange={(e) => {
            setText(e.target.value);
            setFault('');
          }}
        />
        <p className="er" id="move-fault" role="alert">
          {fault}
        </p>
        {failed}
      </div>
      <button type="button" className="btn sm" aria-disabled={busy} onClick={onNo}>
        Cancel
      </button>
      <button type="submit" className="btn sm pri" aria-disabled={busy}>
        {busy ? 'Moving…' : 'Move it there'}
      </button>
    </form>
  );
}

function TurnOff({
  repo,
  name,
  forge,
  onYes,
  ...rest
}: {
  repo: RepoView;
  name: string;
  forge: string;
  busy: boolean;
  failed: ReactNode;
  onYes: () => void;
  onNo: () => void;
}) {
  const contents = contentsQ(repo.id!);
  const left = useQuery({ ...contents, ...untilOver }).data?.unfinished;
  return (
    <Ask
      title={`Turn off ${name}?`}
      no="Cancel"
      yes="Turn off"
      doing="Turning off…"
      onYes={left?.length ? undefined : onYes}
      {...rest}
    >
      Its webhook is taken off {forge}, its crons stop, and pull requests get no checks.
      <Unfinished left={left} what="it can be turned off" contents={contents.queryKey} whyNot={whyNot} />
    </Ask>
  );
}

function Delete({
  repo,
  name,
  forge,
  settings,
  busy,
  failed,
  onYes,
  onNo,
}: {
  repo: RepoView;
  name: string;
  forge: string;
  settings: number;
  busy: boolean;
  failed: ReactNode;
  onYes: () => void;
  onNo: () => void;
}) {
  const contents = contentsQ(repo.id!);
  const { data, error, isFetching, refetch } = useQuery({ ...contents, ...untilOver });
  const left = data?.unfinished;
  const waits = !!left?.length;
  const [typed, setTyped] = useState('');
  const [fault, setFault] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const yes = () => {
    if (waits) return;
    if (typed.trim().toLowerCase() === name.toLowerCase()) return onYes();
    setFault(true);
    input.current?.focus();
  };
  return (
    <Ask
      title={`Delete ${name}?`}
      no="Cancel"
      yes="Delete for good"
      doing="Deleting…"
      bad
      busy={busy}
      failed={failed}
      onYes={waits ? undefined : yes}
      onNo={onNo}
    >
      <span className="lo">
        Gone for good, with nothing to bring it back:{' '}
        {data
          ? lossOf(data, settings).join('; ') + '.'
          : error && !isFetching
            ? 'all its pipelines with their logs and files, and what was set here.'
            : 'counting…'}
      </span>
      {error && !isFetching && (
        <span className="er" role="alert">
          How much it is could not be read. {reasonOf(error)}{' '}
          <button type="button" className="lnk" onClick={() => void refetch()}>
            Try again
          </button>
        </span>
      )}
      <span className="lo">
        The repository on {forge} stays.{repo.active !== false && ' To stop the pipelines only, turn it off instead.'}
      </span>
      <Unfinished left={left} what="it can be deleted" contents={contents.queryKey} whyNot={whyNot} />
      <label htmlFor="delete-name">Type its name to delete it</label>
      <input
        {...field}
        id="delete-name"
        className={'in' + (fault ? ' bad' : '')}
        ref={input}
        value={typed}
        readOnly={busy}
        placeholder={name}
        aria-invalid={fault}
        aria-describedby="delete-fault"
        onChange={(e) => {
          setTyped(e.target.value);
          setFault(false);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.repeat && !busy) yes();
        }}
      />
      <span className="er" id="delete-fault" role="alert">
        {fault && `That is not its name: it is ${name}.`}
      </span>
    </Ask>
  );
}
