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

// Actions: at the left what is the user's to do, that which holds up others
// first; at the right whom they wait for, and the default branches and crons.
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi, Link, useNavigate } from '@tanstack/react-router';
import { HttpError, pullsAt, pullsLeft, q } from '../../lib/api/client';
import type { ApprovalList, PullList } from '../../lib/api/types';
import { askedRepos, checkKeptLogin, useKeep } from '../../lib/routeData';
import { useClock, useListCursor, useMe, useShortcuts } from '../../lib/hooks';
import { count } from '../../lib/format';
import { shortAgo } from '../../lib/time';
import { causeLink } from '../../lib/causeLink';
import { pullLink, runLink } from '../../lib/links';
import { useLayout, useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { unfoldTo, useUnfolded } from '../../lib/unfold';
import { folded } from '../../lib/model/fold';
import { repoName, sameTagged } from '../../lib/model/kind';
import { againOf, mineOf, type Broken, type Mine } from '../../lib/model/mine';
import { countMoves } from '../../lib/model/moves';
import { ageWords, idOf, peopleOf, personKey, type Move } from '../../lib/model/team';
import { saveSnapshot } from '../../lib/snapshot';
import { useChosenScope } from '../../lib/prefs';
import { mark, markPainted } from '../../lib/perf';
import { loginUrl } from '../../lib/login';
import { HELD_UNREAD } from '../../lib/model/words';
import { Glyph } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { TeamContext, type Told } from '../Names';
import { ScreenTitle } from '../Sign';
import { Unread } from '../Unread';
import { BrokenCard, brokenKey, fixLink, flakeOf } from './BrokenCard';
import { HeldRow, heldKey } from './HeldRow';
import { MoveRow } from './MoveRow';
import { lateLeft } from './late';
import { MainAndCrons } from './Side';
import { useRestarts } from './useRestarts';
import { Theirs, ViewAs } from './ViewAs';
import { WaitsFor } from './WaitsFor';
import narrow from './ActionsPhone.css?url';
import './ActionsPage.css';

const NoQueue = lazyPart('What was found of that name could not be shown.', () => import('./NoQueue'));

const route = getRouteApi('/');

/** Read when there is something to tell. */
const notes = () => import('../ListNotes');
const ListNotes = lazyPart('What is missing here could not be shown.', async () => ({
  default: (await notes()).ListNotes,
}));

const signedOut = (e: Error) => e instanceof HttpError && e.status === 401;

/** What the cursor goes over, in the order of the page. */
type Item =
  | { key: string; b: Broken }
  | { key: string; m: Move }
  | { key: string; held: ApprovalList['items'][number] };

export function ActionsPage() {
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
  const chosen = useChosenScope();
  const repo = chosen ?? askedRepos();
  const navigate = useNavigate();
  const { as: asked } = route.useSearch();
  const as = asked && personKey(asked) !== personKey(me) ? asked : undefined;
  // the user's own queue has no name in its address, nor in the title of the tab
  const own = !!asked && !!me && !as;
  useEffect(() => {
    if (own) void navigate({ to: '/', search: {}, replace: true });
  }, [own, navigate]);
  /** whose queue it is */
  const whose = as ?? me;
  // no login, nobody's pull requests to ask for: an empty person would be everybody
  const pullsQ = useQuery({ ...q.pulls({ repo, person: whose }), enabled: me !== '', refetchInterval: pullsLeft });
  useKeep(q.pulls({ repo, person: whose }).queryKey, pullsQ.data, as ? 0 : pullsQ.dataUpdatedAt);
  const heldQ = useQuery(q.approvals(repo));
  useKeep(q.approvals(repo).queryKey, heldQ.data, heldQ.dataUpdatedAt);
  const headsQ = useQuery(q.heads(repo));
  useKeep(q.heads(repo).queryKey, headsQ.data, headsQ.dataUpdatedAt);
  const styled = useStyled(narrow);
  const layout = useLayout();
  const live = useLive();
  const now = useClock(30_000);

  const list = pullsQ.data;
  const eventId = list?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);

  const [unfolded, unfold] = useUnfolded('actions');
  // the runs that the user may approve: which another may is not known
  const waits = as ? NO_RUNS : heldQ.data;
  const held = useMemo(() => folded(waits?.items ?? [], unfolded), [waits, unfolded]);
  const mine = useMemo(
    () => (list ? mineOf(list.items, headsQ.data, waits?.items ?? [], whose) : undefined),
    [list, headsQ.data, waits, whose],
  );
  const names = useMemo(
    () => sameTagged([...held, ...(list?.items ?? []), ...(mine?.broken ?? [])].map((p) => p.repo)),
    [held, list, mine],
  );
  const [pointed, setPointed] = useState(false);
  const onRow = useRef(false);
  const cards = useCards(mine?.broken, pointed || onRow.current, whose);
  const items = useMemo<Item[]>(
    () => [
      ...cards.top.map((b) => ({ key: brokenKey(b), b })),
      ...[...(mine?.own ?? []), ...(mine?.reviews ?? [])].map((m) => ({ key: idOf(m.p), m })),
      ...held.map((p) => ({ key: heldKey(p), held: p })),
      ...cards.end.map((b) => ({ key: brokenKey(b), b })),
    ],
    [mine, held, cards],
  );
  const { at, shortcuts } = useListCursor(
    useMemo(() => items.map((x) => x.key), [items]),
    [whose, ...repo].join(),
    (i) => document.querySelector(`[data-pull="${items[i]?.key}"]`)?.scrollIntoView({ block: 'nearest' }),
  );
  const chosenItem = items[at];
  const sel = chosenItem?.key;
  onRow.current = sel !== undefined;

  // what did not come yet may still be the user's to do: it is asked for again
  const known = (x: Pick<typeof pullsQ, 'isError' | 'failureCount'> & { data?: unknown }) =>
    !!x.data || x.isError || x.failureCount > 0;
  const late = useLate(pullsQ.dataUpdatedAt);
  // the rows do not wait long for the runs to approve and the branches; that there is nothing does
  const read =
    known(pullsQ) &&
    (!!mine || pullsQ.isError) &&
    (((!!as || known(heldQ)) && known(headsQ)) || (late && items.length > 0));
  // of whom there is nothing at all it is asked whether there is anybody of that name,
  // in all that the list of people is made of
  const idle = !!as && !!list && !items.length;
  const bot = idle && list.items.some((p) => p.author_bot && personKey(p.author ?? '') === personKey(as));
  const absent = idle && !list.items.length;
  const peopleQ = useQuery({ ...q.people(repo), enabled: absent });
  const allQ = useQuery({ ...q.pulls({ repo }), enabled: absent });
  const settled = read && !(absent && !(known(peopleQ) && known(allQ)));
  const somebody = useMemo(
    () => !absent || peopleOf(allQ.data?.items ?? [], peopleQ.data).some((p) => p.key === personKey(as)),
    [absent, allQ.data, peopleQ.data, as],
  );
  const sure = [list, peopleQ.data, allQ.data].every((x) => x && !x.errors?.length);
  const none = bot ? 'bot' : somebody ? undefined : sure ? 'nobody' : 'unsure';
  const login = (as && mine?.me.login) || whose;
  const drawn = settled && !!mine && styled;
  useLayoutEffect(() => {
    if (!drawn) return;
    mark('actions:commit');
    markPainted('actions:content');
  }, [drawn]);

  const [acts, restart] = useRestarts();
  const open = () => {
    if (!chosenItem) return;
    if ('held' in chosenItem) void navigate(runLink(chosenItem.held.repo, chosenItem.held.number));
    else if ('m' in chosenItem) void navigate(pullLink(chosenItem.m.p.repo, chosenItem.m.p.number));
    else void navigate({ to: '/main' });
  };
  const openCause = () => {
    if (!chosenItem || 'held' in chosenItem) return;
    if ('b' in chosenItem) return void navigate(fixLink(chosenItem.b) ?? { to: '/main' });
    const { p } = chosenItem.m;
    if (p.head && p.bucket === 'fix_ci') void navigate(causeLink(p) ?? runLink(p.repo, p.head.number));
  };
  // of another nothing is done here
  const again =
    !chosenItem || as
      ? undefined
      : 'm' in chosenItem
        ? againOf(chosenItem.m)
        : 'b' in chosenItem
          ? flakeOf(chosenItem.b, now)
          : undefined;
  useShortcuts({
    ...shortcuts,
    Enter: open,
    c: openCause,
    // a restart as its row offers it
    r: () => {
      if (again) restart(again);
    },
  });

  const tellsOf = useMemo<Told>(() => ({ me, now, person: (login) => mine?.person(login) }), [me, now, mine]);
  const moves = as ? (headsQ.data && !none ? items.length : undefined) : countMoves(list, headsQ.data, waits);
  // of what is not read, or not all of it, there is no telling that it is nothing
  const whole = !!waits && !!headsQ.data && !waits.asking.length && !list?.reviews_unread && !list?.errors?.length;
  const nothing = !items.length && !!mine && whole && !none;
  const old = oldOf(as ? [pullsQ, headsQ] : [pullsQ, heldQ, headsQ], now);
  const where =
    repo.length === 1
      ? `in ${repoName(repo[0]!)}`
      : repo.length
        ? `in the ${repo.length} chosen repositories`
        : 'in your repositories';
  const group = { names, now, sel, theirs: !!as };
  const banner = as && settled && mine && !none && <Theirs login={login} where={where} />;
  const card = (b: Broken) => (
    <BrokenCard
      key={brokenKey(b)}
      b={b}
      names={names}
      theirs={!!as}
      now={now}
      selected={sel === brokenKey(b)}
      action={acts[brokenKey(b)]}
      onRestart={restart}
    />
  );

  return (
    <TeamContext value={tellsOf}>
      <div className="act">
        <div className="phd act-hd">
          <ScreenTitle icon="actions">Actions</ScreenTitle>
          {/* no number while a part of it is not known */}
          {moves !== undefined && mine && (moves > 0 || mine.waiting > 0 || nothing) && (
            <p aria-live="polite">
              {moves > 0 && (
                <b>
                  {moves} {moves === 1 ? 'move is' : 'moves are'} {as ? 'theirs' : 'yours'}
                </b>
              )}
              {moves > 0 && mine.waiting > 0 && ' · '}
              {mine.waiting > 0
                ? `${mine.waiting} ${moves > 0 ? '' : as ? 'of theirs ' : 'of yours '}${mine.waiting === 1 ? 'waits' : 'wait'} for others`
                : !moves && `Nothing is waiting on ${as ? login : 'you'}`}
            </p>
          )}
          {old && (
            <p className="old" role="status" data-testid="actions-old">
              As of {ageWords(old, now)} ago: it cannot be read now.
            </p>
          )}
          {!as && (
            <div className="keys">
              {again && (
                <span className="kr">
                  <kbd>r</kbd>
                  <span>{again.failedOnly ? 'restart from failed' : 'restart'}</span>
                </span>
              )}
              <kbd>j</kbd>
              <kbd>k</kbd>
              <span>move</span>
              <kbd>↵</kbd>
              <span>open</span>
            </div>
          )}
          {me && <ViewAs me={me} as={as && login} />}
        </div>
        {layout !== 'wide' && banner}
        <div className="cols2 act-cols">
          <div
            className="act-l"
            data-testid="actions-list"
            onPointerEnter={() => setPointed(true)}
            onPointerLeave={() => setPointed(false)}
          >
            {!styled || (!me && who.isPending) ? (
              <Skeleton />
            ) : !me && who.error && !signedOut(who.error) ? (
              <Unread title="Your login could not be read." error={who.error} onRetry={() => void who.refetch()} />
            ) : !me ? (
              <div className="act-empty" data-testid="actions-no-login">
                <span>
                  <b>Your login is not known.</b> <a href={loginUrl()}>Sign in again</a> to see what waits for you.
                </span>
              </div>
            ) : !settled ? (
              <Skeleton />
            ) : (
              <>
                {layout === 'wide' && banner}
                {cards.top.map(card)}
                {!mine && (
                  <Unread
                    title={as ? `The queue of ${login} could not be read.` : 'Your queue could not be read.'}
                    error={pullsQ.error}
                    button="Retry"
                    onRetry={() => void pullsQ.refetch()}
                  />
                )}
                {mine && mine.own.length > 0 && (
                  <Group
                    is="mine"
                    title={as ? 'Their move' : 'Your move'}
                    n={mine.own.length}
                    hint={`in ${as ? 'their' : 'your'} own pull requests`}
                  >
                    {mine.own.map((m) => (
                      <MoveRow
                        key={idOf(m.p)}
                        m={m}
                        who={mine.me}
                        {...rowOf(idOf(m.p), group)}
                        action={acts[idOf(m.p)]}
                        onRestart={restart}
                      />
                    ))}
                  </Group>
                )}
                {((mine?.reviews.length ?? 0) > 0 || held.length > 0) && (
                  <Others
                    title={`Others wait for ${as ? 'them' : 'you'}`}
                    mine={mine}
                    held={waits}
                    shown={held}
                    onUnfold={unfold}
                  >
                    {mine?.reviews.map((m) => (
                      <MoveRow
                        key={idOf(m.p)}
                        m={m}
                        who={mine.me}
                        {...rowOf(idOf(m.p), group)}
                        action={undefined}
                        onRestart={restart}
                      />
                    ))}
                    {held.map((p) => (
                      <HeldRow key={p.id} p={p} me={me} names={names} now={now} selected={sel === heldKey(p)} />
                    ))}
                  </Others>
                )}
                {cards.end.map(card)}
                {!waits && heldQ.error && !signedOut(heldQ.error) && (
                  <Unread title={HELD_UNREAD} error={heldQ.error} onRetry={() => void heldQ.refetch()} />
                )}
                {!headsQ.data && headsQ.error && !signedOut(headsQ.error) && (
                  <Unread
                    title="The default branches could not be read."
                    error={headsQ.error}
                    onRetry={() => void headsQ.refetch()}
                  />
                )}
                {none ? (
                  <NoQueue
                    is={none}
                    login={login}
                    where={where}
                    failed={(!peopleQ.data && known(peopleQ)) || (!allQ.data && known(allQ))}
                    onRetry={() => void Promise.all([peopleQ.refetch(), allQ.refetch()])}
                  />
                ) : (
                  nothing && (
                    <Nothing
                      of={as && login}
                      waiting={mine.waiting}
                      own={mine.me.pulls.length}
                      total={list!.counts.total}
                      where={as || repo.length ? where : ''}
                    />
                  )
                )}
                <Notes list={list} asking={waits?.asking ?? []} />
              </>
            )}
          </div>
          {styled && me && !none && (
            <aside className="act-r">
              {mine ? <WaitsFor waits={mine.waits} of={as} /> : pullsQ.isError ? null : <SideSkeleton />}
              <MainAndCrons list={headsQ.data} now={now} />
            </aside>
          )}
          {layout === 'phone' && <Nobodys n={list?.nobody} />}
        </div>
        {list && layout !== 'phone' && <Footer list={list} now={now} at={pullsAt(pullsQ)} />}
      </div>
    </TeamContext>
  );
}

type Read = { data?: unknown; dataUpdatedAt: number; failureCount: number; isError: boolean; fetchStatus: string };
/** So long what cannot be read again is not old yet. */
const OLD_MS = 120_000;

/** As of when the page is, where a part of it is old and cannot be read again. */
function oldOf(all: readonly Read[], now: number): string | undefined {
  const at = Math.min(
    ...all
      .filter((x) => x.data && (x.isError || x.failureCount > 0 || x.fetchStatus === 'paused'))
      .map((x) => x.dataUpdatedAt),
  );
  return now - at > OLD_MS ? new Date(at).toISOString() : undefined;
}

/** Whether the rows have waited for the rest long enough: at once for those kept from the last visit. */
function useLate(answered: number): boolean {
  const [late, setLate] = useState(() => lateLeft(answered) <= 0);
  useEffect(() => {
    if (late || !answered) return;
    const t = setTimeout(() => setLate(true), lateLeft(answered));
    return () => clearTimeout(t);
  }, [late, answered]);
  return late;
}

/**
 * The cards of what the user broke: over the rows, but one that comes while a row is pointed at or chosen
 * (held) stands after them till it is let go, as it would move that row away.
 */
function useCards(
  broken: readonly Broken[] | undefined,
  held: boolean,
  whose: string,
): { top: Broken[]; end: Broken[] } {
  const over = useRef<string>(undefined);
  const of = useRef(whose);
  if (over.current === undefined || !held || of.current !== whose) over.current = broken?.map(brokenKey).join('\n');
  of.current = whose;
  const keys = over.current;
  return useMemo(() => {
    const top = new Set(keys?.split('\n'));
    const is = (b: Broken) => top.has(brokenKey(b));
    return { top: broken?.filter(is) ?? [], end: broken?.filter((b) => !is(b)) ?? [] };
  }, [broken, keys]);
}

const rowOf = (
  key: string,
  {
    names,
    now,
    sel,
    theirs,
  }: { names: ReadonlyMap<string, string>; now: number; sel: string | undefined; theirs: boolean },
) => ({ names, now, theirs, selected: sel === key });

const NO_RUNS: Pick<ApprovalList, 'items' | 'total' | 'asking'> = { items: [], total: 0, asking: [] };

function Group({
  is,
  title,
  n,
  hint,
  children,
  after,
}: {
  is: string;
  title: string;
  n: number;
  hint: string;
  children: ReactNode;
  after?: ReactNode;
}) {
  const id = 'group-' + is;
  return (
    <section className="bk-sec mv-warn" data-group={is} aria-labelledby={id}>
      <div className="bk">
        <h2 id={id}>{title}</h2>
        <span className="n">{n}</span>
        <span className="hint">{hint}</span>
      </div>
      <div className="list" role="list" aria-labelledby={id}>
        {children}
      </div>
      {after}
    </section>
  );
}

/** The reviews and the runs that wait for the user: of many runs the first ones, the others once asked for. */
function Others({
  title,
  mine,
  held,
  shown,
  onUnfold,
  children,
}: {
  title: string;
  mine: Mine | undefined;
  held: Pick<ApprovalList, 'items' | 'total'> | undefined;
  shown: readonly unknown[];
  onUnfold: () => void;
  children: ReactNode;
}) {
  const end = useRef<HTMLDivElement>(null);
  const { items = [], total = 0 } = held ?? {};
  const more = items.length - shown.length;
  return (
    <Group
      is="others"
      title={title}
      n={(mine?.reviews.length ?? 0) + total}
      hint="the longest first"
      after={
        <div ref={end}>
          {more > 0 ? (
            <button
              className="btn sm act-more"
              onClick={() =>
                unfoldTo(onUnfold, () => {
                  const rows = end.current?.previousElementSibling?.children;
                  return rows?.[rows.length - more];
                })
              }
            >
              Show {more} more
            </button>
          ) : (
            total > items.length && <p className="act-err">{total - items.length} more, shown as these are decided</p>
          )}
        </div>
      }
    >
      {children}
    </Group>
  );
}

function Nothing({
  of,
  waiting,
  own,
  total,
  where,
}: {
  of: string | undefined;
  waiting: number;
  own: number;
  total: number;
  /** in which repositories; '' for all of the user's own */
  where: string;
}) {
  return (
    <div className="act-empty" data-testid="actions-empty">
      <Glyph kind="ok" size={20} />
      <span>
        <b>
          Nothing is waiting on {of ?? 'you'}
          {of && ' ' + where}.
        </b>{' '}
        {waiting > 0
          ? `${count(waiting, 'pull request')} of ${of ? 'theirs' : 'yours'} ${waiting > 1 ? 'wait' : 'waits'} for others.`
          : own
            ? ''
            : `${of ? 'They' : 'You'} have no open pull requests${of || !where ? '' : ' ' + where}.`}{' '}
        <Link to="/team" className="lnk">
          Longest waits in Team
        </Link>
      </span>
      {total > 0 && (
        <Link to="/pulls" className="btn sm">
          {total === 1 ? 'The one pull request' : `All ${total} pull requests`}
        </Link>
      )}
    </div>
  );
}

/** What may be missing here, and why. */
function Notes({ list, asking }: { list: PullList | undefined; asking: readonly string[] }) {
  const { reviews_unread: unread = 0, reviews_unsupported: silent = 0, counts } = list ?? {};
  return (
    <>
      {asking.length > 0 && (
        <p className="act-err" role="status" data-testid="approvals-asking">
          Pipelines wait for approval in {asking.join(', ')}: asking whether you may push there…
        </p>
      )}
      {unread > 0 && (
        <p className="act-err" role="status" data-testid="reviews-unread">
          Reviews of {count(unread, 'more pull request')} are still being read.
        </p>
      )}
      {silent > 0 && (
        <p className="act-err" role="status" data-testid="reviews-unsupported">
          {silent === counts?.total
            ? 'This forge tells no reviews: only CI moves are shown.'
            : `The forge of ${count(silent, 'pull request')} tells no reviews: only their CI moves are shown.`}
        </p>
      )}
      <div className="act-notes">{list?.errors?.length ? <ListNotes list={list} auto={false} /> : null}</div>
    </>
  );
}

const Bones = ({ rows }: { rows: number }) => (
  <>
    <div className="bk">
      <i />
    </div>
    <div className="list">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="pr">
          <i className="mv" />
          <i />
        </div>
      ))}
    </div>
  </>
);

/** The two groups to come. */
const Skeleton = () => (
  <div className="sk" aria-hidden="true">
    <Bones rows={3} />
    <Bones rows={2} />
  </div>
);

const SideSkeleton = () => (
  <div className="sk side" aria-hidden="true">
    <div className="bk">
      <i />
    </div>
    <div className="list" />
  </div>
);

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
/** What nobody will move is told here to everybody: Team has the list. */
const Nobodys = ({ n = 0 }: { n: number | undefined }) =>
  n > 0 && (
    <Link to="/team" search={{ view: 'people', open: 'nobody' }} className="nb" data-testid="of-nobody">
      {n} {n === 1 ? 'is' : 'are'} nobody’s move
    </Link>
  );

function Footer({ list, now, at }: { list: PullList; now: number; at: number }) {
  const c = list.counts;
  const parts = (['fix_ci', 'rerun_ci', 'running', 'green'] as const).filter((b) => c[b] > 0);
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
      <Nobodys n={list.nobody} />
      <span className="r">computed on the server · updated {shortAgo(new Date(at).toISOString(), now)}</span>
    </div>
  );
}
