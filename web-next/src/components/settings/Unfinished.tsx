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

// The pipelines of a repository that are not over: it is neither turned off
// nor deleted before they are.
import { useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { cancelUnfinished, contentsQ } from '../../lib/api/changeRepo';
import { unfinishedText } from '../../lib/model/repository';

/** What there is of the repository, read again until its pipelines are over. waits: they are not. */
export function useContents(id: number) {
  const read = useQuery({
    ...contentsQ(id),
    refetchInterval: ({ state }) => (state.data?.unfinished?.length ? 2000 : false),
  });
  return { ...read, waits: !!read.data?.unfinished?.length };
}

/** In the question, before it is asked: how many there are, and their cancel. */
export function Unfinished({ id, off }: { id: number; off?: boolean }) {
  const qc = useQueryClient();
  const left = useContents(id).data?.unfinished ?? [];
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
    setNot(await cancelUnfinished(qc, id, left));
    setBusy(false);
  };
  return (
    <>
      <span className="lo" role="status" tabIndex={-1} ref={told}>
        {left.length > 0 ? unfinishedText(left, off ? 'turned off' : 'deleted') : had && 'Its pipelines are over.'}
      </span>
      {some && (
        <button type="button" className="btn sm" aria-disabled={busy} onClick={() => void cancel()}>
          {busy ? 'Canceling…' : left.length === 1 ? 'Cancel it' : 'Cancel them'}
        </button>
      )}
      {!busy && failed.length > 0 && (
        <span className="er" role="alert">
          {failed.map((p) => '#' + p.number).join(', ')} {failed.length === 1 ? 'was' : 'were'} not canceled.{' '}
          {not.get(failed[0]!.id!)}
        </span>
      )}
    </>
  );
}
