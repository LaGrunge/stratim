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

// The overview of a pipeline (the page without an open step): the first
// cause, the steps running now, what else needs attention, the workflows, run
// details and the runs of its pull request or branch.
import { Link } from '@tanstack/react-router';
import { memo, useEffect, useMemo, useRef } from 'react';
import type { Cause, PipelineSummary, Reused, Step, Workflow } from '../../lib/api/types';
import {
  agentNote,
  lastPassed,
  stepKind,
  stepToOpen,
  stepSeconds,
  workflowKind,
  type AttentionGroup,
  waitsAlone,
  waitsWhy,
} from '../../lib/model/pipeline';
import { noAgent } from '../../lib/model/noAgent';
import { clock, spanSeconds } from '../../lib/model/words';
import { nameOf } from '../../lib/model/actions';
import { kindOf } from '../../lib/model/kind';
import { repoParams } from '../../lib/model/pipelines';
import { hasPipelineErrors } from '../../lib/model/pipelineErrors';
import { someOf, workflowErrors, type WorkflowError } from '../../lib/model/workflowErrors';
import type { PipelineOutputs } from '../../lib/model/outputs';
import { useRuns } from '../../lib/pipelineHooks';
import { Glyph, Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import type { Deciding } from './Approval';
import { CauseCard } from './CauseCard';
import { PipelineErrors } from './PipelineErrors';
import { RunDetails, Runs } from './RunDetails';
import { runLink } from '../../lib/links';
import { causeBefore, creditedOf, notPassed, takenOver } from '../../lib/model/credited';
import './Overview.css';

const WhyItWaits = lazyPart('Why it waits could not be shown.', () => import('./WhyItWaits'));
const WaitsForAgent = lazyPart('Why it waits could not be shown.', () => import('./WaitsForAgent'));

export const Overview = memo(function Overview({
  p,
  groups,
  causes,
  onOpen,
  outputs,
  onFiles,
  onAllFiles,
  now,
  highlight,
  showWarnings,
  deciding,
  entries,
}: {
  p: PipelineSummary;
  groups: AttentionGroup[];
  causes: Map<number, Cause>;
  onOpen: (s: Step, at?: number) => void;
  outputs?: PipelineOutputs;
  onFiles: (stepId: number) => void;
  onAllFiles: () => void;
  now: number;
  highlight?: number;
  /** the header's warnings chip was opened: the warnings of the config come first */
  showWarnings?: boolean;
  deciding: Deciding;
  /** to the tests and the files, under the first cause */
  entries?: React.ReactNode;
}) {
  const first = groups[0]?.first ? groups[0] : undefined;
  const rest = groups.filter((g) => g !== first);
  const { runs, loaded, scope } = useRuns(p);
  const passed = first ? lastPassed(runs, p) : undefined;
  const alone = waitsAlone(p);
  // a pipeline that did not run has none: no empty card
  const workflows = p.workflows.length > 0 && (
    <section className="sec wf">
      <h2>
        Workflows{' '}
        <span className="c">
          {p.workflows.length}
          {!!p.reused?.length && ` of ${p.workflows.length + p.reused.length}`}
        </span>
        <span className="r">{p.steps_credited ? 'faded: ran before' : 'one bar per step · height is duration'}</span>
      </h2>
      <div className="rows">
        {p.workflows.map((w) => (
          <WorkflowRow
            key={w.id}
            w={w}
            onOpen={onOpen}
            now={w.status === 'running' ? now : 0}
            none={noAgent(w, now)}
            why={alone ? undefined : waitsWhy(w)?.title}
            sel={w.id === highlight}
          />
        ))}
        {(p.reused ?? []).filter(notPassed).map((r) => (
          <ReusedRow key={`${r.workflow_id}-${r.name}-${r.variant}`} r={r} repo={p.repo} />
        ))}
        {takenOver(p).map(({ key, ...t }) => (
          <TakenOver key={key} {...t} repo={p.repo} />
        ))}
      </div>
    </section>
  );
  const k = kindOf(p.status);
  // passed (or skipped): the workflows take the wide column, no empty space is left
  const calm = groups.length === 0 && (k === 'ok' || k === 'flaky' || k === 'skip');
  // it failed, but no step did: say why, never nothing
  const noStep = groups.length === 0 && (k === 'fail' || k === 'killed');
  const errors = hasPipelineErrors(p);
  const own = useMemo(() => workflowErrors(p), [p]);
  // else the card of that tells them
  const beside = (!noStep || errors) && own.length > 0 && (
    <section className="cause nostep perr" data-testid="workflow-errors">
      <div className="lab">
        <Glyph kind="fail" size={14} />
        <b>{own.length === 1 ? 'Workflow error' : 'Workflow errors'}</b>
      </div>
      <OwnErrors list={own} />
    </section>
  );
  return (
    <div className="cols">
      <div className="colL">
        {p.status === 'blocked' && <WhyItWaits key={p.id} p={p} deciding={deciding} />}
        {alone && <WaitsForAgent p={p} now={now} />}
        {showWarnings && !errors && <PipelineErrors p={p} warningsOnly />}
        {calm ? (
          <>
            {beside}
            {workflows}
          </>
        ) : (
          <>
            {errors ? <PipelineErrors p={p} /> : noStep && <FailedWithoutStep p={p} errors={own} />}
            <CauseCard
              p={p}
              group={first}
              groups={groups}
              causes={causes}
              passed={passed}
              onOpen={onOpen}
              outputs={outputs}
              onFiles={onFiles}
              onAllFiles={onAllFiles}
              now={now}
            />
            {beside}
            {entries && <div className="chips en">{entries}</div>}
            <RunningNow p={p} onOpen={onOpen} now={now} />
            {rest.length > 0 && (
              <section className="sec">
                <h2>
                  Also needs attention <span className="c">{rest.length}</span>
                  <span className="r">open a row for its log</span>
                </h2>
                <div className="rows">
                  {rest.map((g) => (
                    <AttentionRow key={g.key} g={g} onOpen={onOpen} now={now} />
                  ))}
                </div>
              </section>
            )}
          </>
        )}
      </div>
      <div className="colR">
        {!calm && workflows}
        <RunDetails p={p} now={now} />
        {scope && loaded && runs.length > 0 && <Runs p={p} runs={runs} scope={scope} now={now} />}
      </div>
    </div>
  );
});

/** Errors told in full: the others are counted, and open under them. */
const SHOWN = 3;

function OwnErrors({ list }: { list: WorkflowError[] }) {
  const items = (of: WorkflowError[]) => (
    <ul>
      {of.map((e) => (
        <li key={e.text}>
          <div>
            <p className="mono">{e.text}</p>
            <p className="pl" title={e.of.join(', ')}>
              in {someOf(e.of)}
            </p>
          </div>
        </li>
      ))}
    </ul>
  );
  const rest = list.slice(SHOWN);
  return (
    <>
      {items(list.slice(0, SHOWN))}
      {rest.length > 0 && (
        <details>
          <summary>
            {rest.length} more error{rest.length === 1 ? '' : 's'}
          </summary>
          {items(rest)}
        </details>
      )}
    </>
  );
}

/** A pipeline that failed with no failed step: the errors its workflows tell, or that none ran. */
function FailedWithoutStep({ p, errors }: { p: PipelineSummary; errors: WorkflowError[] }) {
  const taken = errors.length ? undefined : p.reused?.find(notPassed);
  const k = kindOf(p.status);
  return (
    <section className="cause nostep perr" data-testid="failed-without-step">
      <div className="lab">
        <Glyph kind={k === 'killed' ? 'killed' : 'fail'} size={14} />
        <b>
          {k === 'killed'
            ? `${p.canceled ? 'Canceled' : 'Killed'} before any step failed`
            : taken
              ? taken.awaits_rerun
                ? 'Not all workflows ran: restart the failed ones once more'
                : 'Failed in a workflow of another pipeline'
              : p.workflows.some((w) => w.steps.some((s) => s.started_at))
                ? 'Failed, but not in a step'
                : 'Failed before any step ran'}
        </b>
        {taken && <span>{taken.name}</span>}
      </div>
      {errors.length > 0 && <OwnErrors list={errors} />}
    </section>
  );
}

/** A workflow a restart took over: where it runs or ran. */
function ReusedRow({ r, repo }: { r: Reused; repo: string }) {
  const inner = (
    <>
      <Glyph kind={kindOf(r.status)} size={16} />
      <span className="nm" title={r.variant}>
        {r.name}
        {r.variant && <span className="var"> {r.variant}</span>}
      </span>
      <span className="tag">
        {r.superseded_by
          ? `restarted in #${r.superseded_by}`
          : r.awaits_rerun
            ? 'awaits another restart'
            : r.pipeline_number
              ? `in #${r.pipeline_number}${r.pipeline_deleted ? ', which was deleted' : ''}`
              : r.status}
      </span>
    </>
  );
  if (!r.pipeline_number || r.pipeline_deleted)
    return (
      <div className="row" data-testid="reused-workflow">
        {inner}
      </div>
    );
  return (
    <Link
      className="row"
      to="/r/$owner/$repo/p/$number"
      params={{ ...repoParams(repo), number: String(r.pipeline_number) }}
      data-testid="reused-workflow"
    >
      {inner}
    </Link>
  );
}

/** The workflows that ended in a run before and are not run again: one row, a way to that run. */
function TakenOver({ run, others, of, repo }: { run: number; others: string[]; of: Reused[]; repo: string }) {
  const [first] = of as [Reused];
  const gone = first.pipeline_deleted;
  const inner = (
    <>
      <Glyph kind="credit" size={16} />
      <span className="t">
        {of.length === 1 ? nameOf(first) : `${of.length} workflows`} {first.status === 'success' ? 'passed' : 'skipped'}{' '}
        in #{run}
        <span className="i3">
          {gone && ', which was deleted'}
          {others.length > 0 && (
            <span title={others.join(', ')}>
              {' '}
              with other variables: {others.slice(0, 2).join(', ')}
              {others.length > 2 && ` +${others.length - 2}`}
            </span>
          )}
          {others.length > 0 ? ', not checked again' : ' · not run again'}
        </span>
      </span>
    </>
  );
  return gone ? (
    <div className="row" data-testid="taken-over">
      {inner}
    </div>
  ) : (
    <Link className="row" {...runLink(repo, run)} data-testid="taken-over">
      {inner}
      <span className="chev">
        <Icon name="chev-r" />
      </span>
    </Link>
  );
}

function AttentionRow({ g, onOpen, now }: { g: AttentionGroup; onOpen: (s: Step) => void; now: number }) {
  const s = g.steps[0]!;
  const kind = g.kind === 'cause' ? 'fail' : g.kind;
  return (
    <button className="row" onClick={() => onOpen(s)}>
      <Glyph kind={kind} size={16} />
      <div className="t">
        <div className="a">
          {g.kind === 'fail' && g.cause && !g.title.startsWith(g.cause.kind) && (
            <span className="kind">{g.cause.kind} · </span>
          )}
          {g.kind === 'killed' || g.kind === 'flaky' ? (
            <>
              <span className="kind">{g.title} · </span>
              {g.note}
            </>
          ) : (
            g.title
          )}
        </div>
        <div className="s">
          {g.steps.map((x) => `${x.workflow} › ${x.name}`).join(', ')}
          {s.exit_code !== undefined && s.exit_code !== 0 && ` · exit ${s.exit_code}`}
        </div>
      </div>
      <span className="d">{clock(s.duration_s ?? spanSeconds(s.started_at, undefined, now))}</span>
      <span className="chev">
        <Icon name="chev-r" />
      </span>
    </button>
  );
}

const WorkflowRow = memo(function WorkflowRow({
  w,
  onOpen,
  now,
  none,
  why,
  sel,
}: {
  w: Workflow;
  onOpen: (s: Step) => void;
  now: number;
  none: boolean;
  /** why it waits, when no card tells it */
  why?: string;
  sel: boolean;
}) {
  const kind = workflowKind(w);
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (sel) ref.current?.scrollIntoView({ block: 'nearest' });
  }, [sel]);
  const bars = [...creditedOf(w), ...w.steps];
  const max = Math.max(60, ...bars.map((s) => s.duration_s ?? 0));
  const target = stepToOpen(w);
  return (
    <button
      ref={ref}
      className={'row' + (sel ? ' sel' : '')}
      onClick={() => target && onOpen(target)}
      aria-current={sel ? 'true' : undefined}
      data-testid={'workflow-' + w.id}
    >
      <Glyph kind={kind} size={16} />
      <span className="nm" title={[w.variant, agentNote(w)].filter(Boolean).join(' · ') || undefined}>
        {w.name}
        {w.variant && <span className="var"> {w.variant}</span>}
      </span>
      {w.stopping && <span className="tag">stopping</span>}
      {none && !why && <span className="tag">no agent</span>}
      {w.superseded_by && <span className="tag">restarted in #{w.superseded_by}</span>}
      {why && <span className={none ? 'wt none' : 'wt'}>{why}</span>}
      <span className="st" aria-hidden="true">
        {(why ? [] : bars).map((s) => {
          const k = s.ran_in ? 'credit' : stepKind(s);
          const secs =
            s.duration_s ?? (k === 'run' && s.started_at ? spanSeconds(s.started_at, undefined, now) : undefined);
          const h =
            k === 'skip' || k === 'pend' ? 3 : Math.max(4, Math.round(20 * Math.sqrt(Math.min(max, secs ?? 30) / max)));
          return (
            <i key={s.id} className={k} style={{ height: k === 'fail' || k === 'killed' ? Math.max(h, 15) : h }} />
          );
        })}
      </span>
      <span className="d">{clock(spanSeconds(w.started_at, w.finished_at, now || undefined))}</span>
      <span className="chev">
        <Icon name="chev-r" />
      </span>
    </button>
  );
});

/** The steps running now, with their live durations: what a running pipeline is busy with. */
const RunningNow = memo(function RunningNow({
  p,
  onOpen,
  now,
}: {
  p: PipelineSummary;
  onOpen: (s: Step) => void;
  now: number;
}) {
  const running = p.workflows.flatMap((w) => w.steps).filter((s) => stepKind(s) === 'run');
  if (!running.length) return null;
  return (
    <section className="sec" data-testid="running-now">
      <h2>
        Running now <span className="c">{running.length}</span>
        <span className="r">open a row to follow its log</span>
      </h2>
      <div className="rows">
        {running.map((s) => {
          const was = causeBefore(p, s);
          return (
            <button key={s.id} className="row" onClick={() => onOpen(s)}>
              <Glyph kind="run" size={16} />
              <div className="t">
                <div className="a">{s.name}</div>
                <div className="s">
                  {s.workflow}
                  {s.background && ' · background'}
                  {was && ` · last time failed: ${was.title}`}
                </div>
              </div>
              <span className="d">{clock(stepSeconds(s, now))}</span>
              <span className="chev">
                <Icon name="chev-r" />
              </span>
            </button>
          );
        })}
      </div>
    </section>
  );
});
