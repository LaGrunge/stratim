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

// The pipeline page: header and step bar, then either the overview (first
// cause, attention, workflows, run details) or, with ?step=, the navigator
// and the step panel.
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useState } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import type { Cause, ExplainResult, PipelineSummary, Step, Workflow } from '../../lib/api/types';
import {
  ago,
  attention,
  clock,
  countSteps,
  findStep,
  human,
  kindOf,
  num,
  spanSeconds,
  splitTicket,
  repoTag,
  stepKind,
  statusWord,
  workflowKind,
  type AttentionGroup,
  type Counts,
} from '../../lib/model/pipeline';
import { Glyph, Icon } from '../glyphs';
import { markOnce, markPainted, mark } from '../../lib/perf';
import { useLive } from '../../lib/live/useLive';
import { Navigator } from './Navigator';
import { StepPanel } from './StepPanel';
import { paint } from './LogView';
import './PipelinePage.css';

const route = getRouteApi('/r/$owner/$repo/p/$number');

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
  const { data: p } = useQuery(q.pipeline(id));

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
  return <Pipeline p={p} owner={owner} repo={repo} stepId={search.step} line={search.L} />;
}

function Pipeline({
  p,
  owner,
  repo,
  stepId,
  line,
}: {
  p: PipelineSummary;
  owner: string;
  repo: string;
  stepId?: number;
  line?: number;
}) {
  const running = p.status === 'running' || p.status === 'pending';
  const now = useNow(running);
  const open = findStep(p, stepId);
  const lead = useMemo(() => attention(p, NO_CAUSES)[0]?.steps[0], [p]);
  const causes = useCauses(lead, open);
  const counts = useMemo(() => countSteps(p), [p]);
  const groups = useMemo(() => attention(p, causes), [p, causes]);
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });

  useEffect(() => {
    for (const g of groups) if (g.cause) for (const s of g.steps) markOnce('cause:shown:' + s.id);
  }, [groups]);

  const openStep = useCallback(
    (s: Step, at?: number) => {
      mark('open:click');
      void navigate({ search: { step: s.id, L: at } });
    },
    [navigate],
  );
  const close = useCallback(() => void navigate({ search: {} }), [navigate]);

  return (
    <>
      <Header p={p} owner={owner} repo={repo} now={now} counts={counts} />
      <StepBar p={p} counts={counts} />
      {open ? (
        <div className="open">
          <Navigator p={p} groups={groups} selected={open.id} onOpen={openStep} onClose={close} now={now} />
          <StepPanel
            key={open.id}
            p={p}
            step={open}
            cause={open.cause ?? causes.get(open.id)}
            sameIn={groups.find((g) => g.steps.some((s) => s.id === open.id))?.steps ?? []}
            line={line}
            onClose={close}
            now={now}
          />
        </div>
      ) : (
        <Overview p={p} groups={groups} onOpen={openStep} now={now} />
      )}
    </>
  );
}

const Header = memo(function Header({
  p,
  owner,
  repo,
  now,
  counts,
}: {
  p: PipelineSummary;
  owner: string;
  repo: string;
  now: number;
  counts: Counts;
}) {
  const kind = kindOf(p.status);
  const [key, title] = splitTicket(p.title);
  const ran = spanSeconds(p.started_at, p.finished_at, now);
  const color =
    kind === 'fail' ? 'var(--fail)' : kind === 'ok' ? 'var(--ok)' : kind === 'run' ? 'var(--run)' : 'var(--ink2)';
  return (
    <>
      <div className="crumbs">
        <span className="tag">{repoTag(repo)}</span>
        <Link to="/pipelines" search={{ repo: [`${owner}/${repo}`] }}>
          {repo}
        </Link>
        {p.pull_request && (
          <>
            <span>/</span>
            <span className="i2">Pull request #{p.pull_request}</span>
          </>
        )}
        <span>/</span>
        <span>Pipeline #{p.number}</span>
      </div>
      <div className="head">
        <Glyph kind={kind} size={22} label={statusWord(p.status, kind)} />
        <h1>
          {key && <span className="k">{key} </span>}
          {title}
        </h1>
        {counts.fail + counts.killed > 0 && (
          <button className="btn pri" title="Restart the failed steps (not in the spike)">
            <Icon name="restart" />
            Restart failed<kbd>r</kbd>
          </button>
        )}
        {p.pull_request_url && (
          <a className="btn" href={p.pull_request_url}>
            Open PR<kbd>u</kbd>
          </a>
        )}
        {p.commit_url && (
          <a className="btn" href={p.commit_url}>
            <Icon name="ext" />
            GitHub
          </a>
        )}
        <button className="btn icon" aria-label="More actions" title="More: cancel, restart all, copy link">
          <Icon name="more" />
        </button>
      </div>
      <div className="meta">
        <span className="state" style={{ color }}>
          {statusWord(p.status, kind)}
        </span>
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
        <span className="dot">·</span>
        <span>
          <span className="mono">{p.commit.slice(0, 7)}</span> by {p.author}
        </span>
        {ran !== undefined && (
          <>
            <span className="dot">·</span>
            <span>
              {p.finished_at ? 'ran' : 'running'} {human(ran)}
            </span>
          </>
        )}
        <span className="dot">·</span>
        <span>
          {p.finished_at
            ? 'finished ' + ago(p.finished_at, now)
            : p.eta_s
              ? `ETA ${Math.ceil(p.eta_s / 60)}m`
              : 'started ' + ago(p.started_at, now)}
        </span>
        <div className="att">
          <span>Attempt</span>
          <a className="on" href="#" onClick={(e) => e.preventDefault()}>
            <Glyph kind={kind} size={10} />1 of 1
          </a>
        </div>
      </div>
    </>
  );
});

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

const StepBar = memo(function StepBar({ p, counts }: { p: PipelineSummary; counts: Counts }) {
  const label = SEGMENTS.filter(([k]) => counts[k])
    .map(([k, w]) => `${counts[k]} ${w}`)
    .join(', ');
  return (
    <div className="sum">
      <div className="bar" role="img" aria-label={`${counts.total} steps: ${label}`}>
        {SEGMENTS.map(([k]) =>
          counts[k] ? (
            <i
              key={k}
              className={k}
              style={{ flex: `${counts[k]} 0 ${k === 'ok' ? 0 : Math.max(10, counts[k] * 5)}px` }}
            />
          ) : null,
        )}
      </div>
      <div className="chips">
        {SEGMENTS.map(([k, w]) =>
          counts[k] ? (
            <span key={k} className={'chip' + (k === 'fail' ? ' on' : '')}>
              <Glyph kind={k as 'ok'} size={12} />
              <b>{counts[k]}</b>
              {w}
            </span>
          ) : null,
        )}
        <span className="r">
          {counts.total} steps in {p.workflows.length} workflows
        </span>
      </div>
    </div>
  );
});

function Overview({
  p,
  groups,
  onOpen,
  now,
}: {
  p: PipelineSummary;
  groups: AttentionGroup[];
  onOpen: (s: Step, at?: number) => void;
  now: number;
}) {
  const first = groups[0]?.first ? groups[0] : undefined;
  const rest = groups.filter((g) => g !== first);
  return (
    <div className="cols">
      <div className="colL">
        <CauseCard group={first} onOpen={onOpen} />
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
              <WorkflowRow key={w.id} w={w} onOpen={onOpen} now={now} />
            ))}
          </div>
        </section>
        <RunDetails p={p} now={now} />
      </div>
    </div>
  );
}

function CauseCard({ group, onOpen }: { group?: AttentionGroup; onOpen: (s: Step, at?: number) => void }) {
  if (!group) {
    return (
      <section className="cause none">
        <div className="lab">
          <Glyph kind="ok" size={14} />
          <span>No step failed.</span>
        </div>
      </section>
    );
  }
  const step = group.steps[0]!;
  const cause = group.cause;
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
      </p>
      <div className="ex">
        {cause?.excerpt?.map((l) => (
          <div key={l.n} className={l.n === cause.line ? 'hit' : undefined}>
            <span className="n">{l.n}</span>
            <span className={l.n > (cause.line ?? 0) && /error|mismatch/i.test(l.text) ? 'rm' : undefined}>
              {paint(l.text, '')}
            </span>
          </div>
        ))}
      </div>
      <div className="acts">
        <button className="btn pri" onClick={() => onOpen(step, cause?.line)} data-testid="open-log-at-cause">
          Open log at cause<kbd>l</kbd>
        </button>
        <button className="btn" title="Not in the spike">
          <Icon name="compare" />
          Compare with last passing
        </button>
        <button className="btn" title="Not in the spike">
          <Icon name="brief" />
          Brief for an agent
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
}: {
  w: Workflow;
  onOpen: (s: Step) => void;
  now: number;
}) {
  const kind = workflowKind(w);
  const max = Math.max(60, ...w.steps.map((s) => s.duration_s ?? 0));
  const target =
    w.steps.find((s) => stepKind(s) === 'fail') ?? w.steps.find((s) => stepKind(s) === 'run') ?? w.steps[0];
  return (
    <button className="row" onClick={() => target && onOpen(target)}>
      <Glyph kind={kind} size={16} />
      <span className="nm">{w.name}</span>
      <span className="st" aria-hidden="true">
        {w.steps.map((s) => {
          const k = stepKind(s);
          const h =
            k === 'skip' || k === 'pend' ? 3 : Math.max(4, Math.round(20 * Math.sqrt((s.duration_s ?? 30) / max)));
          return (
            <i key={s.id} className={k} style={{ height: k === 'fail' || k === 'killed' ? Math.max(h, 15) : h }} />
          );
        })}
      </span>
      <span className="d">{clock(spanSeconds(w.started_at, w.finished_at, now))}</span>
      <span className="chev">
        <Icon name="chev-r" />
      </span>
    </button>
  );
});

function RunDetails({ p, now }: { p: PipelineSummary; now: number }) {
  const wait = spanSeconds(p.created_at, p.started_at, now);
  const rows: [string, string][] = [
    ['Attempts', '1 · attempts are not in API v2 yet'],
    [
      'Timing',
      `${human(spanSeconds(p.started_at, p.finished_at, now))}${wait !== undefined ? ` · waited ${human(wait)} for agents` : ''}`,
    ],
    ['Changes', `${p.commit.slice(0, 7)} by ${p.author ?? '?'}`],
    ['Steps', `${p.steps_ok} of ${p.steps_total} passed · ${p.steps_failed} failed`],
    ['Artifacts', 'not in API v2 yet'],
    ['Tests', 'not in API v2 yet'],
  ];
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
