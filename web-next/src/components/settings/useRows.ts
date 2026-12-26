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

// What the lists of the server do alike: one question or change at a time, told where
// it was asked, or over another page if this one was left; and where the focus goes.
import { useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useRouterState } from '@tanstack/react-router';
import { otherUser } from '../../lib/api/client';
import type { Ended } from '../../lib/api/people';
import { tellLost } from '../../lib/left';
import { forChange } from '../../lib/signedOut';

export interface Asked<A> {
  id: number;
  /** what is asked about it */
  what: A;
}

/** Something typed is not saved yet: the page is not left by itself (lib/signedOut.ts), nor by the browser without a question. */
export const useTyped = (is: boolean) =>
  useEffect(() => {
    if (!is) return;
    const holds = (e: Event) => e.preventDefault();
    window.addEventListener('beforeunload', holds);
    return () => window.removeEventListener('beforeunload', holds);
  }, [is]);

export function useRows<A extends string>(section: string, rows: readonly { id: number }[]) {
  const qc = useQueryClient();
  const [asked, setAsked] = useState<Asked<A>>();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<{ known: boolean; why: string }>();
  const [said, setSaid] = useState('');
  const sending = useRef(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);

  const card = useRef<HTMLDivElement>(null);
  const rowOf = (id: number) => card.current?.querySelector<HTMLElement>(`[data-id="${id}"]`);
  /** the row that gets the focus when what had it is gone; if it is gone too, the list */
  const next = useRef<number>(undefined);
  useEffect(() => {
    if (next.current === undefined || asked) return;
    const row = rowOf(next.current);
    next.current = undefined;
    const has = document.activeElement;
    if (has && has !== document.body && !has.matches('.h-l')) return;
    (row?.querySelector<HTMLElement>('.dos button') ?? card.current?.querySelector<HTMLElement>('.h-l'))?.focus();
  }, [asked, rows]);

  const hash = useRouterState({ select: (s) => s.location.hash });
  const aimed = rows.some((r) => String(r.id) === hash) ? Number(hash) : undefined;
  useEffect(() => {
    if (aimed !== undefined) rowOf(aimed)?.scrollIntoView({ block: 'nearest' });
  }, [aimed]);

  const ask = (id: number, what: A) => {
    if (sending.current) return;
    setSaid('');
    setFailed(undefined);
    setAsked({ id, what });
  };
  const close = () => {
    if (sending.current) return;
    next.current = asked?.id;
    setAsked(undefined);
    setFailed(undefined);
  };
  /** Whether it was done; title: of what is told if the page is left. */
  const does = async (title: string, what: () => Promise<Ended>, done?: string): Promise<boolean> => {
    if (sending.current) return false;
    sending.current = true;
    setBusy(true);
    setFailed(undefined);
    setSaid('');
    const other = await forChange(() => otherUser(qc));
    const r: Ended = other ? { is: 'failed', known: true, why: other } : await what();
    sending.current = false;
    if (!alive.current) {
      if (r.is === 'failed') tellLost({ at: 'server', name: 'Server', section, title, known: r.known, why: r.why });
      return r.is === 'done';
    }
    setBusy(false);
    if (r.is === 'failed') {
      setFailed(r);
      return false;
    }
    if (done) {
      next.current = asked?.id;
      setAsked(undefined);
      setSaid(done);
    }
    return true;
  };

  // somebody else deleted the one that is asked about
  const gone = !busy && !!asked && !rows.some((r) => r.id === asked.id);
  useEffect(() => {
    if (!gone) return;
    next.current = -1;
    setAsked(undefined);
    setSaid('It was deleted meanwhile.');
  }, [gone]);

  return { asked, busy, failed, said, aimed, card, alive, ask, close, does, setSaid };
}
