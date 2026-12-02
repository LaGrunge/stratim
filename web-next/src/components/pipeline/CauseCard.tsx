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
import { useQueries } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { LOG_PAGE, q } from '../../lib/api/client';
import type { Cause, CauseLine, Pipeline, PipelineSummary, Step } from '../../lib/api/types';
import { num, type AttentionGroup } from '../../lib/model/pipeline';
import { repoParams } from '../../lib/model/pipelines';
import { buildBrief } from '../../lib/model/brief';
import { useShortcuts } from '../../lib/hooks';
import { useCopy } from '../../lib/clipboard';
import { Glyph, Icon } from '../glyphs';
import { paint } from './LogView';
import './CauseCard.css';

/** Lines of the log the card shows around the cause: a few before it, more after. */
export const AROUND_BEFORE = 4;
export const AROUND_AFTER = 9;

/**
 * The log around the cause's line, from the pages the log view reads too
 * (so that opening the log is then at once); the excerpt of the cause until
 * they are in, or when they cannot be read.
 */
function useAround(stepId: number | undefined, cause: Cause | undefined): CauseLine[] {
  const line = cause?.line;
  const from = line ? Math.max(1, line - AROUND_BEFORE) : 0;
  const to = line ? line + AROUND_AFTER : 0;
  const pages: number[] = [];
  if (stepId !== undefined && line)
    for (let pg = Math.floor((from - 1) / LOG_PAGE); pg <= Math.floor((to - 1) / LOG_PAGE); pg++) pages.push(pg);
  const got = useQueries({ queries: pages.map((pg) => ({ ...q.logPage(stepId!, pg), retry: false })) });
  const excerpt = cause?.excerpt ?? [];
  if (!pages.length || got.some((r) => !r.data)) return excerpt;
  const lines = got.flatMap((r) => r.data!.lines).filter((l) => l.n >= from && l.n <= to);
  return lines.length > excerpt.length ? lines.map((l) => ({ n: l.n, text: l.text })) : excerpt;
}

export function CauseCard({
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
  const around = useAround(step?.id, cause);
  useShortcuts({ l: () => step && onOpen(step, cause?.line) });
  // nothing failed: nothing to say, the page goes on with what there is
  if (!group || !step) return null;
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
      </p>
      <div className="ex" data-testid="cause-lines">
        {around.map((l) => (
          <div key={l.n} className={l.n === cause?.line ? 'hit' : undefined}>
            <span className="n">{l.n}</span>
            <span className={l.n > (cause?.line ?? 0) && /error|mismatch/i.test(l.text) ? 'rm' : undefined}>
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
