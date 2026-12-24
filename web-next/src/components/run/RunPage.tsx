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
// beside them what will start. Start works at once, whatever is still read.
import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate, useRouter } from '@tanstack/react-router';
import { HttpError, idempotencyKey, keys } from '../../lib/api/client';
import { repeated, runQ, startRun, valuesMissing } from '../../lib/api/run';
import { runRepoQ, type RunRepo } from '../../lib/api/runRepo';
import type { RunPreview, RunRequest } from '../../lib/api/types';
import { useClock } from '../../lib/hooks';
import { forgeName } from '../../lib/forge';
import { useLive } from '../../lib/live/useLive';
import { useLayout, useStyled } from '../../lib/layout';
import { runLink } from '../../lib/links';
import {
  change,
  choices,
  count,
  EMPTY,
  formOf,
  pickedFault,
  requestOf,
  running,
  searchOf,
  setWords,
  sortVars,
  unread,
  unsaid,
  varFaults,
  verdict,
  type RunBase,
  type RunForm as Form,
} from '../../lib/model/run';
import type { RunSearch } from '../../lib/model/runSearch';
import { repoParams } from '../../lib/model/pipelines';
import { reasonOf } from '../../lib/reason';
import { Back } from '../Back';
import { Icon } from '../glyphs';
import { RepoTag } from '../RepoTag';
import { Sign } from '../Sign';
import { Unread } from '../Unread';
import { Answer, type StartFault } from './Answer';
import { BranchPick } from './BranchPick';
import { Params } from './Params';
import narrow from './RunPhone.css?url';
import './RunPage.css';

const route = getRouteApi('/r/$owner/$repo/run');

/** What is typed is asked for once the typing rests. */
const TYPING_MS = 350;
const MAC = /Mac|iP/.test(navigator.platform);

export function RunPage() {
  const { owner, repo: name } = route.useParams();
  const search = route.useSearch();
  const qc = useQueryClient();
  const full = `${owner}/${name}`;
  const repo = useQuery(runRepoQ(qc, full));
  // the pipeline to repeat; the address changes with the form, and is read only as it opens
  const from = useQuery({
    queryKey: ['run-from', full, search.from],
    queryFn: () => repeated(qc, full, search.from!),
    enabled: search.from !== undefined,
    staleTime: Infinity,
    retry: false,
  });
  const styled = useStyled(narrow);
  const live = useLive();
  useEffect(() => live.start(), [live]);
  const waits = !styled || repo.isPending || (search.from !== undefined && from.isPending);
  // one of a fork ran on a branch that is not here
  const fork = !!from.data?.from_fork;
  const p = fork ? undefined : from.data;
  const base = useMemo<RunBase>(
    () =>
      p ? { branch: p.source_branch ?? p.branch, workflow: p.picked_workflow ?? '', vars: p.variables ?? {} } : EMPTY,
    [p],
  );
  const lost = search.from !== undefined && !waits && !p;
  return (
    <div className="rnp">
      <div className="crumbs">
        <Sign icon="pipes" small />
        <RepoTag repo={full} />
        <Link to="/pipelines" search={{ repo: [full] }}>
          {name}
        </Link>
      </div>
      <div className="head">
        <h1>
          Run a pipeline
          {p && <span className="k"> as #{p.number}</span>}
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
              {from.error
                ? `#${search.from} could not be read: ${reasonOf(from.error)}`
                : fork
                  ? `#${search.from} ran on a branch of a fork, which cannot be started here.`
                  : `There is no #${search.from}.`}{' '}
              The form has the defaults.
            </p>
          )}
          {p && valuesMissing(p) && (
            <p className="lostrun" role="status">
              The values of its variables are not told to you: {p.variable_names!.join(', ')}. Without them it starts
              with the defaults.
            </p>
          )}
          <RunForm
            key={`${full} ${search.from ?? ''}`}
            repo={repo.data}
            base={base}
            from={search.from}
            opened={search}
          />
        </>
      )}
    </div>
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

/** A start whose end is not known: it is sent again as it was, with its key, so that it starts once. */
interface Lost {
  req: RunRequest;
  key: string;
  branch: string | undefined;
  why: string;
}

const sameRequest = (a: RunRequest, b: RunRequest) => JSON.stringify(a) === JSON.stringify(b);

/** What is known of a lost start, by whether the form still asks for the same. */
const lostFault = (lost: Lost, same: boolean): StartFault => ({
  title: 'It is not known whether it started',
  ...(same
    ? {
        short: 'Not known whether it started',
        why: lost.why + ' Press Start again: it starts once, even if this one came through.',
      }
    : {
        short: 'May be a second pipeline',
        why: 'The form was changed since: a start now may make a second pipeline.',
        branch: lost.branch,
      }),
});

/** The server itself tells of a forge that is silent with these codes; any other 5xx may come after it was made. */
const isUnknown = (e: unknown) =>
  !(e instanceof HttpError) || (e.status >= 500 && !['unavailable', 'timeout'].includes(e.code));
/** Refused before the key is looked at: of a start sent before with it this tells nothing. */
const BEFORE_KEY = [401, 403, 404, 429];

/** Why nothing started. */
function startError(e: HttpError, repo: string): StartFault {
  const title = 'It did not start';
  const short = title;
  if (e.status === 403) return { title, short, why: `To start it you need push access to ${repo}.` };
  return { title, short, why: reasonOf(new Error(e.message.replace(/^branch: /, ''))) };
}

/** What is asked of the files, or of the start, is refused: not for a while, but as it is. */
const isRefusal = (status: number) => status >= 400 && status < 500 && status !== 429;

function RunForm({ repo, base, from, opened }: { repo: RunRepo; base: RunBase; from?: number; opened: RunSearch }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const router = useRouter();
  const phone = useLayout() === 'phone';
  const [form, setForm] = useState<Form>(() => formOf(opened, base));
  const [message, setMessage] = useState('');
  /** the form as it is asked about: behind the other while one types */
  const [asked, setAsked] = useState(form);
  const [failed, setFailed] = useState<StartFault>();
  const newest = useRef(form);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const update = (to: (f: Form) => Form, typed = false) => {
    const next = to(newest.current);
    newest.current = next;
    setForm(next);
    setFailed(undefined);
    clearTimeout(timer.current);
    if (typed) timer.current = setTimeout(setAsked, TYPING_MS, next);
    else setAsked(next);
  };
  useEffect(() => () => clearTimeout(timer.current), []);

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
  const now = useClock(1000, reading);
  const since = useRef({ form, at: Date.now() });
  // from the last change of the form on
  if (since.current.form !== form) since.current = { form, at: Date.now() };
  const waited = reading ? Math.max(0, Math.round((now - since.current.at) / 1000)) : 0;

  const [starting, setStarting] = useState(false);
  const [lost, setLost] = useState<Lost>();
  const req: RunRequest = { ...requestOf(form), ...(message.trim() && { message: message.trim() }) };
  const again = !!lost && sameRequest(lost.req, req);
  const fault = failed ?? (lost && !starting ? lostFault(lost, again) : undefined);
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => void (here.current = false);
  }, []);
  const answer = useRef<HTMLElement>(null);
  const box = useRef<HTMLDivElement>(null);

  const stopped = current && (isRefusal(status) || (!!p && !p.starts));
  // one sent again may be there already: whether the form could start by now does not matter
  const off = !again && (faults.size > 0 || stopped);
  const toAnswer = () => {
    answer.current?.focus({ preventScroll: true });
    answer.current?.scrollIntoView({ block: 'start', behavior: 'smooth' });
  };

  const sending = useRef(false);
  const start = async () => {
    if (sending.current) return;
    if (off) {
      const field = box.current?.querySelector<HTMLElement>('[data-fault]');
      if (faults.size && field) (field.querySelector<HTMLElement>('button') ?? field).focus();
      else toAnswer();
      return;
    }
    sending.current = true;
    setStarting(true);
    setFailed(undefined);
    // the page it leads to is read meanwhile
    void router.loadRouteChunk(router.routesByPath['/r/$owner/$repo/p/$number'])?.catch(() => {});
    const sent = again ? lost : { req, key: idempotencyKey(), branch };
    try {
      const s = await startRun(qc, repo.id, sent.req, sent.key);
      qc.setQueryData(keys.pipeline(s.id), s);
      qc.setQueryData(keys.pipelineId(s.repo, s.number), s.id);
      // whoever left the form meanwhile stays where they are: the lists tell of it
      // (the form is there for a while yet, until the next page is read)
      if (here.current && router.latestLocation.pathname === own) await navigate(runLink(s.repo, s.number));
    } catch (e) {
      const refusal = e instanceof HttpError && e;
      if (isUnknown(e) || (again && refusal && BEFORE_KEY.includes(refusal.status)))
        setLost({ ...sent, why: reasonOf(e) });
      else if (refusal) {
        // of another one sent before nothing more is known
        if (again) setLost(undefined);
        setFailed(startError(refusal, repo.full_name));
      }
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
  const differs = [cancels, diff, setWords(sorted, known)].filter(Boolean).join(' · ');
  const what = fault
    ? fault.short
    : p && !current
      ? 'Reading…'
      : error && !p
        ? noBranch
          ? 'No such branch'
          : isRefusal(status)
            ? 'It cannot be started now'
            : 'Not known what will start'
        : !p
          ? 'Reading the files'
          : verdict(p) === 'starts'
            ? count(running(p).length)
            : verdict(p) === 'errors'
              ? 'It cannot start as it is'
              : 'Nothing to start';
  const press = () => {
    if (noBranch && !again) box.current?.querySelector<HTMLElement>('[data-testid="run-branch"]')?.focus();
    else void start();
  };
  const label = starting ? 'Starting…' : known || error || form.vars.length ? 'Start' : 'Start with defaults';
  const says = (
    <button type="button" className="says" onClick={toAnswer} data-testid="run-says">
      <b>{what}</b>
      <span>
        {differs || `on ${branch ?? 'the default branch'}`}
        {faults.size > 0 && ' · a field needs a look'}
      </span>
    </button>
  );
  const go = (
    <button
      type="button"
      className="btn pri"
      onClick={press}
      aria-keyshortcuts="Control+Enter Meta+Enter"
      aria-disabled={off || starting || (noBranch && !again) || undefined}
      aria-busy={starting}
      data-testid="run-start"
    >
      {label} {!phone && !starting && <kbd aria-hidden="true">{MAC ? '⌘' : 'Ctrl'} ↵</kbd>}
    </button>
  );

  return (
    <form
      className="card frm"
      // Enter in a field starts nothing
      onSubmit={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        const at = e.target as HTMLElement;
        if (e.key !== 'Enter' || !(e.ctrlKey || e.metaKey) || e.defaultPrevented || at.closest('a, [role="dialog"]'))
          return;
        e.preventDefault();
        if (!e.repeat) press();
      }}
    >
      <div className="cols" ref={box}>
        <div className="l">
          <section className="f">
            <h2>Branch</h2>
            <BranchPick
              repo={repo.id}
              branch={branch}
              defaultBranch={repo.default_branch || (form.branch === undefined ? p?.branch : undefined)}
              describedBy="run-at"
              fault={noBranch}
              onPick={(b) =>
                update((f) => ({ ...f, branch: b === repo.default_branch && !base.branch ? undefined : b }))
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
          <Params
            repoId={repo.id}
            preview={known}
            settled={!!known || !!error}
            unread={!!known && unread(known)}
            sorted={sorted}
            faults={faults}
            unsaid={(v) => unsaid(v, base)}
            onNaming={setNaming}
            onChange={(to, typed) => update((f) => ({ ...f, vars: to(f.vars) }), typed)}
          />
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
        </div>
        <Answer
          boxRef={answer}
          repo={repo.full_name}
          forge={forge}
          p={p}
          error={error}
          noBranch={noBranch}
          waited={waited}
          old={!!p && !current}
          refused={isRefusal(status)}
          busy={preview.isFetching}
          marked={faults.size > 0}
          started={fault}
          onRead={() => void preview.refetch()}
        />
      </div>
      <p className="vh" role="status">
        {current && (p || error) ? `${what}${differs && `, ${differs}`}` : ''}
      </p>
      {phone ? (
        <div className="own-bar bar">
          <Back up={() => void navigate({ to: '/pipelines', search: { repo: [repo.full_name] } })} />
          {says}
          {go}
        </div>
      ) : (
        <div className="bar">
          {says}
          <Link className="btn quiet" to="/pipelines" search={{ repo: [repo.full_name] }}>
            Cancel
          </Link>
          {go}
        </div>
      )}
    </form>
  );
}
