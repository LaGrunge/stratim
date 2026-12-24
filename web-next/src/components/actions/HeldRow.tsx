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

// A pipeline on Actions that waits for the user's approval: why, since when, and the
// way to its page, which has the changes and the buttons.
import { memo } from 'react';
import { Link } from '@tanstack/react-router';
import type { Pipeline } from '../../lib/api/types';
import { runLink } from '../../lib/links';
import { shortAge } from '../../lib/time';
import { Avatar } from '../avatar';
import { Glyph } from '../glyphs';
import { openRow, PullTitle } from '../PullTitle';
import { RepoName, RepoTag } from '../RepoTag';

export const heldKey = (p: Pipeline) => 'held-' + p.id;

/** Why it waits, in the few words a row has room for: its page has the whole. */
const WHY: Record<string, string> = {
  forks: 'from a fork',
  pull_requests: 'pull requests wait here',
  all_events: 'all pipelines wait here',
};

export const HeldRow = memo(function HeldRow({
  p,
  names,
  me,
  now,
  selected,
}: {
  p: Pipeline;
  names: ReadonlyMap<string, string>;
  me: string;
  now: number;
  selected: boolean;
}) {
  const to = runLink(p.repo, p.number);
  const id = 'title-' + heldKey(p);
  return (
    <div
      role="listitem"
      className={'pr' + (selected ? ' sel' : '')}
      data-pull={heldKey(p)}
      data-testid={heldKey(p)}
      aria-current={selected ? 'true' : undefined}
      onClick={openRow}
    >
      <Link className="btn sm mv mv-acc" aria-describedby={id} {...to}>
        Review
      </Link>
      <Glyph kind="pend" size={16} label="Waits for approval" />
      <div className="t">
        <div className="a">
          <span className="id">
            <RepoTag repo={p.repo} />
            {p.pull_request ? `#${p.pull_request}` : null}
          </span>
          <PullTitle p={p} to={to} id={id} />
        </div>
        <div className="s">
          <RepoName repo={p.repo} names={names} />
          <span>
            {p.author && `by ${p.author} · `}
            {WHY[p.approval?.required_for ?? ''] ?? p.approval?.reason}
          </span>
        </div>
      </div>
      <span className="cks">
        <span className="h">pipeline #{p.number}</span>
        <span className="h">{p.commit.slice(0, 7)}</span>
      </span>
      <span className="rv">
        <Avatar login={p.author ?? ''} me={me} size={24} src={p.author_avatar} />
      </span>
      <span className="age" title="Waiting since">
        {shortAge(p.created_at, now)}
      </span>
    </div>
  );
});
