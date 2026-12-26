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

// A pipeline that waits for the user to approve it.
import { memo } from 'react';
import { Link } from '@tanstack/react-router';
import type { Pipeline } from '../../lib/api/types';
import { runLink } from '../../lib/links';
import { markOfAge } from '../../lib/model/team';
import { Avatar } from '../avatar';
import { RepoName } from '../RepoTag';
import { Row, titleId } from './Row';

export const heldKey = (p: Pick<Pipeline, 'id'>) => 'held-' + p.id;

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
  const key = heldKey(p);
  return (
    <Row
      id={key}
      test={key}
      ci="pend"
      repo={p.repo}
      number={p.pull_request}
      of={p}
      to={to}
      since={p.created_at}
      mark={markOfAge(p.created_at, now)}
      now={now}
      selected={selected}
      move={
        <Link className="btn sm mv mv-acc" aria-describedby={titleId(key)} {...to}>
          Approve the run
        </Link>
      }
    >
      <div className="s">
        <RepoName repo={p.repo} names={names} />
        {p.author && (
          <span className="nmi">
            <span className="face" aria-hidden="true">
              <Avatar login={p.author} me={me} size={16} src={p.author_avatar} />
            </span>
            <span>{p.author}</span>
          </span>
        )}
        <span className="why">{WHY[p.approval?.required_for ?? ''] ?? p.approval?.reason}</span>
      </div>
    </Row>
  );
});
