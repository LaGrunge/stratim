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

// What the page of a report by days (Stats, Flakes) shows of its read.
import type { ReactNode } from 'react';
import { dayLabel, dayStart, hhmm } from '../lib/model/days';
import type { Report } from '../lib/useReport';
import { useStyled } from '../lib/layout';
import { reasonOf } from '../lib/reason';
import './Report.css';

/** The numbers shown are of an earlier read: the last one failed. */
export function Stale({ at, error, busy, onRetry }: { at: number; error: Error; busy: boolean; onRetry: () => void }) {
  const [day, today] = [dayStart(at), dayStart(Date.now())];
  const when = (day === today ? '' : dayLabel(day, today) + ', ') + hhmm(new Date(at).toISOString());
  return (
    <p className="rp-old" role="alert" data-testid="report-stale">
      These numbers were read at {when}; the last read failed: {reasonOf(error)}{' '}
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
      <p>{reasonOf(error)}</p>
      <button type="button" className="btn sm mv" disabled={busy} onClick={onRetry}>
        Try again
      </button>
    </div>
  );
}

/** The page under its filters: the report, with a note when its last read failed, or why there is none. */
export function ReportBody<T>({
  report: { data, readAt, error, busy, was, again, body },
  what,
  css,
  loading,
  className,
  testid,
  children,
}: {
  report: Report<T>;
  what: string;
  /** what it looks like in a narrow window: with none yet it is still loading */
  css: string;
  loading: ReactNode;
  className: string;
  testid?: string;
  children: (data: T) => ReactNode;
}) {
  const styled = useStyled(css);
  return (
    <div
      className={'rp-body ' + className + (was ? ' was' : '')}
      aria-busy={was || (data === undefined && !error)}
      ref={body}
      tabIndex={-1}
      data-testid={testid}
    >
      {!styled ? (
        loading
      ) : data !== undefined ? (
        <>
          {error && <Stale at={readAt} error={error} busy={busy} onRetry={again} />}
          {children(data)}
        </>
      ) : error ? (
        <ReadError what={what} error={error} busy={busy} onRetry={again} />
      ) : (
        loading
      )}
    </div>
  );
}
