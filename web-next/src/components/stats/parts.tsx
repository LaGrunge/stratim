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

// The small parts the cards of the statistics share.
import type { Said } from '../../lib/model/stats';
import { dayLabel, dayStart, hhmm } from '../../lib/model/pipelineList';

/** A change in words; an empty cell when the week before is not known. */
export function Change({ said, className }: { said: Said | undefined; className: string }) {
  return (
    <span
      className={className + (said?.tone ? ' d-' + said.tone : '')}
      title={said ? undefined : 'Nothing to compare with'}
    >
      {said?.text ?? '–'}
    </span>
  );
}

/** The numbers shown are of an earlier read: the last one failed. */
export function Stale({ at, error, busy, onRetry }: { at: number; error: Error; busy: boolean; onRetry: () => void }) {
  const [day, today] = [dayStart(at), dayStart(Date.now())];
  const when = (day === today ? '' : dayLabel(day, today) + ', ') + hhmm(new Date(at).toISOString());
  return (
    <p className="st-old" role="alert" data-testid="stats-stale">
      These numbers were read at {when}; the last read failed: {error.message}.{' '}
      <button type="button" aria-disabled={busy} onClick={() => !busy && onRetry()}>
        Try again
      </button>
    </p>
  );
}
