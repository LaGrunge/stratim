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

// Main: the default branches and the crons with their last 30 runs. A row that is
// broken tells who repairs it; its failed steps and the pushes that may have
// broken it open under it.
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import { headsInterval, q } from '../../lib/api/client';
import type { HeadView } from '../../lib/api/types';
import { askedRepos, useKeep } from '../../lib/routeData';
import { useClock, useListCursor, useRereadOnReturn, useShortcuts } from '../../lib/hooks';
import { cronLink, runLink, startLink } from '../../lib/links';
import { useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { atOrDay, clockOrAgo, headCounts } from '../../lib/model/headList';
import { headWord, median, notStarted, standOf, streak, until, type Stand } from '../../lib/model/heads';
import { clock } from '../../lib/model/words';
import { sameTagged, type Kind } from '../../lib/model/kind';
import { reasonOf } from '../../lib/reason';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { began, shortAgo, clockTime } from '../../lib/time';
import { useChosenScope } from '../../lib/prefs';
import { mark, markPainted } from '../../lib/perf';
import { Glyph, Icon } from '../glyphs';
import { RepoName, RepoTag } from '../RepoTag';
import { RunButton } from '../RunButton';
import { ScreenTitle } from '../Sign';
import { Strip } from '../heads/Strip';
import { Unread } from '../Unread';
import { Incident, Sha } from './Incident';
import { headKey, useKeptPlace, useOpenRows } from './keep';
import narrow from './MainPhone.css?url';
import '../ListNotes.css';
import './MainPage.css';

/** The rows were read as they are now, or so short a time ago. */
const FRESH_MS = 60_000;

/** Rows older than this are told as old, when the server is still to answer after so long. */
const OLD_MS = 120_000;
const LATE_MS = 1000;

/** The rows are asked for this often while a run is queued. */
const QUEUED_MS = 10_000;

export function MainPage() {
  const repo = useChosenScope() ?? askedRepos();
  // whether a queued run waits for an agent changes without an event
  const headsQ = useQuery({
    ...q.heads(repo),
    refetchInterval: ({ state }) =>
      state.status !== 'error' && state.data?.items.some((h) => h.runs.at(-1)?.status === 'pending')
        ? QUEUED_MS
        : headsInterval(state.status),
  });
  useKeep(q.heads(repo).queryKey, headsQ.data, headsQ.dataUpdatedAt);
  useRereadOnReturn(headsQ);
  const styled = useStyled(narrow);
  const live = useLive();
  const clockNow = useClock(30_000);
  const navigate = useNavigate();
  const readAt = headsQ.dataUpdatedAt;
  const readIso = new Date(readAt).toISOString();
  const hasData = headsQ.data !== undefined;
  // rows that could not be read again are told as of when they were read
  const late = useLate(hasData && clockNow - readAt > OLD_MS);
  const old = hasData && (headsQ.isError || headsQ.fetchStatus === 'paused' || late);
  const now = old ? readAt : clockNow;

  const { items, isOpen, toggle, kept } = useOpenRows(headsQ.data, repo.join(), Date.now() - readAt < FRESH_MS);
  const list = useRef<HTMLDivElement>(null);
  const itemKeys = useMemo(() => items.map(headKey), [items]);
  const { at, shortcuts } = useListCursor(itemKeys, repo.join(), (i) =>
    list.current?.children[i]?.scrollIntoView({ block: 'nearest' }),
  );
  useKeptPlace(list, itemKeys, kept);

  const eventId = headsQ.data?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('main:commit');
    markPainted('main:content');
  }, [hasData]);

  useShortcuts({
    ...shortcuts,
    // of the row the cursor or the focus is on, else of the first that has any
    e: () => {
      const focused = [...(list.current?.children ?? [])].findIndex((r) => r.contains(document.activeElement));
      const h = items[at] ?? items[focused] ?? items.find((x) => x.break);
      if (h?.break) toggle(h);
    },
    Enter: () => {
      const h = items[at];
      const newest = h?.runs.at(-1);
      if (h && newest) void navigate(runLink(h.repo, newest.number));
    },
  });

  const names = useMemo(() => sameTagged(items.map((h) => h.repo)), [items]);
  const repos = useMemo(() => [...new Set([...repo, ...items.map((h) => h.repo)])], [repo, items]);

  return (
    <div className="mn">
      <div className="phd mn-hd">
        <ScreenTitle icon="main">Main</ScreenTitle>
        {hasData && (
          <p aria-live="polite">
            {old && `as of ${began(readIso, clockNow)}: `}
            {headCounts(items, now).map(({ text, trouble }, i) => (
              <span key={text.replace(/^\d+ /, '')}>
                {i > 0 && ' · '}
                {trouble ? <b className="red">{text}</b> : text}
              </span>
            ))}
          </p>
        )}
        <div className="keys" aria-hidden="true">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>e</kbd>
          <span>details</span>
          <kbd>↵</kbd>
          <span>open</span>
        </div>
        <RunButton repos={repos} />
      </div>
      {old && (
        <div className="note" role="status">
          <span>
            <b>
              This is as of {clockTime(readIso)}, {shortAgo(readIso, clockNow)}.
            </b>{' '}
            {headsQ.isError
              ? `${reasonOf(headsQ.error)} It is asked again every 30 s.`
              : headsQ.fetchStatus === 'paused'
                ? 'This device is offline.'
                : 'The server has not answered yet.'}
          </span>
          <button type="button" className="lnk" onClick={() => void headsQ.refetch()}>
            Ask now
          </button>
        </div>
      )}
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
            <div className={'card mn-list' + (old ? ' old' : '')} role="list" data-testid="heads" ref={list}>
              {items.map((h, i) => (
                <HeadRow
                  key={headKey(h)}
                  h={h}
                  names={names}
                  now={now}
                  old={old}
                  selected={i === at}
                  open={isOpen(h)}
                  onToggle={() => toggle(h)}
                />
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

/** True once it has been on for LATE_MS before the reader's eyes: an answer that comes at once says nothing before it. */
function useLate(on: boolean): boolean {
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (!on) return;
    let t: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      clearTimeout(t);
      setLate(false);
      if (!document.hidden) t = setTimeout(setLate, LATE_MS, true);
    };
    look();
    document.addEventListener('visibilitychange', look);
    return () => {
      clearTimeout(t);
      document.removeEventListener('visibilitychange', look);
    };
  }, [on]);
  return on && late;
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

/** The lamp of a row, and what it tells to who does not see it. */
const LAMP: Record<Stand, [Kind, string]> = {
  red: ['fail', 'red'],
  once: ['fail', 'red'],
  missed: ['fail', 'did not start'],
  waits: ['pend', 'waits for an agent'],
  running: ['run', 'running'],
  queued: ['pend', 'waits to start'],
  green: ['ok', 'green'],
  off: ['skip', 'disabled'],
  none: ['pend', 'no runs yet'],
};

function HeadRow({
  h,
  names,
  now,
  old,
  selected,
  open,
  onToggle,
}: {
  h: HeadView;
  names: ReadonlyMap<string, string>;
  now: number;
  /** the row is of before: times of the clock stay true, ages do not */
  old: boolean;
  selected: boolean;
  open: boolean;
  onToggle: () => void;
}) {
  const id = useId();
  const stand = standOf(h, now);
  const w = headWord(h, now);
  const newest = h.runs.at(-1);
  const [kind, lamp] = LAMP[stand];
  const med = median(h.runs);
  const next = h.next_at && (old ? atOrDay(h.next_at, now) : until(h.next_at, now));
  return (
    <div
      role="listitem"
      className={['hr', 's-' + stand, (stand === 'red' || stand === 'missed') && 'red', selected && 'sel']
        .filter(Boolean)
        .join(' ')}
      data-testid={'head-' + headKey(h)}
      aria-current={selected ? 'true' : undefined}
    >
      <Glyph kind={kind} size={22} label={lamp} />
      <div className="nm">
        <b>{h.kind === 'cron' ? <Link {...cronLink(h.repo, h.name)}>{h.name}</Link> : h.name}</b>
        <div className="s">
          <RepoTag repo={h.repo} />
          <RepoName repo={h.repo} names={names} />
          {h.kind === 'cron' ? (
            <span>
              cron · <span className="mono">{h.schedule ?? h.branch}</span>
            </span>
          ) : (
            <>
              <span>default branch</span>
              <Link className="lnk go" {...startLink(h.repo)} aria-label={`Run a pipeline on ${h.name} of ${h.repo}`}>
                Run…
              </Link>
              <Link className="go" {...repoSettingsLink(h.repo)} title="Settings" aria-label={`Settings of ${h.repo}`}>
                <Icon name="gear" size={14} />
              </Link>
            </>
          )}
        </div>
      </div>
      <div className={'st t-' + w.tone}>
        {newest && (stand === 'running' || stand === 'queued') ? (
          <Link {...runLink(h.repo, newest.number)}>{w.text}</Link>
        ) : (
          <span>{w.text}</span>
        )}
        <small title={h.missed?.text}>{w.sub}</small>
      </div>
      <div className="bars">
        <Strip
          runs={h.runs}
          repo={h.repo}
          height={40}
          last={h.missed && 29}
          missing={h.missed && `${w.text}: ${h.missed.text}`}
        />
        <Commit h={h} />
      </div>
      <div className="nw">
        {newest ? (
          <>
            #{newest.number} ·{' '}
            {!newest.started_at
              ? notStarted(newest.status)
              : old
                ? clockOrAgo(newest.started_at, now)
                : shortAgo(newest.started_at, now)}
            <small>
              {h.disabled
                ? 'no next run'
                : h.kind === 'cron' && next
                  ? `next ${next}`
                  : med
                    ? `median ${clock(med)}`
                    : ''}
            </small>
          </>
        ) : (
          <small>{h.disabled ? 'no next run' : 'no runs yet'}</small>
        )}
      </div>
      {h.break && !h.disabled && <Incident h={h} now={now} open={open} id={id} onToggle={onToggle} />}
    </div>
  );
}

/** What the newest run is of: its commit; of a run that did not start nothing is known. */
function Commit({ h }: { h: HeadView }) {
  if (h.missed)
    return streak(h.runs) ? (
      <div className="cm">
        <span className="t">the last run that started was {h.red_since ? 'red' : 'green'}</span>
      </div>
    ) : null;
  const c = h.commit;
  if (!c) return null;
  return (
    <div className="cm">
      <Sha sha={c.sha} url={c.url} />
      {h.kind !== 'cron' && c.author && <span className="by">{c.author}</span>}
      <span className="t" title={c.title}>
        {c.title}
      </span>
    </div>
  );
}
