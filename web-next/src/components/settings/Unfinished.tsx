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

// The pipelines that are not over: a repository is neither turned off nor
// deleted before they are, nor is an organization of such ones deleted.
import { useEffect, useRef, useState } from 'react';
import { useQueryClient, type QueryKey } from '@tanstack/react-query';
import { cancelUnfinished } from '../../lib/api/cancelUnfinished';
import type { UnfinishedPipeline } from '../../lib/api/generated';
import { unfinishedText } from '../../lib/model/unfinished';
import { Why } from '../SignedOut';

/** What there is of one, for its query: read again until its pipelines are over. */
export const untilOver = {
  refetchInterval: ({ state }: { state: { data?: { unfinished?: readonly UnfinishedPipeline[] } } }) =>
    state.data?.unfinished?.length ? 2000 : (false as const),
};

/** In the question, before it is asked: how many there are, and their cancel. what: “it can be deleted”; contents:
 * the key of the query that tells of them. */
export function Unfinished({
  left = [],
  what,
  contents,
  whyNot,
}: {
  left?: readonly UnfinishedPipeline[];
  what: string;
  contents: QueryKey;
  whyNot: (e: unknown) => string;
}) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [not, setNot] = useState<ReadonlyMap<number, string>>(new Map());
  const [had, setHad] = useState(false);
  const told = useRef<HTMLSpanElement>(null);
  const some = left.some((p) => !p.canceled);
  // by now: it may be over, or canceled, all the same
  const failed = left.filter((p) => !p.canceled && not.has(p.id!));
  useEffect(() => {
    // the button that had the focus is gone
    if (had && !some && document.activeElement === document.body) told.current?.focus();
  }, [had, some]);
  const cancel = async () => {
    if (busy) return;
    setBusy(true);
    setHad(true);
    setNot(new Map());
    setNot(await cancelUnfinished(qc, contents, left, whyNot));
    setBusy(false);
  };
  return (
    <>
      <span className="lo" role="status" tabIndex={-1} ref={told}>
        {left.length > 0 ? unfinishedText(left, what) : had && 'Its pipelines are over.'}
      </span>
      {some && (
        <button type="button" className="btn sm" aria-disabled={busy} onClick={() => void cancel()}>
          {busy ? 'Canceling…' : left.length === 1 ? 'Cancel it' : 'Cancel them'}
        </button>
      )}
      {!busy && failed.length > 0 && (
        <span className="er" role="alert">
          {failed.map((p) => (p.repo ? p.repo + ' ' : '') + '#' + p.number).join(', ')}{' '}
          {failed.length === 1 ? 'was' : 'were'} not canceled. <Why text={not.get(failed[0]!.id!)!} />
        </span>
      )}
    </>
  );
}
