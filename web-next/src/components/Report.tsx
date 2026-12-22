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

// What the pages of a report (Stats, Flakes) say of its read.
import { dayLabel, dayStart, hhmm } from '../lib/model/pipelines';
import './Report.css';

/** The numbers shown are of an earlier read: the last one failed. */
export function Stale({ at, error, busy, onRetry }: { at: number; error: Error; busy: boolean; onRetry: () => void }) {
  const [day, today] = [dayStart(at), dayStart(Date.now())];
  const when = (day === today ? '' : dayLabel(day, today) + ', ') + hhmm(new Date(at).toISOString());
  return (
    <p className="rp-old" role="alert" data-testid="report-stale">
      These numbers were read at {when}; the last read failed: {error.message}.{' '}
      <button type="button" aria-disabled={busy} onClick={() => !busy && onRetry()}>
        Try again
      </button>
    </p>
  );
}

/** There is no answer to show: the read failed. */
export function ReadError({
  what,
  error,
  busy,
  onRetry,
}: {
  what: string;
  error: Error;
  busy: boolean;
  onRetry: () => void;
}) {
  return (
    <div className="card rp-e" role="alert" data-testid="report-error">
      <h2>{what} could not be read</h2>
      <p>{error.message}</p>
      <button type="button" className="btn sm mv" disabled={busy} onClick={onRetry}>
        Try again
      </button>
    </div>
  );
}
