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

// A pull request in which the user has something to do: the verb is the button,
// the reason is under the title.
import { memo, type ReactNode } from 'react';
import type { PullView } from '../../lib/api/types';
import { pullLink } from '../../lib/links';
import { kindBefore } from '../../lib/model/firstCause';
import { kindOf } from '../../lib/model/kind';
import { againOf, doOf, ofCI } from '../../lib/model/mine';
import { headLine } from '../../lib/model/pulls';
import { readyWhy } from '../../lib/model/ready';
import { alsoOf, idOf, markOf, type Move } from '../../lib/model/team';
import { FailingRun } from '../FailingRun';
import { Glyph } from '../glyphs';
import { OfMove } from '../OfMove';
import { RepoName } from '../RepoTag';
import { StoppedCause } from '../StoppedCause';
import { Button, Told } from './Button';
import { Row, titleId } from './Row';
import { useAgain, type OnRestart, type RowAction } from './useRestarts';

export const MoveRow = memo(function MoveRow({
  m,
  who,
  names,
  now,
  selected,
  theirs,
  action: acted,
  onRestart,
}: {
  m: Move;
  who: { key: string };
  /** of the repositories whose tag is another's too */
  names: ReadonlyMap<string, string>;
  now: number;
  selected: boolean;
  /** of another: told, not offered */
  theirs: boolean;
  action: RowAction | undefined;
  onRestart: OnRestart;
}) {
  const { p } = m;
  const key = idOf(p);
  const does = doOf(m);
  const again = againOf(m);
  const { action, lost, told } = useAgain(acted, p.head?.id, again, does.t === 'restart');
  return (
    <Row
      id={key}
      test={'pull-' + p.number}
      ci={p.head ? kindOf(p.head.status) : 'skip'}
      repo={p.repo}
      number={p.number}
      of={p}
      to={pullLink(p.repo, p.number)}
      draft={p.draft}
      since={m.since}
      mark={markOf(m, now)}
      now={now}
      selected={selected}
      told={told}
      move={
        theirs ? (
          <Told tone={m.tone}>{does.t === 'restart' ? m.verb : does.label}</Told>
        ) : (
          <Button
            does={does}
            tone={m.tone}
            by={titleId(key)}
            repo={p.repo}
            again={again}
            action={action}
            lost={lost}
            onRestart={onRestart}
            title={m.slot === 'merge' ? readyWhy(p) : undefined}
          />
        )
      }
    >
      <Reason m={m} who={who} repo={<RepoName repo={p.repo} names={names} />} />
    </Row>
  );
});

/** Of CI what it says of the head, else the words of the move; then what else stands in the way. */
function Reason({ m, who, repo }: { m: Move; who: { key: string }; repo: ReactNode }) {
  const { p } = m;
  const head = p.head;
  const line = ofCI(m) ? headLine(p) : undefined;
  if (line?.t === 'failing')
    return (
      <FailingRun line={line} head={head!} eta={head!.eta_s}>
        {repo}
      </FailingRun>
    );
  const also = alsoOf(p);
  return (
    <div className="s" title={line?.t === 'failed' ? pathOf(line) : undefined}>
      {repo}
      {(line && ofHead(line, p)) || <OfMove m={m} who={who} />}
      {also.length > 0 && <span className="also">also {also.join(', ')}</span>}
    </div>
  );
}

type Line = ReturnType<typeof headLine>;

const pathOf = ({ step, cause }: Extract<Line, { t: 'failed' }>) =>
  `${step.workflow} › ${step.name}` + (cause ? `: ${cause.title}` : '');

function ofHead(line: Line, { head }: PullView): ReactNode {
  switch (line.t) {
    case 'error':
      return <StoppedCause error={line.error} word={line.word} />;
    case 'red':
      return (
        <span>
          #{head?.number} failed · {head?.steps_failed ?? 0} step{head?.steps_failed === 1 ? '' : 's'}, cause not known
        </span>
      );
    case 'failed': {
      const { cause, step, more } = line;
      const kind = cause && kindBefore(cause);
      return (
        <>
          <Glyph kind="cause" size={11} />
          {!cause && <b className="cl">{pathOf(line)}</b>}
          {kind && <b className="cl">{kind}</b>}
          <span className="why">{cause?.title ?? `exit ${step.exit_code ?? '?'}, cause not known yet`}</span>
          {more && <span className="i3 more">{more}</span>}
        </>
      );
    }
    case 'stopped':
      return <span>{line.text}</span>;
  }
}
