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
import { useState, type ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { Strip } from '../heads/Strip';
import { repoParams } from '../../lib/model/pipelines';
import {
  activeRepos,
  count,
  dayName,
  hours,
  long,
  redWords,
  shareOf,
  slower,
  supersededWords,
  type RepoStats,
  type Said,
  type Stats,
} from '../../lib/model/stats';
import { How, type Measure } from './How';
import { Change, RepoTag, Spark } from './parts';

/** The repositories a measure shows at once, the most agent time first. */
const REPOS = 3;
/** The runs of the default branch a strip has room for. */
const STRIP = 24;
/** The height of the superseded bars, and the share it stands for at least. */
const WEEKS_H = 24;
const WEEKS_MAX = 22;

export function Waits({ s }: { s: Stats }) {
  const [all, setAll] = useState(false);
  const active = activeRepos(s);
  const repos = all || active.length <= REPOS + 1 ? active : active.slice(0, REPOS);
  const days = s.dates.length;
  const share = Math.max(WEEKS_MAX, ...repos.flatMap((r) => r.superseded.map((w) => shareOf(w) ?? 0)));
  const reds = repos
    .flatMap((r) => r.trunk.filter((t) => t.red).map((t) => ({ ...t, r })))
    .sort((a, b) => (a.endedAt! < b.endedAt! ? 1 : -1));
  return (
    <div className="card" data-testid="waits">
      <Measured
        of="verdict"
        title="Push → verdict"
        days={days}
        lines={repos.map((r) => (
          <Line
            key={r.id}
            r={r}
            value={r.verdict.now === null && s.counted <= days - 7 ? 'no runs' : long(r.verdict.now)}
            was={slower(r.verdict.now, r.verdict.before)}
          >
            <Spark days={r.verdict.days} label={`Median by day, now ${long(r.verdict.now)}`} />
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
      </Measured>
      <Measured
        of="red"
        title="Red runs of the default branch"
        days={days}
        lines={repos.map((r) => {
          const w = redWords(r.red);
          return (
            <Line key={r.id} r={r} value={w.now} was={w.before}>
              <Strip
                repo={r.repo}
                runs={r.trunk.map((t) => ({
                  id: t.number,
                  number: t.number,
                  status: t.red ? 'failure' : 'success',
                  // nothing ran: the least bar
                  duration_s: t.duration ?? 0,
                }))}
                last={STRIP}
                height={22}
                bar={6}
              />
            </Line>
          );
        })}
      >
        {reds.length ? (
          <table>
            <thead>
              <tr>
                <th>Red in 14 days</th>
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
          <p className="i3">No red run in the last 14 days.</p>
        )}
      </Measured>
      <Measured
        of="superseded"
        title="Superseded"
        days={days}
        lines={repos.map((r) => {
          const w = supersededWords(r.superseded);
          return (
            <Line key={r.id} r={r} value={w.now} was={w.before}>
              <Weeks r={r} max={share} />
            </Line>
          );
        })}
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
      </Measured>
      {active.length > repos.length && (
        <button type="button" className="more" onClick={() => setAll(true)} data-testid="more-repos">
          <Icon name="chev-d" size={14} />
          {count(active.length - repos.length, 'more repository', 'more repositories')}
        </button>
      )}
    </div>
  );
}

/** A measure: its lines, and what is behind them once it is opened. */
function Measured({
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

function Line({ r, value, was, children }: { r: RepoStats; value: string; was?: Said; children: ReactNode }) {
  return (
    <div className="ml">
      <RepoTag repo={r.repo} />
      {children}
      <span className={'v' + (value === 'no runs' ? ' none' : '')}>{value}</span>
      {value === 'no runs' && !was ? <span /> : <Change className="w" said={was} />}
    </div>
  );
}

/** The superseded share of each week, the last one apart; a week not counted in full has no bar. */
function Weeks({ r, max }: { r: RepoStats; max: number }) {
  return (
    <span className="wks" style={{ height: WEEKS_H }}>
      {r.superseded.map((w, i) => {
        const p = shareOf(w);
        return (
          <i
            key={i}
            className={p === null ? 'none' : undefined}
            style={{ height: p === null ? undefined : (p / max) * WEEKS_H }}
            title={p === null ? (w ? 'no runs' : 'not counted in full') : `${Math.round(p)}%`}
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
