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
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQueryClient, type QueryClient } from '@tanstack/react-query';
import { decidePipeline, HttpError, keepAnswer, keys, type Decision } from '../../lib/api/client';
import type { ApprovalList, PipelineSummary } from '../../lib/api/types';
import { actionError } from '../../lib/model/actions';

export interface Deciding {
  /** another took its place, or its pull request has a newer commit: it can only be declined */
  outdated: boolean;
  busy?: Decision;
  /** told under the header: the card goes with the wait */
  error?: string;
  decide: (d: Decision) => void;
  /** a button goes that had the focus */
  onLost: () => void;
  dismiss: () => void;
}

/** What was answered of a pipeline, and what came of it. */
interface Answer {
  id: number;
  busy?: Decision;
  error?: string;
}

/**
 * A pipeline that is decided goes from what waits for the user at once, whether or not an
 * event tells; what else shows it is read again.
 */
function decided(qc: QueryClient, id: number) {
  qc.setQueriesData<ApprovalList>({ queryKey: keys.allApprovals }, (l) =>
    l?.items.some((p) => p.id === id) ? { ...l, items: l.items.filter((p) => p.id !== id), total: l.total - 1 } : l,
  );
  for (const queryKey of [keys.allApprovals, keys.allLists, keys.allPulls]) void qc.invalidateQueries({ queryKey });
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

  // the button with the focus went with the wait, whoever ended it: what became of it
  // has it then
  useEffect(() => {
    if (refocus.current === undefined) return;
    const here = refocus.current === id;
    refocus.current = undefined;
    if (here && document.activeElement === document.body) document.querySelector<HTMLElement>('.ppl .state')?.focus();
  }, [id, status, outdated]);

  const decide = useCallback(
    (d: Decision) => {
      if (sent.current.has(id)) return;
      sent.current.add(id);
      setLast({ id, busy: d });
      const ended = (answer: Answer) => {
        sent.current.delete(id);
        setLast((l) => (l?.id === id ? answer : l));
      };
      decidePipeline(qc, id, d).then(
        (s) => {
          keepAnswer(qc, s);
          decided(qc, id);
          ended({ id });
        },
        (e: unknown) => {
          ended({ id, error: actionError(d, repo, e) });
          // somebody else decided it, or it was canceled
          if (e instanceof HttpError) {
            void qc.invalidateQueries({ queryKey: keys.pipeline(id), exact: true });
            void qc.invalidateQueries({ queryKey: keys.allApprovals });
          }
        },
      );
    },
    [qc, id, repo],
  );
  const onLost = useCallback(() => void (refocus.current = id), [id]);
  const dismiss = useCallback(() => setLast(undefined), []);
  // the same one as long as nothing of it changed: the header is drawn again with it
  return useMemo(
    () => ({ outdated, busy, error, decide, onLost, dismiss }),
    [outdated, busy, error, decide, onLost, dismiss],
  );
}

/** Busy they keep the focus, and do nothing. */
export function DecideButtons({ deciding }: { deciding: Deciding }) {
  return (
    <>
      <DecideButton d="decline" cls="btn" word="Decline" doing="Declining…" deciding={deciding} />
      {!deciding.outdated && (
        <DecideButton d="approve" cls="btn pri" word="Approve and run" doing="Approving…" deciding={deciding} />
      )}
    </>
  );
}

function DecideButton({
  d,
  cls,
  word,
  doing,
  deciding: { busy, decide, onLost },
}: {
  d: Decision;
  cls: string;
  word: string;
  doing: string;
  deciding: Deciding;
}) {
  const ref = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const button = ref.current;
    return () => {
      // it is in the page still
      if (button && button === document.activeElement) onLost();
    };
  }, [onLost]);
  return (
    <button
      ref={ref}
      className={cls}
      onClick={() => decide(d)}
      aria-disabled={!!busy}
      aria-busy={busy === d}
      data-testid={d}
    >
      {busy === d ? doing : word}
    </button>
  );
}
