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

// What a pipeline that waits for an approval is answered with: the buttons that let
// it run or decline it. A phone has them in the bar of the header, else they are in
// the card that tells why it waits (WhyItWaits.tsx).
import { useCallback, useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { decidePipeline, HttpError, keepAnswer, keys, type Decision } from '../../lib/api/client';
import type { PipelineSummary } from '../../lib/api/types';
import { actionError } from '../../lib/model/actions';

export interface Deciding {
  /** another took its place, or its pull request has a newer commit: it can only be declined */
  outdated: boolean;
  busy?: Decision;
  /** told under the header: the card goes with the wait */
  error?: string;
  decide: (d: Decision) => void;
  dismiss: () => void;
}

/** What was answered of a pipeline, and what came of it. */
interface Answer {
  id: number;
  busy?: Decision;
  error?: string;
}

/** Approves or declines a pipeline; whatever became of it is then on the page. */
export function useDecide(p: PipelineSummary): Deciding {
  const qc = useQueryClient();
  const [last, setLast] = useState<Answer>();
  const sent = useRef(new Set<number>()); // two presses may come before a render
  const refocus = useRef<number | undefined>(undefined);
  const { id, repo, status } = p;
  const outdated = !!(p.approval?.newer_pipeline || p.approval?.newer_commit);
  // the pages of two pipelines may follow one another: each has its own answer
  const { busy, error }: Partial<Answer> = last?.id === id ? last : {};

  // the button with the focus went with the wait: what became of it has it then
  useEffect(() => {
    if (refocus.current === undefined) return;
    const here = refocus.current === id;
    refocus.current = undefined;
    if (here && document.activeElement === document.body) document.querySelector<HTMLElement>('.ppl .state')?.focus();
  }, [id, status, outdated]);

  const decide = (d: Decision) => {
    if (sent.current.has(id)) return;
    sent.current.add(id);
    refocus.current = id;
    setLast({ id, busy: d });
    const ended = (answer: Answer) => {
      sent.current.delete(id);
      setLast((l) => (l?.id === id ? answer : l));
    };
    decidePipeline(qc, id, d).then(
      (s) => {
        keepAnswer(qc, s);
        ended({ id });
      },
      (e: unknown) => {
        ended({ id, error: actionError(d, repo, e) });
        // somebody else decided it, or it was canceled
        if (e instanceof HttpError) void qc.invalidateQueries({ queryKey: keys.pipeline(id), exact: true });
      },
    );
  };
  return { outdated, busy, error, decide, dismiss: useCallback(() => setLast(undefined), []) };
}

/** Busy they keep the focus, and do nothing. */
export function DecideButtons({ deciding: { outdated, busy, decide } }: { deciding: Deciding }) {
  const button = (d: Decision, cls: string, word: string, doing: string) => (
    <button className={cls} onClick={() => decide(d)} aria-disabled={!!busy} aria-busy={busy === d} data-testid={d}>
      {busy === d ? doing : word}
    </button>
  );
  return (
    <>
      {button('decline', 'btn', 'Decline', 'Declining…')}
      {!outdated && button('approve', 'btn pri', 'Approve and run', 'Approving…')}
    </>
  );
}
