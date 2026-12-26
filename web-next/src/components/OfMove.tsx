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

// Why somebody has a move, in a line: the same words on every screen.
import type { PullView } from '../lib/api/types';
import { count } from '../lib/format';
import { firstCause } from '../lib/model/firstCause';
import { personKey, whyOf, type Move } from '../lib/model/team';
import { Glyph } from './glyphs';
import { Names, useName } from './Names';

/** Why CI failed, when that is what to do about it. */
export function Cause({ p }: { p: PullView }) {
  const first = p.head && firstCause(p.head);
  if (!first?.cause) return null;
  return (
    <>
      <Glyph kind="cause" size={11} />
      <b className="cl">{first.step.name}</b>
      <span className="why">{first.cause.title}</span>
    </>
  );
}

export const why = (text: string) => <span className="why">{text}</span>;
/** Who owes it a review. */
export const owing = (p: PullView) => (p.reviewers ?? []).filter((r) => r.task && !r.team).map((r) => r.login);

/** Why it is their move, and who waits for it. */
export function OfMove({ m, who }: { m: Move; who: { key: string } }) {
  const { p } = m;
  const name = useName();
  if (m.slot === 'review') {
    const others = owing(p).filter((l) => personKey(l) !== who.key);
    return (
      <>
        {p.author_bot || !p.author ? (
          why(p.author ? `opened by ${p.author}` : 'its author has no account any more')
        ) : (
          <>
            <Names logins={[p.author]} />
            {why(name(p.author) === 'you' ? 'wait' : 'waits')}
          </>
        )}
        {others.length > 0 && (
          <span className="ot">
            asked too: <Names logins={others} />
          </span>
        )}
      </>
    );
  }
  if (p.mover_role === 'main_owner')
    return why(`${p.target_branch || 'its base branch'} is red, and this waits for it`);
  if (m.slot === 'fix' && p.head?.failed_steps?.some((s) => s.cause)) return <Cause p={p} />;
  if (p.group === 'awaiting_author' && p.unanswered?.length)
    return (
      <>
        <Names logins={p.unanswered.map((r) => r.login ?? '')} />
        {why(p.threads_open ? `asked · ${count(p.threads_open, 'open thread')}` : 'asked')}
      </>
    );
  if (p.group === 'reviewers_silent')
    return (
      <>
        <Names logins={owing(p)} />
        {why('did not answer')}
      </>
    );
  return why(whyOf(p));
}
