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

// The pull requests whose pipelines took most agent time, or of those the
// ones with most of it superseded.
import { memo } from 'react';
import { Link } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { splitTicket } from '../../lib/model/words';
import { repoParams } from '../../lib/model/pipelines';
import { count, hours } from '../../lib/format';
import { useMore } from '../../lib/focus';
import type { PullStats, Stats } from '../../lib/model/stats';
import { daysSaid, sum } from '../../lib/model/weeks';
import { RepoTag } from '../RepoTag';
import { How } from './How';

/** limit are the pull requests listed at once. */
export const Expensive = memo(function Expensive({
  s,
  limit,
  superseded,
}: {
  s: Stats;
  limit: number;
  superseded: boolean;
}) {
  const { all, box, more } = useMore<HTMLDivElement>('.xp');
  const pulls = superseded
    ? s.pulls.filter((p) => p.superseded > 0).sort((a, b) => b.superseded - a.superseded)
    : s.pulls;
  const shown = all || pulls.length <= limit + 1 ? pulls : pulls.slice(0, limit);
  const rest = pulls.length - shown.length;
  return (
    <>
      <div className="sec-h">
        <h2>
          Most expensive pull requests <How of="pulls" days={s.dates.length} end />
        </h2>
        <span className="hint">
          {pulls.length ? `${hours(sum(pulls.map((p) => timeOf(p, superseded))))} across ${pulls.length}` : ''}
        </span>
      </div>
      <div className="card" data-testid="expensive" ref={box}>
        {!pulls.length && (
          <p className="tb-e">
            {s.pulls.length ? 'Nothing of them was superseded' : 'No pull request had a pipeline'} in {daysSaid(s)}.
          </p>
        )}
        {shown.map((p) => (
          <PullLine key={`${p.repo}#${p.number}`} p={p} superseded={superseded} />
        ))}
        {rest > 0 && (
          <button type="button" className="more" onClick={() => more(shown.length)}>
            <Icon name="chev-d" size={14} />
            {count(rest, 'more pull request')}
          </button>
        )}
      </div>
    </>
  );
});

const timeOf = (p: PullStats, superseded: boolean) => (superseded ? p.superseded : p.total);

function PullLine({ p, superseded }: { p: PullStats; superseded: boolean }) {
  const [ticket, title] = splitTicket(p.title);
  return (
    <Link
      className="xp"
      to="/r/$owner/$repo/pull/$number"
      params={{ ...repoParams(p.repo), number: String(p.number) }}
      title={p.title}
    >
      <RepoTag repo={p.repo} />
      <span className="t">
        {ticket && <span className="i3">{ticket} </span>}
        {title || `Pull request #${p.number}`}
      </span>
      <b>{hours(timeOf(p, superseded))}</b>
      <span className="l2">
        <small>
          #{p.number}
          {p.author && ` · ${p.author}`} · {count(p.runs, 'run')}
        </small>
        <small>{superseded ? `of ${hours(p.total)}` : p.superseded > 0 && hours(p.superseded) + ' superseded'}</small>
      </span>
    </Link>
  );
}
