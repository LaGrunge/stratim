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

// The header of the pipeline page: where it is, its title and status, and
// what can be done with it: restart or cancel, its pull request or commit on
// the forge, and a menu of the rest. Who may not push is told so
// in place of a restart; cancel is shown to everyone, and a refusal says why under the header.
import { memo, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import { cancelPipeline, getFile, HttpError, keepAnswer, keys } from '../../lib/api/client';
import { NotKnown } from '../../lib/api/kept';
import { restartAs, useLost, type Way } from '../../lib/api/restart';
import { planKey } from '../../lib/api/restartPlan';
import type { PipelineSummary, RestartPlan } from '../../lib/api/types';
import {
  actionError,
  cancelNote,
  deployment,
  canCancel,
  restartableWorkflows,
  noRestart,
  restartOffer,
  stillFinishing,
  type Action,
} from '../../lib/model/actions';
import { hasPipelineErrors, pipelineWarnings } from '../../lib/model/pipelineErrors';
import { type Counts, queuedAt } from '../../lib/model/pipeline';
import { ago } from '../../lib/model/days';
import { clock, human, spanSeconds, statusWord } from '../../lib/model/words';
import { kindOf, repoTag, type Kind } from '../../lib/model/kind';
import { hhmm } from '../../lib/model/days';
import { menuKeys } from '../../lib/focus';
import { usePopover, useShortcuts, useWhoami } from '../../lib/hooks';
import { useSecondClick } from '../../lib/secondClick';
import { useCopy } from '../../lib/clipboard';
import { forgeName } from '../../lib/forge';
import { putFirst } from '../../lib/api/menu';
import { runLink, startLink } from '../../lib/links';
import {
  canceledParts,
  firstError,
  firstNote,
  metadataCommand,
  metadataError,
  metadataFile,
  pipelineMenu,
  waits,
} from '../../lib/model/menu';
import { saveAs } from '../../lib/save';
import { useLayout } from '../../lib/layout';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { Avatar } from '../avatar';
import { Back } from '../Back';
import { Tickets, Title } from '../PullTitle';
import { Glyph, Icon } from '../glyphs';
import { Gear } from '../settings/Gear';
import { Pop } from '../Sheet';
import { Sign } from '../Sign';
import { RestartText } from './RestartText';
import { CopyItem, Line, Menu } from './Menu';
import { DecideButtons, type Deciding } from './Approval';
import { CHOICES, loadRestart, PLAN_TO_COME, PlanLine, RestartChoice, RestartOf, type Choice } from './restartChoice';
import './Header.css';

/** The links of a pipeline on its forge: the PR, the commit, (on GitHub) its branch, and the repository. */
function forgeLinks(p: PipelineSummary): { label: string; href: string; mono?: string }[] {
  const out: { label: string; href: string; mono?: string }[] = [];
  if (p.pull_request && p.pull_request_url)
    out.push({ label: `Pull request #${p.pull_request}`, href: p.pull_request_url });
  if (p.commit_url) out.push({ label: 'Commit', mono: p.commit.slice(0, 7), href: p.commit_url });
  const base = p.commit_url?.replace(/(\/-)?\/commits?\/[^/]+$/, '');
  if (!base || base === p.commit_url) return out;
  // a branch page only where its URL is known: GitHub's /tree/; a PR's branch may be on a fork
  if (forgeName(base) === 'GitHub' && !p.pull_request && p.branch && p.trigger !== 'tag')
    out.push({
      label: 'Branch',
      mono: p.branch,
      href: `${base}/tree/${p.branch.split('/').map(encodeURIComponent).join('/')}`,
    });
  out.push({
    label: 'Repository on ' + (forgeName(base) ?? 'the forge'),
    mono: p.repo,
    href: base,
  });
  return out;
}

/** An agent stops a step within seconds: later the button to tell it so is back. */
const TELL_AGAIN_MS = 30_000;

function openExternal(href: string) {
  window.open(href, '_blank', 'noopener,noreferrer');
}

export const Header = memo(function Header({
  p,
  owner,
  repo,
  now,
  counts,
  compact = false,
  deciding,
  warningsOpen = false,
  onWarnings,
  onConfig,
}: {
  p: PipelineSummary;
  owner: string;
  repo: string;
  now: number;
  counts: Counts;
  /** a step or the config is open: one line, so that the tree and the log get the height */
  compact?: boolean;
  deciding: Deciding;
  /** the warnings of the config are shown on the page */
  warningsOpen?: boolean;
  onWarnings?: () => void;
  onConfig: () => void;
}) {
  const kind = kindOf(p.status);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [busy, setBusy] = useState<Action | undefined>();
  const [error, setError] = useState<string | undefined>();
  /** nothing broke: the plan changed, and what the button does with it */
  const [moved, setMoved] = useState<{ text: string; passed?: number } | undefined>();
  /** how many workflows of it were put first */
  const [first, setFirst] = useState<number>();
  /** as long as they wait; that none does, till it has ended */
  if (first !== undefined && (first ? !waits(p) : !canCancel(p.status))) setFirst(undefined);
  /** what of the menu is on its way, one at a time */
  const [doing, setDoing] = useState<'first' | 'metadata'>();
  /** the run that came of a restart while another pipeline was on the page */
  const [made, setMade] = useState<{ of: number; run: PipelineSummary }>();
  /** what is asked before it is done: to cancel it, or to stop its finishing steps too */
  const [asking, setAsking] = useState<'cancel' | 'finish'>();
  /** the finishing steps were told to stop, and end soon: they can be told again if they do not */
  const [ending, setEnding] = useState(false);
  useEffect(() => {
    if (!ending) return;
    const t = setTimeout(() => setEnding(false), TELL_AGAIN_MS);
    return () => clearTimeout(t);
  }, [ending]);
  /** the note of a restart without an answer was put away */
  const [quiet, setQuiet] = useState(false);
  const offer = restartOffer(p.status, counts.fail + counts.killed, p.workflows.length, restartableWorkflows(p));
  // who may not push is told so by the line of the plan
  const may = p.may_restart === true || p.rights.state !== 'fresh';
  const [choice, setChoice] = useState<Choice>('failed');
  const failedOnly = offer === 'failed' && choice === 'failed';
  const lost = useLost(offer && p.id, failedOnly);
  const menu = usePopover<HTMLDivElement>();
  const planned = usePopover<HTMLDivElement>();
  // the line of the plan is not on the way to the first content: its code and its answer come after
  const [painted, setPainted] = useState(false);
  useEffect(() => {
    let t: ReturnType<typeof setTimeout>;
    const id = requestAnimationFrame(() => (t = setTimeout(() => setPainted(true))));
    return () => {
      cancelAnimationFrame(id);
      clearTimeout(t);
    };
  }, []);
  // one that waits for an approval is declined
  const cancelable = canCancel(p.status) && p.status !== 'blocked';
  const finishing = stillFinishing(p);
  const stops = finishing && ending;
  // somebody else canceled it meanwhile: a yes to the one question is none to the other
  if (asking && (asking === 'finish') !== finishing) setAsking(undefined);
  const links = forgeLinks(p);
  const primary = links[0];
  const phone = useLayout() === 'phone';
  // a phone has the buttons of the card in the bar, and nothing beside them
  const decides = phone && p.status === 'blocked' && p.rights.push === true;

  // a new pipeline page starts without the note of the one before
  useEffect(() => {
    setError(undefined);
    setMoved(undefined);
    setMade(undefined);
    setFirst(undefined);
    setDoing(undefined);
    setAsking(undefined);
    setEnding(false);
    setQuiet(false);
    setChoice('failed');
  }, [p.id]);

  const needsPush = noRestart(p);
  /** of the pipeline on the page; 0: the page was left */
  const idRef = useRef(0);
  useLayoutEffect(() => {
    idRef.current = p.id;
    return () => void (idRef.current = 0);
  }, [p.id]);
  const restart = async (way: Way = failedOnly ? 'failed' : 'all') => {
    if (!offer || busy) return;
    if (!may) return setError(needsPush);
    const { id } = p;
    // another pipeline may be on the page when the answer comes
    const here = () => idRef.current === id;
    const seen = qc.getQueryData<RestartPlan>(planKey(p));
    menu.setOpen(false);
    planned.setOpen(false);
    setBusy('restart');
    setFirst(undefined);
    setError(undefined);
    setMoved(undefined);
    setQuiet(false);
    try {
      const s = await restartAs(qc, p.id, way, way === 'failed' ? seen?.key : undefined);
      // the new pipeline's page opens from the cache: its summary is the answer
      qc.setQueryData(keys.pipeline(s.id), s);
      qc.setQueryData(keys.pipelineId(s.repo, s.number), s.id);
      // who went on to something else is not pulled away from it
      if (!here()) return idRef.current && idRef.current !== s.id ? setMade({ of: p.number, run: s }) : undefined;
      await navigate(runLink(s.repo, s.number));
    } catch (e) {
      if (e instanceof HttpError && e.plan) {
        // it does what was looked at or nothing: the plan of now is shown, for another press
        qc.setQueryData(planKey(p), e.plan);
        const { changes, passedSince } = await loadRestart();
        if (!here()) return;
        const passed = passedSince(seen, e.plan);
        setMoved({
          text: `Nothing restarted, the plan changed: ${changes(seen, e.plan).join('; ') || 'see what runs now'}. Press again to ${passed ? 'run them all the same' : 'go by the new plan'}.`,
          passed,
        });
      } else if (!(e instanceof NotKnown) && here()) setError(actionError('restart', p.repo, e));
    } finally {
      setBusy(undefined);
    }
  };

  const askCancel = () => {
    setAsking(finishing ? 'finish' : 'cancel');
    // who waits for it, no event tells
    void qc.invalidateQueries({ queryKey: keys.pipeline(p.id), exact: true });
  };

  const cancel = async () => {
    if (busy) return;
    setAsking(undefined);
    setBusy('cancel');
    setFirst(undefined);
    setError(undefined);
    setMoved(undefined);
    try {
      keepAnswer(qc, await cancelPipeline(qc, p.id, finishing));
      if (finishing && idRef.current === p.id) setEnding(true);
    } catch (e) {
      setError(actionError('cancel', p.repo, e));
    } finally {
      setBusy(undefined);
    }
  };

  /** Does one of the menu, and tells whether it is done; what comes of it is told on the page it was asked on. */
  const act = async <T,>(
    what: 'first' | 'metadata',
    send: () => Promise<T>,
    done: (of: T) => void,
    why: (e: unknown) => string,
  ) => {
    if (doing) return true;
    const { id } = p;
    const here = () => idRef.current === id;
    setDoing(what);
    setError(undefined);
    setFirst(undefined);
    try {
      const got = await send();
      if (here()) done(got);
      return true;
    } catch (e) {
      if (here()) setError(why(e));
      return false;
    } finally {
      if (here()) setDoing(undefined);
    }
  };
  const toFirst = () => void act('first', () => putFirst(qc, p.id), setFirst, firstError);
  const toMetadata = () =>
    act(
      'metadata',
      () => getFile(`api/v2/pipelines/${p.id}/metadata`),
      (data) => saveAs(metadataFile(p), data),
      (e) => metadataError(p.repo, e),
    );

  // a pull request's pipeline leads up to the PR page; any other to the forge's page of its commit
  const pr = p.pull_request && /^\d+$/.test(p.pull_request) ? p.pull_request : undefined;
  const toPull = () => pr && void navigate({ to: '/r/$owner/$repo/pull/$number', params: { owner, repo, number: pr } });

  useShortcuts({
    r: () => void restart(),
    u: () => (pr ? toPull() : primary && openExternal(primary.href)),
    C: () => (cancelable || (finishing && !stops)) && !busy && askCancel(),
  });

  const question = (cancelable || finishing) && asking && (
    <CancelConfirm
      again={finishing}
      note={finishing ? 'Their work is left undone' : cancelNote(p)}
      onYes={() => void cancel()}
      onNo={() => setAsking(undefined)}
    />
  );
  const more = (
    <MoreMenu
      p={p}
      links={phone ? links : []}
      doing={doing}
      onFirst={toFirst}
      onConfig={onConfig}
      onMetadata={toMetadata}
    />
  );
  const actions = (
    <>
      {offer === 'failed' && may && (
        <div className="split pop-anchor" ref={menu.ref} onKeyDown={menuKeys}>
          <button
            className="btn pri"
            onClick={() => void restart()}
            disabled={!!busy}
            aria-busy={busy === 'restart'}
            data-testid="restart"
            title={
              choice === 'full'
                ? 'Run every workflow again as a new pipeline'
                : cancelable
                  ? 'Go on from what failed, now, as a new pipeline; the others run on'
                  : 'Go on from what failed, as a new pipeline'
            }
          >
            <Icon name="restart" />
            {busy === 'restart' ? 'Restarting…' : CHOICES[choice]}
            <kbd>r</kbd>
          </button>
          <button
            className="btn pri icon"
            aria-label="Choose the restart"
            aria-haspopup="menu"
            aria-expanded={menu.open}
            disabled={!!busy}
            onClick={() => menu.setOpen(!menu.open)}
            onKeyDown={(e) => {
              if (e.key !== 'ArrowDown' || menu.open) return;
              e.preventDefault();
              e.stopPropagation();
              menu.setOpen(true);
            }}
            data-testid="restart-choice"
          >
            <Icon name="chev-d" size={14} />
          </button>
          {menu.open && (
            <RestartChoice
              p={p}
              choice={choice}
              onChoice={(c) => {
                setChoice(c);
                // it told of the other choice
                setMoved(undefined);
              }}
              onStart={() => void restart()}
              onPlan={
                compact
                  ? undefined
                  : () => {
                      menu.setOpen(false);
                      planned.setOpen(true);
                    }
              }
              onClose={() => menu.setOpen(false)}
            />
          )}
        </div>
      )}
      {offer && !may && (offer === 'all' || compact || p.rights.push) && (
        <button className="btn" disabled title={needsPush} data-testid="restart">
          <Icon name="restart" />
          {offer === 'all' || phone ? 'Restart' : CHOICES.failed}
        </button>
      )}
      {offer === 'all' && may && (
        <button
          className="btn"
          onClick={() => void restart()}
          disabled={!!busy}
          aria-busy={busy === 'restart'}
          data-testid="restart"
          title="Run it again as a new pipeline"
        >
          <Icon name="restart" />
          {busy === 'restart' ? 'Restarting…' : 'Restart'}
          <kbd>r</kbd>
        </button>
      )}
      {(cancelable || finishing) &&
        (question || (
          <button
            className="btn"
            onClick={askCancel}
            disabled={!!busy || stops}
            aria-busy={busy === 'cancel' || stops}
            data-testid="cancel"
            title={
              finishing
                ? 'It was canceled, and its finishing steps still run: stop them too (Shift C)'
                : 'Cancel the pipeline (Shift C)'
            }
          >
            <Icon name="x" />
            {finishing
              ? busy === 'cancel' || stops
                ? 'Stopping…'
                : 'Stop finishing steps'
              : busy === 'cancel'
                ? 'Cancelling…'
                : 'Cancel'}
          </button>
        ))}
      {pr ? (
        <Link
          className="btn"
          to="/r/$owner/$repo/pull/$number"
          params={{ owner, repo, number: pr }}
          aria-label={phone ? `Pull request #${pr}` : undefined}
          data-testid="pull-link"
        >
          {phone ? <Icon name="pr" /> : 'Pull request '}#{pr}
          <kbd>u</kbd>
        </Link>
      ) : (
        // a phone has it under More
        primary &&
        !phone && (
          <a className="btn" href={primary.href} target="_blank" rel="noopener noreferrer" data-testid="forge-primary">
            {primary.label}
            {primary.mono && <span className="mono">{primary.mono}</span>}
            <kbd>u</kbd>
          </a>
        )
      )}
      {links.length > 0 && !phone && <ForgeMenu links={links} name={forgeName(primary?.href) ?? 'the forge'} />}
      {more}
    </>
  );
  const denied = offer && !may && !compact && (
    <p className="rp-no" data-testid="restart-denied">
      {p.rights.push ? (
        needsPush
      ) : (
        <>
          To restart it you need push access to <span className="mono">{p.repo}</span>.
        </>
      )}
    </p>
  );
  const line = offer === 'failed' && !compact && (
    <div className="rp-at" ref={planned.ref}>
      {!painted && PLAN_TO_COME}
      {painted && (
        <PlanLine
          p={p}
          may={may}
          choice={choice}
          open={planned.open}
          onOpen={planned.setOpen}
          onWhole={() => void restart('start')}
        />
      )}
    </div>
  );
  const note = quiet ? undefined : lost?.text;
  const told = error ?? moved?.text ?? (made && `#${made.of} was restarted.`) ?? note ?? deciding.error;
  // the restart of the other choice, which the button does not send
  const other = note && told === note && !lost?.again ? lost : undefined;
  const calm = !error && !!(moved || made);
  const refused = told && (
    <div className={'act-note' + (calm ? ' warn' : '')} role="alert" data-testid="action-error">
      <Glyph kind={calm ? 'cause' : 'fail'} size={12} />
      <span>
        {told}
        {other && ' Sent again, that one starts once, even if it came through.'}
      </span>
      {!error && moved?.passed && (
        <Link className="btn sm" {...runLink(p.repo, moved.passed)}>
          Open #{moved.passed}
        </Link>
      )}
      {!error && !moved && made && (
        <Link className="btn sm" {...runLink(made.run.repo, made.run.number)}>
          Open #{made.run.number}
        </Link>
      )}
      {other && (
        <button className="btn sm" onClick={() => void restart(other.way)} disabled={!!busy}>
          Send it again
        </button>
      )}
      <button
        className="btn sm icon quiet"
        aria-label="Dismiss"
        onClick={() =>
          error
            ? setError(undefined)
            : moved
              ? setMoved(undefined)
              : made
                ? setMade(undefined)
                : note
                  ? setQuiet(true)
                  : deciding.dismiss()
        }
      >
        <Icon name="x" size={14} />
      </button>
    </div>
  );

  const put = (doing === 'first' || first !== undefined) && (
    <div className="act-note said" role="status" data-testid="first-note">
      {(doing || !!first) && <Icon name={doing ? 'clock' : 'check'} />}
      <span>{doing ? 'Putting it first…' : firstNote(first!, p.number)}</span>
      {!doing && (
        <button className="btn sm icon quiet" aria-label="Dismiss" onClick={() => setFirst(undefined)}>
          <Icon name="x" size={14} />
        </button>
      )}
    </div>
  );

  // the page ends over the bar, however high a question or a refusal makes it
  const barRef = useRef<HTMLDivElement>(null);
  const bar = phone && !compact;
  useLayoutEffect(() => {
    const el = barRef.current;
    const page = el?.closest<HTMLElement>('.ppl');
    if (!bar || !el || !page) return;
    const ro = new ResizeObserver(() => page.style.setProperty('--acts', `${el.offsetHeight}px`));
    ro.observe(el);
    return () => ro.disconnect();
  }, [bar]);

  // a phone has the whole of its window for the step
  if (phone && compact) return null;
  return (
    <div className={'phead' + (compact ? ' compact' : '')} data-testid="pipeline-header">
      {!compact && <Crumbs p={p} owner={owner} repo={repo} pr={pr} />}
      <div className="head">
        <Glyph kind={kind} size={compact ? 16 : 22} label={statusWord(p.status, kind)} />
        <h1>
          {!compact && <Tickets of={p.tickets} />}
          {p.title ? <Title p={compact ? { title: p.title } : p} /> : p.commit.slice(0, 7)}
        </h1>
        {compact && <CompactMeta p={p} kind={kind} now={now} />}
        {!phone && actions}
      </div>
      {!compact && <HeaderMeta p={p} kind={kind} now={now} warningsOpen={warningsOpen} onWarnings={onWarnings} />}
      {!compact && p.restart && <RestartOf p={p} />}
      {!compact && <RestartText key={p.id} p={p} />}
      {!phone && denied}
      {!phone && line}
      {phone ? (
        <div className="own-bar acts-bar" ref={barRef}>
          {refused}
          {put}
          {!question && denied}
          {!question && line}
          <div className="r">
            {question || (
              <>
                <Back up={() => (pr ? toPull() : void navigate({ to: '/pipelines' }))} />
                {decides ? (
                  <>
                    <DecideButtons deciding={deciding} />
                    {more}
                  </>
                ) : (
                  actions
                )}
              </>
            )}
          </div>
        </div>
      ) : (
        <>
          {refused}
          {put}
        </>
      )}
    </div>
  );
});

/** Who canceled it, or what, in place of the word of its status; the newer pipeline is a way there. */
function State({ p, kind }: { p: PipelineSummary; kind: Kind }) {
  const parts = stopped(p) ? canceledParts(p.canceled) : undefined;
  return (
    <span className={'state s-' + kind + (parts ? ' by-whom' : '')} tabIndex={-1} data-testid="state">
      {parts?.map((x) =>
        typeof x === 'string' ? (
          x
        ) : 'run' in x ? (
          <Link key="run" className="lnk" {...runLink(p.repo, x.run)}>
            #{x.run}
          </Link>
        ) : (
          <span key="code" className="mono">
            {x.code}
          </span>
        ),
      ) ?? statusWord(p.status, kind)}
    </span>
  );
}

const stopped = (p: PipelineSummary) => p.status === 'killed' || p.status === 'canceled';

/** Where the pipeline is: its repository, its pull request, its number. */
function Crumbs({ p, owner, repo, pr }: { p: PipelineSummary; owner: string; repo: string; pr?: string }) {
  const phone = useLayout() === 'phone';
  return (
    <div className="crumbs">
      <Sign icon="pipes" small />
      <span className="tag">{repoTag(repo)}</span>
      <Link to="/pipelines" search={{ repo: [`${owner}/${repo}`] }}>
        {repo}
      </Link>
      {p.pull_request && (
        <>
          <span>/</span>
          {pr ? (
            <Link to="/r/$owner/$repo/pull/$number" params={{ owner, repo, number: pr }}>
              Pull request #{pr}
            </Link>
          ) : (
            <span className="i2">Pull request #{p.pull_request}</span>
          )}
        </>
      )}
      <span>/</span>
      <span>Pipeline #{p.number}</span>
      {/* a phone has it under More */}
      {!phone && <Gear repo={p.repo} />}
    </div>
  );
}

/** The meta line under the title: status, branches, commit, author, timing. */
function HeaderMeta({
  p,
  kind,
  now,
  warningsOpen,
  onWarnings,
}: {
  p: PipelineSummary;
  kind: Kind;
  now: number;
  warningsOpen: boolean;
  onWarnings?: () => void;
}) {
  // the warnings of a pipeline that has errors are told with them, on the page
  const warnings = hasPipelineErrors(p) ? 0 : pipelineWarnings(p);
  return (
    <div className="meta">
      {p.deploy && (
        <>
          <span className="deploys" title={deployment(p.deploy)} data-testid="deploys-to">
            {deployment(p.deploy)}
          </span>
          <span className="dot">·</span>
        </>
      )}
      <State p={p} kind={kind} />
      {(p.source_branch || p.branch) && (
        <>
          <span className="dot">·</span>
          <span>
            <span className="mono">{p.source_branch ?? p.branch}</span>
            {p.target_branch && (
              <>
                {' → '}
                <span className="mono">{p.target_branch}</span>
              </>
            )}
          </span>
        </>
      )}
      <span className="dot">·</span>
      <span className="mono">{p.commit.slice(0, 7)}</span>
      {p.author && <span className="dot">·</span>}
      {p.author && (
        <span className="by">
          <Avatar login={p.author} src={p.author_avatar} size={20} />
          {p.author}
        </span>
      )}
      <Timing p={p} now={now} />
      {warnings > 0 && onWarnings && (
        <button
          className={'wchip' + (warningsOpen ? ' on' : '')}
          aria-expanded={warningsOpen}
          aria-controls="pipeline-warnings"
          onClick={onWarnings}
          data-testid="warnings-chip"
        >
          {warnings} warning{warnings === 1 ? '' : 's'}
        </button>
      )}
      {/* attempts: a switcher goes here once the API tells a pipeline's attempts */}
    </div>
  );
}

/** The meta of the one-line header of an open step: status, number, commit, timing. */
function CompactMeta({ p, kind, now }: { p: PipelineSummary; kind: Kind; now: number }) {
  return (
    <span className="cmeta" data-testid="compact-meta">
      <span className={'state s-' + kind}>{statusWord(p.status, kind)}</span>
      <span className="mono">#{p.number}</span>
      <span className="mono">{p.commit.slice(0, 7)}</span>
      <Timing p={p} now={now} />
    </span>
  );
}

/** started 16:39, running 31:20 · ETA 17:35, in ~25 min — or ran 47m 12s · finished 8 min ago. */
function Timing({ p, now }: { p: PipelineSummary; now: number }) {
  const parts: string[] = [];
  if (p.finished_at) {
    const ran = spanSeconds(p.started_at, p.finished_at, now);
    if (ran !== undefined) parts.push('ran ' + human(ran));
    parts.push((stopped(p) ? 'canceled ' : 'finished ') + ago(p.finished_at, now));
  } else if (p.status === 'declined') {
    if (p.approval?.by) parts.push('by ' + p.approval.by);
  } else if (p.started_at) {
    parts.push(`started ${hhmm(p.started_at)}, running ${clock(spanSeconds(p.started_at, undefined, now))}`);
    if (p.eta_s !== undefined) {
      const at = new Date(now + p.eta_s * 1000).toISOString();
      parts.push(`ETA ${hhmm(at)}, in ~${Math.max(1, Math.round(p.eta_s / 60))} min`);
    }
  } else if (p.created_at) {
    parts.push((p.status === 'blocked' ? 'waiting for approval since ' : 'queued ') + ago(queuedAt(p), now));
  }
  return (
    <>
      {parts.map((t) => (
        <span key={t.slice(0, 4)} className="tm">
          <span className="dot">·</span>
          <span>{t}</span>
        </span>
      ))}
    </>
  );
}

/** In place of the Cancel button: "Cancel pipeline? Yes / No"; Esc is No. */
function CancelConfirm({
  again,
  note,
  onYes,
  onNo,
}: {
  /** a second time: only its finishing steps still run */
  again: boolean;
  note?: string;
  onYes: () => void;
  onNo: () => void;
}) {
  const noRef = useRef<HTMLButtonElement>(null);
  useSecondClick();
  // it takes the place of Cancel: the second tap of two on that is no answer
  const [ready, setReady] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setReady(true), 500);
    return () => clearTimeout(t);
  }, []);
  useEffect(() => {
    noRef.current?.focus();
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onNo();
      }
    };
    document.addEventListener('keydown', key, true);
    return () => document.removeEventListener('keydown', key, true);
  }, [onNo]);
  return (
    <div
      className="confirm"
      role="group"
      aria-label={again ? 'Stop the finishing steps?' : 'Cancel the pipeline?'}
      data-testid="cancel-confirm"
    >
      <span>
        {again ? 'Stop the finishing steps too?' : 'Cancel pipeline?'}
        {note && (
          <span className="note" data-testid="cancel-note">
            {note}
          </span>
        )}
      </span>
      <button className="btn sm danger" onClick={onYes} disabled={!ready} data-testid="cancel-yes">
        {again ? 'Yes, stop' : 'Yes, cancel'}
      </button>
      <button className="btn sm" ref={noRef} onClick={onNo}>
        No<kbd>Esc</kbd>
      </button>
    </div>
  );
}

const LinkItems = ({ links, onPick }: { links: ForgeLinks; onPick: () => void }) =>
  links.map((l) => (
    <a
      key={l.href}
      role="menuitem"
      className="pop-i"
      href={l.href}
      target="_blank"
      rel="noopener noreferrer"
      onClick={onPick}
    >
      <span className="pop-t">
        {l.label} {l.mono && <span className="mono">{l.mono}</span>}
      </span>
      <Icon name="ext" size={14} />
    </a>
  ));

function ForgeMenu({ links, name }: { links: ForgeLinks; name: string }) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  return (
    <div className="pop-anchor" ref={ref}>
      <button
        className="btn quiet forge"
        aria-expanded={open}
        aria-haspopup="menu"
        onClick={() => setOpen(!open)}
        data-testid="forge-menu"
      >
        <Icon name="ext" size={15} />
        on {name}
        <Icon name="chev-d" size={14} />
      </button>
      {open && (
        <Pop className="end" onClose={() => setOpen(false)} role="menu" name={'On ' + name}>
          <LinkItems links={links} onPick={() => setOpen(false)} />
        </Pop>
      )}
    </div>
  );
}

type ForgeLinks = ReturnType<typeof forgeLinks>;

/** `links`: those of the forge, where they have no menu of their own. What one may not do is not in it. */
function MoreMenu({
  p,
  links,
  doing,
  onFirst,
  onConfig,
  onMetadata,
}: {
  p: PipelineSummary;
  links: ForgeLinks;
  doing?: 'first' | 'metadata';
  onFirst: () => void;
  onConfig: () => void;
  /** whether it is here: the command to use it with is beside it, why not is told on the page */
  onMetadata: () => Promise<boolean>;
}) {
  const by = useCopy();
  const may = pipelineMenu(p, useWhoami());
  const command = by.state('command');
  const phone = useLayout() === 'phone';
  return (
    <Menu name="Pipeline menu" testid="more">
      {(close) => (
        <>
          {may.first && (
            <>
              <button
                type="button"
                role="menuitem"
                className="pop-i"
                aria-disabled={!!doing || undefined}
                onClick={() => {
                  close();
                  onFirst();
                }}
                data-testid="put-first"
              >
                <span className="pop-t">Put first</span>
              </button>
              <Line />
            </>
          )}
          {p.from_fork ? (
            <button role="menuitem" className="pop-i" aria-disabled="true" data-testid="run-again">
              <span className="pop-t">
                Run again <span className="i3">· its branch is in a fork</span>
              </span>
            </button>
          ) : (
            <Link
              role="menuitem"
              className="pop-i"
              {...startLink(p.repo, { from: p.number })}
              onClick={close}
              data-testid="run-again"
            >
              <span className="pop-t">Run again…</span>
            </Link>
          )}
          {may.deploy && (
            <Link
              role="menuitem"
              className="pop-i"
              {...startLink(p.repo, { deploy: p.number })}
              onClick={close}
              data-testid="deploy"
            >
              <span className="pop-t">Deploy…</span>
            </Link>
          )}
          <button
            type="button"
            role="menuitem"
            className="pop-i"
            onClick={() => {
              close();
              onConfig();
            }}
            data-testid="open-config"
          >
            <span className="pop-t">Config</span>
            <Icon name="file" size={14} />
          </button>
          {may.metadata && (
            <div className="pop-2" role="none">
              <button
                type="button"
                role="menuitem"
                className="pop-i"
                aria-disabled={!!doing || undefined}
                aria-busy={doing === 'metadata'}
                onClick={() => void onMetadata().then((ok) => ok || close())}
                data-testid="metadata"
              >
                <span className="pop-t">
                  Download metadata <small>for woodpecker-cli exec</small>
                </span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="btn icon quiet"
                aria-label="Copy the command"
                title={command === 'copied' ? 'Copied' : command ? 'Could not copy' : 'Copy the command'}
                onClick={() => void by.copy('command', metadataCommand(p))}
                data-testid="metadata-command"
              >
                <Icon name={command === 'copied' ? 'check' : command ? 'x' : 'copy'} />
              </button>
              <span className="of-said" role="status">
                {command === 'copied' ? 'Copied' : command && 'Could not copy'}
              </span>
            </div>
          )}
          <Line />
          <LinkItems links={links} onPick={close} />
          {phone && (
            <Link role="menuitem" className="pop-i" {...repoSettingsLink(p.repo)} onClick={close}>
              <span className="pop-t">Repository settings</span>
            </Link>
          )}
          <CopyItem by={by} id="link" text={location.href} label="Copy link" />
          <CopyItem by={by} id="id" text={String(p.id)} label="Copy pipeline id">
            {' '}
            <span className="mono i3">{p.id}</span>
          </CopyItem>
        </>
      )}
    </Menu>
  );
}
