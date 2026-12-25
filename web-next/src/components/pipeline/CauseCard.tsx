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

// The first cause card of the overview: the leading failed step's cause, its
// excerpt, and the brief for a coding agent.
import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { LOG_PAGE, logQ } from '../../lib/api/logs';
import type { Cause, CauseLine, Pipeline, PipelineSummary, Step } from '../../lib/api/types';
import { type AttentionGroup } from '../../lib/model/pipeline';
import { num } from '../../lib/model/words';
import { repoParams } from '../../lib/model/pipelines';
import { aroundLines, aroundWindow } from '../../lib/model/around';
import { useShortcuts } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { verdict } from '../../lib/model/credited';
import { useCopy } from '../../lib/clipboard';
import type { PipelineOutputs } from '../../lib/model/outputs';
import { Glyph, Icon } from '../glyphs';
import { CrashFiles } from './CrashFiles';
import { withDiffs } from '../../lib/diff';
import { paint } from '../../lib/paint';
import { useBrief } from './useBrief';
import './CauseCard.css';

/**
 * The log around the cause's line, from the pages the log view reads too
 * (so that opening the log is then at once); the excerpt of the cause until
 * they are in, or when they cannot be read.
 */
function useAround(stepId: number | undefined, cause: Cause | undefined): CauseLine[] {
  const qc = useQueryClient();
  const line = cause?.line;
  const excerpt = cause?.excerpt;
  const [read, setRead] = useState<{ key: string; lines: CauseLine[] }>();
  const key = `${stepId}:${line}`;
  useEffect(() => {
    const w = stepId === undefined ? undefined : aroundWindow(line, LOG_PAGE);
    if (!w) return;
    let live = true;
    // read when the page is idle, off the path of its first paint; from the
    // cache when the log view has read those pages, and kept there for it
    const start = () => {
      // with the size of the log and its groups, which the view waits for
      void qc.prefetchQuery({ ...logQ.meta(stepId!), retry: false });
      void Promise.all(w.pages.map((pg) => qc.fetchQuery({ ...logQ.page(stepId!, pg), retry: false })))
        .then((pages) => live && setRead({ key, lines: aroundLines(w, line, pages, excerpt ?? []) }))
        .catch(() => undefined);
    };
    const idle = window.requestIdleCallback?.(start, { timeout: 500 });
    const t = idle === undefined ? setTimeout(start, 50) : undefined;
    return () => {
      live = false;
      if (idle !== undefined) window.cancelIdleCallback(idle);
      clearTimeout(t);
    };
  }, [qc, stepId, line, excerpt, key]);
  // the excerpt until the window is read, or when it cannot be
  return read?.key === key && read.lines.length ? read.lines : withDiffs(excerpt ?? []).lines;
}

/** So many lines a phone has room for, with one more for that of the cause, which may wrap. */
const FEW = 5;
/** The line of the cause and those around it. */
function near(lines: CauseLine[], line?: number) {
  const at = Math.max(0, lines.findIndex((l) => l.n === line) - 2);
  const from = Math.min(at, Math.max(0, lines.length - FEW));
  return lines.slice(from, from + FEW);
}

export function CauseCard({
  p,
  group,
  groups,
  causes,
  passed,
  onOpen,
  outputs,
  onFiles,
  onAllFiles,
  now,
}: {
  p: PipelineSummary;
  group?: AttentionGroup;
  groups: AttentionGroup[];
  causes: Map<number, Cause>;
  passed?: Pipeline;
  onOpen: (s: Step, at?: number) => void;
  outputs?: PipelineOutputs;
  onFiles: (stepId: number) => void;
  onAllFiles: () => void;
  now: number;
}) {
  const { copy, state } = useCopy();
  const phone = useLayout() === 'phone';
  const step = group?.steps[0];
  const cause = group?.cause;
  const around = useAround(step?.id, cause);
  useShortcuts({ l: () => step && onOpen(step, cause?.line) });
  const { brief, soon } = useBrief(p, groups, causes, !!step);
  // nothing failed: nothing to say, the page goes on with what there is
  if (!group || !step) return null;
  const said = verdict(p, step, cause);
  const lines = phone ? near(around, cause?.line) : around;
  const copied = state('brief');
  return (
    <section className="cause" data-testid="first-cause">
      <div className="lab">
        <Glyph kind="cause" size={14} />
        <b>First cause</b>
        <span>{cause ? `${cause.kind} · confidence ${cause.confidence}` : 'looking for it in the log…'}</span>
        {cause?.line && <span className="r">line {num(cause.line)}</span>}
      </div>
      {said && (
        <p className="vd" data-testid="cause-before">
          {said.text}
        </p>
      )}
      <h2 className="ch" title={cause?.title}>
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
        {said?.was && ` ${said.was}`}
      </p>
      {cause?.gone ? (
        <p data-testid="cause-gone">{cause.gone}</p>
      ) : (
        <div className={'ex' + (cause?.line ? ' win' : '')} data-testid="cause-lines">
          {lines.map((l) => (
            <div key={l.n} className={l.n === cause?.line ? 'hit' : undefined}>
              <span className="n">{l.n}</span>
              <span>{paint(l)}</span>
            </div>
          ))}
        </div>
      )}
      <CrashFiles outputs={outputs} steps={group.steps} card now={now} onFiles={onFiles} onAll={onAllFiles} />
      <div className="acts">
        <button className="btn pri" onClick={() => onOpen(step, cause?.line)} data-testid="open-log-at-cause">
          {cause?.gone ? 'Open step' : 'Open log at cause'}
          <kbd>l</kbd>
        </button>
        <button
          className={'btn' + (copied === 'copied' ? ' done' : '')}
          {...soon}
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
