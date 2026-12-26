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

// The default branches and crons as strips of their last runs, beside the moves of Actions.
import { Link } from '@tanstack/react-router';
import type { HeadList, HeadView } from '../../lib/api/types';
import { headWord, notStarted } from '../../lib/model/heads';
import { isTrouble, sameTagged } from '../../lib/model/kind';
import { cronLink } from '../../lib/links';
import { shortAge } from '../../lib/time';
import { RepoName, RepoTag } from '../RepoTag';
import { Strip } from '../heads/Strip';

export function MainAndCrons({ list, now }: { list: HeadList | undefined; now: number }) {
  // one that is off is told of on Main alone
  const heads = list?.items.filter((h) => !h.disabled) ?? [];
  const names = sameTagged(heads.map((h) => h.repo));
  return (
    <section className="side">
      <h2 className="side-h">
        Main and crons
        <Link to="/pipelines" className="r">
          all pipelines
        </Link>
      </h2>
      <div className="card" data-testid="side-heads">
        {heads.length ? (
          heads.map((h) => <HeadMini key={`${h.repo}/${h.kind}/${h.name}`} h={h} names={names} now={now} />)
        ) : (
          <div className="side-empty">{list ? 'No default branch has run yet.' : ' '}</div>
        )}
      </div>
    </section>
  );
}

function HeadMini({ h, names, now }: { h: HeadView; names: ReadonlyMap<string, string>; now: number }) {
  const w = headWord(h, now);
  const newest = h.runs.at(-1);
  return (
    <div className={'br' + (isTrouble(h) ? ' red' : '')}>
      <span className="nm">
        <RepoTag repo={h.repo} />
        {h.kind === 'cron' ? (
          <Link className="n" title={h.name} {...cronLink(h.repo, h.name)}>
            {h.name}
          </Link>
        ) : (
          <span className="n" title={h.name}>
            {h.name}
          </span>
        )}
        {h.kind === 'cron' && <span className="c">cron</span>}
      </span>
      <span className={'stt t-' + w.tone}>
        {isTrouble(h) ? w.text.toLowerCase() : w.tone === 'ok' ? `green · ${w.sub.replace(' in a row', '')}` : w.text}
      </span>
      <RepoName repo={h.repo} names={names} />
      <Strip runs={h.runs} repo={h.repo} last={12} height={22} bar={8} />
      <span className="last">
        {newest && (
          <>
            #{newest.number} · {shortAge(newest.started_at, now) || notStarted(newest.status)}
            {newest.started_at ? ' ago' : ''}
          </>
        )}
      </span>
    </div>
  );
}
