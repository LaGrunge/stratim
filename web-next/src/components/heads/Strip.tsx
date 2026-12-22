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

import { memo } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { APP_BASE } from '../../lib/base';
import type { RunCell } from '../../lib/api/types';
import { stripBars } from '../../lib/model/heads';
import { clock, STATUS_WORD } from '../../lib/model/pipeline';
import { repoParams } from '../../lib/model/pipelines';

/**
 * The last runs of a branch or cron, oldest left: a bar per run, its height
 * the run's duration, its colour the status; each a link to its pipeline.
 */
export const Strip = memo(function Strip({
  runs,
  repo,
  last,
  height = 26,
  bar,
}: {
  runs: readonly RunCell[];
  repo: string;
  last?: number;
  height?: number;
  /** the width of a bar; without it the page's styles give one */
  bar?: number;
}) {
  const bars = stripBars(runs, last);
  const navigate = useNavigate();
  const { owner, repo: name } = repoParams(repo);
  // plain links: a strip has up to 30, a router Link each would cost the first paint
  const href = (n: number) => `${APP_BASE}r/${encodeURIComponent(owner)}/${encodeURIComponent(name)}/p/${n}`;
  return (
    <span className="strip" style={{ height }} role="list" aria-label="Last runs, oldest first">
      {bars.map(({ run, kind, h }) => (
        <a
          key={run.id}
          role="listitem"
          href={href(run.number)}
          onClick={(e) => {
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            void navigate({
              to: '/r/$owner/$repo/p/$number',
              params: { owner, repo: name, number: String(run.number) },
            });
          }}
          className={'sb k-' + kind}
          style={{ height: Math.round(h * height), width: bar }}
          title={`#${run.number} · ${STATUS_WORD[kind] ?? run.status}${run.duration_s ? ' · ' + clock(run.duration_s) : ''}${run.title ? '\n' + run.title : ''}${run.cause_title ? '\n' + run.cause_title : ''}`}
          aria-label={`#${run.number} ${run.status}`}
        />
      ))}
    </span>
  );
});
