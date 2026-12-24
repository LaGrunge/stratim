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
import { useQuery } from '@tanstack/react-query';
import { getRouteApi } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import { useMe } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { SECTIONS } from '../../lib/model/settings';
import { Unread } from '../Unread';
import { NotFound } from '../notfound/NotFound';
import { OldFrame, OrgFrame, RepoFrame } from './Frame';
import { Pulls } from './Pulls';

const repoRoute = getRouteApi('/r/$owner/$repo/settings/{-$section}');
const orgRoute = getRouteApi('/o/$org/settings/{-$section}');
const ownRoute = getRouteApi('/settings_/$level');

/** The crons have a page of their own: the first section is the one this page has. */
const FIRST = SECTIONS.repo[0]!.key;
const useSection = (asked: string | undefined) => {
  const phone = useLayout() === 'phone';
  return asked ?? (phone ? undefined : FIRST);
};

export function RepoSettings() {
  const { owner, repo, section: asked } = repoRoute.useParams();
  const full = `${owner}/${repo}`;
  const section = useSection(asked);
  if (section && section !== FIRST) return <NotFound />;
  return (
    <RepoFrame key={full} repo={full} section={section}>
      <Pulls at="repo" name={full} />
    </RepoFrame>
  );
}

export function OrgSettings() {
  const { org, section: asked } = orgRoute.useParams();
  const section = useSection(asked);
  if (section && section !== FIRST) return <NotFound />;
  return (
    <OrgFrame key={org} org={org} section={section}>
      <Pulls at="org" name={org} />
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
