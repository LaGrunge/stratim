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

// A cron of a file of the repository: it is changed there, and turned off, run
// or copied here.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { useRef } from 'react';
import { HttpError } from '../../lib/api/client';
import { setupQ } from '../../lib/api/cronSetup';
import type { RunRepo } from '../../lib/api/runRepo';
import type { CronList, CronView } from '../../lib/api/types';
import { forgeName } from '../../lib/forge';
import { useClock } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { cronLink, newCronLink } from '../../lib/links';
import { lets, ownZone, startsNothing, whenWords } from '../../lib/model/cronForm';
import { fileUrl, needs } from '../../lib/model/run';
import { scheduleWords } from '../../lib/model/schedule';
import { useNavigate } from '@tanstack/react-router';
import { repoParams } from '../../lib/model/pipelines';
import { Back } from '../Back';
import { Icon } from '../glyphs';
import { Answer } from '../run/Answer';
import { isRefusal, useWaited } from '../run/asking';
import { CronHead, RepoProblem } from './CronHead';
import { NextRuns } from './NextRuns';
import { Untold } from './Untold';
import { useCronDo } from './useCronDo';

export function ManagedCron({ repo, list, cron }: { repo: RunRepo; list: CronList; cron: CronView }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const phone = useLayout() === 'phone';
  const now = useClock(30_000);
  const own = ownZone();
  const does = useCronDo(repo, cron);
  const answer = useRef<HTMLElement>(null);
  // the runs of one that is off are told as if it were on; no change of it can be asked about
  const askQ = useQuery(setupQ.run(qc, repo.id, { id: cron.id }));
  const onQ = useQuery({
    ...setupQ.schedule(qc, repo.id, { id: cron.id, enabled: true }),
    enabled: !cron.enabled,
  });
  const p = askQ.data;
  const times = cron.enabled ? p : onQ.data;
  const waited = useWaited(cron.id, askQ.isPending);
  const problem = lets(p, 'repo') ?? cron.problems?.find((x) => x.field === 'repo');
  const inactive = !!cron.problems?.length;
  const status = askQ.error instanceof HttpError ? askQ.error.status : 0;
  const url = p?.run && fileUrl(p.run, cron.file);
  const forge = forgeName(repo.forge_url ?? p?.run?.commit_url) ?? 'the forge';
  const words = scheduleWords(cron.schedule);
  const more = p?.run ? needs(cron.workflow, p.run.workflows) : [];
  const next = times?.next[0];
  const { act, busy } = does;
  const run = (
    <button type="button" className="btn" aria-disabled={!!busy} onClick={() => void act('run')}>
      {busy === 'run' ? 'Starting…' : 'Run now'}
    </button>
  );
  const others = (
    <>
      <button
        type="button"
        className="btn quiet"
        aria-disabled={!!busy}
        onClick={() => void act(cron.enabled ? 'turn off' : 'turn on')}
      >
        {cron.enabled ? 'Turn off' : 'Turn on'}
      </button>
      <Link className="btn quiet" {...newCronLink(repo.full_name, cron.id)}>
        Copy as one made here
      </Link>
    </>
  );
  const says = (
    <div className="says">
      <b>
        {inactive
          ? 'It will not run'
          : !cron.enabled
            ? 'It is off'
            : next
              ? `Next run ${whenWords(next, now, cron.timezone, own)}`
              : 'Reading…'}
      </b>
    </div>
  );
  return (
    <>
      <CronHead repo={repo.full_name} cron={cron} does={does} asks={false} onAsk={() => {}} />
      {problem && <RepoProblem repo={repo.full_name} problem={problem} off={inactive} />}
      <div className="top" data-testid="cron-file">
        <div>
          <b>It comes from a file.</b> Change it there
          {cron.file && (
            <>
              : <code>{cron.file}</code>, under <code>crons › {cron.key}</code>
            </>
          )}
          . Once that is on {list.default_branch}, it follows here.
        </div>
        {url && (
          <div className="acts">
            <a className="btn" href={url} target="_blank" rel="noopener noreferrer">
              Open the file <Icon name="ext" size={13} />
            </a>
          </div>
        )}
      </div>
      <div className="card frm">
        <div className="cols">
          <div className="l">
            <dl className="ro o1">
              <dt>When</dt>
              <dd>
                {words && words + ' '}
                <code>{cron.schedule}</code>
                <small>{cron.timezone}</small>
              </dd>
              <dt>Branch</dt>
              <dd>
                <code>{list.default_branch}</code>
                <small>A cron of a file is always of the default branch.</small>
              </dd>
              <dt>What it runs</dt>
              <dd>
                <code>{[cron.workflow, ...more].join(', ')}</code>
                <small>The workflow it is written in, and those that one needs.</small>
              </dd>
              {!!cron.variable_names?.length && (
                <>
                  <dt>Variables</dt>
                  <dd>
                    {cron.variable_names.map((n) => (
                      <code key={n} className="var">
                        {cron.variables ? `${n}=${cron.variables[n]}` : n}
                      </code>
                    ))}
                  </dd>
                </>
              )}
              <dt>Its runs</dt>
              <dd>
                <Link className="lnk" {...cronLink(repo.full_name, cron.name)}>
                  See them
                </Link>
              </dd>
            </dl>
            {phone && <section className="f o7 acts">{others}</section>}
          </div>
          <div className="r">
            <NextRuns
              repo={repo.full_name}
              p={times}
              zone={cron.timezone}
              own={own}
              crons={list.items}
              id={cron.id}
              starts={!startsNothing(p)}
              why={inactive ? 'None while the repository is turned off.' : undefined}
              off={!cron.enabled}
              old={false}
            />
            {p && !p.run ? (
              <Untold p={p} off={inactive} busy={askQ.isFetching} onRead={() => void askQ.refetch()} />
            ) : (
              <Answer
                boxRef={answer}
                repo={repo.full_name}
                forge={forge}
                p={p?.run}
                error={askQ.error}
                noBranch={false}
                waited={waited}
                old={false}
                refused={isRefusal(status)}
                busy={askQ.isFetching}
                marked={false}
                started={undefined}
                of="cron"
                folds={phone}
                onRead={() => void askQ.refetch()}
              />
            )}
          </div>
        </div>
        {phone ? (
          <div className="own-bar bar">
            <Back
              up={() => void navigate({ to: '/r/$owner/$repo/settings/crons', params: repoParams(repo.full_name) })}
            />
            {says}
            {run}
          </div>
        ) : (
          <div className="bar">
            {says}
            {others}
            {run}
          </div>
        )}
      </div>
    </>
  );
}
