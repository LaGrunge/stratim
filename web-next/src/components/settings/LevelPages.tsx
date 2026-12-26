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

// The settings of a level by its address: with no section, the first page of a
// phone; a wide one has the first section beside the list of them.
import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getRouteApi, useNavigate } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { queueQ } from '../../lib/api/queueRead';
import { forgesQ } from '../../lib/api/forgeList';
import type { SetsAt } from '../../lib/api/settings';
import { tokensQ } from '../../lib/api/tokenList';
import { useMe } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { queueMark, queueSum } from '../../lib/model/queueMark';
import { FORGES, QUEUE, SECTIONS, TOKENS, type Level, type Summary } from '../../lib/model/settings';
import { tokensMark } from '../../lib/model/tokensMark';
import { settingsLink } from '../../lib/settingsLinks';
import { lazyPart } from '../lazyPart';
import { OrgForge } from './level';
import { Unread } from '../Unread';
import { NotFound } from '../notfound/NotFound';
import { OrgFrame, OwnFrame, RepoFrame } from './Frame';
import type { FieldsProps } from './Fields';
import type { HeldProps } from './HeldCard';
import { Pulls } from './Pulls';
import { usePeopleMarks } from './peopleMarks';

const Fields = lazyPart<FieldsProps>(
  'The settings could not be shown.',
  () => import('./Fields'),
  <div className="card wait" aria-busy="true" />,
);
const Secrets = lazyPart<HeldProps>(
  'The secrets could not be shown.',
  () => import('./Secrets'),
  <div className="card wait" aria-busy="true" />,
);
const Registries = lazyPart<HeldProps>(
  'The registries could not be shown.',
  () => import('./Registries'),
  <div className="card wait" aria-busy="true" />,
);
const Forges = lazyPart<HeldProps>(
  'The forges could not be shown.',
  () => import('./Forges'),
  <div className="card wait" aria-busy="true" />,
);
const Tokens = lazyPart<HeldProps>(
  'The tokens could not be shown.',
  () => import('./Tokens'),
  <div className="card wait" aria-busy="true" />,
);
const Agents = lazyPart<HeldProps>(
  'The agents could not be shown.',
  () => import('./Agents'),
  <div className="card wait" aria-busy="true" />,
);
const Queue = lazyPart<HeldProps>(
  'The queue could not be shown.',
  () => import('./Queue'),
  <div className="card wait" aria-busy="true" />,
);
const About = lazyPart<HeldProps>(
  'The version could not be shown.',
  () => import('./About'),
  <div className="card wait" aria-busy="true" />,
);
const Repository = lazyPart<HeldProps>(
  'The repository could not be shown.',
  () => import('./Repository'),
  <div className="card wait" aria-busy="true" />,
);
const Users = lazyPart<HeldProps>(
  'The users could not be shown.',
  () => import('./Users'),
  <div className="card wait" aria-busy="true" />,
);
const Orgs = lazyPart<HeldProps>(
  'The organizations could not be shown.',
  () => import('./Orgs'),
  <div className="card wait" aria-busy="true" />,
);
const Repos = lazyPart<HeldProps>(
  'The repositories could not be shown.',
  () => import('./Repos'),
  <div className="card wait" aria-busy="true" />,
);
const HELD: Partial<Record<string, typeof Secrets>> = {
  secrets: Secrets,
  registries: Registries,
  tokens: Tokens,
  agents: Agents,
  queue: Queue,
  about: About,
  forges: Forges,
  repository: Repository,
  users: Users,
  organizations: Orgs,
  repositories: Repos,
};

const repoRoute = getRouteApi('/_settings/r/$owner/$repo/settings/{-$section}');
const orgRoute = getRouteApi('/_settings/o/$org/settings/{-$section}');
const ownRoute = getRouteApi('/_settings/settings_/$level/{-$section}');

/** What a wide page opens with. */
const firstOf = (level: Level) => SECTIONS[level][0]!.key;
/** The section to show: on a phone none till one is asked for. */
const useSection = (level: Level, name: string, asked: string | undefined) => {
  const navigate = useNavigate();
  const first = firstOf(level);
  const phone = useLayout() === 'phone';
  // a window that gets narrow keeps what it shows
  const [wide, setWide] = useState(!phone);
  useEffect(() => {
    if (!phone) setWide(true);
    else if (asked) setWide(false);
    // the address of the section takes the place of the one that names none
    else if (wide) void navigate({ ...settingsLink(level, name, first), replace: true });
  }, [phone, asked, wide]);
  return asked ?? (phone && !wide ? undefined : first);
};

const isHere = (at: Level, section: string | undefined) => !section || SECTIONS[at].some((s) => s.key === section);

function Open({ at, name, section }: { at: SetsAt; name: string; section?: string }) {
  if (!section || section === firstOf(at)) return <Pulls at={at} name={name} />;
  const Held = HELD[section];
  return Held ? (
    <Held key={section + name} level={at} name={name} />
  ) : (
    <Fields key={section} at={at} name={name} section={section} />
  );
}

export function RepoSettings() {
  const { owner, repo, section: asked } = repoRoute.useParams();
  const full = `${owner}/${repo}`;
  const section = useSection('repo', full, asked);
  if (!isHere('repo', section)) return <NotFound />;
  return (
    <RepoFrame key={full} repo={full} section={section}>
      <Open at="repo" name={full} section={section} />
    </RepoFrame>
  );
}

export function OrgSettings() {
  const { org, section: asked } = orgRoute.useParams();
  const { forge } = orgRoute.useSearch();
  const section = useSection('org', org, asked);
  if (!isHere('org', section)) return <NotFound />;
  return (
    <OrgForge value={forge} key={org + (forge ?? '')}>
      <OrgFrame org={org} section={section}>
        <Open at="org" name={org} section={section} />
      </OrgFrame>
    </OrgForge>
  );
}

export function OwnSettings() {
  const { level, section } = ownRoute.useParams();
  if ((level !== 'you' && level !== 'server') || !isHere(level, section)) return <NotFound />;
  return <Own key={level} level={level} asked={section} />;
}

const SUMMARY: Record<'you' | 'server', Summary> = {
  you: ['What only you use:', 'your tokens, and what the pipelines of your own repositories get.'],
  server: ['The whole server.', 'Only its admins see this page.'],
};

function Own({ level, asked }: { level: 'you' | 'server'; asked?: string }) {
  const me = useMe();
  const whoQ = useQuery(q.whoami());
  const section = useSection(level, '', asked);
  const tokens = useQuery({ ...tokensQ(), enabled: level === 'you' }).data;
  const admin = level === 'server' && !!whoQ.data?.user?.admin;
  const queue = useQuery({ ...queueQ(), enabled: admin }).data;
  const forges = useQuery({ ...forgesQ(), enabled: admin }).data?.items.length;
  const marks = usePeopleMarks(admin);
  if (level === 'server') {
    // told to its admins alone
    if (!whoQ.data)
      return whoQ.error && !whoQ.isFetching ? (
        <Unread title="Who you are could not be read." error={whoQ.error} onRetry={() => void whoQ.refetch()} />
      ) : (
        <p aria-busy="true" />
      );
    if (!admin) return <NotFound />;
  }
  const name = level === 'server' ? 'Server' : (me ?? 'You');
  const Held = HELD[section ?? firstOf(level)]!;
  return (
    <OwnFrame
      level={level}
      name={name}
      section={section}
      summary={(level === 'server' && queueSum(queue)) || SUMMARY[level]}
      marks={{
        ...marks,
        [TOKENS.key]: tokensMark(tokens, Date.now()),
        [QUEUE.key]: queueMark(queue),
        [FORGES.key]: forges ? { text: String(forges), plain: true } : undefined,
      }}
    >
      <Held key={section} level={level} name={name} />
    </OwnFrame>
  );
}
