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

// A minimal list of a repository's pipelines: the page the budget
// "list → pipeline ≤ 100 ms from cache" starts from. Not the U1 list.
import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, Link } from '@tanstack/react-router';
import { q } from '../api/client';
import { Glyph } from '../ui/glyphs';
import { ago, kindOf, repoTag, splitTicket } from '../model/pipeline';
import { mark, markPainted } from '../perf';
import { watchRepo } from '../live/events';

const route = getRouteApi('/r/$owner/$repo');

export function PipelineList() {
  const { owner, repo } = route.useParams();
  const full = `${owner}/${repo}`;
  const qc = useQueryClient();
  const { data } = useQuery(q.pipelines(full));
  useEffect(() => {
    markPainted('list:content');
    if (data) watchRepo(qc, full, data.event_id);
  }, [qc, full, data]);
  const now = Date.now();
  return (
    <div className="plist" style={{ overflow: 'auto', paddingBottom: 24 }}>
      <div className="crumbs">
        <span className="tag">{repoTag(repo)}</span>
        <span>{full}</span>
      </div>
      <div className="head">
        <h1>Pipelines</h1>
      </div>
      <section className="sec" style={{ marginTop: 18 }}>
        <div className="rows">
          {data?.items.map((p) => {
            const [key, rest] = splitTicket(p.title);
            return (
              <Link
                key={p.id}
                className="row"
                to="/r/$owner/$repo/p/$number"
                params={{ owner, repo, number: String(p.number) }}
                onClick={() => mark('nav:start')}
                data-testid={'pipeline-' + p.number}
              >
                <Glyph kind={kindOf(p.status)} size={16} />
                <span className="num mono">#{p.number}</span>
                <div className="t">
                  <div className="a">
                    {key && <span className="i3">{key} </span>}
                    {rest}
                  </div>
                  <div className="s">
                    <span className="mono">{p.source_branch ?? p.branch}</span> · {p.commit.slice(0, 7)} by {p.author} ·{' '}
                    {p.steps_total} steps
                  </div>
                </div>
                <span className="i3">{ago(p.finished_at ?? p.created_at, now)}</span>
              </Link>
            );
          })}
        </div>
      </section>
    </div>
  );
}
