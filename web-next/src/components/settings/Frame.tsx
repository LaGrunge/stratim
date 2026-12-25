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
// and the server: the title, what is set in words, the sections beside the one
// that is open. On a phone they are a page of their own, and a section is
// opened from it.
import { useEffect, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { repositoryQ } from '../../lib/api/repository';
import { settingsQ } from '../../lib/api/settings';
import { APP_BASE } from '../../lib/base';
import { useLayout, useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { agentsMark } from '../../lib/model/agentsMark';
import {
  AGENTS,
  brokenCrons,
  CRONS,
  oldPath,
  oldSections,
  PULLS_KEYS,
  REPOSITORY,
  sectionsOf,
  setHere,
  summaryOf,
  TITLES,
  type Level,
  type Mark,
  type Section,
  type Summary,
} from '../../lib/model/settings';
import { repoName } from '../../lib/model/kind';
import { repositoryMark } from '../../lib/model/repositoryMark';
import { settingsLink } from '../../lib/settingsLinks';
import { Icon } from '../glyphs';
import { NotFound } from '../notfound/NotFound';
import { RepoTag } from '../RepoTag';
import { Sign } from '../Sign';
import { Unread, Unstyled } from '../Unread';
import { UNREAD, useAgents, useLevel, useRegistries, useSecrets, type LevelRead } from './level';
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

/** What of a repository its settings begin with; its crons tell which are broken. */
export function RepoFrame({ repo, section, children }: { repo: string; section?: string; children: ReactNode }) {
  const of = useLevel('repo', repo);
  const headsQ = useQuery(q.heads([repo]));
  const stands = repositoryMark(useQuery(repositoryQ(repo)).data);
  if (of.gone) return <NotFound />;
  return (
    <Frame
      level="repo"
      of={of}
      name={repo}
      section={section}
      marks={{ [CRONS.key]: brokenCrons(headsQ.data?.items), [REPOSITORY.key]: stands }}
    >
      {children}
    </Frame>
  );
}

export function OrgFrame({ org, section, children }: { org: string; section?: string; children: ReactNode }) {
  const of = useLevel('org', org);
  if (of.gone) return <NotFound />;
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
  marks?: Record<string, Mark | undefined>;
  children: ReactNode;
}) => <Frame {...props} />;

/** How many are set at the level itself; none where they are not told. */
const countIn = ({ place, read }: ReturnType<typeof useSecrets | typeof useRegistries>) =>
  place && read.data?.items.filter((h) => h.mine).length;

function Frame({
  level,
  of: { id, settings, error, retry } = {},
  name,
  section,
  summary,
  marks = {},
  children,
}: {
  level: Level;
  of?: Partial<LevelRead>;
  name: string;
  /** the one that is open; none on the first page of a phone */
  section?: string;
  summary?: Summary;
  marks?: Record<string, Mark | undefined>;
  children?: ReactNode;
}) {
  const agents = useAgents(level, name);
  const schema = useQuery({ ...settingsQ.schema(), enabled: !!settings }).data;
  const lists = { secrets: useSecrets(level, name), registries: useRegistries(level, name) };
  const styled = useStyled(narrow);
  const live = useLive();
  useEffect(() => live.start(), [live]);
  const phone = useLayout() === 'phone';
  const title = TITLES[level];
  if (!styled) return <Unstyled title={title} />;
  const sees = (s: Section) =>
    s === AGENTS ? agents.may && !!agents.place && !agents.refused : !s.held || !lists[s.held].refused;
  const sections = sectionsOf(level, settings).filter(sees);
  const own = level === 'you' || level === 'server';
  // where the old UI lets nobody else in, they are not led
  const old = own || settings?.can_change ? oldSections(level) : [];
  const { secrets, registries } = lists;
  // not till all of it is known: it would not be true yet
  if (settings && !summary && [secrets, registries].every(({ place, read }) => !place || read.data || read.error))
    summary = summaryOf(settings, { secrets: countIn(secrets), registries: countIn(registries) });
  const countOf = (held: Section['held']): Mark | undefined => {
    const count = held && lists[held].read.data?.items.length;
    return count ? { text: String(count), plain: true } : undefined;
  };
  const mark = ({ key, held }: Section): Mark | undefined =>
    marks[key] ??
    (key === AGENTS.key ? agentsMark(agents.read.data?.items) : countOf(held)) ??
    setHere(
      settings,
      key === sections[0]?.key
        ? PULLS_KEYS
        : schema?.settings?.flatMap((f) => (f.section === key && f.key ? f.key : [])),
    );
  const list = (
    <nav className="sn" aria-label="Sections">
      <div className="lst">
        {sections.map((s) => {
          const m = mark(s);
          return (
            <Link
              key={s.key}
              {...settingsLink(level, name, s.key)}
              className={s.key === section ? 'on' : undefined}
              aria-current={s.key === section ? 'page' : undefined}
            >
              {s.title}
              {m && <span className={'own' + (m.bad ? ' bad' : m.plain ? ' n' : '')}>{m.text}</span>}
              {phone && <Icon name="chev-r" size={14} />}
            </Link>
          );
        })}
      </div>
      {!!old.length && (
        <>
          <p>Still in the old UI</p>
          <div className="lst">
            {old.map((o) => (
              <a key={o.title} href={APP_BASE + oldPath(level, id) + o.path} title={own ? undefined : o.about}>
                {own ? (
                  <span>
                    {o.title}
                    <small>{o.about}</small>
                  </span>
                ) : (
                  o.title
                )}
                <Icon name="ext" size={13} />
              </a>
            ))}
          </div>
        </>
      )}
    </nav>
  );
  // on a phone a section is a page of its own
  const alone = phone && !!section;
  return (
    <div className="stg ph-full" data-testid="settings">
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
      <div className={alone ? undefined : 'fr'}>
        {!alone && list}
        {(!phone || alone) && <div>{children}</div>}
      </div>
    </div>
  );
}
