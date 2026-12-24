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

// Actions v0, the home page (mockup F2/actions): the user's open pull
// requests by what CI asks of them, with the main branches and crons and the
// latest pipelines beside them. The rows tell of CI only.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, useNavigate } from '@tanstack/react-router';
import { HttpError, keys, pullsAt, q } from '../../lib/api/client';
import { NotKnown } from '../../lib/api/kept';
import { restartPipeline } from '../../lib/api/restart';
import type { ApprovalList, PullList, PullView } from '../../lib/api/types';
import { askedRepos, checkKeptLogin, useKeep } from '../../lib/routeData';
import { useClock, useListCursor, useMe, useMyAvatar, useShortcuts } from '../../lib/hooks';
import { causeLink } from '../../lib/causeLink';
import { pullLink, runLink } from '../../lib/links';
import { useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { unfoldTo, useUnfolded } from '../../lib/unfold';
import { folded } from '../../lib/model/fold';
import { sameTagged } from '../../lib/model/kind';
import { groupByBucket } from '../../lib/model/pulls';
import { myMoves } from '../../lib/model/moves';
import { saveSnapshot } from '../../lib/snapshot';
import { useChosenScope } from '../../lib/prefs';
import { mark, markPainted } from '../../lib/perf';
import { Glyph } from '../glyphs';
import { ScreenTitle } from '../Sign';
import { Avatar } from '../avatar';
import { PullRow, pullKey, type RowAction } from './PullRow';
import { actionError } from '../../lib/model/actions';
import { nextMove } from '../../lib/model/pulls';
import { apiPath } from '../../lib/base';
import { HELD_UNREAD } from '../../lib/model/words';
import { Unread } from '../Unread';
import { HeldRow, heldKey } from './HeldRow';
import { Side } from './Side';
import narrow from './ActionsPhone.css?url';
import './ActionsPage.css';

const route = getRouteApi('/');

const signedOut = (e: Error) => e instanceof HttpError && e.status === 401;

export function ActionsPage() {
  const myAvatar = useMyAvatar();
  const loaded = route.useLoaderData();
  const whoami = useMe();
  // the login whoami tells wins over the one kept; a new one is kept for the next reload
  const me = whoami ?? loaded.me;
  useEffect(() => {
    if (!whoami) return;
    // painted with another user's kept answers: forget them and load again
    if (checkKeptLogin(loaded.me, whoami)) return;
    saveSnapshot('me', whoami);
  }, [whoami, loaded.me]);
  // the state of the read that useMe makes
  const who = useQuery({ ...q.whoami(), enabled: false });
  const repo = useChosenScope() ?? askedRepos();
  // no login, no pull requests to ask for: an empty author would be every author's
  const pullsQ = useQuery({ ...q.pulls({ repo, author: me }), enabled: me !== '' });
  useKeep(q.pulls({ repo, author: me }).queryKey, pullsQ.data, pullsQ.dataUpdatedAt);
  const heldQ = useQuery(q.approvals(repo));
  useKeep(q.approvals(repo).queryKey, heldQ.data, heldQ.dataUpdatedAt);
  const styled = useStyled(narrow);
  const live = useLive();
  const now = useClock(30_000);
  const navigate = useNavigate();

  const eventId = pullsQ.data?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);

  const [unfolded, unfold] = useUnfolded('actions');
  const waits = heldQ.data;
  const held = useMemo(() => {
    return folded(waits?.items ?? [], unfolded);
  }, [waits, unfolded]);
  // a pull request whose run the user is to approve is there already
  const items = useMemo(() => {
    const ids = new Set(waits?.items.map((p) => p.id));
    return (pullsQ.data?.items ?? []).filter((p) => !(p.bucket === 'approve' && p.head && ids.has(p.head.id)));
  }, [pullsQ.data, waits]);
  const groups = useMemo(() => groupByBucket(items), [items]);
  const flat = useMemo(() => groups.flatMap((g) => g.items), [groups]);
  const names = useMemo(() => sameTagged([...held, ...items].map((p) => p.repo)), [held, items]);
  const flatKeys = useMemo(() => [...held.map(heldKey), ...flat.map(pullKey)], [held, flat]);
  const { at: cursor, shortcuts } = useListCursor(flatKeys, [me, ...repo].join(), (i) =>
    document.querySelector(`[data-pull="${flatKeys[i]}"]`)?.scrollIntoView({ block: 'nearest' }),
  );

  const at = cursor - held.length;

  const hasData = pullsQ.data !== undefined;
  useLayoutEffect(() => {
    if (!hasData) return;
    mark('actions:commit');
    markPainted('actions:content');
  }, [hasData]);

  const open = () => {
    const h = held[cursor];
    if (h) return void navigate(runLink(h.repo, h.number));
    const p = flat[at];
    if (p) void navigate(pullLink(p.repo, p.number));
  };
  const qc = useQueryClient();
  const [acts, setActs] = useState<Record<string, RowAction | undefined>>({});
  const restart = useCallback(
    async (p: PullView) => {
      const k = pullKey(p);
      if (!p.head || acts[k]?.t === 'busy') return;
      setActs((a) => ({ ...a, [k]: { t: 'busy' } }));
      try {
        // as its row offers: the failed workflows of a failed head, all of a
        // stopped one or of one in which no workflow ran
        const m = nextMove(p);
        const s = await restartPipeline(qc, p.head.id, m.t === 'restart' ? m.failedOnly : true);
        qc.setQueryData(keys.pipeline(s.id), s);
        qc.setQueryData(keys.pipelineId(s.repo, s.number), s.id);
        setActs((a) => ({ ...a, [k]: { t: 'done', number: s.number } }));
        void qc.invalidateQueries({ queryKey: keys.allPulls });
      } catch (e) {
        // of one without an answer the row tells by itself
        const told: RowAction | undefined =
          e instanceof NotKnown
            ? undefined
            : { t: 'error', message: actionError('restart', p.repo, e), head: p.head!.id };
        setActs((a) => ({ ...a, [k]: told }));
      }
    },
    [qc, acts],
  );
  const openCause = () => {
    const p = flat[at];
    const head = p?.head;
    if (!p || !head || p.bucket !== 'fix_ci') return;
    void navigate(causeLink(p) ?? runLink(p.repo, head.number));
  };
  useShortcuts({
    ...shortcuts,
    Enter: open,
    c: openCause,
    r: () => {
      const p = flat[at];
      if (p && p.head && ['fix_ci', 'rerun_ci'].includes(p.bucket)) {
        // a restart as its row offers it; none for an error to read first, nor without a run
        const m = nextMove(p);
        if (m.t === 'restart' || m.t === 'cause') void restart(p);
      }
    },
  });

  const moves = myMoves(items) + (waits?.total ?? 0);
  const waiting = items.length - myMoves(items);

  return (
    <div className="act">
      <div className="phd act-hd">
        <ScreenTitle icon="actions">Actions</ScreenTitle>
        {/* no number while a part of it is not known */}
        {hasData && waits && (moves > 0 || !waits.asking.length) && (
          <p aria-live="polite">
            {moves > 0 ? (
              <b>
                {moves} move{moves === 1 ? ' is' : 's are'} yours
              </b>
            ) : (
              <span>Nothing is waiting on you</span>
            )}
            {waiting > 0 && ` · ${waiting} in flight or green`}
          </p>
        )}
        <div className="keys">
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
          <kbd>r</kbd>
          <span>restart from failed</span>
          {me && (
            <span className="who" title="Pull requests of this login">
              <Avatar login={me} me={me} size={22} src={myAvatar} />
              {me}
            </span>
          )}
        </div>
      </div>
      <div className="cols2 act-cols">
        <div className="act-l" data-testid="actions-list">
          {styled && waits && (
            <Held list={waits} shown={held} onUnfold={unfold} names={names} me={me} now={now} cursor={cursor} />
          )}
          {styled && !waits && heldQ.error && !signedOut(heldQ.error) && (
            <Unread title={HELD_UNREAD} error={heldQ.error} onRetry={() => void heldQ.refetch()} />
          )}
          {!styled || (!me && who.isPending) ? (
            <Skeleton />
          ) : !me && who.error && !signedOut(who.error) ? (
            <Unread title="Your login could not be read." error={who.error} onRetry={() => void who.refetch()} />
          ) : !me ? (
            <div className="act-empty" data-testid="actions-no-login">
              <b>Your login is not known.</b> <a href={apiPath('login')}>Sign in again</a> to see your pull requests.
            </div>
          ) : pullsQ.isError && !hasData ? (
            <Unread
              title="Your pull requests could not be read."
              error={pullsQ.error}
              onRetry={() => void pullsQ.refetch()}
            />
          ) : !hasData ? (
            <Skeleton />
          ) : !items.length ? (
            waits ? (
              held.length || waits.asking.length ? null : (
                <div className="act-empty" data-testid="actions-empty">
                  <Glyph kind="ok" size={16} />
                  <span>
                    <b>Nothing is waiting on you.</b> You have no open pull requests
                    {repo.length ? ' in the repositories in scope' : ''}.
                  </span>
                </div>
              )
            ) : heldQ.isError ? null : (
              <Skeleton />
            )
          ) : (
            groups.map((g) => (
              <section key={g.bucket} className={'bk-sec mv-' + g.meta.tone} data-bucket={g.bucket}>
                <div className="bk">
                  <i className="dotk" aria-hidden="true" />
                  <h2>{g.meta.title}</h2>
                  <span className="n">{g.items.length}</span>
                  {g.meta.hint && <span className="hint">{g.meta.hint}</span>}
                </div>
                <div className="list" role="list">
                  {g.items.map((p) => (
                    <PullRow
                      key={pullKey(p)}
                      p={p}
                      names={names}
                      me={me}
                      now={now}
                      selected={flat[at] === p}
                      action={acts[pullKey(p)]}
                      onRestart={restart}
                    />
                  ))}
                </div>
              </section>
            ))
          )}
          <Errors list={pullsQ.data} />
        </div>
        {styled && <Side repo={repo} now={now} />}
      </div>
      {pullsQ.data && <Footer list={pullsQ.data} now={now} at={pullsAt(pullsQ)} />}
    </div>
  );
}

function Held({
  list: { items, total, asking },
  shown,
  onUnfold,
  names,
  me,
  now,
  cursor,
}: {
  list: ApprovalList;
  shown: readonly ApprovalList['items'][number][];
  onUnfold: () => void;
  names: ReadonlyMap<string, string>;
  me: string;
  now: number;
  cursor: number;
}) {
  const rows = useRef<HTMLDivElement>(null);
  return (
    <>
      {items.length > 0 && (
        <section className="bk-sec mv-acc" data-bucket="held">
          <div className="bk">
            <i className="dotk" aria-hidden="true" />
            <h2>To approve</h2>
            <span className="n">{total}</span>
            <span className="hint">waiting for you, longest first</span>
          </div>
          <div className="list" role="list" ref={rows}>
            {shown.map((p, i) => (
              <HeldRow key={p.id} p={p} names={names} me={me} now={now} selected={cursor === i} />
            ))}
          </div>
          {shown.length < items.length ? (
            <button
              className="btn sm act-more"
              onClick={() => unfoldTo(onUnfold, () => rows.current?.children[shown.length])}
            >
              Show {items.length - shown.length} more
            </button>
          ) : total > items.length ? (
            <p className="act-err">{total - items.length} more, shown as these are decided</p>
          ) : null}
        </section>
      )}
      {asking.length > 0 && (
        <p className="act-err" role="status" data-testid="approvals-asking">
          Pipelines wait for approval in {asking.join(', ')}: asking whether you may push there…
        </p>
      )}
    </>
  );
}

function Errors({ list }: { list: PullList | undefined }) {
  const errors = list?.errors ?? [];
  const of = (code: string) => errors.filter((e) => e.code === code).map((e) => e.repo);
  const reading = of('warming');
  const stale = of('stale');
  const inactive = of('inactive');
  // no reviews are shown here
  const down = errors
    .filter((e) => !['warming', 'stale', 'inactive', 'reviews_stale'].includes(e.code))
    .map((e) => e.repo);
  if (errors.length === 0) return null;
  return (
    <>
      {reading.length > 0 && (
        <p className="act-err" role="status" data-testid="pulls-warming">
          Reading the pull requests of {reading.join(', ')}…
        </p>
      )}
      {stale.length > 0 && (
        <p className="act-err" role="status" data-testid="pulls-stale">
          As last read: the forge has not answered for a while for {stale.join(', ')}.
        </p>
      )}
      {inactive.length > 0 && (
        <p className="act-err" role="status">
          Not active, so not read: {inactive.join(', ')}.
        </p>
      )}
      {down.length > 0 && (
        <p className="act-err" role="status">
          Not listed: the forge did not answer for {down.join(', ')}.
        </p>
      )}
    </>
  );
}

function Skeleton() {
  return (
    <div className="list sk" aria-hidden="true">
      {[0, 1, 2, 3].map((i) => (
        <div key={i} className="pr">
          <i className="mv" />
          <i />
        </div>
      ))}
    </div>
  );
}

const FOOT_LABEL: Record<string, string> = {
  fix_ci: 'fix CI',
  rerun_ci: 'rerun CI',
  running: 'running',
  green: 'green',
};

const TONE: Record<string, string> = {
  fix_ci: 'var(--fail)',
  rerun_ci: 'var(--gold)',
  running: 'var(--run)',
  green: 'var(--ok)',
};

/**
 * The open pull requests in scope, everybody's, by the state of their CI: the server's
 * count. Those that wait for an approval are in the total alone: "to approve" on this
 * page is what the user may approve.
 */
function Footer({ list, now, at }: { list: PullList; now: number; at: number }) {
  const c = list.counts;
  const parts = (['fix_ci', 'rerun_ci', 'running', 'green'] as const).filter((b) => c[b] > 0);
  const secs = Math.max(0, Math.round((now - at) / 1000));
  return (
    <div className="act-foot" data-testid="actions-foot">
      <span>
        <b>{c.total}</b> open PR{c.total === 1 ? '' : 's'}
      </span>
      <span className="fb" aria-hidden="true">
        {parts.map((b) => (
          <i key={b} style={{ flex: `${c[b]} 0 0`, background: TONE[b] }} />
        ))}
      </span>
      {parts.map((b) => (
        <span key={b} className={'k ' + b}>
          <i style={{ background: TONE[b] }} />
          <b>{c[b]}</b> {FOOT_LABEL[b]}
        </span>
      ))}
      <span className="r">
        computed on the server · {secs < 60 ? 'updated just now' : `updated ${Math.floor(secs / 60)}m ago`}
      </span>
    </div>
  );
}
