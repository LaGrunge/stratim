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

// A row of Actions: the move, the state of CI, the pull request or the pipeline
// with the reason under its title, and how long it waits.
import type { ReactNode } from 'react';
import type { LinkProps } from '@tanstack/react-router';
import type { Ticket } from '../../lib/api/types';
import type { Kind } from '../../lib/model/kind';
import type { Mark } from '../../lib/model/team';
import { STATUS_WORD } from '../../lib/model/words';
import { Glyph } from '../glyphs';
import { openRow, PullTitle } from '../PullTitle';
import { RepoTag } from '../RepoTag';
import { Waited } from '../Waited';

/** The title of a row: what its move, which comes before it, is of. */
export const titleId = (id: string) => 'title-' + id;

export function Row({
  id,
  test,
  move,
  ci,
  repo,
  number,
  of,
  to,
  draft,
  since,
  mark,
  now,
  selected,
  told,
  children,
}: {
  /** its key among the rows */
  id: string;
  test: string;
  move: ReactNode;
  ci: Kind;
  repo: string;
  number: number | string | undefined;
  of: { title?: string; tickets?: Ticket[] };
  to: LinkProps;
  draft?: boolean;
  since: string | undefined;
  mark: Mark;
  now: number;
  selected: boolean;
  /** what became of its move, in place of the reason */
  told?: string | false;
  children: ReactNode;
}) {
  const title = titleId(id);
  return (
    <div
      role="listitem"
      className={'pr' + (selected ? ' sel' : '')}
      data-pull={id}
      data-testid={test}
      aria-current={selected ? 'true' : undefined}
      onClick={openRow}
    >
      {move}
      <Glyph kind={ci} size={16} label={'CI: ' + (ci === 'skip' ? 'no run' : (STATUS_WORD[ci] ?? ci).toLowerCase())} />
      <div className="t">
        <span className="id">
          <RepoTag repo={repo} />
          {number ? `#${number}` : null}
        </span>
        <div className="ln ph-clamp">
          <div className="a">
            <PullTitle p={of} to={to} id={title} by={title + '-s'} />
            {draft && <span className="draft">draft</span>}
          </div>
        </div>
        <div className="y" id={title + '-s'}>
          {told ? (
            <div className="s told" role="alert">
              {told}
            </div>
          ) : (
            children
          )}
        </div>
      </div>
      <Waited since={since} mark={mark} now={now} />
    </div>
  );
}
