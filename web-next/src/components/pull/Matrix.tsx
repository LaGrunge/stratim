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

// Checks × commits: a row per check (workflow), a column per attempt, oldest
// left, the head right. One picture answers "did it ever pass", "which commit
// broke it" and "is it a flake". A superseded attempt is a thin grey column.
import { Link } from '@tanstack/react-router';
import type { WorkflowCell } from '../../lib/api/types';
import { clock, STATUS_WORD } from '../../lib/model/words';
import { kindOf, type Kind } from '../../lib/model/kind';
import { type Matrix as M, type MatrixColumn } from '../../lib/model/matrix';
import { shortAge } from '../../lib/time';
import { Glyph } from '../glyphs';

export function Matrix({ m, owner, repo, now }: { m: M; owner: string; repo: string; now: number }) {
  // the legend explains the marks that are there
  const broke = m.columns.some((c) => c.brokeIt);
  const superseded = m.columns.some((c) => c.superseded);
  const flaky = m.columns.some((c) => [...c.cells.values()].some((cell) => cell.flaky));
  return (
    <>
      <div className="mx-wrap" data-testid="matrix">
        <table className="mx">
          <thead>
            <tr>
              <th className="nm" scope="col">
                Check
              </th>
              {m.columns.map((c) => (
                <th
                  key={c.pipelineId}
                  scope="col"
                  className={(c.superseded ? 'sup' : '') + (c === m.latest ? ' hd' : '') + (c.brokeIt ? ' broke' : '')}
                  title={c.superseded ? `#${c.pipelineNumber}: superseded by a newer push` : undefined}
                >
                  {c.superseded ? (
                    <span className="mono">·</span>
                  ) : (
                    <Link
                      to="/r/$owner/$repo/p/$number"
                      params={{ owner, repo, number: String(c.pipelineNumber) }}
                      className="colh"
                    >
                      <span className="a">
                        <span className="mono">{c.commit.sha.slice(0, 7)}</span>
                        {c.of > 1 && <span className="try">try {c.attempt}</span>}
                      </span>
                      <span className="s">
                        {c === m.latest ? 'head' : `#${c.pipelineNumber}`} ·{' '}
                        {shortAge(c.finishedAt ?? c.createdAt, now) || 'queued'}
                        {c.brokeIt && <b> · broke it</b>}
                      </span>
                    </Link>
                  )}
                </th>
              ))}
              <th className="vd" scope="col">
                Verdict
              </th>
            </tr>
          </thead>
          <tbody>
            {m.rows.map((r) => (
              <tr key={r.name}>
                <th scope="row" className="nm">
                  {r.name}
                </th>
                {m.columns.map((c) => (
                  <Cell key={c.pipelineId} col={c} cell={c.cells.get(r.name)} owner={owner} repo={repo} />
                ))}
                <td className={'vd t-' + r.verdict.tone}>{r.verdict.text}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {(broke || flaky || superseded) && (
        <div className="mx-legend" aria-hidden="true">
          {broke && (
            <span>
              <i className="lg-broke" />
              the commit where a check turned red
            </span>
          )}
          {flaky && (
            <span>
              <Glyph kind="flaky" size={11} />
              flake: failed, then passed on one commit
            </span>
          )}
          {superseded && (
            <span>
              <i className="lg-sup" />
              superseded by a newer push
            </span>
          )}
        </div>
      )}
    </>
  );
}

function Cell({
  col,
  cell,
  owner,
  repo,
}: {
  col: MatrixColumn;
  cell: WorkflowCell | undefined;
  owner: string;
  repo: string;
}) {
  const cls = (col.superseded ? 'sup' : '') + (col.brokeIt ? ' broke' : '') + (col.head ? ' onhead' : '');
  if (!cell) return <td className={cls + ' none'}>–</td>;
  const kind: Kind = cell.flaky ? 'flaky' : kindOf(cell.status);
  if (col.superseded)
    return (
      <td className={cls} title={`${cell.name}: ${cell.status}`}>
        <Glyph kind={kind} size={10} />
      </td>
    );
  // the steps that failed besides the one named
  const more = kind === 'fail' ? (cell.failed_step_names?.slice(1) ?? []) : [];
  const word =
    kind === 'fail' && cell.failed_step
      ? cell.failed_step.name
      : cell.flaky
        ? 'passed on retry'
        : (STATUS_WORD[kind] ?? cell.status).toLowerCase();
  return (
    <td className={cls + ' k-' + kind}>
      <Link
        to="/r/$owner/$repo/p/$number"
        params={{ owner, repo, number: String(col.pipelineNumber) }}
        search={{ workflow: cell.pid }}
        title={
          cell.failed_step
            ? [
                `${cell.name} › ${cell.failed_step.name}${cell.failed_step.cause_title ? ': ' + cell.failed_step.cause_title : ''}`,
                ...more.map((name) => `${cell.name} › ${name}`),
              ].join('\n')
            : `${cell.name}: ${cell.status}`
        }
      >
        <Glyph kind={kind} size={12} />
        <span className="w">{word}</span>
        {more.length > 0 && (
          <>
            <span className="m" aria-hidden="true">
              +{more.length}
            </span>
            <span className="vh">, {more.join(', ')} failed</span>
          </>
        )}
        {kind === 'ok' && cell.duration_s !== undefined && <span className="d mono">{clock(cell.duration_s)}</span>}
      </Link>
    </td>
  );
}
