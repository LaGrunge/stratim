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

// The list of places that have settings: one's own, the server's, the
// organizations with their repositories. The one that is open has its sections
// under it; the others tell what is broken there.
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useRouterState } from '@tanstack/react-router';
import { MOST_REPOS, q } from '../../lib/api/client';
import { agentsQ } from '../../lib/api/held';
import { queueQ } from '../../lib/api/queueRead';
import { settingsQ } from '../../lib/api/settings';
import { tokensQ } from '../../lib/api/tokenList';
import type { OrgList } from '../../lib/api/types';
import { forgeName } from '../../lib/forge';
import { useAfterPaint } from '../../lib/hooks';
import { agentsMark } from '../../lib/model/agentsMark';
import { repoName } from '../../lib/model/kind';
import { queueMark } from '../../lib/model/queueMark';
import { cronsNote, SECTIONS } from '../../lib/model/settings';
import {
  firstSection,
  groupsOf,
  openPlace,
  samePlace,
  type Group,
  type OpenPlace,
  type SettingsPlace,
} from '../../lib/model/settingsPlaces';
import { tokensMark } from '../../lib/model/tokensMark';
import { reasonOf } from '../../lib/reason';
import { useKeep } from '../../lib/routeData';
import { sayAt, useSaid } from '../../lib/said';
import { keepPlace, placeLink } from '../../lib/settingsPlace';
import { loadSnapshot, saveSnapshot, snapName } from '../../lib/snapshot';
import { Avatar } from '../avatar';
import { Glyph, Icon } from '../glyphs';
import { OrgForge, useLevel } from '../settings/level';
import { ReadAgain } from '../settings/ReadAgain';
import { useSections } from '../settings/useSections';
import { Sign } from '../Sign';

const YOU: SettingsPlace = { level: 'you', name: '' };
const SERVER: SettingsPlace = { level: 'server', name: '' };
/** Rows in the place of the list till it is read, as long as a name: an organization and its repositories, twice. */
const BARS = [150, 190, 110, 90, 130, 80];
/** What tells of the closed places is read again as another one is opened, not sooner than this. */
const OLD_MS = 60_000;
/** The snapshot of whether the user administers the server. */
const ADMIN = 'admin';

const holds = (g: Group, at?: SettingsPlace) =>
  at?.level === 'org' ? g.name === at.name : at?.level === 'repo' && g.repos.length > 0;

export function Places() {
  const open = useRouterState({
    select: (s) => openPlace(s.matches.at(-1) as unknown as Parameters<typeof openPlace>[0]),
    structuralSharing: true,
  });
  return (
    <OrgForge value={open?.forge}>
      <List open={open} />
    </OrgForge>
  );
}

function List({ open }: { open?: OpenPlace }) {
  // its loader has begun to read it, and gives what was kept of it
  // tried once more, not for long: the open repository is looked up in it
  const reposQ = useQuery({ ...q.allRepos(), retry: 1 });
  useKeep(q.allRepos().queryKey, reposQ.data, reposQ.dataUpdatedAt);
  const ofOrgs = settingsQ.orgs();
  const last = () => loadSnapshot<OrgList>(snapName(ofOrgs.queryKey));
  const orgsQ = useQuery({ ...ofOrgs, initialData: () => last()?.data, initialDataUpdatedAt: () => last()?.at });
  useKeep(ofOrgs.queryKey, orgsQ.data, orgsQ.dataUpdatedAt);
  const whoQ = useQuery({ ...q.whoami(), retry: false });
  const user = whoQ.data?.user;
  const [wasAdmin] = useState(() => loadSnapshot<boolean>(ADMIN)?.data);
  const admin = whoQ.data ? !!user?.admin : wasAdmin;
  useEffect(() => {
    if (whoQ.data) saveSnapshot(ADMIN, !!whoQ.data.user?.admin);
  }, [whoQ.data]);

  const sets = open?.level === 'repo' || open?.level === 'org';
  const of = useLevel(open?.level === 'org' ? 'org' : 'repo', open?.name ?? '', sets);
  const opened = open && !of.gone && (open.level !== 'server' || user?.admin) ? open : undefined;
  const isShown = !!opened && (!sets || !!of.settings);
  useEffect(() => {
    if (isShown) keepPlace(open!);
  }, [isShown, open]);

  // last of all: the page is there by then
  const later = { enabled: useAfterPaint() && (isShown || !!of.error), staleTime: OLD_MS };
  const states = useQuery({ ...q.repoStates([]), ...later }).data?.items;
  const tokens = tokensMark(useQuery({ ...tokensQ(), ...later }).data, Date.now());
  const ofServer = { ...later, enabled: later.enabled && !!admin };
  const queue = queueMark(useQuery({ ...queueQ(), ...ofServer }).data);
  const agents = agentsMark(useQuery({ ...agentsQ({ level: 'server', id: 0 }), ...ofServer }).data?.items);

  const repos = reposQ.data?.items;
  const orgs = orgsQ.data?.items;
  const unread = !repos && !!reposQ.error && !reposQ.isFetching;
  // it comes whole: with the row of the server, or without it
  const whole = !!repos && (admin !== undefined || !!whoQ.error);
  // one that is not in the list is, once it is known to be there. It stays while it is read again: its sections
  // read it too, and would come and go with each failure
  const [found, setFound] = useState<OpenPlace>();
  if (open && (of.id !== undefined || of.error) && !samePlace(found, open)) setFound(open);
  const known = samePlace(found, open) ? opened : undefined;
  const groups = useMemo(() => groupsOf(repos ?? [], orgs, known), [repos, orgs, known]);
  const forge = forgeName(repos?.find((r) => r.forge_url)?.forge_url);

  const nav = useRef<HTMLElement>(null);
  const said = useSaid('/settings');
  /** the place whose link was pressed: it is in view */
  const pressed = useRef<SettingsPlace>(undefined);
  useEffect(() => {
    if (samePlace(pressed.current, open)) return;
    pressed.current = undefined;
    for (const of of ['.on', '.open']) nav.current?.querySelector(of)?.scrollIntoView({ block: 'nearest' });
  }, [whole, open?.level, open?.name, open?.forge, !!known]);

  /** Whoever may set there sees more of the sections: they have their place before they are read. */
  const mayAll = (owner: string) => !!admin || !!orgs?.find((o) => o.name === owner)?.rights?.admin;
  const place = (at: SettingsPlace, name: ReactNode, row: Omit<RowProps, 'at' | 'name'> = {}, waits = true) => {
    const is = samePlace(at, opened);
    return (
      <>
        <Row {...row} at={at} name={name} open={is} onPress={() => (pressed.current = at)} />
        {is && <Sections at={at} section={open!.section} waits={waits && !of.error} />}
      </>
    );
  };
  const tile = (icon: 'grid' | 'team') => (
    <span className="tile">
      <Icon name={icon} size={14} />
    </span>
  );
  const bad = [queue, agents].find((m) => m?.bad);
  return (
    <nav className="plc" aria-label="Places of settings" ref={nav}>
      <p className="ttl">
        <Sign icon="gear" />
        Settings
      </p>
      <p role="status" className={said ? 'say' : 'vh'}>
        {said}
      </p>
      <ul>
        <li>
          {place(YOU, 'Your settings', {
            sign: <Avatar login={user?.login ?? '?'} me={user?.login ?? '?'} src={user?.avatar_url} size={24} />,
            mark: tokens?.bad && tokens.text,
          })}
        </li>
        {admin && <li>{place(SERVER, 'Server', { sign: tile('grid'), mark: bad?.text })}</li>}
      </ul>
      <p className="lab" id="places-r">
        Repositories
      </p>
      {whole || unread ? (
        <ul aria-labelledby="places-r">
          {(unread ? groups.filter((g) => holds(g, opened)) : groups).map(
            ({ name: owner, forge: other, mine, repos }) => (
              <li key={owner + (other ?? '')}>
                {mine ? (
                  place(
                    { level: 'org', name: owner, forge: other },
                    owner,
                    { sign: tile('team'), org: true },
                    mayAll(owner),
                  )
                ) : (
                  <p className="nl">{owner}</p>
                )}
                {!!repos.length && (
                  <ul>
                    {repos.map((r) => {
                      const full = r.full_name;
                      const note = cronsNote(states?.find((s) => s.repo === full));
                      return (
                        <li key={full}>
                          {place(
                            { level: 'repo', name: full },
                            repoName(full),
                            { section: firstSection(r), mark: r.active === false && 'turned off', broken: note },
                            mayAll(owner),
                          )}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </li>
            ),
          )}
        </ul>
      ) : (
        <div className="bars" aria-busy="true">
          {BARS.map((width, i) => (
            <p key={i} className={i % 3 ? undefined : 'nl'}>
              <i style={{ width }} />
            </p>
          ))}
        </div>
      )}
      {unread && (
        <div className="err" role="alert">
          <b>The repositories could not be read.</b> {reasonOf(reposQ.error)}
          <button type="button" className="btn sm" onClick={() => void reposQ.refetch()}>
            Try again
          </button>
        </div>
      )}
      {whole && !orgs && !!orgsQ.error && !orgsQ.isFetching && (
        <p className="note">
          The organizations could not be read.{' '}
          <button type="button" className="lnk" onClick={() => void orgsQ.refetch()}>
            Try again
          </button>
        </p>
      )}
      {whole && !repos.length && (
        <p className="note">
          None yet. Turn on one that you have on {forge ?? 'the forge'}, or ask an admin of a repository there to let
          you in.
        </p>
      )}
      {repos?.length === MOST_REPOS && (
        <p className="note">These are the newest {MOST_REPOS}: another opens by its address.</p>
      )}
      {whole && (
        <div className="acts">
          <Link className="row" to="/settings/turn-on">
            {repos.length ? 'Turn on another repository…' : 'Turn on a repository…'}
          </Link>
          <ReadAgain forge={forge} />
        </div>
      )}
    </nav>
  );
}

interface RowProps {
  at: SettingsPlace;
  name: ReactNode;
  /** its sections are under it */
  open?: boolean;
  /** an organization: its repositories are under it */
  org?: boolean;
  sign?: ReactNode;
  /** where its link leads, when it is not to the first one */
  section?: string;
  /** what it tells while it is closed */
  mark?: string | false;
  /** what is broken there: a sign, with this for who asks */
  broken?: string;
  onPress?: () => void;
}

function Row({ at, name, open, org, sign, section, mark, broken, onPress }: RowProps) {
  const tells = open ? undefined : mark;
  const warns = !open && broken;
  return (
    <Link
      {...placeLink(at, section)}
      // the section that is open is the current page, not its place too
      activeOptions={{ exact: true }}
      className={'row' + (org ? ' org' : '') + (open ? ' open' : '')}
      aria-expanded={open || undefined}
      title={warns || undefined}
      onClick={() => {
        onPress?.();
        // what was told is read by now
        sayAt('/settings', '');
      }}
    >
      {sign ?? (warns && <Glyph kind="fail" size={12} />)}
      <b>{name}</b>
      {warns && <span className="vh">{warns}</span>}
      {tells && <i className={at.level === 'repo' ? undefined : 'bad'}>{tells}</i>}
    </Link>
  );
}

/** Of the open place. waits: one that is not known yet has its row, so that nothing moves under the pointer. */
function Sections({ at, section, waits }: { at: SettingsPlace; section?: string; waits: boolean }) {
  const on = section ?? SECTIONS[at.level][0]!.key;
  return (
    <ul className="secs" aria-label="Sections">
      {useSections(at.level, at.name).map(({ key, title, mark: m, has }) =>
        has ? (
          <li key={key}>
            <Link
              {...placeLink(at, key)}
              className={key === on ? 'on' : undefined}
              aria-current={key === on ? 'page' : undefined}
            >
              {title}
              {m && <span className={'own' + (m.bad ? ' bad' : m.plain ? ' n' : '')}>{m.text}</span>}
            </Link>
          </li>
        ) : (
          has === undefined && waits && <li key={key} className="gap" aria-hidden="true" />
        ),
      )}
    </ul>
  );
}
