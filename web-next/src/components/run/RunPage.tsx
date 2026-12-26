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

// Start a pipeline by hand: the branch, the workflow, the parameters, and
// beside them what will start. Or deploy one that passed: the target, the task,
// the parameters, and the same beside them. Start works at once, whatever is still read.
import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type Ref } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link, useBlocker, useNavigate, useRouter } from '@tanstack/react-router';
import { HttpError, keys } from '../../lib/api/client';
import { forget, useKept, type Kept } from '../../lib/api/kept';
import { repeated, runQ, startRun, startsOf, startSlot, valuesMissing } from '../../lib/api/run';
import { runRepoQ, type RunRepo } from '../../lib/api/runRepo';
import type { PipelineSummary, RunPreview, RunRequest } from '../../lib/api/types';
import { forgeName } from '../../lib/forge';
import { useLive } from '../../lib/live/useLive';
import { useClock } from '../../lib/hooks';
import { useLayout, useStyled } from '../../lib/layout';
import { runLink } from '../../lib/links';
import {
  change,
  choices,
  count,
  EMPTY,
  filled,
  formOf,
  pickedFault,
  requestOf,
  running,
  searchOf,
  setWords,
  sortVars,
  touchedOf,
  unread,
  unsaid,
  varFaults,
  verdict,
  type Deploy,
  type RunBase,
  type RunForm as Form,
} from '../../lib/model/run';
import { MAX_DEPLOY_TEXT, type RunSearch } from '../../lib/model/runSearch';
import { agoLong } from '../../lib/model/days';
import { repoParams } from '../../lib/model/pipelines';
import { reasonOf } from '../../lib/reason';
import { Back } from '../Back';
import { Icon } from '../glyphs';
import { RepoTag } from '../RepoTag';
import { Gear } from '../settings/Gear';
import { Sign } from '../Sign';
import { Unread } from '../Unread';
import { Answer, type StartFault } from './Answer';
import { isRefusal, SUBMIT_KEYS, submitKeys, useAsked, useWaited } from './asking';
import { BranchPick } from './BranchPick';
import { Leaving } from './Leaving';
import { Params } from './Params';
import narrow from './RunPhone.css?url';
import './RunPage.css';

const route = getRouteApi('/r/$owner/$repo/run');

export function RunPage() {
  const { owner, repo: name } = route.useParams();
  const search = route.useSearch();
  const qc = useQueryClient();
  const full = `${owner}/${name}`;
  const repo = useQuery(runRepoQ(qc, full));
  const { deploy } = search;
  const other = deploy ?? search.from;
  // the pipeline to repeat or to deploy; the address changes with the form, and is read only as it opens
  const from = useQuery({
    queryKey: ['run-from', full, other],
    queryFn: () => repeated(qc, full, other!),
    enabled: other !== undefined,
    staleTime: Infinity,
    retry: false,
  });
  const styled = useStyled(narrow);
  const live = useLive();
  useEffect(() => live.start(), [live]);
  const waits = !styled || repo.isPending || (other !== undefined && !from.isFetched);
  // one of a fork ran on a branch that is not here; a deployment runs its commit
  const fork = !deploy && !!from.data?.from_fork;
  const p = fork ? undefined : from.data;
  const base = useMemo<RunBase>(
    () =>
      p
        ? {
            ...(deploy ? { workflow: '' } : { branch: p.source_branch ?? p.branch, workflow: p.picked_workflow ?? '' }),
            vars: p.variables ?? {},
          }
        : EMPTY,
    [p, deploy],
  );
  const lost = other !== undefined && !waits && !p;
  return (
    <div className="rnp">
      <div className="crumbs">
        <Sign icon="pipes" small />
        <RepoTag repo={full} />
        <Link to="/pipelines" search={{ repo: [full] }}>
          {name}
        </Link>
        <Gear repo={full} />
      </div>
      <div className="head">
        <h1>
          {deploy ? 'Deploy' : 'Run a pipeline'}
          {(deploy || p) && (
            <span className="k">
              {!deploy && ' as'} #{other}
            </span>
          )}
        </h1>
      </div>
      {repo.error ? (
        repo.error instanceof HttpError && repo.error.status === 404 ? (
          <NoRight repo={full} gone />
        ) : (
          <Unread title="The repository could not be read." error={repo.error} onRetry={() => void repo.refetch()} />
        )
      ) : waits || !repo.data ? (
        <div className="card wait" aria-busy="true" />
      ) : (
        <>
          {lost && (
            <p className="lostrun" role="status">
              {from.isFetching
                ? `Reading #${other}…`
                : from.error
                  ? `#${other} could not be read: ${reasonOf(from.error)}`
                  : fork
                    ? `#${other} ran on a branch of a fork, which cannot be started here.`
                    : `There is no #${other}.`}{' '}
              {!deploy && 'The form has the defaults. '}
              {(from.error || from.isFetching) && (
                <button type="button" className="btn sm" onClick={() => void from.refetch()}>
                  Try again
                </button>
              )}
            </p>
          )}
          {p && valuesMissing(p) && (
            <p className="lostrun" role="status">
              The values of its variables are not told to you: {p.variable_names!.join(', ')}. Without them it starts
              with the defaults.
            </p>
          )}
          {deploy && p && <Deploying p={p} />}
          {(!deploy || p) && (
            <RunForm
              key={`${full} ${deploy ? 'deploy' : ''} ${other ?? ''}`}
              repo={repo.data}
              read={base}
              from={search.from}
              opened={search}
            />
          )}
        </>
      )}
    </div>
  );
}

/** What is deployed: the commit of a pipeline that passed. */
function Deploying({ p }: { p: PipelineSummary }) {
  const now = useClock(30_000);
  return (
    <p className="lostrun" data-testid="deploy-of">
      The commit of{' '}
      <Link className="lnk" {...runLink(p.repo, p.number)}>
        #{p.number}
      </Link>
      , <span className="mono">{p.commit.slice(0, 7)}</span>.
      {p.status === 'success' && p.finished_at && ` Passed ${agoLong(p.finished_at, now)}.`}
    </p>
  );
}

/** Who may only read, before any field: nothing here would work for them. */
function NoRight({ repo, url, gone = false }: { repo: string; url?: string; gone?: boolean }) {
  const forge = forgeName(url) ?? 'its forge';
  return (
    <div className="card no" role="alert" data-testid="run-no-right">
      <p>
        {gone ? (
          <>
            <b>There is no repository {repo} here, or you cannot read it.</b> If access was given to you lately, sign in
            again.
          </>
        ) : (
          <>
            <b>You can read this repository, not start its pipelines.</b> Those who may push to it on {forge} start them
            here. If that was given to you lately, sign in again.
          </>
        )}
      </p>
      <div className="acts">
        <Link className="btn" to="/pipelines" search={gone ? {} : { repo: [repo] }}>
          See {gone ? 'the' : 'its'} pipelines
        </Link>
        {url && (
          <a className="btn quiet" href={url} target="_blank" rel="noopener noreferrer">
            Open on {forge} <Icon name="ext" size={13} />
          </a>
        )}
      </div>
    </div>
  );
}

/** What is known of a lost start, by whether the form still asks for the same. */
const lostFault = (lost: Kept, same: boolean, press: string): StartFault => ({
  title: lost.note?.deploy
    ? `It is not known whether the deployment of ${lost.note.deploy} started`
    : 'It is not known whether it started',
  ...(same
    ? {
        short: 'Not known whether it started',
        why: (lost.why ?? 'No answer came.') + ` Press ${press} again: it starts once, even if this one came through.`,
      }
    : {
        short: 'May be a second pipeline',
        why: 'It was started with another form: a start now may make a second pipeline.',
        branch: lost.note?.branch || undefined,
      }),
});

/** Why nothing started. */
function startError(e: HttpError, repo: string): StartFault {
  const title = 'It did not start';
  const short = title;
  if (e.status === 403) return { title, short, why: `To start it you need push access to ${repo}.` };
  return { title, short, why: reasonOf(new Error(e.message.replace(/^branch: /, ''))) };
}

function RunForm({ repo, read, from, opened }: { repo: RunRepo; read: RunBase; from?: number; opened: RunSearch }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const router = useRouter();
  const phone = useLayout() === 'phone';
  // what it began with; that of a pipeline read later is filled in below
  const [base, setBase] = useState(read);
  const { form, asked, update: ask } = useAsked<Form>(() => formOf(opened, base));
  const touched = useRef(touchedOf(opened)).current;
  const [message, setMessage] = useState('');
  const [failed, setFailed] = useState<StartFault>();
  /** of the button as it was pressed, until the form changes: "Deploy again" is shorter too */
  const [width, setWidth] = useState<number>();
  const update: typeof ask = (to, typed) => {
    setFailed(undefined);
    setWidth(undefined);
    ask(to, typed);
  };

  const preview = useQuery(runQ.preview(qc, repo.id, requestOf(asked)));
  const p = preview.data;
  const { error, isPlaceholderData: behind } = preview;
  // the same by the defaults, to tell what the variables change
  const plain = useQuery({
    ...runQ.preview(qc, repo.id, requestOf({ ...asked, vars: [] })),
    enabled: !!p && asked.vars.length > 0,
    refetchInterval: false,
    refetchOnWindowFocus: false,
  });
  const status = error instanceof HttpError ? error.status : 0;
  const { deploy } = form;
  const to = deploy?.to.trim() ?? '';
  const noTarget = !!deploy && !to;
  // of an answer to what the form no longer asks nothing is concluded
  const current = !behind && asked === form;
  /** the newest answer of a branch: its parameters stay in the form when the next one fails */
  const last = useRef(new Map<string, RunPreview>()).current;
  if (p && current) last.set(form.branch ?? '', p);
  const known = p ?? last.get(form.branch ?? '');
  const sorted = sortVars(form, known);
  const faults = varFaults(sorted, known);
  // where the branch stood as it was first read
  const firstCommit = useRef(new Map<string, string>()).current;
  if (p && !firstCommit.has(p.branch)) firstCommit.set(p.branch, p.commit);
  const moved = p && firstCommit.get(p.branch) !== p.commit;

  /** the variable whose name is being typed */
  const [naming, setNaming] = useState<number>();
  // the address follows the form, a while behind the typing
  const own = useRef(router.latestLocation.pathname).current;
  useEffect(() => {
    // on the way to another page it stays there
    if (asked !== form || router.latestLocation.pathname !== own) return;
    void navigate({
      to: '/r/$owner/$repo/run',
      params: repoParams(repo.full_name),
      search: searchOf(form, base, from, naming),
      replace: true,
    });
  }, [asked, form, base, from, naming, navigate, own, repo.full_name, router]);

  const reading = preview.isPending || !current;
  const waited = useWaited(form, reading);

  const [starting, setStarting] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const req: RunRequest = { ...requestOf(form), ...(message.trim() && { message: message.trim() }) };
  // until its end is known a start is sent again as it was, also after a reload
  const kept = useKept(startsOf(repo.id));
  /** the values the address does not have, lost with the page */
  const only = form.vars.filter((v) => v.name && unsaid(v, base)).map((v) => v.name);
  const address = only.length ? undefined : searchOf(form, base, from);
  const loses = useRef(false);
  // without the right to start there is no form to stay in, and what was sent is not lost
  useEffect(() => void (loses.current = only.length > 0 && status !== 403 && !starting));
  const started = useRef(false);
  const asksToLeave = useCallback(() => loses.current && !started.current, []);
  const leaving = useBlocker({
    // the address that follows the form is no other page
    shouldBlockFn: ({ current: at, next }) => at.pathname !== next.pathname && asksToLeave(),
    enableBeforeUnload: asksToLeave,
    withResolver: true,
  });
  const slot = startSlot(repo.id, req, address, base);
  const same = kept.find(([k]) => k === slot)?.[1];
  const again = !!same;
  const lost = same ?? kept.at(-1)?.[1];
  // the address does not have the message
  const untouched = useRef(true);
  const said = kept.find(
    ([k, x]) => x.note?.message && address && k === startSlot(repo.id, { message: x.note.message }, address, base),
  )?.[1].note?.message;
  useEffect(() => {
    if (!untouched.current || !said) return;
    untouched.current = false;
    setMessage((typed) => typed || said);
  }, [said]);
  // not while this start may have come through: sent again it would be another one
  const fill = base !== read && !starting && !again;
  useEffect(() => {
    if (!fill) return;
    setBase(read);
    ask((f) => filled(f, read, touched));
  }, [fill, read, ask, touched]);
  const fault = failed ?? (lost && !starting ? lostFault(lost, again, deploy ? 'Deploy' : 'Start') : undefined);
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => void (here.current = false);
  }, []);
  const answer = useRef<HTMLElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const target = useRef<HTMLInputElement>(null);

  const stopped = current && (isRefusal(status) || (!!p && !p.starts));
  // one sent again may be there already: whether the form could start by now does not matter
  const blocked = faults.size > 0 || stopped || noTarget;
  const off = !again && blocked;
  const toAnswer = () => {
    answer.current?.focus({ preventScroll: true });
    answer.current?.scrollIntoView({ block: 'start', behavior: 'smooth' });
  };

  const sending = useRef(false);
  /** another: not the one again whose answer was lost */
  const start = async (another = false) => {
    if (sending.current) return;
    if (another ? blocked : off) {
      const field = box.current?.querySelector<HTMLElement>('[data-fault]');
      if (faults.size && field) (field.querySelector<HTMLElement>('button') ?? field).focus();
      else toAnswer();
      return;
    }
    if (another) forget(slot);
    sending.current = true;
    // the label gets shorter, and a second press at the same place is not to be one of Cancel
    setWidth(button.current?.getBoundingClientRect().width);
    setStarting(true);
    setFailed(undefined);
    // the page it leads to is read meanwhile
    void router.loadRouteChunk(router.routesByPath['/r/$owner/$repo/p/$number'])?.catch(() => {});
    try {
      const s = await startRun(qc, repo.id, req, slot, branch);
      qc.setQueryData(keys.pipeline(s.id), s);
      qc.setQueryData(keys.pipelineId(s.repo, s.number), s.id);
      // whoever left the form meanwhile stays where they are: the lists tell of it
      // (the form is there for a while yet, until the next page is read)
      started.current = true;
      if (here.current && router.latestLocation.pathname === own) await navigate(runLink(s.repo, s.number));
    } catch (e) {
      const refusal = e instanceof HttpError && e;
      if (refusal) setFailed(startError(refusal, repo.full_name));
      if (refusal && refusal.status < 500) void preview.refetch();
      requestAnimationFrame(() => answer.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }));
    } finally {
      sending.current = false;
      setStarting(false);
    }
  };

  const forge = forgeName(repo.forge_url ?? p?.commit_url) ?? 'the forge';
  if (status === 403) return <NoRight repo={repo.full_name} url={repo.forge_url} />;

  const branch = form.branch ?? p?.branch ?? (repo.default_branch || undefined);
  const noBranch = status === 400 && /^branch:/.test(error!.message);
  const pickFault = p && current && form.workflow ? pickedFault(p) : undefined;
  const diff = p && current && asked.vars.length > 0 && !plain.isPlaceholderData ? change(plain.data, p) : '';
  const cancels = p && current && p.cancels?.length ? `cancels ${p.cancels.map((n) => '#' + n).join(', ')}` : '';
  const differs = [noTarget ? '' : deploy && `to ${to}`, cancels, !noTarget && diff, setWords(sorted, known)]
    .filter(Boolean)
    .join(' · ');
  const what = fault
    ? fault.short
    : noTarget && !error
      ? 'No target yet'
      : p && !current
        ? 'Reading…'
        : error && !p
          ? noBranch
            ? 'No such branch'
            : isRefusal(status)
              ? `It cannot be ${deploy ? 'deployed' : 'started now'}`
              : 'Not known what will start'
          : !p
            ? 'Reading the files'
            : verdict(p) === 'starts'
              ? count(running(p).length)
              : verdict(p) === 'errors'
                ? 'It cannot start as it is'
                : deploy
                  ? 'It starts nothing'
                  : 'Nothing to start';
  const up = deploy
    ? runLink(repo.full_name, deploy.pipeline)
    : { to: '/pipelines' as const, search: { repo: [repo.full_name] } };
  const press = () => {
    if (noBranch && !again) box.current?.querySelector<HTMLElement>('[data-testid="run-branch"]')?.focus();
    else if (noTarget && !again) target.current?.focus();
    else void start();
  };
  const label = starting
    ? 'Starting…'
    : deploy
      ? again
        ? 'Deploy again'
        : 'Deploy' + (to && ` to ${to}`)
      : known || error || form.vars.length
        ? 'Start'
        : 'Start with defaults';
  const says = (
    <button type="button" className="says" onClick={toAnswer} data-testid="run-says">
      <b>{what}</b>
      <span>
        {differs || (!deploy && `on ${branch ?? 'the default branch'}`)}
        {faults.size > 0 && ' · a field needs a look'}
      </span>
    </button>
  );
  const go = (
    <button
      type="button"
      className="btn pri"
      ref={button}
      style={{ minWidth: width }}
      onClick={press}
      aria-keyshortcuts="Control+Enter Meta+Enter"
      aria-disabled={off || starting || (noBranch && !again) || undefined}
      aria-busy={starting}
      data-testid="run-start"
    >
      <span className="to">{label}</span> {!phone && !starting && <kbd aria-hidden="true">{SUBMIT_KEYS} ↵</kbd>}
    </button>
  );

  return (
    <>
      {leaving.status === 'blocked' && (
        <Leaving title="Leave without starting it?" onStay={leaving.reset} onLeave={leaving.proceed}>
          {only.join(', ')} {only.length === 1 ? 'is' : 'are'} not in the address, and lost with the page.
        </Leaving>
      )}
      <form
        className="card frm"
        // Enter in a field starts nothing
        onSubmit={(e) => e.preventDefault()}
        onKeyDown={submitKeys(press)}
      >
        <div className="cols" ref={box}>
          <div className="l">
            {deploy ? (
              <DeployFields
                targetRef={target}
                deploy={deploy}
                before={known?.targets}
                onChange={(d, typed) => update((f) => ({ ...f, deploy: { ...f.deploy!, ...d } }), typed)}
              />
            ) : (
              <>
                <section className="f">
                  <h2>Branch</h2>
                  <BranchPick
                    repo={repo.id}
                    branch={branch}
                    defaultBranch={repo.default_branch || (form.branch === undefined ? p?.branch : undefined)}
                    describedBy="run-at"
                    fault={noBranch}
                    onPick={(b) =>
                      update((f) => ({ ...f, branch: b === repo.default_branch && from === undefined ? undefined : b }))
                    }
                  />
                  <p className={noBranch ? 'bad' : 'hp'} id="run-at" aria-live="polite">
                    {noBranch ? (
                      `The repository has no branch ${branch}. One of a fork cannot be started here.`
                    ) : p ? (
                      <>
                        {moved ? 'It has moved on meanwhile: now ' : 'At its newest commit, '}
                        {p.commit_url ? (
                          <a className="lnk mono" href={p.commit_url} target="_blank" rel="noopener noreferrer">
                            {p.commit.slice(0, 7)}
                          </a>
                        ) : (
                          <span className="mono">{p.commit.slice(0, 7)}</span>
                        )}
                        .
                      </>
                    ) : error ? (
                      'At its newest commit.'
                    ) : (
                      'Its newest commit is being asked for.'
                    )}
                  </p>
                </section>
                <section className="f">
                  <h2>
                    <label htmlFor="run-workflow">What to run</label>
                  </h2>
                  <span className={'in' + (pickFault ? ' bad' : '')}>
                    <select
                      id="run-workflow"
                      value={form.workflow}
                      aria-invalid={!!pickFault || undefined}
                      onChange={(e) => {
                        const workflow = e.target.value;
                        touched.workflow = true;
                        update((f) => ({ ...f, workflow }));
                      }}
                    >
                      {choices(known, form.workflow).map((c) => (
                        <option key={c.value} value={c.value}>
                          {c.label}
                        </option>
                      ))}
                    </select>
                    <Icon name="chev-d" size={14} />
                  </span>
                  {pickFault && <p className="bad">{pickFault}</p>}
                </section>
              </>
            )}
            <Params
              repo={repo.full_name}
              preview={known}
              settled={!!known || !!error}
              unread={!!known && unread(known)}
              none={noTarget ? 'They are told with what will start.' : undefined}
              undecided={noTarget}
              sorted={sorted}
              faults={faults}
              unsaid={(v) => unsaid(v, base)}
              onNaming={setNaming}
              onChange={(to, typed) => {
                for (const v of form.vars) touched.vars.add(v.name);
                update((f) => ({ ...f, vars: to(f.vars) }), typed);
              }}
            />
            {!deploy && (
              <section className="f after">
                <h2>
                  <label htmlFor="run-message">
                    Message <span className="opt">optional</span>
                  </label>
                </h2>
                <input
                  id="run-message"
                  className="in say"
                  value={message}
                  maxLength={500}
                  placeholder="why it runs"
                  onChange={(e) => setMessage(e.target.value)}
                />
                <p className="hp">Stands in the lists in place of the commit’s own.</p>
              </section>
            )}
          </div>
          <Answer
            boxRef={answer}
            repo={repo.full_name}
            forge={forge}
            p={p}
            deploy={deploy && { number: deploy.pipeline, to }}
            error={error}
            noBranch={noBranch}
            waited={waited}
            old={!!p && !current}
            refused={isRefusal(status)}
            busy={preview.isFetching}
            marked={faults.size > 0}
            started={fault}
            onRead={() => void preview.refetch()}
            onAnother={again && fault && !failed ? () => void start(true) : undefined}
          />
        </div>
        <p className="vh" role="status">
          {current && (p || error) ? `${what}${differs && `, ${differs}`}` : ''}
        </p>
        {phone ? (
          <div className="own-bar bar">
            <Back up={() => void navigate(up)} />
            {says}
            {go}
          </div>
        ) : (
          <div className="bar">
            {says}
            <Link
              className="btn quiet"
              {...up}
              aria-disabled={starting || undefined}
              onClick={(e) => starting && e.preventDefault()}
            >
              Cancel
            </Link>
            {go}
          </div>
        )}
      </form>
    </>
  );
}

const NO_HELP = { autoCapitalize: 'off', autoComplete: 'off', spellCheck: false, maxLength: MAX_DEPLOY_TEXT } as const;

function DeployFields({
  targetRef,
  deploy,
  before,
  onChange,
}: {
  targetRef: Ref<HTMLInputElement>;
  deploy: Deploy;
  /** the targets used before */
  before: string[] | undefined;
  onChange: (to: Partial<Deploy>, typed: boolean) => void;
}) {
  // there it would bring the keyboard over the form
  const phone = useLayout() === 'phone';
  return (
    <>
      <section className="f">
        <h2>
          <label htmlFor="run-target">Target</label>
        </h2>
        <input
          {...NO_HELP}
          ref={targetRef}
          id="run-target"
          className="in"
          value={deploy.to}
          autoFocus={!deploy.to && !phone}
          aria-describedby={before?.length ? 'run-before' : undefined}
          onChange={(e) => onChange({ to: e.target.value }, true)}
        />
        {!!before?.length && (
          <p className="hp" id="run-before">
            Used before:{' '}
            {before.map((t, i) => (
              <Fragment key={t}>
                {i > 0 && ', '}
                <button type="button" className="lnk" onClick={() => onChange({ to: t }, false)}>
                  {t}
                </button>
              </Fragment>
            ))}
          </p>
        )}
      </section>
      <section className="f">
        <h2>
          <label htmlFor="run-task">
            Task <span className="opt">optional</span>
          </label>
        </h2>
        <input
          {...NO_HELP}
          id="run-task"
          className="in"
          value={deploy.task}
          onChange={(e) => onChange({ task: e.target.value }, true)}
        />
      </section>
    </>
  );
}
