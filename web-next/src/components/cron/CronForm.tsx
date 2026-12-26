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

// The form of a cron made here. It works at once: when it runs is told by the
// server without the forge, what it starts once the files are read.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useBlocker, useNavigate } from '@tanstack/react-router';
import { HttpError } from '../../lib/api/client';
import { keepCron, saveCron, setupQ } from '../../lib/api/cronSetup';
import type { RunRepo } from '../../lib/api/runRepo';
import type { CronList, CronProblem, CronRequest, CronView, RunPreview } from '../../lib/api/types';
import { runCron } from '../../lib/api/cronActions';
import { NotKnown } from '../../lib/api/kept';
import { forgeName } from '../../lib/forge';
import { useClock } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { cronFormLink, cronLink, runLink } from '../../lib/links';
import {
  blocks,
  formOf,
  holds,
  lets,
  maybeSent,
  meet,
  ownZone,
  runRequest,
  saveRequest,
  scheduleRequest,
  settled as settledWith,
  startsNothing,
  take,
  touch,
  usualZone,
  valuesHidden,
  waited as waitedFor,
  waiter,
  waits,
  whenWords,
  wordsFault,
  type CronForm as Form,
  type Met,
} from '../../lib/model/cronForm';
import { sentence } from '../../lib/model/crons';
import { choices, count, running, sortVars, unread, varFaults } from '../../lib/model/run';
import { repoParams } from '../../lib/model/pipelines';
import { reasonOf } from '../../lib/reason';
import { Back } from '../Back';
import { Answer } from '../run/Answer';
import { isRefusal, submitKeys, useAsked, useWaited } from '../run/asking';
import { BranchPick } from '../run/BranchPick';
import { Leaving } from '../run/Leaving';
import { Params } from '../run/Params';
import { CronHead, GoneHead, Meanwhile, Mono, RepoProblem } from './CronHead';
import { NextRuns } from './NextRuns';
import { Untold } from './Untold';
import { NOTHING_RUNS, useCronDo } from './useCronDo';
import { Pick, When } from './When';

/** Names the files wait for: the others are counted. */
const WAITED = 4;
/** The `when` of the one picked does not count: each can be. */
const NEVER: string[] = [];
const NONE: CronView[] = [];
const capital = (s: string) => s[0]!.toUpperCase() + s.slice(1);

interface Failed {
  title: string;
  why: string;
  /** its runs tell more */
  runs?: boolean;
  /** what others changed too is to be looked at */
  clash?: boolean;
}

/** Why the run of a new cron failed: told at its own address, which is another page. */
let handed: { id: number; failed: Failed } | undefined;

const NOTHING = new Error(NOTHING_RUNS);
/** The cron could not be read again before it is saved. */
class Unread extends Error {}

/** Whether it may have come through though no good answer did. */
const isLost = (e: unknown) =>
  !(e instanceof HttpError) || (e.status >= 500 && !['unavailable', 'timeout'].includes(e.code));

export function CronForm({
  repo,
  list,
  settled,
  cron: given,
  copy,
}: {
  repo: RunRepo;
  list: CronList | undefined;
  /** the crons are read, or could not be */
  settled: boolean;
  /** the one to change */
  cron?: CronView;
  /** the one a new one begins from */
  copy?: CronView;
}) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const phone = useLayout() === 'phone';
  const clock = useClock(30_000);
  const own = ownZone();
  const crons = list?.items ?? NONE;
  /** as it was opened: what others change meanwhile is not sent back */
  const [opened, setOpened] = useState(given);
  // whether it is on is as it is now
  const listed = crons.find((c) => c.id === opened?.id);
  const cron = listed ?? opened;
  /** somebody has deleted it: what is here is of a new one */
  const gone = !!opened && !!list && !listed;
  const was = gone ? undefined : opened;
  const { form, asked, update: change } = useAsked<Form>(() => formOf(given ?? copy, !given));
  const [failed, setFailed] = useState(() => (handed && handed.id === given?.id ? handed.failed : undefined));
  useEffect(() => void (handed = undefined), []);
  /** what others changed since it was opened */
  const [met, setMet] = useState<Met[]>([]);
  useEffect(() => {
    if (!failed?.clash) return;
    document.querySelector('[data-testid="cron-met"]')?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  }, [failed]);
  const [saving, setSaving] = useState<'save' | 'run'>();
  const sending = useRef(false);
  /** what was sent without an answer: the cron may have it */
  const ours = useRef<CronRequest>(undefined);
  const put: typeof change = (to, typed) => {
    // what is typed while it is saved would not be in it
    if (sending.current) return;
    setFailed(undefined);
    change(to, typed);
  };
  /** each input of a person: what it changes is theirs from then on */
  const update: typeof change = (to, typed) => put((f) => touch(f, to(f), was), typed);
  const usual = useMemo(() => usualZone(crons), [crons]);
  const zone = form.timezone ?? usual ?? own;
  const hidden = valuesHidden(was);

  // the zone of a new one is that of the others: it is asked about once they are read
  const timesQ = useQuery({
    ...setupQ.schedule(qc, repo.id, scheduleRequest(asked, asked.timezone ?? usual ?? own, was?.id)),
    enabled: settled,
  });
  const askQ = useQuery(setupQ.run(qc, repo.id, runRequest(asked, was)));
  const times = timesQ.data;
  const p = askQ.data;
  // of an answer to what the form no longer asks nothing is concluded
  const timesNow = asked === form && !timesQ.isPlaceholderData;
  const current = asked === form && !askQ.isPlaceholderData;
  const status = askQ.error instanceof HttpError ? askQ.error.status : 0;
  /** the newest answer of a branch: its parameters stay in the form when the next one fails */
  const last = useRef(new Map<string, RunPreview>()).current;
  if (p?.run && current) last.set(form.branch, p.run);
  const known = p?.run ?? last.get(form.branch);
  const sorted = sortVars(form, known);
  const faults = varFaults(sorted, known);
  // only the names of variables stop it: a value the files do not take is told, and may be of tomorrow's files
  const nameless = sorted.free.some((v) => faults.has(v.id));
  const reading = askQ.isPending || !current;
  const waited = useWaited(form, reading);

  // each tells of its own fields: the other was not asked about them
  const stops = new Map<string, CronProblem>();
  if (timesNow) for (const [f, x] of blocks(times)) if (f !== 'branch' && f !== 'workflow') stops.set(f, x);
  if (current) for (const [f, x] of blocks(p)) if (['branch', 'workflow', 'variables'].includes(f)) stops.set(f, x);
  const noName = !form.name.trim();
  const nameProblem = noName ? undefined : stops.get('name');
  const fault = wordsFault(form);
  const branchProblem = current ? p?.problems.find((x) => x.field === 'branch') : undefined;
  const workflowProblem = current ? p?.problems.find((x) => x.field === 'workflow') : undefined;
  /** what is not saved is lost with the page */
  const first = useRef(form).current;
  const asSent = (f: Form) => JSON.stringify(saveRequest(f, f.timezone ?? ''));
  const unsaved =
    gone ||
    !!ours.current ||
    (was ? !holds(was, saveRequest(form, form.timezone ?? zone, was)) : asSent(form) !== asSent(first));
  const free = useRef(false);
  const kept = useRef(unsaved);
  useEffect(() => void (kept.current = unsaved));
  const asksToLeave = useCallback(() => kept.current && !free.current, []);
  const leaving = useBlocker({ shouldBlockFn: asksToLeave, enableBeforeUnload: asksToLeave, withResolver: true });
  const does = useCronDo(repo, cron, unsaved, free, !!failed || !!saving);
  const repoProblem = lets(p, 'repo') ?? lets(times, 'repo');
  const inactive = repo.active === false || !!lets(times, 'repo');
  const stopped = noName || stops.size > 0 || !!fault || nameless;
  const nothing = current && startsNothing(p);

  // a cron that is not found is looked for among the crons
  const missing = !!was && (status === 404 || (timesQ.error instanceof HttpError && timesQ.error.status === 404));
  const { reread } = does;
  useEffect(() => {
    if (missing) void reread();
    // once each time it is not found
  }, [missing]);

  /** Brings what others changed into the form: what was changed here stays, and both are told. */
  const bring = (now: CronView): { form: Form; met: Met[] } => {
    const got = meet(form, was, now, ours.current);
    if (got.form !== form) change(() => got.form);
    setOpened(now);
    const keys = new Set(got.met.map((m) => m.key));
    setMet((before) => [...before.filter((m) => !keys.has(m.key)), ...got.met]);
    return got;
  };
  useEffect(() => {
    if (listed && was && !saving && listed !== was) bring(listed);
    // once for each reading of the crons
  }, [listed, saving]);

  const box = useRef<HTMLDivElement>(null);
  const answer = useRef<HTMLElement>(null);
  const [asks, setAsks] = useState(false);
  /** Saves it. Where the answer is lost, the crons are read: they tell whether it came through. */
  const send = async (req: CronRequest): Promise<CronView> => {
    try {
      return await saveCron(qc, repo.id, was?.id, req);
    } catch (e) {
      if (!isLost(e) || !list) throw e;
      if (was) {
        ours.current = req;
        change((f) => maybeSent(f, req));
      }
      const now = await qc.fetchQuery({ ...setupQ.list(repo.id), staleTime: 0 }).catch(() => undefined);
      if (was) {
        const is = now?.items.find((c) => c.id === was.id);
        if (now && !is) throw new HttpError(404, 'not_found', 'It is no more there');
        if (!is || !holds(is, req)) throw e;
        return is;
      }
      const made = now?.items.find((c) => c.name === req.name && !crons.some((x) => x.id === c.id));
      if (!made) throw now ? new HttpError(503, 'lost', 'No answer came, and it is not among the crons') : e;
      return made;
    }
  };
  const save = async (run: boolean) => {
    if (sending.current) return;
    if (stopped) {
      const at = box.current?.querySelector<HTMLElement>(noName ? '[data-testid="cron-name"]' : '[data-fault]');
      at?.focus();
      return;
    }
    sending.current = true;
    setSaving(run ? 'run' : 'save');
    setFailed(undefined);
    let saved: CronView | undefined;
    try {
      let [now, base] = [form, was];
      if (was) {
        const { items } = await qc.fetchQuery({ ...setupQ.list(repo.id), staleTime: 0 }).catch((e: unknown) => {
          throw new Unread(reasonOf(e));
        });
        base = items.find((c) => c.id === was.id);
        if (!base) return;
        const got = bring(base);
        now = got.form;
        if (got.met.some((m) => m.mine !== undefined)) {
          setFailed({
            title: 'Not saved yet',
            why: 'Somebody else changed it too. Save again to have yours.',
            clash: true,
          });
          return;
        }
      }
      const req = saveRequest(now, now.timezone ?? zone, base);
      if (gone && !cron!.enabled) req.enabled = false;
      saved = await send(req);
      keepCron(qc, repo.id, saved);
      setOpened(saved);
      ours.current = undefined;
      const is = saved;
      change((f) => settledWith(f, is));
      setMet([]);
      void does.reread();
      const number = run ? await runCron(qc, repo.id, saved.id) : undefined;
      if (run && number === undefined) throw NOTHING;
      free.current = true;
      // back from there leads to no form of a cron that is made
      await navigate({
        ...(number === undefined ? cronLink(repo.full_name, saved.name) : runLink(repo.full_name, number)),
        replace: !was,
      });
    } catch (e) {
      // it is told once the crons are read again
      if (was && !saved && e instanceof HttpError && e.status === 404) {
        const now = await qc.fetchQuery({ ...setupQ.list(repo.id), staleTime: 0 }).catch(() => undefined);
        if (now && !now.items.some((c) => c.id === was.id)) return;
      }
      const why: Failed = saved
        ? e instanceof NotKnown
          ? {
              title: 'It is saved; it is not known whether it started',
              why: 'No answer came. Save and run now again: it starts no second one.',
              runs: true,
            }
          : { title: 'It is saved, but did not start', why: reasonOf(e) }
        : isLost(e) && !(e instanceof Unread) && !(e instanceof HttpError && e.code === 'lost')
          ? {
              title: 'It is not known whether it was saved',
              why:
                reasonOf(e) +
                (was ? ' Press Save again: it changes nothing twice.' : ' See the crons before you save it again.'),
            }
          : {
              title: 'It was not saved',
              why:
                e instanceof HttpError && e.status === 403
                  ? `To change the crons you need push access to ${repo.full_name}.`
                  : reasonOf(e),
            };
      setFailed(why);
      if (!saved) {
        void timesQ.refetch();
        void askQ.refetch();
      } else if (!was) {
        // it is there now, and so is its address
        handed = { id: saved.id, failed: why };
        free.current = true;
        await navigate({ ...cronFormLink(repo.full_name, saved.id), replace: true });
      }
    } finally {
      sending.current = false;
      setSaving(undefined);
    }
  };

  const forge = forgeName(repo.forge_url ?? p?.run?.commit_url) ?? 'the forge';
  const next = times?.next[0];
  const starts = !p
    ? askQ.error
      ? 'Not known what it starts'
      : 'Reading the files'
    : !current
      ? 'Reading…'
      : p.run
        ? `starts ${count(running(p.run).length)}`
        : 'if that is repaired by then';
  const runs = next ? whenWords(next, clock, zone, own) : '';
  // on a phone there is room for the time alone
  const [what, more] = failed
    ? [phone && failed.runs ? 'Not known if it started' : failed.title, failed.why]
    : noName
      ? ['It needs a name', 'Any name will do']
      : stopped
        ? ['It cannot be saved yet', whyStopped(stops, fault)]
        : inactive
          ? ['It will not run', 'The repository is turned off']
          : branchProblem
            ? ['No run can start', 'Its branch is gone']
            : nothing
              ? ['It would start nothing', 'It can be saved as it is']
              : cron && !cron.enabled
                ? ['It is off', 'Saving does not turn it on']
                : next && timesNow
                  ? [phone ? capital(runs) : `${was ? 'Next' : 'First'} run ${runs}`, starts]
                  : ['Reading…', ''];
  const toAnswer = () => {
    const at = answer.current ?? box.current?.querySelector<HTMLElement>('.r');
    at?.scrollIntoView({ block: 'start', behavior: 'smooth' });
  };
  const says = (
    <button type="button" className="says" onClick={toAnswer} data-testid="cron-says">
      <b>{what}</b>
      <span>{more}</span>
    </button>
  );
  const anyway = !stopped && !inactive && nothing;
  const main = (
    <button
      type="button"
      className={'btn' + (anyway ? '' : ' pri')}
      aria-disabled={stopped || !!saving || undefined}
      aria-busy={saving === 'save'}
      aria-keyshortcuts="Control+Enter Meta+Enter"
      onClick={() => void save(false)}
      data-testid="cron-save"
    >
      {saving === 'save' ? 'Saving…' : gone ? 'Make it anew' : anyway ? 'Save anyway' : 'Save'}
    </button>
  );
  // it would start nothing, or be refused
  const runNow = !anyway && !inactive && !repoProblem && !branchProblem && (
    <button
      type="button"
      className="btn"
      aria-disabled={stopped || !!saving || undefined}
      aria-busy={saving === 'run'}
      onClick={() => void save(true)}
      data-testid="cron-save-run"
    >
      {saving === 'run' ? 'Starting…' : 'Save and run now'}
    </button>
  );

  const unmade = !was && noName ? waitedFor(p?.names, crons) : [];
  const waiting = waits(p?.names, form.name.trim());
  const taken = nameProblem && crons.find((c) => c.name === form.name.trim() && c.id !== was?.id);
  return (
    <>
      {/* a new one has its title till it has its own address */}
      {given && cron && !gone && (
        <CronHead repo={repo.full_name} cron={cron} does={does} asks={asks} unsaved={unsaved} onAsk={setAsks} />
      )}
      {leaving.status === 'blocked' && (
        <Leaving title="Leave without saving?" onStay={leaving.reset} onLeave={leaving.proceed}>
          What you changed here is lost.
        </Leaving>
      )}
      {gone && (
        <GoneHead
          cron={opened}
          hidden={valuesHidden(opened)}
          busy={stopped || !!saving}
          onMake={() => void save(false)}
        />
      )}
      <Meanwhile
        met={met}
        onTake={(key) => {
          put((f) => take(f, opened!, key));
          setMet(met.filter((m) => m.key !== key));
        }}
      />
      {repoProblem && <RepoProblem repo={repo.full_name} problem={repoProblem} off={inactive} />}
      <form
        className="card frm"
        onSubmit={(e) => e.preventDefault()}
        onKeyDown={submitKeys(() => void save(false))}
        aria-busy={!!saving}
        data-testid="cron-form"
      >
        <div className="cols" ref={box}>
          <div className="l">
            <section className="f o1">
              <div className="two">
                <div>
                  <h2>
                    <label htmlFor="cron-name">Name</label>
                  </h2>
                  <input
                    id="cron-name"
                    className={'in' + (nameProblem ? ' bad' : '')}
                    value={form.name}
                    placeholder="nightly"
                    maxLength={250}
                    autoFocus={!was && !phone}
                    autoCapitalize="off"
                    autoComplete="off"
                    spellCheck={false}
                    aria-invalid={!!nameProblem || undefined}
                    aria-describedby="cron-name-is"
                    data-fault={nameProblem ? true : undefined}
                    data-testid="cron-name"
                    onChange={(e) => {
                      const name = e.target.value;
                      update((f) => ({ ...f, name }), true);
                    }}
                  />
                  <div id="cron-name-is" aria-live="polite">
                    {nameProblem ? (
                      <p className="bad">
                        {sentence(nameProblem.message)}{' '}
                        {taken && (
                          <Link className="lnk" {...cronFormLink(repo.full_name, taken.id)}>
                            Open it
                          </Link>
                        )}
                      </p>
                    ) : waiting.length > 0 ? (
                      <p className="hp">
                        {capital(waiting.map(waiter).join(', '))}{' '}
                        {waiting.length > 1 || waiting[0]!.steps?.[1] ? 'wait' : 'waits'} for this name.
                      </p>
                    ) : (
                      was && <p className="hp">Under a new name its history begins anew.</p>
                    )}
                  </div>
                  {unmade.length > 0 && (
                    <div className="wait4" data-testid="cron-waited">
                      <p>The files wait for crons that nobody has made:</p>
                      {unmade.slice(0, WAITED).map((n) => (
                        <div key={n.name}>
                          <span>
                            <b>{n.name}</b>
                            {waiter(n)}
                          </span>
                          <button
                            type="button"
                            className="btn sm"
                            onClick={() => {
                              document.getElementById('cron-name')?.focus();
                              update((f) => ({ ...f, name: n.name }));
                            }}
                          >
                            Use it<span className="vh"> {n.name}</span>
                          </button>
                        </div>
                      ))}
                      {unmade.length > WAITED && <p>and {unmade.length - WAITED} more</p>}
                    </div>
                  )}
                </div>
                <div>
                  <h2>Branch</h2>
                  <BranchPick
                    repo={repo.id}
                    branch={form.branch || list?.default_branch || repo.default_branch || p?.run?.branch}
                    defaultBranch={list?.default_branch || repo.default_branch}
                    describedBy="cron-branch-is"
                    fault={!!branchProblem?.blocks}
                    onPick={(b) =>
                      update((f) => ({ ...f, branch: b === (list?.default_branch || repo.default_branch) ? '' : b }))
                    }
                  />
                  <p
                    className={branchProblem ? (branchProblem.blocks ? 'bad' : 'warn') : 'hp'}
                    id="cron-branch-is"
                    aria-live="polite"
                  >
                    {branchProblem
                      ? sentence(branchProblem.message)
                      : !form.branch && 'Follows the default branch if that changes.'}
                  </p>
                </div>
              </div>
            </section>
            <When
              form={form}
              zone={zone}
              usual={usual}
              own={own}
              problem={fault ? undefined : stops.get('schedule')}
              zoneProblem={stops.get('timezone')}
              onChange={update}
            />
            <section className="f o4">
              <h2>
                <label htmlFor="cron-workflow">What to run</label>
              </h2>
              <Pick
                id="cron-workflow"
                value={form.workflow}
                bad={!!workflowProblem?.blocks}
                describedBy="cron-workflow-is"
                onPick={(workflow) => update((f) => ({ ...f, workflow }))}
              >
                {choices(known, form.workflow, 'All that run on crons', NEVER).map((c) => (
                  <option key={c.value} value={c.value}>
                    {c.label}
                  </option>
                ))}
              </Pick>
              <p className={workflowProblem ? (workflowProblem.blocks ? 'bad' : 'warn') : 'hp'} id="cron-workflow-is">
                {workflowProblem
                  ? sentence(workflowProblem.message)
                  : form.workflow && (
                      <>
                        It runs whatever its <Mono>when</Mono> says.
                      </>
                    )}
              </p>
            </section>
            {hidden ? (
              <section className="f after o6">
                <h2>Parameters</h2>
                <p className="hp">
                  Its variables <Mono>{was!.variable_names!.join(', ')}</Mono> stay as they are: their values are not
                  told to you now.
                </p>
              </section>
            ) : (
              <Params
                repo={repo.full_name}
                preview={known}
                settled={!!known || !!askQ.error || !!p}
                unread={!!known && unread(known)}
                sorted={sorted}
                faults={faults}
                unsaid={() => false}
                onChange={(to, typed) => update((f) => ({ ...f, vars: to(f.vars) }), typed)}
              />
            )}
            {phone && runNow && <section className="f o7">{runNow}</section>}
          </div>
          <div className="r">
            <NextRuns
              repo={repo.full_name}
              p={times}
              zone={zone}
              own={own}
              crons={crons}
              id={was?.id}
              starts={!nothing}
              why={
                inactive
                  ? 'None while the repository is turned off.'
                  : stops.has('schedule')
                    ? 'They are told once the expression is right.'
                    : stops.has('timezone')
                      ? 'They are told once the time zone is right.'
                      : timesQ.error && !times
                        ? `They could not be worked out. ${reasonOf(timesQ.error)}`
                        : undefined
              }
              off={!!cron && !cron.enabled}
              old={!timesNow}
            />
            {failed && (
              <section className="ans o5" role="alert" data-testid="cron-failed">
                <h2>{failed.title}</h2>
                <p>{failed.why}</p>
                {failed.runs && cron && (
                  <div className="acts">
                    <Link className="btn" {...cronLink(repo.full_name, cron.name)}>
                      See its runs
                    </Link>
                  </div>
                )}
              </section>
            )}
            {p && !p.run ? (
              <Untold p={p} off={inactive} busy={askQ.isFetching} onRead={() => void askQ.refetch()} />
            ) : (
              <Answer
                boxRef={answer}
                repo={repo.full_name}
                forge={forge}
                p={p?.run}
                error={askQ.error}
                noBranch={false}
                waited={waited}
                old={!!p && !current}
                refused={isRefusal(status)}
                busy={askQ.isFetching}
                marked={faults.size > 0}
                started={undefined}
                of="cron"
                folds={phone}
                onRead={() => void askQ.refetch()}
              />
            )}
            {p?.variables_hidden && (
              <section className="ans o5">
                <p>This is worked out without its variables: with them it may start others.</p>
              </section>
            )}
          </div>
        </div>
        <p className="vh" role="status">
          {timesNow && current ? `${what}. ${more}` : ''}
        </p>
        {phone ? (
          <div className="own-bar bar">
            <Back
              up={() => void navigate({ to: '/r/$owner/$repo/settings/crons', params: repoParams(repo.full_name) })}
            />
            {says}
            {main}
          </div>
        ) : (
          <div className="bar">
            {says}
            <Link className="btn quiet" to="/r/$owner/$repo/settings/crons" params={repoParams(repo.full_name)}>
              Cancel
            </Link>
            {runNow}
            {main}
          </div>
        )}
      </form>
    </>
  );
}

function whyStopped(stops: ReadonlyMap<string, CronProblem>, fault: string | undefined): string {
  if (fault) return fault;
  const [field] = [...stops.keys()];
  switch (field) {
    case undefined:
    case 'variables':
      return 'A variable needs a look';
    case 'name':
      return 'The name cannot be taken';
    case 'schedule':
      return 'The expression has a mistake';
    case 'timezone':
      return 'There is no such time zone';
    case 'branch':
      return 'There is no such branch';
    default:
      return sentence(stops.get(field)!.message);
  }
}
