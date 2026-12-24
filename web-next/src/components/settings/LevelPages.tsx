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
import type { SetsAt } from '../../lib/api/settings';
import { useMe } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { SECTIONS } from '../../lib/model/settings';
import { orgSettingsLink, repoSettingsLink } from '../../lib/settingsLinks';
import { lazyPart } from '../lazyPart';
import { Unread } from '../Unread';
import { NotFound } from '../notfound/NotFound';
import { OldFrame, OrgFrame, RepoFrame } from './Frame';
import type { FieldsProps } from './Fields';
import { Pulls } from './Pulls';

const Fields = lazyPart<FieldsProps>(
  'The settings could not be shown.',
  () => import('./Fields'),
  <div className="card wait" aria-busy="true" />,
);

const repoRoute = getRouteApi('/r/$owner/$repo/settings/{-$section}');
const orgRoute = getRouteApi('/o/$org/settings/{-$section}');
const ownRoute = getRouteApi('/settings_/$level');

/** The crons have a page of their own: the first section is the one this page has. */
const FIRST = SECTIONS.repo[0]!.key;
/** go: to the address of the section, in place of the one that names none. */
const useSection = (asked: string | undefined, go: (section: string) => void) => {
  const phone = useLayout() === 'phone';
  // a window that gets narrow keeps what it shows
  const [wide, setWide] = useState(!phone);
  useEffect(() => {
    if (!phone) setWide(true);
    else if (asked) setWide(false);
    else if (wide) go(FIRST);
  }, [phone, asked, wide]);
  return asked ?? (phone && !wide ? undefined : FIRST);
};

const isHere = (at: SetsAt, section: string | undefined) => !section || SECTIONS[at].some((s) => s.key === section);

const Open = ({ at, name, section }: { at: SetsAt; name: string; section?: string }) =>
  !section || section === FIRST ? (
    <Pulls at={at} name={name} />
  ) : (
    <Fields key={section} at={at} name={name} section={section} />
  );

export function RepoSettings() {
  const { owner, repo, section: asked } = repoRoute.useParams();
  const full = `${owner}/${repo}`;
  const navigate = useNavigate();
  const section = useSection(asked, (to) => void navigate({ ...repoSettingsLink(full, to), replace: true }));
  if (!isHere('repo', section)) return <NotFound />;
  return (
    <RepoFrame key={full} repo={full} section={section}>
      <Open at="repo" name={full} section={section} />
    </RepoFrame>
  );
}

export function OrgSettings() {
  const { org, section: asked } = orgRoute.useParams();
  const navigate = useNavigate();
  const section = useSection(asked, (to) => void navigate({ ...orgSettingsLink(org, to), replace: true }));
  if (!isHere('org', section)) return <NotFound />;
  return (
    <OrgFrame key={org} org={org} section={section}>
      <Open at="org" name={org} section={section} />
    </OrgFrame>
  );
}

export function OwnSettings() {
  const { level } = ownRoute.useParams();
  const me = useMe();
  const whoQ = useQuery(q.whoami());
  if (level === 'you')
    return (
      <OldFrame
        level="you"
        name={me ?? 'You'}
        summary={['What only you use:', 'your tokens, and what the pipelines of your own repositories get.']}
      />
    );
  if (level !== 'server') return <NotFound />;
  // told to its admins alone
  if (!whoQ.data)
    return whoQ.error && !whoQ.isFetching ? (
      <Unread title="Who you are could not be read." error={whoQ.error} onRetry={() => void whoQ.refetch()} />
    ) : (
      <p aria-busy="true" />
    );
  if (!whoQ.data.user?.admin) return <NotFound />;
  return <OldFrame level="server" name="Server" summary={['The whole server.', 'Only its admins see this page.']} />;
}
