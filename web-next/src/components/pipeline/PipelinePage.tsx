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

// The pipeline page, three levels of disclosure: the header and step bar,
// then the overview (first cause, attention, workflows, run details, the runs
// of its pull request or branch) or, with ?step=, the navigator and the step
// panel, whose tabs are the third level. ?workflow=PID (the forge's commit
// status links) opens that workflow's leading failed step.
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useInfiniteQuery, useQueries, useQuery } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import type { Cause, ExplainResult, Pipeline, PipelineSummary, Step, Workflow } from '../../lib/api/types';
import {
  ago,
  attention,
  clock,
  countSteps,
  deepLink,
  findStep,
  human,
  inRunOrderPipeline,
  kindOf,
  lastPassed,
  num,
  runPhrase,
  spanSeconds,
  stepKind,
  stepSeconds,
  workflowKind,
  type AttentionGroup,
  type Counts,
} from '../../lib/model/pipeline';
import { repoParams } from '../../lib/model/pipelines';
import type { PipelineSearch } from '../../lib/model/pipelineSearch';
import { buildBrief } from '../../lib/model/brief';
import { useAfterPaint, useShortcuts } from '../../lib/hooks';
import { useCopy } from '../../lib/clipboard';
import { Glyph, Icon } from '../glyphs';
import { markOnce, markPainted, mark } from '../../lib/perf';
import { useLive } from '../../lib/live/useLive';
import { Header } from './Header';
import { Navigator } from './Navigator';
import { StepPanel } from './StepPanel';
import { paint } from './LogView';
import './PipelinePage.css';

const route = getRouteApi('/r/$owner/$repo/p/$number');

/** Runs of the pull request (or branch) the right column lists. */
const RUNS = 8;

/** A clock that ticks only while something runs. */
export function useNow(running: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [running]);
  return running ? now : Date.now();
}

/**
 * The causes the summary does not carry: explain is asked for the step the
 * page leads with (its card shows the excerpt) and the open one only.
 */
function useCauses(lead: Step | undefined, open: Step | undefined): Map<number, Cause> {
  const want: number[] = [];
  if (lead && !lead.cause?.excerpt) want.push(lead.id);
  if (open && stepKind(open) === 'fail' && !open.cause && open.id !== lead?.id) want.push(open.id);
  // combine is re-run only when a result changes: the map keeps its identity
  // across renders, and so do the attention groups made from it
  return useQueries({
    queries: want.map((id) => q.explain(id)),
    combine: causesOf,
  });
}

const NO_CAUSES = new Map<number, Cause>();

/** A stable function: TanStack Query re-runs combine when its identity changes. */
function causesOf(results: { data?: ExplainResult }[]): Map<number, Cause> {
  const map = new Map<number, Cause>();
  for (const r of results) {
    const c = r.data?.causes[0];
    if (r.data && c) map.set(r.data.step_id, c);
  }
  return map;
}

export function PipelinePage() {
  const { id } = route.useLoaderData();
  const { owner, repo } = route.useParams();
  const search = route.useSearch();
  const live = useLive();
  const { data: raw } = useQuery(q.pipeline(id));
  // steps in run order; the same summary object when the server's order is it
  const p = useMemo(() => raw && inRunOrderPipeline(raw), [raw]);

  useLayoutEffect(() => {
    mark('pipeline:commit');
    markPainted('pipeline:content');
  }, [id]);
  useEffect(() => {
    // the tab's one stream brings this pipeline's events at debug, from the first summary's cursor
    const ev = p?.event_id;
    if (ev !== undefined) live.focus(id, ev);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [live, id, p !== undefined]);

  if (!p) return null;
  return <PipelineView p={p} owner={owner} repo={repo} search={search} />;
}

function PipelineView({
  p,
  owner,
  repo,
  search,
}: {
  p: PipelineSummary;
  owner: string;
  repo: string;
  search: PipelineSearch;
}) {
  const running = !p.finished_at && (p.status === 'running' || p.status === 'pending');
  const now = useNow(running);
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });
  // ?workflow= of a forge's status link: its leading failed step, by the
  // summary's causes (the same rule the page leads with)
  const link = useMemo(
    () =>
      search.workflow !== undefined && search.step === undefined ? deepLink(p, search.workflow, NO_CAUSES) : undefined,
    [p, search.workflow, search.step],
  );
  const stepId = search.step ?? link?.step?.id;
  const lineParam = search.L ?? (link?.step && link.line ? String(link.line) : undefined);
  const linkedStep = link?.step?.id;
  useEffect(() => {
    // the URL then names the step: shareable, and Back does not come here again
    if (linkedStep !== undefined) void navigate({ search: { step: linkedStep, L: lineParam }, replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [linkedStep]);

  const open = findStep(p, stepId);
  const lead = useMemo(() => attention(p, NO_CAUSES)[0]?.steps[0], [p]);
  const causes = useCauses(lead, open);
  const counts = useMemo(() => countSteps(p), [p]);
  const groups = useMemo(() => attention(p, causes), [p, causes]);
  const [wide, setWide] = useState(false);

  useEffect(() => {
    for (const g of groups) if (g.cause) for (const s of g.steps) markOnce('cause:shown:' + s.id);
  }, [groups]);

  const openStep = useCallback(
    (s: Step, at?: number) => {
      mark('open:click');
      void navigate({ search: { step: s.id, L: at === undefined ? undefined : String(at) } });
    },
    [navigate],
  );
  const close = useCallback(() => void navigate({ search: {} }), [navigate]);

  return (
    <>
      <Header p={p} owner={owner} repo={repo} now={now} counts={counts} />
      <StepBar p={p} counts={counts} />
      {open ? (
        <div className={'open' + (wide ? ' wide' : '')}>
          {!wide && <Navigator p={p} groups={groups} selected={open.id} onOpen={openStep} onClose={close} now={now} />}
          <StepPanel
            key={open.id}
            p={p}
            step={open}
            cause={open.cause ?? causes.get(open.id)}
            causes={causes}
            groups={groups}
            sameIn={groups.find((g) => g.steps.some((s) => s.id === open.id))?.steps ?? []}
            lines={lineParam}
            onClose={close}
            wide={wide}
            onWide={() => setWide((w) => !w)}
            now={now}
          />
        </div>
      ) : (
        <Overview
          p={p}
          groups={groups}
          causes={causes}
          onOpen={openStep}
          now={now}
          highlight={link && !link.step ? link.workflow.id : undefined}
        />
      )}
    </>
  );
}

const SEGMENTS: [keyof Counts, string][] = [
  ['fail', 'failed'],
  ['killed', 'killed'],
  ['flaky', 'passed on retry'],
  ['skip', 'skipped'],
  ['run', 'running'],
  ['pend', 'pending'],
  ['unknown', 'other'],
  ['ok', 'passed'],
];
/** While it runs: what failed already, what runs, what passed, then what waits (mockup H). */
const SEGMENTS_RUNNING: [keyof Counts, string][] = [
  ['fail', 'failed already'],
  ['killed', 'killed'],
  ['run', 'running'],
  ['ok', 'passed'],
  ['flaky', 'passed on retry'],
  ['skip', 'skipped'],
  ['unknown', 'other'],
  ['pend', 'waiting'],
];

const StepBar = memo(function StepBar({ p, counts }: { p: PipelineSummary; counts: Counts }) {
  const running = counts.run + counts.pend > 0 && !p.finished_at;
  const segments = running ? SEGMENTS_RUNNING : SEGMENTS;
  const label = segments
    .filter(([k]) => counts[k])
    .map(([k, w]) => `${counts[k]} ${w}`)
    .join(', ');
  const done = counts.total - counts.run - counts.pend;
  const wfRunning = p.workflows.filter((w) => workflowKind(w) === 'run').length;
  return (
    <div className="sum">
      <div className="bar" role="img" aria-label={`${counts.total} steps: ${label}`}>
        {segments.map(([k]) =>
          counts[k] ? (
            <i
              key={k}
              className={k}
              style={{ flex: `${counts[k]} 0 ${k === 'ok' || k === 'pend' ? 0 : Math.max(10, counts[k] * 5)}px` }}
            />
          ) : null,
        )}
      </div>
      <div className="chips">
        {segments.map(([k, w]) =>
          counts[k] ? (
            <span key={k} className={'chip' + (k === 'fail' ? ' on' : '')}>
              <Glyph kind={k as 'ok'} size={12} />
              <b>{counts[k]}</b>
              {w}
            </span>
          ) : null,
        )}
        <span className="r">
          {running ? (
            <>
              <b>
                {done} of {counts.total}
              </b>{' '}
              done · {Math.floor((done / Math.max(1, counts.total)) * 100)}% · {wfRunning} of {p.workflows.length}{' '}
              workflows running
            </>
          ) : (
            `${counts.total} steps in ${p.workflows.length} workflows`
          )}
        </span>
      </div>
    </div>
  );
});

/** The runs of the pull request, else of the branch: read after the content, kept current by the event stream. */
function useRuns(p: PipelineSummary): { runs: Pipeline[]; loaded: boolean; scope: 'pr' | 'branch' | undefined } {
  const ready = useAfterPaint();
  const scope = p.pull_request ? 'pr' : p.branch ? 'branch' : undefined;
  const query =
    scope === 'pr'
      ? { repo: [p.repo], pull_request: p.pull_request, limit: RUNS }
      : { repo: [p.repo], branch: p.branch, limit: RUNS };
  const { data, isSuccess } = useInfiniteQuery({ ...q.pipelines(query), enabled: ready && scope !== undefined });
  const runs = useMemo(() => data?.pages.flatMap((pg) => pg.items) ?? [], [data]);
  return { runs, loaded: isSuccess, scope };
}

function Overview({
  p,
  groups,
  causes,
  onOpen,
  now,
  highlight,
}: {
  p: PipelineSummary;
  groups: AttentionGroup[];
  causes: Map<number, Cause>;
  onOpen: (s: Step, at?: number) => void;
  now: number;
  highlight?: number;
}) {
  const first = groups[0]?.first ? groups[0] : undefined;
  const rest = groups.filter((g) => g !== first);
  const { runs, loaded, scope } = useRuns(p);
  const passed = first ? lastPassed(runs, p) : undefined;
  return (
    <div className="cols">
      <div className="colL">
        <CauseCard p={p} group={first} groups={groups} causes={causes} passed={passed} onOpen={onOpen} />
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
      </div>
      <div className="colR">
        <section className="sec wf">
          <h2>
            Workflows <span className="c">{p.workflows.length}</span>
            <span className="r">one bar per step · height is duration</span>
          </h2>
          <div className="rows">
            {p.workflows.map((w) => (
              <WorkflowRow
                key={w.id}
                w={w}
                onOpen={onOpen}
                now={w.status === 'running' ? now : 0}
                sel={w.id === highlight}
              />
            ))}
          </div>
        </section>
        <RunDetails p={p} now={now} />
        {scope && loaded && runs.length > 0 && <Runs p={p} runs={runs} scope={scope} now={now} />}
      </div>
    </div>
  );
}

function CauseCard({
  p,
  group,
  groups,
  causes,
  passed,
  onOpen,
}: {
  p: PipelineSummary;
  group?: AttentionGroup;
  groups: AttentionGroup[];
  causes: Map<number, Cause>;
  passed?: Pipeline;
  onOpen: (s: Step, at?: number) => void;
}) {
  const { copy, state } = useCopy();
  const step = group?.steps[0];
  const cause = group?.cause;
  useShortcuts({ l: () => step && onOpen(step, cause?.line) });
  if (!group || !step) {
    const k = kindOf(p.status);
    return (
      <section className="cause none">
        <div className="lab">
          <Glyph kind={k === 'run' || k === 'pend' ? k : 'ok'} size={14} />
          <span>{k === 'run' || k === 'pend' ? 'No step has failed so far.' : 'No step failed.'}</span>
        </div>
      </section>
    );
  }
  const brief = () => buildBrief(p, groups, causes, location.href.replace(/\?.*$/, ''));
  const copied = state('brief');
  return (
    <section className="cause" data-testid="first-cause">
      <div className="lab">
        <Glyph kind="cause" size={14} />
        <b>First cause</b>
        <span>{cause ? `${cause.kind} · confidence ${cause.confidence}` : 'looking for it in the log…'}</span>
        {cause?.line && <span className="r">line {num(cause.line)}</span>}
      </div>
      <h2 className="ch">
        {cause ? cause.title : `${step.workflow} › ${step.name} failed, exit ${step.exit_code ?? '?'}`}
      </h2>
      <p>
        {group.steps.length > 1 ? (
          <>
            <b>Same cause in {group.steps.length} steps</b>:{' '}
            {group.steps.map((s) => `${s.workflow} › ${s.name}`).join(', ')}.
          </>
        ) : (
          <>
            In <span className="mono">{step.name}</span> on {step.workflow}, exit {step.exit_code ?? '?'}.
          </>
        )}
        {passed && (
          <>
            {' '}
            Last passed in{' '}
            <Link
              to="/r/$owner/$repo/p/$number"
              params={{ ...repoParams(passed.repo), number: String(passed.number) }}
              className="lnk"
              data-testid="last-passed"
            >
              #{passed.number}
            </Link>
            .
          </>
        )}
      </p>
      <div className="ex">
        {cause?.excerpt?.map((l) => (
          <div key={l.n} className={l.n === cause.line ? 'hit' : undefined}>
            <span className="n">{l.n}</span>
            <span className={l.n > (cause.line ?? 0) && /error|mismatch/i.test(l.text) ? 'rm' : undefined}>
              {paint(l.text)}
            </span>
          </div>
        ))}
      </div>
      <div className="acts">
        <button className="btn pri" onClick={() => onOpen(step, cause?.line)} data-testid="open-log-at-cause">
          Open log at cause<kbd>l</kbd>
        </button>
        <button
          className={'btn' + (copied === 'copied' ? ' done' : '')}
          onClick={() => void copy('brief', brief)}
          title="Copy a Markdown brief of this failure for a coding agent"
          data-testid="brief"
        >
          <Icon name={copied === 'copied' ? 'check' : 'brief'} />
          {copied === 'copied' ? 'Copied' : copied === 'failed' ? 'Could not copy' : 'Brief for an agent'}
        </button>
      </div>
    </section>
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
  sel,
}: {
  w: Workflow;
  onOpen: (s: Step) => void;
  now: number;
  sel: boolean;
}) {
  const kind = workflowKind(w);
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (sel) ref.current?.scrollIntoView({ block: 'nearest' });
  }, [sel]);
  const max = Math.max(60, ...w.steps.map((s) => s.duration_s ?? 0));
  const target =
    w.steps.find((s) => stepKind(s) === 'fail') ?? w.steps.find((s) => stepKind(s) === 'run') ?? w.steps[0];
  return (
    <button
      ref={ref}
      className={'row' + (sel ? ' sel' : '')}
      onClick={() => target && onOpen(target)}
      aria-current={sel ? 'true' : undefined}
      data-testid={'workflow-' + w.id}
    >
      <Glyph kind={kind} size={16} />
      <span className="nm">{w.name}</span>
      <span className="st" aria-hidden="true">
        {w.steps.map((s) => {
          const k = stepKind(s);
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
function RunningNow({ p, onOpen, now }: { p: PipelineSummary; onOpen: (s: Step) => void; now: number }) {
  const running = p.workflows.flatMap((w) => w.steps).filter((s) => stepKind(s) === 'run');
  if (!running.length) return null;
  return (
    <section className="sec" data-testid="running-now">
      <h2>
        Running now <span className="c">{running.length}</span>
        <span className="r">open a row to follow its log</span>
      </h2>
      <div className="rows">
        {running.map((s) => (
          <button key={s.id} className="row" onClick={() => onOpen(s)}>
            <Glyph kind="run" size={16} />
            <div className="t">
              <div className="a">{s.name}</div>
              <div className="s">{s.workflow}</div>
            </div>
            <span className="d">{clock(stepSeconds(s, now))}</span>
            <span className="chev">
              <Icon name="chev-r" />
            </span>
          </button>
        ))}
      </div>
    </section>
  );
}

const TRIGGER_WORD: Record<string, string> = {
  push: 'Push',
  pull_request: 'Pull request',
  pull_request_closed: 'Pull request closed',
  pull_request_metadata: 'Pull request edited',
  tag: 'Tag',
  release: 'Release',
  deployment: 'Deployment',
  cron: 'Cron',
  manual: 'Manual',
};

/** What the API tells of the run: rows without data are left out. */
function RunDetails({ p, now }: { p: PipelineSummary; now: number }) {
  const c = countSteps(p);
  const wait = spanSeconds(p.created_at, p.started_at, now);
  const ran = spanSeconds(p.started_at, p.finished_at, now);
  const timing = [
    ran !== undefined && (p.finished_at ? `ran ${human(ran)}` : `running ${human(ran)}`),
    !p.finished_at && p.eta_s !== undefined && `about ${human(p.eta_s)} to go`,
    wait !== undefined && `waited ${human(wait)} for agents`,
    !p.started_at && p.created_at && `queued ${ago(p.created_at, now)}`,
  ].filter(Boolean);
  const trigger = TRIGGER_WORD[p.trigger] ?? p.trigger;
  const rows: [string, React.ReactNode][] = [];
  if (timing.length) rows.push(['Timing', timing.join(' · ')]);
  rows.push([
    'Changes',
    <>
      {p.commit_url ? (
        <a className="mono lnk" href={p.commit_url} target="_blank" rel="noopener noreferrer">
          {p.commit.slice(0, 7)}
        </a>
      ) : (
        <span className="mono">{p.commit.slice(0, 7)}</span>
      )}
      {p.author && ` by ${p.author}`}
      {p.title && ` · ${p.title}`}
    </>,
  ]);
  rows.push([
    'Trigger',
    p.pull_request
      ? `${trigger} #${p.pull_request}${p.target_branch ? ` into ${p.target_branch}` : ''}`
      : `${trigger}${p.branch ? ` on ${p.branch}` : ''}`,
  ]);
  rows.push([
    'Steps',
    [
      `${c.ok + c.flaky} of ${c.total - c.skip} passed`,
      c.fail && `${c.fail} failed`,
      c.killed && `${c.killed} killed`,
      c.flaky && `${c.flaky} on retry`,
      c.run && `${c.run} running`,
      c.pend && `${c.pend} waiting`,
      c.skip && `${c.skip} skipped`,
    ]
      .filter(Boolean)
      .join(' · '),
  ]);
  return (
    <section className="sec det">
      <h2>Run details</h2>
      <div className="rows">
        {rows.map(([k, v]) => (
          <div className="row" key={k}>
            <span className="k">{k}</span>
            <span className="v">{v}</span>
          </div>
        ))}
      </div>
    </section>
  );
}

function Runs({ p, runs, scope, now }: { p: PipelineSummary; runs: Pipeline[]; scope: 'pr' | 'branch'; now: number }) {
  return (
    <section className="sec runs" data-testid="runs">
      <h2>
        {scope === 'pr' ? (
          'Runs of this pull request'
        ) : (
          <>
            Recent runs on <span className="mono">{p.branch}</span>
          </>
        )}{' '}
        <span className="c">{runs.length}</span>
      </h2>
      <div className="rows">
        {runs.map((r) => {
          const cur = r.id === p.id;
          return (
            <Link
              key={r.id}
              to="/r/$owner/$repo/p/$number"
              params={{ ...repoParams(r.repo), number: String(r.number) }}
              className={'row' + (cur ? ' sel' : '')}
              aria-current={cur ? 'page' : undefined}
              data-testid={'run-' + r.number}
            >
              <Glyph kind={kindOf(r.status)} size={14} label={r.status} />
              <span className="num">#{r.number}</span>
              <span className="t">
                <span className="mono i3">{r.commit.slice(0, 7)}</span> · {runPhrase(r, now)}
                {cur && <span className="i3"> · this run</span>}
              </span>
              <span className="when">{ago(r.finished_at ?? r.started_at ?? r.created_at, now)}</span>
              <span className="chev">
                <Icon name="chev-r" />
              </span>
            </Link>
          );
        })}
      </div>
    </section>
  );
}
