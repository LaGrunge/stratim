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

// The crons of a repository: the broken first, with why and since when; run
// now, turned off and on, deleted. Those of files and those made by hand are
// told apart. They are made and edited in the old UI until the form is here.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link } from '@tanstack/react-router';
import { HttpError, keys, q } from '../../lib/api/client';
import { cronsFormUrl } from '../../lib/api/cronActions';
import { cronsKey, cronsQuery } from '../../lib/api/crons';
import { useClock, useListCursor, useRereadOnReturn, useShortcuts } from '../../lib/hooks';
import { useLayout, useStyled } from '../../lib/layout';
import { runLink } from '../../lib/links';
import { useLive } from '../../lib/live/useLive';
import { cronRow, cronsApart, hold, inPlace, isOf, matches } from '../../lib/model/crons';
import { SHOWS, type CronsSearch, type Show } from '../../lib/model/cronsSearch';
import { repoTag } from '../../lib/model/kind';
import { mark, markPainted } from '../../lib/perf';
import { reasonOf } from '../../lib/reason';
import { useKeep } from '../../lib/routeData';
import { Find, useUrlText } from '../filters/Find';
import { NotFound } from '../notfound/NotFound';
import { Segments } from '../Segments';
import { Sign } from '../Sign';
import { Unread } from '../Unread';
import { CronItem, Place } from './CronItem';
import narrow from './CronsPhone.css?url';
import './CronsPage.css';

const route = getRouteApi('/r/$owner/$repo/settings/crons');

/** When the reader last came back to the tab: what they have not seen may move. */
function useReturned(): number {
  const [at, setAt] = useState(0);
  useEffect(() => {
    const look = () => document.visibilityState === 'visible' && setAt(Date.now());
    document.addEventListener('visibilitychange', look);
    return () => document.removeEventListener('visibilitychange', look);
  }, []);
  return at;
}

/** The settings are waited for so long: then the rows are told without what may be done. */
const SETTINGS_MS = 1000;

/** What is told over the page goes after so long. */
const LOST_MS = 10_000;

/** True once it has been on for so long. */
function useLasts(on: boolean, ms: number): boolean {
  const [lasts, setLasts] = useState(false);
  useEffect(() => {
    if (!on) return;
    const t = setTimeout(setLasts, ms, true);
    return () => {
      clearTimeout(t);
      setLasts(false);
    };
  }, [on, ms]);
  return on && lasts;
}

export function CronsPage() {
  const { owner, repo: name } = route.useParams();
  const repo = `${owner}/${name}`;
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const qc = useQueryClient();
  const headsQ = useQuery(q.heads([repo]));
  useKeep(q.heads([repo]).queryKey, headsQ.data, headsQ.dataUpdatedAt);
  useRereadOnReturn(headsQ);
  const repoId = headsQ.data?.items[0]?.repo_id;
  const cronsQ = useQuery({ ...cronsQuery(repoId ?? 0), enabled: repoId !== undefined });
  const styled = useStyled(narrow);
  const phone = useLayout() === 'phone';
  const now = useClock(30_000);

  const live = useLive();
  const eventId = headsQ.data?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);

  // null: the reader may not push; undefined: not known yet, or it could not be read
  const crons = cronsQ.data;
  const main = headsQ.data?.items.find((h) => h.kind === 'branch')?.name;
  const heads = useMemo(() => headsQ.data?.items.filter((h) => h.kind === 'cron'), [headsQ.data]);
  const rows = useMemo(() => {
    const by = new Map(crons?.map((c) => [c.name, c]));
    return heads?.map((h) => cronRow(h, by.get(h.name), now, main));
  }, [heads, crons, now, main]);

  // changed elsewhere, as by a push of its file: no event tells of it, so both are read again, once for each change
  const reading = headsQ.isFetching || cronsQ.isFetching;
  const differs = crons && heads ? cronsApart(heads, crons) : undefined;
  const asked = useRef<string>(undefined);
  useEffect(() => {
    // one of them is read before the other: they are compared once both are there
    if (reading || repoId === undefined || differs === asked.current) return;
    asked.current = differs;
    if (!differs) return;
    void qc.invalidateQueries({ queryKey: keys.heads([repo]) });
    void qc.invalidateQueries({ queryKey: cronsKey(repoId) });
  }, [reading, differs, repo, repoId, qc]);

  const show: Show = search.show ?? 'all';
  const returned = useReturned();
  // what is read then is of what they have not seen either: laid out once more
  const reread = headsQ.dataUpdatedAt > returned;
  // the rows of the last visit are laid out anew once they are read
  const [old] = useState(headsQ.isStale);
  const fresh = !old || headsQ.isFetchedAfterMount;
  const late = useLasts(rows !== undefined && cronsQ.isPending, SETTINGS_MS);
  // once laid out it stays, whatever is asked for again
  const laid = useRef<string>(undefined);
  const ready = rows !== undefined && (laid.current === repo || repoId === undefined || !cronsQ.isPending || late);
  if (ready) laid.current = repo;
  const latest = useRef(rows);
  latest.current = rows;
  // laid out anew in another view and when the reader comes back; an update leaves the rows where they are
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const held = useMemo(
    () => (ready ? { ...hold(latest.current ?? []), unknown: crons === undefined } : undefined),
    [repo, show, returned, reread, ready, fresh],
  );

  // laid out without the settings, it has a line that tells what becomes of them: nothing else comes above the rows
  const unknown = held ? held.unknown : crons === undefined;

  const { text, setText, wrote } = useUrlText(search.q);
  const typed = text.trim() || undefined;
  const shown = useMemo(
    () => (held && rows ? inPlace(rows, held).filter((r) => isOf(show, r, held) && matches(r, typed)) : []),
    [rows, held, show, typed],
  );
  const go = useCallback(
    (next: CronsSearch, replace = false) => {
      wrote(next.q);
      void navigate({ search: next, replace });
    },
    [navigate, wrote],
  );
  const onText = (t: string) => {
    setText(t);
    go({ show: search.show, q: t.trim() || undefined }, true);
  };

  const list = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const names = useMemo(() => shown.map((r) => r.name), [shown]);
  const { at, select, shortcuts } = useListCursor(names, [repo, show, typed].join('\n'), (i) =>
    list.current?.children[i]?.scrollIntoView({ block: 'nearest' }),
  );
  useShortcuts({
    ...shortcuts,
    f: () => input.current?.select(),
    Enter: () => {
      const newest = shown[at]?.h.runs.at(-1);
      if (newest) void navigate(runLink(repo, newest.number));
    },
  });

  const hasRows = !!held && styled;
  useEffect(() => {
    if (!hasRows) return;
    mark('crons:commit');
    markPainted('crons:content');
  }, [hasRows]);
  // the one a link leads to: once, when it is first there
  const led = useRef<string>(undefined);
  const to = search.cron;
  useEffect(() => {
    if (!hasRows || !to || led.current === to) return;
    led.current = to;
    const i = names.indexOf(to);
    if (i < 0) return;
    select(to);
    list.current?.children[i]?.scrollIntoView({ block: 'center' });
  }, [hasRows, to, names, select]);

  /** Told to who does not see the row change. */
  const [said, setSaid] = useState('');
  /** Of one somebody else deleted: shown to all, as its row goes with why. */
  const [lost, setLost] = useState(false);
  const changed = useCallback(
    async (what?: string) => {
      if (what) {
        setSaid(what);
        setLost(false);
      }
      await Promise.all([
        qc.invalidateQueries({ queryKey: keys.allHeads }),
        repoId !== undefined && qc.invalidateQueries({ queryKey: cronsKey(repoId) }),
      ]);
    },
    [qc, repoId],
  );
  const gone = useCallback((what: string) => {
    setSaid(what);
    setLost(true);
  }, []);
  // it lies over the page: closed, after a while, and in another view it goes
  const unsay = useCallback(() => {
    setSaid('');
    setLost(false);
  }, []);
  useEffect(() => {
    if (!lost) return;
    const t = setTimeout(unsay, LOST_MS);
    return () => clearTimeout(t);
  }, [lost, said, unsay]);
  useEffect(() => unsay, [repo, show, typed, unsay]);

  // what had the focus is gone with what was read: the list has it then
  const focused = useRef<Element>(null);
  useLayoutEffect(() => {
    if (!focused.current || focused.current.isConnected) return;
    focused.current = null;
    if (document.activeElement === document.body) list.current?.focus({ preventScroll: true });
  });

  // told till they are read, also while they are asked for again
  const unread = useRef<unknown>(undefined);
  if (cronsQ.isError) unread.current = cronsQ.error;
  if (crons !== undefined) unread.current = undefined;

  const mayPush = !!crons;
  const form = mayPush && repoId !== undefined ? cronsFormUrl(repoId) : undefined;
  const count = (s: Show) => rows?.filter((r) => isOf(s, r)).length ?? 0;
  const word: Record<Show, string> = {
    all: 'All',
    files: phone ? 'Files' : 'From files',
    here: 'Made here',
    broken: 'Broken',
  };
  const newCron = form && (
    <a className="btn pri" href={form} data-testid="new-cron">
      New cron
    </a>
  );

  // one that is not there, and one the reader may not see, are told alike
  if (headsQ.error instanceof HttpError && headsQ.error.status === 404) return <NotFound />;
  return (
    <div className="crons ph-full" onFocus={(e) => (focused.current = e.target)}>
      <div className="crumbs">
        <Sign icon="cron" small />
        <span className={'tag' + (repoTag(repo) === 'col' ? '' : ' n')}>{repoTag(repo)}</span>
        <Link to="/pipelines" search={{ repo: [repo] }}>
          {phone ? name : repo}
        </Link>
        <span>/</span>
        <span>Settings</span>
      </div>
      <div className="cr-h">
        <div>
          <h1>Crons</h1>
          <p>
            Pipelines that start by the clock.
            {rows?.length !== 0 &&
              ' The broken come first, then those that run, then by the next start. A time is in UTC unless a zone stands by it.'}
            {crons === null && !unknown && ' To run or change them you need push access.'}
          </p>
        </div>
        {!!rows?.length && (newCron || (unknown && <Place kind="pri">New cron</Place>))}
      </div>
      <div className={lost ? 'cr-g' : 'vh'}>
        <p role="status">{said}</p>
        {lost && (
          <button type="button" className="btn sm" onClick={unsay}>
            Close
          </button>
        )}
      </div>
      {headsQ.isError && !headsQ.data ? (
        <Unread title="The crons could not be read." error={headsQ.error} onRetry={() => void headsQ.refetch()} />
      ) : !hasRows || !rows ? (
        <Skeleton />
      ) : !rows.length ? (
        <div className="card cr-n" data-testid="no-crons">
          <p>
            <b>No crons yet.</b> A night run finds what a pull request has no time for.{' '}
            {mayPush ? 'Make one here, or write it' : 'Write one'} into a workflow under{' '}
            <span className="mono">crons</span>: it then shows up here by itself.
          </p>
          {newCron}
        </div>
      ) : (
        <div className="card cr-c">
          <div className="cr-f">
            <Find
              text={text}
              label="Find a cron"
              inputRef={input}
              onText={onText}
              onEscape={(e) => (text ? onText('') : e.blur())}
            />
            <Segments
              label="Which crons"
              value={show}
              options={SHOWS.map((s) => [s, `${word[s]} ${count(s)}`] as const)}
              onChange={(s) => go({ show: s === 'all' ? undefined : s, q: typed })}
            />
          </div>
          {unknown && (
            <div className="cr-u" role={unread.current ? 'alert' : undefined}>
              {unread.current ? (
                <>
                  <span>
                    <b>They cannot be run or changed from here now.</b> {reasonOf(unread.current)}
                  </span>
                  <button
                    type="button"
                    className="btn sm"
                    aria-disabled={cronsQ.isFetching}
                    onClick={() => void cronsQ.refetch({ cancelRefetch: false })}
                  >
                    Try again
                  </button>
                </>
              ) : crons ? (
                'They can be run and changed now.'
              ) : crons === null ? (
                'To run or change them you need push access.'
              ) : (
                'Asking whether they can be run and changed…'
              )}
            </div>
          )}
          <div role="list" aria-label="Crons" ref={list} tabIndex={-1} data-testid="crons">
            {shown.map((r, i) => (
              <CronItem
                key={r.name}
                r={r}
                repo={repo}
                form={form}
                now={now}
                phone={phone}
                known={mayPush}
                waits={unknown}
                layout={held}
                boxed={held.boxed.has(r.name)}
                calm={!held.open.has(r.name)}
                led={r.name === to}
                selected={i === at}
                onChanged={changed}
                onGone={gone}
              />
            ))}
          </div>
          {!shown.length && (
            <div className="cr-n" data-testid="no-match">
              <p>{typed ? `No cron has “${typed}”.` : show === 'broken' ? 'None is broken.' : 'There is none.'}</p>
              <button
                type="button"
                className="btn"
                onClick={() => {
                  setText('');
                  go({});
                }}
              >
                Show all
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

const Skeleton = () => (
  <div className="card sk" aria-hidden="true">
    {[0, 1, 2, 3, 4].map((i) => (
      <div key={i} className="cr-r">
        <i />
        <i style={{ height: 28 }} />
        <i />
        <i />
      </div>
    ))}
  </div>
);
