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

// What the forge tells of a pull request beside its CI, as small marks in its
// row: whether it merges into its base, who reviews it with their verdicts, and
// the threads that are open. Nothing where the forge does not tell.
import type { PullReviewer, PullView } from '../../lib/api/types';
import { Avatar } from '../avatar';
import { Glyph } from '../glyphs';

/** Reviewers that fit under the name of the author; the worst verdicts are first, the title tells the others. */
const REVIEWERS_SHOWN = 3;

const VERDICT: Record<string, string> = {
  approved: 'approved',
  changes_requested: 'requests changes',
  commented: 'commented',
  dismissed: 'review dismissed',
};

/** carl approved, asked again */
export function verdict(r: PullReviewer): string {
  const said = r.state && (VERDICT[r.state] ?? r.state.replaceAll('_', ' '));
  if (!said) return `${r.login}${r.team ? ' (team)' : ''}: asked to review`;
  return `${r.login}: ${said}${r.requested ? ', asked again' : ''}`;
}

export function BaseMark({ p }: { p: PullView }) {
  if (p.conflict_since)
    return (
      <span className="bm bad" title={`Conflicts with ${p.target_branch || 'its base'}`}>
        conflict
      </span>
    );
  if (p.merge_state === 'behind')
    return (
      <span className="bm" title={`Has to be updated from ${p.target_branch || 'its base'} before it can be merged`}>
        behind
      </span>
    );
  return null;
}

export function ThreadsMark({ n }: { n: number | undefined }) {
  if (!n) return null;
  const says = n === 1 ? '1 open thread waits for the author' : `${n} open threads wait for the author`;
  return (
    <span className="th" title={says} role="img" aria-label={says}>
      <svg width="13" height="13" viewBox="0 0 13 13" fill="none" stroke="currentColor" strokeWidth="1.3">
        <path d="M2.5 1.9h8a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H6.3L3.8 11.3V8.9H2.5a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1z" />
      </svg>
      {n}
    </span>
  );
}

export function Reviewers({ of, me }: { of: readonly PullReviewer[]; me: string | undefined }) {
  const shown = of.length > REVIEWERS_SHOWN ? of.slice(0, REVIEWERS_SHOWN - 1) : of;
  const rest = of.slice(shown.length);
  return (
    <div className="rv">
      {shown.map((r) => {
        // an approval that is asked for again does not stand
        const kind =
          r.state === 'changes_requested' ? 'fail' : r.state === 'approved' && !r.requested ? 'ok' : undefined;
        const says = verdict(r);
        return (
          <span
            key={(r.team ? 't:' : '') + r.login}
            className={'r1' + (kind ? ' ' + kind : r.state && !r.requested ? '' : ' wait') + (r.team ? ' team' : '')}
            role="img"
            aria-label={says}
            title={says}
          >
            <Avatar login={r.login} me={me} size={18} src={r.avatar} />
            {kind && <Glyph kind={kind} size={9} />}
          </span>
        );
      })}
      {rest.length > 0 && (
        <span className="rr" title={rest.map(verdict).join('\n')}>
          +{rest.length}
        </span>
      )}
    </div>
  );
}
