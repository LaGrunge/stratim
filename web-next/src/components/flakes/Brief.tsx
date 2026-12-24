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

// The task for an agent, as it is copied. It quotes text of the build: shown
// as text, never as markup.
import { useEffect, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { StepDays } from '../../lib/api/client';
import { reportsQ } from '../../lib/api/reports';
import { useCopy } from '../../lib/clipboard';
import { ownArrows } from '../../lib/focus';
import { briefLines } from '../../lib/model/flakes';
import { Icon } from '../glyphs';
import { ReadError, Stale } from '../Report';
import './Brief.css';

export function Brief({ id, days, stamp }: { id: number; days: StepDays; stamp?: string }) {
  const { data, dataUpdatedAt, error, isFetching, refetch } = useQuery(reportsQ.flakyBrief(id, days));
  // it tells the numbers of the step: read again as they change
  const of = useRef(stamp);
  useEffect(() => {
    if (of.current !== undefined && of.current !== stamp) void refetch();
    of.current = stamp;
  }, [stamp, refetch]);
  const { copy, state } = useCopy();
  const copied = state('brief');
  const text = data?.text;
  if (text === undefined)
    return error ? (
      <div className="pb">
        <ReadError what="The brief" error={error} busy={isFetching} onRetry={() => void refetch()} />
      </div>
    ) : (
      <p className="fk-n" role="status">
        Writing the brief…
      </p>
    );
  return (
    <div className="bf">
      {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={() => void refetch()} />}
      <div className="bfh">
        <span>
          Markdown with links to the logs, for a coding agent to look for the cause. It quotes text of the build.
        </span>
        <button type="button" className="btn pri sm" onClick={() => void copy('brief', text)}>
          <Icon name={copied === 'copied' ? 'check' : 'copy'} size={15} />
          {copied === 'copied' ? 'Copied' : copied === 'failed' ? 'Could not copy' : 'Copy'}
        </button>
        <span className="vh" role="status">
          {copied === 'copied' ? 'Copied' : copied === 'failed' ? 'Could not copy' : ''}
        </span>
      </div>
      <pre className="mono" onKeyDown={ownArrows} tabIndex={0} aria-label="The brief" data-testid="brief">
        {briefLines(text).map((l, i) => (
          <span key={i} className={l.look}>
            {l.text + '\n'}
          </span>
        ))}
      </pre>
    </div>
  );
}
