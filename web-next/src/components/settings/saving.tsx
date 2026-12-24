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

// A setting that is saved as it is picked (Saver), and the line that tells how
// that goes.
import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { changeSettings, settingsQ, type SetsAt } from '../../lib/api/settings';
import { Saver, type Saving } from '../../lib/saver';
import { reasonOf } from '../../lib/reason';

/**
 * One for each setting. The button that was pressed may be gone once it is
 * saved: then what `focus` selects within the card has the focus.
 */
export function useSaving(at: SetsAt, id: number, focus: string) {
  const qc = useQueryClient();
  const [saver] = useState(() => {
    const query = settingsQ.of(at, id);
    return new Saver({
      send: (patch) => changeSettings(qc, at, id, patch),
      read: async () => {
        // not one that began before the change
        await qc.cancelQueries({ queryKey: query.queryKey });
        return qc.fetchQuery({ ...query, staleTime: 0, retry: false });
      },
      now: () => qc.getQueryData(query.queryKey),
    });
  });
  const saving = useSyncExternalStore(saver.listen, saver.get);
  const card = useRef<HTMLDivElement>(null);
  /** what has the focus then, sooner than `focus` */
  const pressed = useRef<string | false>(false);
  useEffect(() => {
    if (pressed.current === false) return;
    const find = (what: string) => (what ? card.current?.querySelector<HTMLElement>(what) : undefined);
    if (document.activeElement === document.body) (find(pressed.current) ?? find(focus))?.focus();
    else if (saving.pending) return;
    pressed.current = false;
  });
  return {
    card,
    saving,
    save: saver.save,
    clear: saver.clear,
    /** what a button does that may be gone after it */
    press: (does: () => void, first?: string) => () => {
      pressed.current = first ?? '';
      does();
    },
  };
}

export type Saves = ReturnType<typeof useSaving>;

/** The foot of a card: how the last change went, else what is given; can: the right to change it
 * is there still; end: a button that is there with either. */
export function Foot({ of, can, end, children }: { of?: Saves; can: boolean; end?: ReactNode; children: ReactNode }) {
  const { pending, said, undo, failed } = of?.saving ?? {};
  const press = of?.press;
  const Undo = can && undo && (
    <button type="button" className="btn sm" onClick={press?.(undo)}>
      Undo
    </button>
  );
  return (
    <div
      className={'foot' + (failed ? ' bad' : said ? ' chg' : '')}
      role={failed ? 'alert' : 'status'}
      aria-busy={!!pending}
    >
      {pending ? (
        <span>Saving…</span>
      ) : failed ? (
        <>
          <span>
            <b>{told(failed)}</b> {reasonOf(failed.error)}
          </span>
          {Undo}
          {can && failed.again && (
            <button type="button" className="btn sm" onClick={press?.(failed.again)}>
              Try again
            </button>
          )}
        </>
      ) : said ? (
        <>
          <span>{said}</span>
          {Undo}
        </>
      ) : (
        children
      )}
      {end}
    </div>
  );
}

export const told = ({ known, last }: NonNullable<Saving['failed']>) =>
  !known
    ? 'It is not known whether it was changed.'
    : last
      ? 'The last change was not taken, the one before it holds.'
      : 'It was not changed.';
