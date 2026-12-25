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
import { useContext, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { HttpError } from '../../lib/api/client';
import { changeSettings, readSettings } from '../../lib/api/changeSettings';
import { settingsQ, type SetsAt } from '../../lib/api/settings';
import { tellLost, type Lost } from '../../lib/left';
import { APPROVAL_KEY, askedAbout, faultOf, VISIBILITY_KEY } from '../../lib/model/fields';
import { Saver, type Saving } from '../../lib/saver';
import { reasonOf } from '../../lib/reason';
import { useSecondClick } from '../../lib/secondClick';
import { OrgForge } from './level';

/**
 * One for each setting. The button that was pressed may be gone once it is
 * saved: then what `focus` selects within the card has the focus.
 */
type Where = Omit<Lost, 'known' | 'why'>;
type Failed = NonNullable<Saving['failed']>;

/** The page is left: when what is on its way fails, that is told elsewhere. */
function follow(saver: Saver, where: Where) {
  const end = saver.listen(() => {
    const { pending, failed } = saver.get();
    // or it is still found out what became of it
    if (pending || (failed && !failed.again)) return;
    end();
    if (failed) tell(where, failed);
  });
}
const tell = (where: Where, failed: Failed) => tellLost({ ...where, known: failed.known, why: whyOf(failed) });
/** A failure that was told on its page no longer than that may not have been seen. */
const SEEN_MS = 2000;

/** Why it failed, without the key the server names. */
export const whyOf = ({ error, keys }: Failed) =>
  reasonOf(error instanceof HttpError ? faultOf(error.message, keys).fault || error : error);

/** focus: what gets it when what was pressed is gone, the first of these that is there. */
export function useSaving(at: SetsAt, id: number, focus: readonly string[], of: Omit<Where, 'at' | 'name' | 'forge'>) {
  const qc = useQueryClient();
  const [saver] = useState(() => {
    const now = () => qc.getQueryData(settingsQ.of(at, id).queryKey);
    return new Saver({
      send: async (patch, mine) => {
        await changeSettings(qc, at, id, patch, mine);
        // the page has the answer before it is told to have it
        await new Promise((ok) => setTimeout(ok));
      },
      read: () => readSettings(qc, at, id),
      now,
      asks: (patch, pending) => askedAbout(now(), patch, pending),
    });
  });
  const { data } = useQuery({ ...settingsQ.of(at, id), enabled: false });
  useEffect(() => saver.check(), [saver, data]);
  const where = useRef<Where>(undefined);
  const forge = useContext(OrgForge);
  useEffect(() => void (where.current = data && { ...of, at, name: data.name, forge }));
  const saving = useSyncExternalStore(saver.listen, saver.get);
  const { failed } = saving;
  /** since when it is told here that it failed */
  const since = useRef(0);
  useEffect(() => void (since.current = performance.now()), [failed]);
  useEffect(
    () => () => {
      const { pending, failed } = saver.get();
      if (!where.current) return;
      if (pending || (failed && !failed.again)) follow(saver, where.current);
      // while the next page was read already
      else if (failed && performance.now() - since.current < SEEN_MS) tell(where.current, failed);
    },
    [saver],
  );
  const card = useRef<HTMLDivElement>(null);
  /** what has the focus then, sooner than `focus` */
  const pressed = useRef<string | false>(false);
  useEffect(() => {
    if (pressed.current === false) return;
    if (document.activeElement === document.body)
      [pressed.current || [], focus]
        .flat()
        .map((what) => card.current?.querySelector<HTMLElement>(what))
        .find(Boolean)
        ?.focus();
    else if (saving.pending) return;
    pressed.current = false;
  });
  return {
    card,
    saving,
    save: saver.save,
    /** as it is now, not as the page was drawn */
    now: saver.get,
    clear: saver.clear,
    /** what a button does that may be gone after it */
    press: (does: () => void, first?: string) => () => {
      pressed.current = first ?? '';
      does();
    },
  };
}

export type Saves = ReturnType<typeof useSaving>;

/** What is asked before one of these holds, by the key of its setting: the button, and what comes of it. */
const QUESTIONS: Record<string, { ask: string; yes: string; comes: string }> = {
  [VISIBILITY_KEY]: {
    ask: 'Make it public?',
    yes: 'Make it public',
    comes: 'Everybody will see the pipelines, their logs and artifacts, even without a login.',
  },
  [APPROVAL_KEY]: {
    ask: 'Run every pipeline at once?',
    yes: 'Run them at once',
    comes: 'Pull requests of anybody will run too, with what the repository gives its pipelines.',
  },
};

function Ask({ of, onYes, onNo }: { of: string; onYes: () => void; onNo: () => void }) {
  const { ask, yes, comes } = QUESTIONS[of]!;
  const button = useRef<HTMLButtonElement>(null);
  useSecondClick();
  useEffect(() => button.current?.focus(), []);
  return (
    <div
      className="foot chg ask"
      role="group"
      aria-label={ask}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        onNo();
      }}
    >
      <span>
        <b>{ask}</b> {comes}
      </span>
      <button type="button" className="btn quiet" onClick={onNo}>
        Cancel
      </button>
      <button type="button" className="btn pri" ref={button} onClick={onYes}>
        {yes}
      </button>
    </div>
  );
}

/** The foot of a card: how the last change went, else what is given; can: the right to change it
 * is there still; end: a button that is there with either. */
export function Foot({ of, can, end, children }: { of?: Saves; can: boolean; end?: ReactNode; children: ReactNode }) {
  const { pending, said, undo, failed, asks } = of?.saving ?? {};
  const press = of?.press;
  if (of && asks && can) return <Ask of={asks.of} onYes={of.press(asks.yes)} onNo={of.press(asks.no)} />;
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
            <b>{told(failed)}</b> {whyOf(failed)}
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
