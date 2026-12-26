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

// The frame of all settings, one for a repository, an organization, the user
// and the server: whose they are, what is set in words, the section that is
// open. The sections are in the list of places beside it (components/places);
// in a window without that they stand over the section, and on a phone they are
// a page of their own.
import { useContext, useEffect, type ReactNode } from 'react';
import { Link, useNavigate } from '@tanstack/react-router';
import { apiPath } from '../../lib/base';
import { useLayout, useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { CRONS, summaryOf, TITLES, type Level, type Summary } from '../../lib/model/settings';
import type { SettingsPlace } from '../../lib/model/settingsPlaces';
import { repoName } from '../../lib/model/kind';
import { useBeside, useRoomy } from '../../lib/room';
import { settingsLink } from '../../lib/settingsLinks';
import { forgetPlace, wasLed } from '../../lib/settingsPlace';
import { clearSnapshots } from '../../lib/snapshot';
import { Icon } from '../glyphs';
import { NotFound } from '../notfound/NotFound';
import { RepoTag } from '../RepoTag';
import { Sign } from '../Sign';
import { Unread, Unstyled } from '../Unread';
import { OrgForge, UNREAD, useLevel, useRegistries, useSecrets, type LevelRead } from './level';
import { ownClass, useSections } from './useSections';
import narrow from './SettingsPhone.css?url';
import './Settings.css';

/** The title of a section, what it is about, and the button for a new one of it. */
export function SectionHead({
  title,
  action,
  sub,
  children,
}: {
  title: string;
  action?: ReactNode;
  /** another one is above it */
  sub?: boolean;
  children: ReactNode;
}) {
  // on a phone it is the title of the page
  const Title = useLayout() === 'phone' && !sub ? 'h1' : 'h2';
  return (
    <div className="hh">
      <div>
        <Title>{title}</Title>
        <p>{children}</p>
      </div>
      {action}
    </div>
  );
}

const WHAT: Record<Level, string> = { repo: 'repository', org: 'organization', you: 'place', server: 'place' };

/** In place of settings that are not there. Where only "Settings" led to them, another place is opened. */
export function Gone(at: SettingsPlace) {
  const navigate = useNavigate();
  const led = wasLed(at);
  const beside = useBeside();
  useEffect(() => {
    forgetPlace(at);
    if (led) void navigate({ to: '/settings', replace: true });
  }, []);
  if (led) return <p aria-busy="true" />;
  return (
    <NotFound>
      There is no such {WHAT[at.level]}, or you may not see it.{beside && ' Pick another place in the list.'}
    </NotFound>
  );
}

/** What of a repository its settings begin with. */
export function RepoFrame({ repo, section, children }: { repo: string; section?: string; children: ReactNode }) {
  const of = useLevel('repo', repo);
  if (of.gone) return <Gone level="repo" name={repo} />;
  return (
    <Frame level="repo" of={of} name={repo} section={section}>
      {children}
    </Frame>
  );
}

export function OrgFrame({ org, section, children }: { org: string; section?: string; children: ReactNode }) {
  const of = useLevel('org', org);
  const forge = useContext(OrgForge);
  if (of.gone) return <Gone level="org" name={org} forge={forge} />;
  return (
    <Frame level="org" of={of} name={org} section={section}>
      {children}
    </Frame>
  );
}

export const OwnFrame = (props: {
  level: 'you' | 'server';
  name: string;
  section?: string;
  summary: Summary;
  children: ReactNode;
}) => <Frame {...props} />;

/** How many are set at the level itself; none where they are not told. */
const countIn = ({ place, read }: ReturnType<typeof useSecrets | typeof useRegistries>) =>
  place && read.data?.items.filter((h) => h.mine).length;

/** The sections over the one that is open; on a phone, the page of them. */
function Sections({ level, name, section }: { level: Level; name: string; section?: string }) {
  const phone = useLayout() === 'phone';
  return (
    <nav className="sn" aria-label="Sections">
      <div className="lst">
        {useSections(level, name)
          .filter((s) => s.has ?? !!s.held)
          .map(({ key, title, mark: m }) => (
            <Link
              key={key}
              {...settingsLink(level, name, key)}
              className={key === section ? 'on' : undefined}
              aria-current={key === section ? 'page' : undefined}
            >
              {title}
              {m && <span className={ownClass(m)}>{m.text}</span>}
              {phone && <Icon name="chev-r" size={14} />}
            </Link>
          ))}
      </div>
    </nav>
  );
}

/** Whose they are, with the list of places beside the page. */
function PlaceTitle({ level, name }: { level: Level; name: string }) {
  return (
    <div className="head whose">
      <h1 title={level === 'repo' ? name : undefined}>
        {level === 'repo' ? repoName(name) : level === 'org' ? name : TITLES[level]}
      </h1>
      {level === 'repo' && <RepoTag repo={name} />}
      {level === 'org' && <span className="tag n">organization</span>}
      {level === 'repo' && (
        <Link className="to-p" to="/pipelines" search={{ repo: [name] }}>
          Its pipelines
        </Link>
      )}
      {/* what this tab keeps is of who leaves */}
      {level === 'you' && (
        <a className="btn" href={apiPath('logout')} onClick={clearSnapshots}>
          Log out
        </a>
      )}
    </div>
  );
}

function Frame({
  level,
  of: { settings, error, retry } = {},
  name,
  section,
  summary,
  children,
}: {
  level: Level;
  of?: Partial<LevelRead>;
  name: string;
  /** the one that is open; none on the first page of a phone */
  section?: string;
  summary?: Summary;
  children?: ReactNode;
}) {
  const [secrets, registries] = [useSecrets(level, name), useRegistries(level, name)];
  const styled = useStyled(narrow);
  const live = useLive();
  useEffect(() => live.start(), [live]);
  const phone = useLayout() === 'phone';
  const beside = useBeside();
  const roomy = useRoomy();
  const title = TITLES[level];
  if (!styled) return <Unstyled title={title} />;
  // not till all of it is known: it would not be true yet
  if (settings && !summary && [secrets, registries].every(({ place, read }) => !place || read.data || read.error))
    summary = summaryOf(settings, { secrets: countIn(secrets), registries: countIn(registries) });
  // on a phone a section is a page of its own
  const alone = phone && !!section;
  return (
    <div className={'stg ph-full' + (roomy || phone ? '' : ' tight')} data-testid="settings">
      {alone ? (
        <p className="up">
          <Link {...settingsLink(level, name)}>
            <Icon name="chev-r" size={14} />
            {title}
          </Link>
          <span>/</span>
          <span>{repoName(name)}</span>
        </p>
      ) : (
        <>
          {beside ? (
            <PlaceTitle level={level} name={name} />
          ) : (
            <>
              <div className="crumbs">
                <Sign icon="gear" small />
                {level === 'repo' ? (
                  <>
                    <RepoTag repo={name} />
                    <Link to="/pipelines" search={{ repo: [name] }}>
                      {phone ? repoName(name) : name}
                    </Link>
                    <span>/</span>
                    <span>Settings</span>
                  </>
                ) : (
                  <>
                    <Link to="/settings">Settings</Link>
                    <span>/</span>
                    <span>{name}</span>
                  </>
                )}
              </div>
              <div className="head">
                <h1>{title}</h1>
              </div>
            </>
          )}
          <p className="sum">
            {summary && (
              <>
                <b>{summary[0]}</b> {summary[1]}
              </>
            )}
          </p>
          {/* a section that has them tells it itself, in its place */}
          {error && retry && (!section || section === CRONS.key) && (
            <Unread title={UNREAD} error={error} onRetry={retry} />
          )}
        </>
      )}
      {/* the section stays as it is, with what is typed there, as the window gets narrow or wide */}
      <div className={alone ? undefined : beside ? 'open' : 'fr'}>
        {!alone && !beside && <Sections level={level} name={name} section={section} />}
        {(!phone || alone) && <div>{children}</div>}
      </div>
    </div>
  );
}
