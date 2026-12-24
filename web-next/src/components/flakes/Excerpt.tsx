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

// The lines of a log around the first cause of a failure: those kept with it,
// else read from the log. They are text of the build, shown as text only.
import { useQuery } from '@tanstack/react-query';
import { HttpError } from '../../lib/api/client';
import { logQ } from '../../lib/api/logs';
import { ownArrows } from '../../lib/focus';
import { linesOf, type Failure, type Line } from '../../lib/model/flakes';
import { reasonOf } from '../../lib/reason';
import './Excerpt.css';

export function Excerpt({ f, kept = [] }: { f: Failure; kept?: readonly Line[] }) {
  const { step: id, deleted } = f.failed;
  const read = !kept.length && !deleted;
  const { data, error, isFetching, refetch } = useQuery({ ...logQ.around(id), enabled: read });
  if (deleted && !kept.length) return <Said>The pipeline was deleted, and its log with it.</Said>;
  if (read && !data) {
    if (!error || isFetching) return <Said>Reading the log…</Said>;
    if (error instanceof HttpError && error.status === 404) return <Said>There is no log of this step any more.</Said>;
    return (
      <Said>
        The log could not be read: {reasonOf(error)}{' '}
        <button type="button" className="lnk" onClick={() => void refetch()}>
          Try again
        </button>
      </Said>
    );
  }
  const lines = kept.length ? kept : linesOf(data?.lines);
  if (!lines.length) return <Said>The log has no lines: they were deleted, or the step wrote none.</Said>;
  // a window around no cause is the end of the log
  const at = read ? data?.around : f.line;
  return (
    <>
      {!at && <Said>No cause was found in the log; it ends with:</Said>}
      <div
        className="xl mono"
        onKeyDown={ownArrows}
        tabIndex={0}
        role="group"
        aria-label="Lines of the log"
        data-testid="excerpt"
      >
        {lines.map((l) => (
          <div key={l.n} className={l.n === at ? 'hit' : undefined}>
            <i>{l.n}</i>
            <span>{l.text}</span>
          </div>
        ))}
      </div>
    </>
  );
}

const Said = ({ children }: { children: React.ReactNode }) => (
  <p className="xl-n" role="status">
    {children}
  </p>
);
