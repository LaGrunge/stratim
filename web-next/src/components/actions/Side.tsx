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

// The right column of Actions: the default branches and crons as strips of
// their last runs, and the latest pipelines of the repositories in scope.
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import type { HeadView } from '../../lib/api/types';
import { useKeep } from '../../lib/routeData';
import { useAfterPaint } from '../../lib/hooks';
import { Avatar } from '../avatar';
import { headWord, notStarted } from '../../lib/model/heads';
import { isTrouble, kindOf, sameTagged } from '../../lib/model/kind';
import { splitTicket } from '../../lib/model/words';
import { cronLink } from '../../lib/links';
import { repoParams } from '../../lib/model/pipelines';
import { shortAge } from '../../lib/time';
import { useScope } from '../../lib/scope';
import { Began } from '../Began';
import { Glyph } from '../glyphs';
import { RepoName, RepoTag } from '../RepoTag';
import { Strip } from '../heads/Strip';

const LATEST = 12;

export function Side({ repo, now }: { repo: string[]; now: number }) {
  const headsQ = useQuery(q.heads(repo));
  useKeep(q.heads(repo).queryKey, headsQ.data, headsQ.dataUpdatedAt);
  // one that is off is told of on Main alone
  const heads = headsQ.data?.items.filter((h) => !h.disabled) ?? [];
  const names = sameTagged(heads.map((h) => h.repo));
  return (
    <aside className="act-r">
      <section className="side">
        <h2 className="side-h">
          Main and crons
          <Link to="/main" className="r">
            last 12 runs
          </Link>
        </h2>
        <div className="card" data-testid="side-heads">
          {heads.length ? (
            heads.map((h) => <HeadMini key={`${h.repo}/${h.kind}/${h.name}`} h={h} names={names} now={now} />)
          ) : (
            <div className="side-empty">{headsQ.data ? 'No default branch has run yet.' : ' '}</div>
          )}
        </div>
      </section>
      <Latest now={now} />
    </aside>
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

function Latest({ now }: { now: number }) {
  // the user's repositories are read after the first paint: this column is not part of it
  const ready = useAfterPaint();
  const scope = useScope({ auto: ready });
  const list = useInfiniteQuery({ ...q.pipelines({ repo: scope.repos }), enabled: ready && scope.repos.length > 0 });
  const items = list.data?.pages[0]?.items.slice(0, LATEST) ?? [];
  return (
    <section className="side">
      <h2 className="side-h">
        Latest pipelines
        <Link to="/pipelines" className="r">
          all pipelines
        </Link>
      </h2>
      <div className="card" data-testid="side-latest">
        {items.length === 0 && <div className="side-empty"> </div>}
        {items.map((p) => {
          const [key, title] = splitTicket(p.title);
          return (
            <Link
              key={p.id}
              className="lt"
              to="/r/$owner/$repo/p/$number"
              params={{ ...repoParams(p.repo), number: String(p.number) }}
            >
              <Began run={p} now={now} />
              <Glyph kind={kindOf(p.status)} size={14} label={p.status} />
              <span className="n">#{p.number}</span>
              <span className="x">
                {key && <span className="i3">{key} </span>}
                {title || p.commit.slice(0, 7)}
              </span>
              <Avatar login={p.author} src={p.author_avatar} size={20} />
            </Link>
          );
        })}
      </div>
    </section>
  );
}
