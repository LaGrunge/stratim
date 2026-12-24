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

// The page of a cron: a new one, a copy, one made here to change, or one of a
// file to look at.
import { useEffect, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link } from '@tanstack/react-router';
import { HttpError } from '../../lib/api/client';
import { setupQ } from '../../lib/api/cronSetup';
import { runRepoQ, type RunRepo } from '../../lib/api/runRepo';
import type { CronList } from '../../lib/api/types';
import { forgeName } from '../../lib/forge';
import { useStyled } from '../../lib/layout';
import { useLive } from '../../lib/live/useLive';
import { repoParams } from '../../lib/model/pipelines';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { NotFound } from '../notfound/NotFound';
import { Icon } from '../glyphs';
import { RepoTag } from '../RepoTag';
import { Sign } from '../Sign';
import { Unread } from '../Unread';
import { CronForm } from './CronForm';
import { ManagedCron } from './ManagedCron';
import formNarrow from '../run/RunPhone.css?url';
import narrow from './CronFormPhone.css?url';
import '../run/RunPage.css';
import './CronForm.css';

const newRoute = getRouteApi('/r/$owner/$repo/settings/crons_/new');
const oneRoute = getRouteApi('/r/$owner/$repo/settings/crons_/$cron');

export function NewCronPage() {
  const { owner, repo } = newRoute.useParams();
  const { copy } = newRoute.useSearch();
  const full = `${owner}/${repo}`;
  return (
    <Setup key={`${full} ${copy ?? ''}`} repo={full} waits={copy !== undefined} title="New cron">
      {(r, list, error) => {
        const from = list?.items.find((c) => c.id === copy);
        const lost = copy !== undefined && !from && 'The cron to copy is gone: the form has the defaults.';
        return (
          <>
            {lost && (
              <p className="lostrun" role="status">
                {lost}
              </p>
            )}
            <CronForm repo={r} list={list} settled={!!list || error} copy={from} />
          </>
        );
      }}
    </Setup>
  );
}

export function CronPage() {
  const { owner, repo, cron } = oneRoute.useParams();
  const full = `${owner}/${repo}`;
  return (
    <Setup key={`${full} ${cron}`} repo={full} waits>
      {(r, list) => list && <OneCron repo={r} list={list} id={cron} />}
    </Setup>
  );
}

function OneCron({ repo, list, id }: { repo: RunRepo; list: CronList; id: string }) {
  const now = list.items.find((x) => String(x.id) === id);
  // deleted meanwhile, the form stays with what was typed
  const [opened] = useState(now);
  const c = now ?? (opened?.managed ? undefined : opened);
  if (!c) return <Gone repo={repo.full_name} />;
  return c.managed ? (
    <ManagedCron repo={repo} list={list} cron={c} />
  ) : (
    <CronForm repo={repo} list={list} settled cron={c} />
  );
}

/** The crumbs, the title of a new one, and the form once what it needs is read. */
function Setup({
  repo,
  title,
  waits,
  children,
}: {
  repo: string;
  title?: string;
  /** without the crons there is nothing to show */
  waits: boolean;
  children: (repo: RunRepo, list: CronList | undefined, error: boolean) => ReactNode;
}) {
  const qc = useQueryClient();
  const live = useLive();
  useEffect(() => live.start(), [live]);
  const repoQ = useQuery(runRepoQ(qc, repo));
  const id = repoQ.data?.id;
  const listQ = useQuery({ ...setupQ.list(id ?? 0), enabled: id !== undefined });
  const formStyled = useStyled(formNarrow);
  const styled = useStyled(narrow) && formStyled;
  const refused = listQ.error instanceof HttpError && [403, 404].includes(listQ.error.status);
  const missing = repoQ.error instanceof HttpError && repoQ.error.status === 404;
  // one that is not there, and one the reader may not see, are told alike
  if (missing) return <NotFound />;
  const failed = repoQ.error ?? (waits && !listQ.data ? listQ.error : null);
  return (
    <div className="rnp cnf">
      <div className="crumbs">
        <Sign icon="cron" small />
        <RepoTag repo={repo} />
        <span className="full">
          <Link to="/pipelines" search={{ repo: [repo] }}>
            {repo}
          </Link>
        </span>
        <span className="full">/</span>
        <Link {...repoSettingsLink(repo)}>Settings</Link>
        <span>/</span>
        <Link to="/r/$owner/$repo/settings/crons" params={repoParams(repo)}>
          Crons
        </Link>
      </div>
      {title && (
        <div className="head">
          <h1>{title}</h1>
        </div>
      )}
      {refused && repoQ.data ? (
        <NoRight repo={repoQ.data} />
      ) : failed ? (
        <Unread
          title="The crons could not be read."
          error={failed}
          onRetry={() => void (repoQ.error ? repoQ : listQ).refetch()}
        />
      ) : !styled || !repoQ.data || (waits && !listQ.data) ? (
        <div className="card wait" aria-busy="true" />
      ) : (
        children(repoQ.data, listQ.data, !!listQ.error)
      )}
    </div>
  );
}

function NoRight({ repo }: { repo: RunRepo }) {
  const forge = forgeName(repo.forge_url) ?? 'its forge';
  return (
    <div className="card no" role="alert" data-testid="cron-no-right">
      <p>
        <b>You can read this repository, not change its crons.</b> Those who may push to it on {forge} change them here.
        If that was given to you lately, sign in again.
      </p>
      <div className="acts">
        <Link className="btn" to="/r/$owner/$repo/settings/crons" params={repoParams(repo.full_name)}>
          See its crons
        </Link>
        {repo.forge_url && (
          <a className="btn quiet" href={repo.forge_url} target="_blank" rel="noopener noreferrer">
            Open on {forge} <Icon name="ext" size={13} />
          </a>
        )}
      </div>
    </div>
  );
}

const Gone = ({ repo }: { repo: string }) => (
  <div className="card no" role="alert" data-testid="cron-gone">
    <p>
      <b>There is no such cron.</b> Somebody may have deleted it, or it went with its file.
    </p>
    <div className="acts">
      <Link className="btn" to="/r/$owner/$repo/settings/crons" params={repoParams(repo)}>
        See the crons
      </Link>
    </div>
  </div>
);
