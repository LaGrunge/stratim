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

// Settings: whose to set, a repository, an organization, one's own or those of
// the server. With the list of places beside the page that tells it: then the
// place opened last takes the place of this one.
import { useEffect, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from '@tanstack/react-router';
import { MOST_REPOS, q } from '../../lib/api/client';
import { queueQ } from '../../lib/api/queueRead';
import { settingsQ } from '../../lib/api/settings';
import { tokensQ } from '../../lib/api/tokenList';
import type { RepoState } from '../../lib/api/types';
import { apiPath } from '../../lib/base';
import { forgeName } from '../../lib/forge';
import { useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { queueMark } from '../../lib/model/queueMark';
import { cronsNote, repoCount } from '../../lib/model/settings';
import { firstPlace } from '../../lib/model/settingsPlaces';
import { tokensMark } from '../../lib/model/tokensMark';
import { useBeside } from '../../lib/room';
import { useSaid } from '../../lib/said';
import { orgSettingsLink, ownSettingsLink, repoSettingsLink } from '../../lib/settingsLinks';
import { isGone, lastPlace, leadTo, placeLink } from '../../lib/settingsPlace';
import { clearSnapshots } from '../../lib/snapshot';
import { RepoTag } from '../RepoTag';
import { ScreenTitle } from '../Sign';
import { Unread, Unstyled } from '../Unread';
import { ReadAgain } from './ReadAgain';
import narrow from './SettingsPhone.css?url';
import './Settings.css';

export const SettingsPage = () => (useBeside() ? <Last /> : <All />);

/** Nothing is under the address of all settings: another one is in its place in the history too. */
function Last() {
  const navigate = useNavigate();
  const kept = lastPlace();
  const { data, error } = useQuery({ ...q.allRepos(), enabled: !kept });
  const to = kept ?? ((data || error) && firstPlace(data?.items.filter((r) => !isGone(r.full_name))));
  useEffect(() => {
    if (!to) return;
    leadTo(to);
    void navigate({ ...placeLink(to, to.section), replace: true });
  }, [!to]);
  return <p aria-busy="true" />;
}

function All() {
  const reposQ = useQuery(q.allRepos());
  const orgsQ = useQuery(settingsQ.orgs());
  // of the newest: the note of the others waits till they are opened
  const states = useQuery(q.repoStates([])).data;
  const admin = useQuery(q.whoami()).data?.user?.admin;
  const ending = tokensMark(useQuery(tokensQ()).data, Date.now());
  const queue = queueMark(useQuery({ ...queueQ(), enabled: !!admin }).data);
  const repos = reposQ.data?.items;
  const by = new Map<string, RepoState>(states?.items.map((s) => [s.repo, s]));
  const said = useSaid('/settings');
  const live = useLive();
  useEffect(() => live.start(), [live]);
  if (!useStyled(narrow)) return <Unstyled title="Settings" />;
  return (
    <div className="stg ph-full" data-testid="settings">
      <div className="phd">
        <ScreenTitle icon="gear">Settings</ScreenTitle>
      </div>
      <p className="sum">Pick what to set. The gear on a page of a repository leads straight to its own.</p>
      <p role="status" className={said ? 'ok-said' : 'vh'}>
        {said}
      </p>
      <div className="hub">
        <List title="Repositories" action={<ReadAgain forge={forgeName(repos?.find((r) => r.forge_url)?.forge_url)} />}>
          <Rows q={reposQ} what="The repositories could not be read.">
            {repos?.map((r) => (
              <Link key={r.id} {...repoSettingsLink(r.full_name)}>
                <RepoTag repo={r.full_name} />
                <b>{r.full_name}</b>
                <span>{r.active === false ? 'turned off' : cronsNote(by.get(r.full_name))}</span>
              </Link>
            ))}
            {repos?.length === MOST_REPOS && <p>These are the newest {MOST_REPOS}: another opens by its address.</p>}
          </Rows>
          <Link to="/settings/turn-on">Turn on another repository…</Link>
        </List>
        <div>
          <List title="Organizations">
            <Rows q={orgsQ} what="The organizations could not be read.">
              {orgsQ.data?.items.map((o) => (
                <Link key={o.id} {...orgSettingsLink(o.name)}>
                  <b>{o.name}</b>
                  <span>{repos && repoCount(repos, o.id)}</span>
                </Link>
              ))}
              {orgsQ.data?.items.length === 0 && <p>You are in none.</p>}
            </Rows>
          </List>
          <List title="You">
            <Link {...ownSettingsLink('you')}>
              Tokens, secrets, registries and more
              {ending?.warn && (
                <span>{ending.text.replace(' ', ending.text.startsWith('1 ') ? ' token ' : ' tokens ')}</span>
              )}
            </Link>
            {/* what this tab keeps is of who leaves */}
            <a href={apiPath('logout')} onClick={clearSnapshots}>
              Log out
            </a>
          </List>
          {admin && (
            <List title="Server">
              <Link {...ownSettingsLink('server')}>
                Queue, agents, users, forges and more
                {queue && <span>{queue.bad ? 'the queue is paused' : queue.text}</span>}
              </Link>
            </List>
          )}
        </div>
      </div>
    </div>
  );
}

const List = ({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) => (
  <section aria-label={title}>
    <div className="hd">
      <h2>{title}</h2>
      {action}
    </div>
    <div className="card">{children}</div>
  </section>
);

function Rows({
  q,
  what,
  children,
}: {
  q: { data?: unknown; error: Error | null; refetch: () => unknown };
  what: string;
  children: ReactNode;
}) {
  if (q.data) return children;
  if (q.error) return <Unread title={what} error={q.error} onRetry={() => void q.refetch()} />;
  return <p aria-busy="true">Reading…</p>;
}
