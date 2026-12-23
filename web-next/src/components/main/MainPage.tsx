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

// Main v0 (mockup H/main): the default branches and the crons with their last
// 30 runs, a red one with the cause of its newest run. Incident cards (owner,
// suspects, class) arrive in U7.
import { useEffect, useLayoutEffect, useMemo, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import type { HeadView } from '../../lib/api/types';
import { askedRepos, useKeep } from '../../lib/routeData';
import { useClock, useListCursor, useShortcuts } from '../../lib/hooks';
import { runLink } from '../../lib/links';
import { useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { clockTime, headCounts, headWord, until } from '../../lib/model/heads';
import { clock } from '../../lib/model/words';
import { sameTagged } from '../../lib/model/kind';
import { shortAge } from '../../lib/time';
import { useChosenScope } from '../../lib/prefs';
import { mark, markPainted } from '../../lib/perf';
import { Glyph, Icon } from '../glyphs';
import { RepoName, RepoTag } from '../RepoTag';
import { ScreenTitle } from '../Sign';
import { Strip } from '../heads/Strip';
import { Unread } from '../Unread';
import narrow from './MainPhone.css?url';
import './MainPage.css';

const headKey = (h: HeadView) => `${h.repo}/${h.kind}/${h.name}`;

/** The median of the durations of the finished runs. */
function median(h: HeadView): number | undefined {
  const d = h.runs
    .map((r) => r.duration_s)
    .filter((x): x is number => x !== undefined)
    .sort((a, b) => a - b);
  return d.length ? d[Math.floor(d.length / 2)] : undefined;
}

export function MainPage() {
  const repo = useChosenScope() ?? askedRepos();
  const headsQ = useQuery(q.heads(repo));
  useKeep(q.heads(repo).queryKey, headsQ.data, headsQ.dataUpdatedAt);
  const styled = useStyled(narrow);
  const live = useLive();
  const now = useClock(30_000);
  const navigate = useNavigate();
  const items = useMemo(() => headsQ.data?.items ?? [], [headsQ.data]);
  const list = useRef<HTMLDivElement>(null);
  const itemKeys = useMemo(() => items.map(headKey), [items]);
  const { at, shortcuts } = useListCursor(itemKeys, repo.join(), (i) =>
    list.current?.children[i]?.scrollIntoView({ block: 'nearest' }),
  );

  const eventId = headsQ.data?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);
  const hasData = headsQ.data !== undefined;
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('main:commit');
    markPainted('main:content');
  }, [hasData]);

  useShortcuts({
    ...shortcuts,
    Enter: () => {
      const h = items[at];
      const newest = h?.runs.at(-1);
      if (h && newest) void navigate(runLink(h.repo, newest.number));
    },
  });

  const names = useMemo(() => sameTagged(items.map((h) => h.repo)), [items]);
  const c = headCounts(items);
  const crons = items.filter((h) => h.kind === 'cron' && h.next_at).sort((a, b) => (a.next_at! < b.next_at! ? -1 : 1));

  return (
    <div className="mn">
      <div className="phd mn-hd">
        <ScreenTitle icon="main">Main</ScreenTitle>
        {hasData && (
          <p aria-live="polite">
            {c.red > 0 && <b className="red">{c.red} red</b>}
            {c.red > 0 && ' · '}
            {c.green} green · {c.running} running
          </p>
        )}
        <div className="keys" aria-hidden="true">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
        </div>
      </div>
      <div className="cols2 mn-cols">
        <div className="mn-l">
          <div className="sec-h">
            <h2>Default branches and crons {headsQ.data && <span className="c">{items.length}</span>}</h2>
            <span className="hint">last 30 runs · height is duration · newest on the right</span>
          </div>
          {headsQ.isError && !hasData ? (
            <Unread
              title="The branches could not be read."
              error={headsQ.error}
              onRetry={() => void headsQ.refetch()}
            />
          ) : !hasData || !styled ? (
            <Skeleton />
          ) : !items.length ? (
            <div className="mn-empty">No repositories in scope have a default branch with runs.</div>
          ) : (
            <div className="card mn-list" role="list" data-testid="heads" ref={list}>
              {items.map((h, i) => (
                <HeadRow key={headKey(h)} h={h} names={names} now={now} selected={i === at} />
              ))}
            </div>
          )}
        </div>
        <aside className="mn-r">
          {crons.length > 0 && (
            <section>
              <h2 className="side-h">Next scheduled</h2>
              <div className="card">
                {crons.map((h) => (
                  <div key={headKey(h)} className="ns">
                    <Icon name="clock" size={15} />
                    <RepoTag repo={h.repo} />
                    <RepoName repo={h.repo} names={names} />
                    <span className="nm">{h.name}</span>
                    <span className="mono w">
                      {clockTime(h.next_at)} · {until(h.next_at, now)}
                    </span>
                  </div>
                ))}
              </div>
            </section>
          )}
        </aside>
      </div>
    </div>
  );
}

function Skeleton() {
  return (
    <div className="card mn-list sk" aria-hidden="true">
      {[0, 1, 2, 3].map((i) => (
        <div key={i} className="hr">
          <i className="o" style={{ height: 22 }} />
          <i />
          <i />
          <i style={{ height: 40 }} />
          <i />
        </div>
      ))}
    </div>
  );
}

function HeadRow({
  h,
  names,
  now,
  selected,
}: {
  h: HeadView;
  names: ReadonlyMap<string, string>;
  now: number;
  selected: boolean;
}) {
  const w = headWord(h);
  const newest = h.runs.at(-1);
  const kind = h.state === 'red' ? 'fail' : h.state === 'running' ? 'run' : h.state === 'green' ? 'ok' : 'pend';
  const cause = h.state === 'red' ? h.failed_steps?.[0] : undefined;
  const med = median(h);
  return (
    <div
      role="listitem"
      className={'hr' + (h.state === 'red' ? ' red' : '') + (selected ? ' sel' : '')}
      data-testid={`head-${h.repo}/${h.kind}/${h.name}`}
      aria-current={selected ? 'true' : undefined}
    >
      <Glyph kind={kind} size={22} label={h.state} />
      <div className="nm">
        <b>{h.name}</b>
        <div className="s">
          <RepoTag repo={h.repo} />
          <RepoName repo={h.repo} names={names} />
          {h.kind === 'cron' ? (
            <span>
              cron · <span className="mono">{h.schedule ?? h.branch}</span>
            </span>
          ) : (
            <span>default branch</span>
          )}
        </div>
      </div>
      <div className={'st t-' + w.tone}>
        {newest && h.state === 'running' ? (
          <Link {...runLink(h.repo, newest.number)}>{w.text}</Link>
        ) : (
          <span>{w.text}</span>
        )}
        {/* two lines where one has no room, never the number apart from its words */}
        <small>{w.sub.replace('last green ', 'last\u00a0green\u00a0')}</small>
      </div>
      <Strip runs={h.runs} repo={h.repo} height={40} />
      <div className="nw">
        {newest ? (
          <>
            #{newest.number} · {newest.started_at ? shortAge(newest.started_at, now) + ' ago' : 'queued'}
            <small>
              {h.kind === 'cron' && h.next_at ? `next ${until(h.next_at, now)}` : med ? `median ${clock(med)}` : ''}
            </small>
          </>
        ) : (
          <small>no runs yet</small>
        )}
      </div>
      {cause && (
        <div className="cz">
          <Glyph kind="cause" size={12} />
          <span className="cl">{cause.cause?.kind ?? 'failed'}</span>
          <span className="mono path">
            {cause.workflow} › {cause.name}
          </span>
          <span className="why ph-clamp">
            {cause.cause ? cause.cause.title : `exit ${cause.exit_code ?? '?'}, cause not known yet`}
          </span>
          {(h.failed_steps?.length ?? 0) > 1 && (
            <span className="i3">+{(h.failed_steps?.length ?? 1) - 1} more failed</span>
          )}
          {h.last_green && <span className="i3 lg">last green #{h.last_green.number}</span>}
        </div>
      )}
    </div>
  );
}
