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

// Whether it gets better: how long a push waits for its verdict, how often
// the default branch is red, and how much is superseded, a line a
// repository. A median of two repositories would tell of neither.
import { memo, useMemo, useState, type ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { Strip } from '../heads/Strip';
import { repoParams } from '../../lib/model/pipelines';
import { count, dayName, hours, long } from '../../lib/format';
import { useMore } from '../../lib/focus';
import {
  activeRepos,
  redRuns,
  redWords,
  shareOf,
  shareWords,
  supersededWords,
  TRUNK_DAYS,
  verdictWords,
  type Measured,
  type RepoStats,
  type Stats,
} from '../../lib/model/stats';
import { daysSaid } from '../../lib/model/weeks';
import { Spark } from '../charts/Spark';
import { RepoTag } from '../RepoTag';
import { How, type Measure } from './How';
import { Change } from './parts';

/** The repositories a measure shows at once, the most agent time first. */
const REPOS = 3;
/** The runs of the default branch a strip has room for. */
const STRIP = 24;
/** The height of the superseded bars, and the share it stands for at least. */
const WEEKS_H = 24;
const WEEKS_MAX = 22;

export const Waits = memo(function Waits({ s }: { s: Stats }) {
  const { all, box, more } = useMore<HTMLDivElement>('[data-measure=verdict] .ml');
  const active = useMemo(() => activeRepos(s), [s]);
  const repos = all || active.length <= REPOS + 1 ? active : active.slice(0, REPOS);
  const strips = useMemo(() => new Map(active.map((r) => [r.id, stripOf(r)])), [active]);
  const days = s.dates.length;
  const share = Math.max(WEEKS_MAX, ...repos.flatMap((r) => r.superseded.map((w) => shareOf(w) ?? 0)));
  const reds = redRuns(s, repos);
  const trunkDays = daysSaid(s, TRUNK_DAYS);
  return (
    <div className="card" data-testid="waits" ref={box}>
      <Card
        of="verdict"
        title="Push → verdict"
        days={days}
        lines={repos.map((r) => (
          <Line key={r.id} r={r} said={verdictWords(r)}>
            <Spark days={r.verdict.days} label="Median by day" format={long} />
          </Line>
        ))}
      >
        <table>
          <thead>
            <tr>
              <th>Last 7 days</th>
              <th>Median</th>
              <th>p90</th>
              <th>Longest</th>
              <th>Runs</th>
            </tr>
          </thead>
          <tbody>
            {repos.map(({ id, repo, verdict: v }) => (
              <tr key={id}>
                <td>
                  <RepoTag repo={repo} />
                </td>
                <td>{long(v.now)}</td>
                <td>{long(v.p90)}</td>
                <td>
                  {long(v.max)}
                  {v.max !== null && v.maxPipeline && (
                    <>
                      {' · '}
                      <RunLink repo={repo} number={v.maxPipeline} />
                    </>
                  )}
                </td>
                <td>{v.now === null ? '–' : v.runs}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
      <Card
        of="red"
        title="Red runs of the default branch"
        days={days}
        lines={repos.map((r) => (
          <Line key={r.id} r={r} said={redWords(r.red)}>
            <Strip repo={r.repo} runs={strips.get(r.id)!} last={STRIP} height={22} bar={6} />
          </Line>
        ))}
      >
        {reds.length ? (
          <table>
            <thead>
              <tr>
                <th>Red in {trunkDays}</th>
                <th>Took</th>
                <th>Ended</th>
                <th>Run</th>
              </tr>
            </thead>
            <tbody>
              {reds.map((t) => (
                <tr key={`${t.r.id}/${t.number}`}>
                  <td>
                    <RepoTag repo={t.r.repo} />
                    <span title={t.r.branch}>{t.r.branch}</span>
                  </td>
                  <td>{t.duration === undefined ? 'nothing ran' : long(t.duration)}</td>
                  <td>{t.endedAt ? dayName(t.endedAt) : '–'}</td>
                  <td>
                    <RunLink repo={t.r.repo} number={t.number} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <p className="i3">
            No red run {repos.length < active.length && 'of these repositories '}in {trunkDays}.
          </p>
        )}
      </Card>
      <Card
        of="superseded"
        title="Superseded"
        days={days}
        lines={repos.map((r) => (
          <Line key={r.id} r={r} said={supersededWords(r.superseded)}>
            <Weeks r={r} max={share} />
          </Line>
        ))}
      >
        <table>
          <thead>
            <tr>
              <th>Last 7 days</th>
              <th>Time</th>
              <th>Runs</th>
            </tr>
          </thead>
          <tbody>
            {repos.map((r) => {
              const w = r.superseded.at(-1);
              return (
                <tr key={r.id}>
                  <td>
                    <RepoTag repo={r.repo} />
                  </td>
                  <td>{w ? `${hours(w.s)} of ${hours(w.of)}` : '–'}</td>
                  <td>{w ? `${w.runs} of ${w.ofRuns}` : '–'}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </Card>
      {active.length > repos.length && (
        <button type="button" className="more" onClick={() => more(repos.length)} data-testid="more-repos">
          <Icon name="chev-d" size={14} />
          {count(active.length - repos.length, 'more repository', 'more repositories')}
        </button>
      )}
    </div>
  );
});

/** The runs of the default branch as a strip draws them. */
const stripOf = (r: RepoStats) =>
  r.trunk.map((t) => ({
    id: t.number,
    number: t.number,
    status: t.red ? 'failure' : 'success',
    // nothing ran: the least bar
    duration_s: t.duration ?? 0,
  }));

/** A measure: its lines, and what is behind them once it is opened. */
function Card({
  of,
  title,
  days,
  lines,
  children,
}: {
  of: Measure;
  title: string;
  days: number;
  lines: ReactNode;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <section className="ms" data-measure={of}>
      <h3>
        {title} <How of={of} days={days} end />
        <button
          type="button"
          className="op"
          aria-expanded={open}
          aria-label={`Details of ${title}`}
          onClick={() => setOpen(!open)}
        >
          <Icon name="chev-r" size={14} />
        </button>
      </h3>
      {lines}
      {open && <div className="ms-x">{children}</div>}
    </section>
  );
}

function Line({ r, said, children }: { r: RepoStats; said: Measured; children: ReactNode }) {
  return (
    <div className="ml" tabIndex={-1}>
      <RepoTag repo={r.repo} />
      {children}
      <span className={'v' + (said.none ? ' none' : '') + (said.none && !said.before ? ' only' : '')}>{said.now}</span>
      {(!said.none || said.before) && <Change className="w" said={said.before} />}
    </div>
  );
}

/** The superseded share of each week, the last one apart; a week not counted in full has no bar. */
function Weeks({ r, max }: { r: RepoStats; max: number }) {
  return (
    <span
      className="wks"
      style={{ height: WEEKS_H }}
      role="img"
      aria-label={`Superseded by week, the oldest first: ${r.superseded.map(shareWords).join(', ')}`}
    >
      {r.superseded.map((w, i) => {
        const p = shareOf(w);
        return (
          <i
            key={i}
            className={p === null ? 'none' : undefined}
            style={{ height: p === null ? undefined : (p / max) * WEEKS_H }}
            title={shareWords(w)}
          />
        );
      })}
    </span>
  );
}

function RunLink({ repo, number }: { repo: string; number: number }) {
  return (
    <Link to="/r/$owner/$repo/p/$number" params={{ ...repoParams(repo), number: String(number) }}>
      #{number}
    </Link>
  );
}
