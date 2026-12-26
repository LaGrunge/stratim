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

// The pull request page v0 (mockup H/pull), CI only: what CI says of the
// head, the checks of every attempt of every commit, why the head is red,
// the commits and the pipelines.
import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate } from '@tanstack/react-router';
import { keys, q } from '../../lib/api/client';
import { NotKnown } from '../../lib/api/kept';
import { restartPipeline, useLost } from '../../lib/api/restart';
import type { Pipeline, PullDetail, Step } from '../../lib/api/types';
import { useClock, useShortcuts } from '../../lib/hooks';
import { useStyled } from '../../lib/layout';
import { Avatar } from '../avatar';
import { useLive } from '../../lib/live/useLive';
import { actionError } from '../../lib/model/actions';
import { kindOf } from '../../lib/model/kind';
import { agoLong } from '../../lib/model/days';
import { kindBefore } from '../../lib/model/firstCause';
import { repoParams } from '../../lib/model/pipelines';
import { blockerLine, buildMatrix, type Matrix } from '../../lib/model/matrix';
import { causeGroups } from '../../lib/model/pulls';
import { shortAge } from '../../lib/time';
import { Began } from '../Began';
import { Tickets, Title } from '../PullTitle';
import { Glyph, Icon } from '../glyphs';
import { Gear } from '../settings/Gear';
import { RepoTag } from '../RepoTag';
import { Sign } from '../Sign';
import { Matrix as MatrixTable } from './Matrix';
import { Unstyled } from '../Unread';
import narrow from './PullPhone.css?url';
import './PullPage.css';

const route = getRouteApi('/r/$owner/$repo/pull/$number');

export function PullPage() {
  const { owner, repo } = route.useParams();
  const { number } = route.useLoaderData();
  const full = `${owner}/${repo}`;
  const { data } = useQuery(q.pull(full, number));
  const live = useLive();
  const eventId = data?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);
  const styled = useStyled(narrow);
  if (!data) return null;
  if (!styled) return <Unstyled title={data.pull.title} />;
  return <Pull d={data} owner={owner} repo={repo} />;
}

/** What was to be done with the commits of one no longer open; of the others it wants to merge them. */
const INTENT: Record<string, string> = { closed: 'wanted to merge', merged: 'merged', unknown: 'wanted to merge' };

/** What the state of a pull request no longer open says. */
const ENDED: Record<string, string> = { closed: 'Closed', merged: 'Merged', unknown: 'Not open' };

/** The newest attempt of the head commit: what CI says now. */
function latestOf(d: PullDetail): Pipeline | undefined {
  const head = d.commits.find((c) => c.is_head);
  return head?.attempts.filter((a) => !a.superseded).at(-1)?.pipeline;
}

function Pull({ d, owner, repo }: { d: PullDetail; owner: string; repo: string }) {
  const p = d.pull;
  const now = useClock(30_000);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const matrix = useMemo(() => buildMatrix(d), [d]);
  const latest = latestOf(d);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | undefined>();
  const failed = latest && ['fail', 'killed'].includes(kindOf(latest.status));
  // told until a newer pipeline of the head comes
  const lost = useLost(failed ? latest?.id : undefined, true);
  const told = error ?? lost?.text;
  const causes = latest?.failed_steps ?? [];
  const first = causes.find((s) => s.cause) ?? causes[0];

  const restart = async () => {
    if (!latest || !failed || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const s = await restartPipeline(qc, latest.id, true);
      qc.setQueryData(keys.pipeline(s.id), s);
      qc.setQueryData(keys.pipelineId(s.repo, s.number), s.id);
      void qc.invalidateQueries({ queryKey: keys.pull(p.repo, p.number) });
      await navigate({ to: '/r/$owner/$repo/p/$number', params: { owner, repo, number: String(s.number) } });
    } catch (e) {
      if (!(e instanceof NotKnown)) setError(actionError('restart', p.repo, e));
    } finally {
      setBusy(false);
    }
  };
  const openPipeline = () =>
    latest &&
    void navigate({ to: '/r/$owner/$repo/p/$number', params: { owner, repo, number: String(latest.number) } });
  const openCause = () =>
    latest &&
    first &&
    void navigate({
      to: '/r/$owner/$repo/p/$number',
      params: { owner, repo, number: String(latest.number) },
      search: { step: first.id },
    });
  useShortcuts({ r: () => void restart(), p: openPipeline, c: openCause });

  const ended = p.state ? ENDED[p.state] : undefined;
  const kind = latest ? kindOf(latest.status) : 'pend';
  const commits = d.commits.filter((c) => c.attempts.length || c.is_head);
  const pipelines = d.commits.flatMap((c) => c.attempts.map((a) => ({ a, c }))).reverse();

  return (
    <div className="pull">
      <div className="crumbs">
        <Sign icon="pr" small />
        <RepoTag repo={p.repo} />
        <Link to="/pipelines" search={{ repo: [p.repo] }}>
          {repo}
        </Link>
        <span>/</span>
        <span>Pull requests</span>
        <span>/</span>
        <span>#{p.number}</span>
        <Gear repo={p.repo} />
      </div>
      <div className="head">
        <Glyph kind={kind} size={22} label={latest?.status ?? 'no run'} />
        <h1>
          <Tickets of={p.tickets} />
          <Title p={p} />
          <span className="n"> #{p.number}</span>
        </h1>
        {failed && (
          <button className="btn pri" onClick={() => void restart()} disabled={busy} data-testid="pull-restart">
            <Icon name="restart" />
            {busy ? 'Restarting…' : 'Restart from failed'}
            <kbd>r</kbd>
          </button>
        )}
        {latest && (
          <Link
            className="btn"
            to="/r/$owner/$repo/p/$number"
            params={{ owner, repo, number: String(latest.number) }}
            data-testid="open-pipeline"
          >
            Open pipeline
            <kbd>p</kbd>
          </Link>
        )}
        {p.url && (
          <a className="btn" href={p.url} target="_blank" rel="noopener noreferrer">
            <Icon name="ext" />
            GitHub
          </a>
        )}
      </div>
      <div className="meta">
        <span className={'state ' + (ended ? 'gone' : p.draft ? 'draft' : 'open')} data-testid="pull-state">
          {ended ?? (p.draft ? 'Draft' : 'Open')}
        </span>
        {p.author && (
          <b className="by">
            <Avatar login={p.author} src={p.author_avatar} size={20} />
            {p.author}
          </b>
        )}
        <span>
          {INTENT[p.state ?? ''] ?? 'wants to merge'} {commits.length} commit{commits.length === 1 ? '' : 's'}
          {p.target_branch && (
            <>
              {' '}
              into <span className="mono">{p.target_branch}</span>
            </>
          )}
          {p.source_branch && (
            <>
              {' '}
              from <span className="mono">{p.source_branch}</span>
            </>
          )}
        </span>
        {p.created_at && (
          <>
            <span className="dot">·</span>
            <span>
              opened {agoLong(p.created_at, now)}
              {p.updated_at ? `, updated ${agoLong(p.updated_at, now)}` : ''}
            </span>
          </>
        )}
      </div>
      {told && (
        <div className="err-note" role="alert">
          <Glyph kind="fail" size={12} />
          {told}
        </div>
      )}
      <div className="pull-cols">
        <div className="pull-l">
          <Blocker d={d} matrix={matrix} onCause={first ? openCause : undefined} />
          <section>
            <div className="sec-h">
              <h2>
                Checks across commits{' '}
                <span className="c">
                  {matrix.rows.length} checks · {commits.length} commit{commits.length === 1 ? '' : 's'} ·{' '}
                  {matrix.columns.filter((c) => c.head).length} attempt
                  {matrix.columns.filter((c) => c.head).length === 1 ? '' : 's'} on the head
                </span>
              </h2>
              <span className="hint">a cell is one run of a check · open it for its steps</span>
            </div>
            {matrix.columns.length ? (
              <MatrixTable m={matrix} owner={owner} repo={repo} now={now} />
            ) : (
              <div className="pull-empty">No pipeline has run for this pull request yet.</div>
            )}
          </section>
          {causes.length > 0 && latest && <Causes causes={causes} latest={latest} owner={owner} repo={repo} />}
        </div>
        <aside className="pull-r">
          <section>
            <h2 className="side-h">
              Commits <span className="c">{commits.length}</span>
            </h2>
            <div className="card" data-testid="commits">
              {[...commits].reverse().map((c) => {
                const last = c.attempts.at(-1);
                return (
                  <div key={c.sha} className="cm">
                    <Glyph kind={last ? kindOf(last.pipeline.status) : 'pend'} size={13} />
                    <span className="mono sha">{c.sha.slice(0, 7)}</span>
                    <span className="x">
                      <b>{c.title ?? ''}</b>
                      {c.is_head && <span className="i3"> · head</span>}
                    </span>
                    <span className="w">
                      {c.attempts.length > 1
                        ? `${c.attempts.length} attempts`
                        : last
                          ? `#${last.pipeline.number}`
                          : 'no run'}
                      {last?.pipeline.created_at ? ` · ${shortAge(last.pipeline.created_at, now)}` : ''}
                    </span>
                  </div>
                );
              })}
            </div>
          </section>
          <section>
            <h2 className="side-h">
              Pipelines <span className="c">{pipelines.length}</span>
            </h2>
            <div className="card" data-testid="pipelines">
              {pipelines.slice(0, 12).map(({ a, c }) => (
                <Link
                  key={a.pipeline.id}
                  className="pl"
                  to="/r/$owner/$repo/p/$number"
                  params={{ ...repoParams(p.repo), number: String(a.pipeline.number) }}
                >
                  <Began run={a.pipeline} now={now} />
                  <Glyph kind={kindOf(a.pipeline.status)} size={13} label={a.pipeline.status} />
                  <span className="mono n">#{a.pipeline.number}</span>
                  <span className="mono i2">
                    {c.sha.slice(0, 7)} · try {a.attempt}
                  </span>
                  {a.superseded && <span className="w">superseded</span>}
                </Link>
              ))}
              {pipelines.length > 12 && (
                <Link className="pl more" to="/pipelines" search={{ repo: [p.repo] }}>
                  {pipelines.length - 12} older in the pipelines list
                </Link>
              )}
            </div>
          </section>
        </aside>
      </div>
    </div>
  );
}

/** What CI says of the head, as a merge box line. */
function Blocker({ d, matrix, onCause }: { d: PullDetail; matrix: Matrix; onCause?: () => void }) {
  const p = d.pull;
  const line = blockerLine(p, matrix);
  const kind =
    p.bucket === 'fix_ci'
      ? 'fail'
      : p.bucket === 'green'
        ? 'ok'
        : p.bucket === 'running'
          ? 'run'
          : p.bucket === 'rerun_ci'
            ? 'killed'
            : 'pend';
  return (
    <div className="box" data-testid="blocker">
      <div className={'bl b-' + kind}>
        <Glyph kind={kind} size={14} />
        <div className="x">
          <b>{line.title}</b>
          {line.detail && <span>{line.detail}</span>}
        </div>
        {onCause && p.bucket === 'fix_ci' && (
          <button className="btn sm mv cause" onClick={onCause}>
            Open first cause
            <kbd>c</kbd>
          </button>
        )}
      </div>
    </div>
  );
}

function Causes({ causes, latest, owner, repo }: { causes: Step[]; latest: Pipeline; owner: string; repo: string }) {
  // steps with the same cause are one line: the cause, then where it failed
  const list = causeGroups(causes);
  return (
    <section>
      <div className="sec-h">
        <h2>
          Why it is red{' '}
          <span className="c">
            {list.length} cause{list.length === 1 ? '' : 's'} in #{latest.number}
          </span>
        </h2>
      </div>
      <div className="why" data-testid="why">
        {list.map(({ steps }, i) => {
          const s = steps[0]!;
          const kind = s.cause ? kindBefore(s.cause) : 'failed';
          return (
            <div key={s.id} className={'cause' + (i === 0 ? ' first' : '')}>
              <Glyph kind={i === 0 ? 'cause' : 'fail'} size={12} />
              <div className="x">
                <div className="a">
                  {i === 0 && <span className="fc">First cause · </span>}
                  {kind && <span className="kd">{kind} </span>}
                  <span className="mono">
                    {s.cause ? s.cause.title : `exit ${s.exit_code ?? '?'}, cause not known yet`}
                  </span>
                </div>
                <div className="s">
                  {steps.map((x) => `${x.workflow} › ${x.name}`).join(' · ')}
                  {steps.length > 1 ? ` · same cause in ${steps.length} steps` : ''}
                </div>
              </div>
              <Link
                className="btn sm"
                to="/r/$owner/$repo/p/$number"
                params={{ owner, repo, number: String(latest.number) }}
                search={{ step: s.id }}
              >
                Open log
              </Link>
            </div>
          );
        })}
      </div>
    </section>
  );
}
