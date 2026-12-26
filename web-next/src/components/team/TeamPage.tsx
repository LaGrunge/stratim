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

// Team: who has the move and who waits for whom, from the open pull requests
// of everybody and from who took part in them lately. Two views of the same
// people: each with both sides of their waits, and the threads between them.
// The address tells the view; j/k move, Enter opens, v changes the view.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi, useNavigate } from '@tanstack/react-router';
import { pullsLeft, q } from '../../lib/api/client';
import type { PeopleList, PullList } from '../../lib/api/types';
import { count } from '../../lib/format';
import { useClock, useListCursor, useRereadOnReturn, useShortcuts } from '../../lib/hooks';
import { useLayout, useStyled } from '../../lib/layout';
import { pullLink } from '../../lib/links';
import { useLive } from '../../lib/live/useLive';
import { repoName } from '../../lib/model/kind';
import { keepPlaces } from '../../lib/model/places';
import { isWhole, listNames, listTroubles } from '../../lib/model/listTroubles';
import { longWaits, personKey, teamOf, type Person, type Team } from '../../lib/model/team';
import { linesOf, MANY } from '../../lib/model/teamRows';
import { mark, markPainted } from '../../lib/perf';
import { useChosenScope } from '../../lib/prefs';
import { reasonOf } from '../../lib/reason';
import { askedRepos, checkKeptLogin, useKeep } from '../../lib/routeData';
import { loadSnapshot, saveSnapshot } from '../../lib/snapshot';
import { Find } from '../filters/Find';
import { Glyph } from '../glyphs';
import { ListNotes } from '../ListNotes';
import { Segments } from '../Segments';
import { Close, Sheet, SheetHead } from '../Sheet';
import { ScreenTitle } from '../Sign';
import { Unread } from '../Unread';
import { Details, PullsDetails } from './Details';
import { loadView, saveView } from './keptView';
import { Longest } from './Longest';
import { Face, Hole, TeamContext, type Told } from '../Names';
import { BOTS, Dots, Name, NOBODY, useHeld, useLast } from './parts';
import { People } from './People';
import { VIEWS, type View } from './view';
import { Waits } from './Waits';
import narrow from './TeamPhone.css?url';
import './Team.css';

const route = getRouteApi('/team');

/** With more people than this one is looked for by name. */
const FEW = 12;
/** A list longer than this is not kept for the next reload, as on Pull requests. */
const MAX_KEPT = 500;

export function TeamPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const repo = useChosenScope() ?? askedRepos();
  const pullsQ = useQuery({ ...q.pulls({ repo }), refetchInterval: pullsLeft });
  const peopleQ = useQuery(q.people(repo));
  // the user is the first of the list: by the login of the last visit, else known before it is drawn
  const [kept] = useState(() => loadSnapshot<string>('me')?.data ?? '');
  const whoQ = useQuery({ ...q.whoami(), retry: false });
  const whoami = whoQ.data?.user?.login;
  const me = whoami || kept || undefined;
  useEffect(() => {
    // another user than the one whose lists are kept: checkKeptLogin loads the page again
    if (whoami && !checkKeptLogin(kept, whoami)) saveSnapshot('me', whoami);
  }, [whoami, kept]);
  useRereadOnReturn(pullsQ);
  const list = pullsQ.data;
  useKeep(q.pulls({ repo }).queryKey, list && list.items.length <= MAX_KEPT ? list : undefined, pullsQ.dataUpdatedAt);
  useKeep(q.people(repo).queryKey, peopleQ.data, peopleQ.dataUpdatedAt);
  const styled = useStyled(narrow);
  const live = useLive();
  const eventId = list?.event_id;
  useEffect(() => {
    if (eventId !== undefined) live.start(eventId);
  }, [live, eventId]);

  const view = search.view ?? loadView();
  const show = useCallback((v: View) => void navigate({ to: '/team', search: { view: v }, replace: true }), [navigate]);
  useEffect(() => {
    if (!search.view) show(view);
  }, [search.view, view, show]);
  const pick = (v: View) => {
    saveView(v);
    show(v);
  };

  const team = useMemo(() => list && teamOf(list.items, peopleQ.data, me), [list, peopleQ.data, me]);
  const now = useClock(30_000);
  const long = useMemo(() => longWaits(list?.items ?? [], now), [list, now]);
  const ready = !!list && (!!me || !whoQ.isPending) && styled;
  // of repositories that are not read, how many there are is not known
  const told = ready && (isWhole(list) || list.items.length > 0);
  useLayoutEffect(() => {
    if (!ready) return;
    mark('team:commit');
    markPainted('team:content');
  }, [ready]);

  return (
    <div className="team">
      <div className="phd">
        <ScreenTitle icon="team">Team</ScreenTitle>
        <Segments label="View" value={view} options={VIEWS} onChange={pick} />
        {told && (
          <p>
            {peopleQ.data && (
              <>
                <b>{count(team!.people.length + team!.free.length, 'person', 'people')}</b> ·{' '}
              </>
            )}
            {list.items.length ? count(list.items.length, 'open PR') : 'no open PRs'}
            {long.length > 0 && (
              <>
                {' '}
                · <b className="gd">{count(long.length, 'long wait')}</b>
              </>
            )}
          </p>
        )}
        <div className="keys" aria-hidden="true">
          <kbd>v</kbd>
          <span>view</span>
          <kbd>j</kbd>
          <kbd>k</kbd>
          <span>move</span>
          <kbd>↵</kbd>
          <span>open</span>
        </div>
      </div>
      {!ready ? (
        pullsQ.isError && !list ? (
          <Unread
            title="The pull requests could not be read."
            error={pullsQ.error}
            onRetry={() => void pullsQ.refetch()}
          />
        ) : (
          <Skeleton />
        )
      ) : (
        <Body
          // other repositories, other people: nothing of these is kept
          key={repo.join()}
          list={list}
          people={peopleQ.data}
          team={team!}
          me={me}
          now={now}
          long={long}
          view={view}
          onView={pick}
          told={told}
          asked={search.open}
          notes={
            <>
              <ListNotes list={list} auto={!repo.length} />
              <Notes team={team!} list={list} people={peopleQ.data} />
              {pullsQ.isError && (
                <Failed
                  what="The pull requests are as last read."
                  error={pullsQ.error}
                  onRetry={() => void pullsQ.refetch()}
                />
              )}
              {peopleQ.isError && !peopleQ.data && (
                <Failed
                  what="Who else is on the team could not be read."
                  error={peopleQ.error}
                  onRetry={() => void peopleQ.refetch()}
                />
              )}
            </>
          }
        />
      )}
    </div>
  );
}

function Failed({ what, error, onRetry }: { what: string; error: Error; onRetry: () => void }) {
  return (
    <div className="note" role="status">
      <Glyph kind="unknown" size={14} />
      <span>
        <b>{what}</b> {reasonOf(error)}
      </span>
      <button type="button" className="lnk" onClick={onRetry}>
        Try again
      </button>
    </div>
  );
}

/** What is not known of the people and of the reviews: it is told, not shown as nothing. */
function Notes({ team, list, people }: { team: Team; list: PullList; people: PeopleList | undefined }) {
  const { unread, unsupported, total } = team;
  // what else is wrong with a repository is told of its pull requests already
  const known = new Set(Object.values(listTroubles(list)).flat());
  const reading = (people?.errors ?? []).filter((e) => !known.has(e.repo)).map((e) => repoName(e.repo));
  const silent = new Set(list.items.filter((p) => p.reviews === 'unsupported').map((p) => repoName(p.repo)));
  return (
    <>
      {unread > 0 && (
        <div className="note" role="status" data-testid="team-unread">
          <Glyph kind="pend" size={14} />
          <span>
            {unread === total ? (
              <>
                <b>The reviews are being read.</b> Until then it is not known who owes one.
              </>
            ) : (
              <>
                <b>
                  The reviews of {unread} of {total} pull requests are not read yet.
                </b>{' '}
                Who owes one of these is missing here.
              </>
            )}
          </span>
        </div>
      )}
      {unsupported > 0 && (
        <div className="note" role="status" data-testid="team-unsupported">
          <Glyph kind="unknown" size={14} />
          <span>
            <b>CI only{unsupported < total && ` for ${listNames([...silent])}`}:</b> the forge does not tell of reviews,
            so nobody is shown to owe one.
          </span>
        </div>
      )}
      {reading.length > 0 && (
        <div className="note" role="status" data-testid="team-reading">
          <Glyph kind="pend" size={14} />
          <span>
            <b>The last 90 days of {listNames(reading)} are still being read.</b> Who has nothing open may be missing
            until then.
          </span>
        </div>
      )}
    </>
  );
}

const nobodyThere = (p: Person): Person => ({ ...p, pulls: [], moves: [], waits: [] });

function Body({
  list,
  people: known,
  team,
  me,
  now,
  long,
  view,
  onView,
  told,
  notes,
  asked,
}: {
  list: PullList;
  people: PeopleList | undefined;
  team: Team;
  me: string | undefined;
  now: number;
  long: ReturnType<typeof longWaits>;
  view: View;
  onView: (v: View) => void;
  told: boolean;
  notes: React.ReactNode;
  /** what the address asks to have open */
  asked: 'nobody' | undefined;
}) {
  const navigate = useNavigate();
  const layout = useLayout();
  const scroller = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [find, setFind] = useState('');
  const [open, setOpen] = useState<string>();
  const [whole, setWhole] = useState(false);
  /** the side whose button showed the rest: the focus goes on to the first line that did */
  const cut = useRef<Element | null>(null);
  const onWhole = useCallback((button: Element) => {
    cut.current = button.closest('section');
    setWhole(true);
  }, []);
  useLayoutEffect(() => {
    if (whole) cut.current?.querySelectorAll<HTMLElement>('.ln .tt')[MANY]?.focus();
    cut.current = null;
  }, [whole]);
  const [inside, setInside] = useState(false);
  /** a move of the cursor, not a change of the list, brings its row into view */
  const [moved, setMoved] = useState(0);

  // ---- the people in their places
  const held = inside || open !== undefined;
  const keys = useHeld<readonly string[]>(
    useMemo(() => team.people.map((p) => p.key), [team]),
    keepPlaces,
    held,
  );
  const by = useMemo(() => new Map([...team.people, ...team.free].map((p) => [p.key, p])), [team]);
  const last = useLast(keys, by);
  const people = useMemo(() => keys.map((k) => by.get(k) ?? nobodyThere(last.get(k)!)), [keys, by, last]);
  const free = team.free.filter((p) => !keys.includes(p.key));
  const found = useMemo(() => {
    const t = find.trim().toLowerCase();
    return (key: string) => key.includes(t);
  }, [find]);

  // ---- the cursor: over the rows, and the lines of the one that is open
  const pulls = { [BOTS]: team.bots, [NOBODY]: team.nobody } as Record<string, Team['bots']>;
  // the row went with its last pull request: it holds no places
  if (open !== undefined && pulls[open]?.length === 0) setOpen(undefined);
  const rows = [
    ...people.filter((p) => found(p.key)).map((p) => p.key),
    ...[BOTS, NOBODY].filter((k) => pulls[k]!.length),
  ];
  const current = people.find((p) => p.key === open);
  const lines =
    open === undefined
      ? []
      : linesOf(current ?? open, pulls[open]).flatMap((side) => (whole ? side : side.slice(0, MANY)));
  const cursor = rows.flatMap((k) => (k === open ? [k, ...lines.map((l) => l.key)] : [k]));
  const { at, select, shortcuts } = useListCursor(cursor, '', () => setMoved((n) => n + 1));
  const sel = cursor[at];
  /** what opened it, when the focus was there: it goes back to that */
  const opener = useRef<Element | null>(null);
  const toggle = useCallback(
    (key: string) => {
      opener.current = document.activeElement?.closest('[data-person]') ? document.activeElement : null;
      select(key);
      setOpen((o) => (o === key ? undefined : key));
      setWhole(false);
      setMoved((n) => n + 1);
    },
    [select],
  );
  // a link to what nobody will move: it is there open, and in view
  useEffect(() => {
    if (!asked) return;
    select(NOBODY);
    setOpen(NOBODY);
    setMoved(1);
  }, [asked, select]);
  useEffect(() => {
    if (asked && open === NOBODY) document.querySelector('.team .dt')?.scrollIntoView({ block: 'nearest' });
  }, [asked, open]);
  const fold = () => {
    if (open !== undefined) select(open);
    setOpen(undefined);
    // a sheet gives it back by itself
    if (!document.activeElement?.closest('.team :is(.dock, .dt)')) return;
    const from = opener.current?.isConnected ? opener.current : undefined;
    const row = document.querySelector(`.team :is(button[data-person="${open}"], [data-person="${open}"] .xp)`);
    ((from ?? row) as HTMLElement | null)?.focus();
  };
  useEffect(() => {
    if (!moved) return;
    // the card of a chosen line is chosen as well, and comes before it
    const el = ['.ln.sel', ':is(.it.sel > .rw, .nd.sel)'].map((of) => document.querySelector('.team ' + of));
    (el[0] ?? el[1])?.scrollIntoView({ block: 'nearest' });
  }, [moved]);

  // opened by a key from its card, the dock has the focus: it comes last in the page
  const dock = useRef<HTMLElement>(null);
  useEffect(() => {
    if (open !== undefined && opener.current?.matches(':focus-visible')) dock.current?.focus({ preventScroll: true });
  }, [open]);

  // a sheet over the page is of the view it was opened in
  const sheet = view === 'waits' && layout !== 'wide';
  const change = (v: View) => {
    if (layout !== 'wide') setOpen(undefined);
    onView(v);
  };
  useShortcuts({
    ...shortcuts,
    v: () => change(view === 'people' ? 'waits' : 'people'),
    f: () => input.current?.select(),
    Enter: () => {
      const line = lines.find((l) => l.key === sel);
      if (line) void navigate(pullLink(line.p.repo, line.p.number));
      else if (sel) toggle(sel);
    },
    Escape: () => (open === undefined ? select('') : fold()),
  });

  const context = useMemo<Told>(() => ({ me, now, person: (login) => by.get(personKey(login)) }), [by, me, now]);
  const unread = team.unread === team.total;
  const props = {
    people,
    found,
    bots: team.bots,
    nobody: team.nobody,
    open,
    sel,
    onOpen: toggle,
    unread,
    held,
    whole,
    onWhole,
  };
  const title = open === BOTS ? 'Opened by bots' : open === NOBODY ? 'Nobody’s move' : (current?.login ?? '');
  const details = current ? (
    <Details p={current} sel={sel} unread={unread} whole={whole} onWhole={onWhole} />
  ) : (
    open !== undefined && <PullsDetails of={open} pulls={pulls[open] ?? []} sel={sel} whole={whole} onWhole={onWhole} />
  );

  return (
    <TeamContext value={context}>
      <div className="sc ph-full" ref={scroller} data-testid="team-scroll">
        {notes}
        {!told ? (
          listTroubles(list).warming.length > 0 ? (
            <Skeleton />
          ) : (
            <p className="empty">
              <b>Nothing to show yet.</b> Whether pull requests are open is not known until the forge answers.
            </p>
          )
        ) : !list.items.length ? (
          <p className="empty">
            <b>No open pull requests.</b> Nobody waits for anybody in these repositories.
          </p>
        ) : (
          <div
            className="view"
            key={view}
            // a finger is on nothing once it is lifted
            onPointerEnter={(e) => e.pointerType === 'mouse' && setInside(true)}
            onPointerLeave={() => setInside(false)}
          >
            {view === 'people' && <Longest waits={long} held={held} shown={layout === 'wide' ? 3 : 2} />}
            {people.length > FEW && (
              <Find
                text={find}
                label="Find a person"
                inputRef={input}
                onText={setFind}
                onEscape={(el) => {
                  setFind('');
                  el.blur();
                }}
              />
            )}
            {view === 'people' ? <People {...props} /> : <Waits {...props} />}
            {!people.some((p) => found(p.key)) && <p className="empty">Nobody here is called that.</p>}
          </div>
        )}
        {told && free.length > 0 && (
          <div className="free">
            <span className="q">Nothing open</span>
            {free.map((p) => (
              <span key={p.key} className="nmi" title={p.login}>
                <Face login={p.login} size={22} />
                <span>{p.login}</span>
              </span>
            ))}
          </div>
        )}
        {told && known && !known.errors?.length && people.length + free.length === 1 && (
          <p className="empty">
            <b>Only you so far.</b> People appear here once they open a pull request or are asked to review one.
          </p>
        )}
      </div>
      {view === 'waits' &&
        open !== undefined &&
        title &&
        (sheet ? (
          <Sheet aria-label={title} onClose={fold}>
            <SheetHead title={title} onClose={fold} />
            <div className="team of">{details}</div>
          </Sheet>
        ) : (
          <section className="dock" aria-label={title} tabIndex={-1} ref={dock}>
            <div className="cur">
              {current ? (
                <>
                  <Face login={current.login} size={28} />
                  <Name login={current.login} />
                  <Dots pulls={current.pulls} max={14} />
                </>
              ) : (
                <>
                  <Hole />
                  <span className="nm">{title}</span>
                </>
              )}
              <Close onClick={fold} />
            </div>
            <div className="in">{details}</div>
          </section>
        ))}
    </TeamContext>
  );
}

function Skeleton() {
  return (
    <div className="tbl sk" aria-hidden="true" data-testid="team-loading">
      {[62, 48, 70, 55, 40, 66].map((w, i) => (
        <div key={i} className="rw">
          <div className="pn">
            <i className="o" style={{ height: 36, width: 36 }} />
            <i style={{ width: `${w}%` }} />
          </div>
        </div>
      ))}
    </div>
  );
}
