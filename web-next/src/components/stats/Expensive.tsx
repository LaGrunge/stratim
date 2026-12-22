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

// The pull requests whose pipelines took most agent time.
import { memo } from 'react';
import { Link } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { splitTicket } from '../../lib/model/pipeline';
import { repoParams } from '../../lib/model/pipelines';
import { count, hours } from '../../lib/format';
import { useMore } from '../../lib/focus';
import type { PullStats, Stats } from '../../lib/model/stats';
import { daysSaid } from '../../lib/model/weeks';
import { RepoTag } from '../RepoTag';
import { How } from './How';

/** limit are the pull requests listed at once. */
export const Expensive = memo(function Expensive({ s, limit }: { s: Stats; limit: number }) {
  const { all, box, more } = useMore<HTMLDivElement>('.xp');
  const shown = all || s.pulls.length <= limit + 1 ? s.pulls : s.pulls.slice(0, limit);
  const rest = s.pulls.length - shown.length;
  return (
    <>
      <div className="sec-h">
        <h2>
          Most expensive pull requests <How of="pulls" days={s.dates.length} end />
        </h2>
        <span className="hint">{s.dates.length} days</span>
      </div>
      <div className="card" data-testid="expensive" ref={box}>
        {!s.pulls.length && <p className="tb-e">No pull request had a pipeline in {daysSaid(s)}.</p>}
        {shown.map((p) => (
          <PullLine key={`${p.repo}#${p.number}`} p={p} />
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

function PullLine({ p }: { p: PullStats }) {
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
      <b>{hours(p.total)}</b>
      <span className="l2">
        <small>
          #{p.number}
          {p.author && ` · ${p.author}`} · {count(p.runs, 'run')}
        </small>
        <small>{p.superseded > 0 && hours(p.superseded) + ' superseded'}</small>
      </span>
    </Link>
  );
}
